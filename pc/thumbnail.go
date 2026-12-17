package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

var unavailable = errors.New("Image preview unavailable.")

// CoDirex uploads require an unchanged file from the private upload manifest.
func uploadedPhoto(thread, client, path string) ([]byte, error) {
	if !uuid.MatchString(thread) {
		return nil, unavailable
	}
	base, err := attachmentRoot()
	if err != nil {
		return nil, unavailable
	}
	batch := strings.TrimPrefix(filepath.Base(filepath.Dir(path)), "message-")
	if !uuid.MatchString(batch) {
		return nil, unavailable
	}
	dir := filepath.Join(thread, "message-"+batch)
	name := filepath.Base(path)
	// Old messages contain absolute paths. Accept the exact historical spelling
	// for this submission, but always open the migrated file under the new root.
	legacy := filepath.Join(filepath.Dir(filepath.Dir(base)), "DirectCodex", "attachments", "v2")
	if !strings.EqualFold(filepath.Join(base, dir, name), filepath.Clean(path)) &&
		!strings.EqualFold(filepath.Join(legacy, dir, name), filepath.Clean(path)) {
		return nil, unavailable
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, unavailable
	}
	defer root.Close()
	raw, err := root.ReadFile(filepath.Join(dir, manifest))
	var hashes map[string]string
	if err != nil || json.Unmarshal(raw, &hashes) != nil || hashes[name] == "" {
		return nil, unavailable
	}
	if name == queueOwner || strings.HasPrefix(name, previewGrant) {
		return nil, unavailable
	}
	if !ownsPreview(hashes, batch, client, name) {
		return nil, unavailable
	}
	f, err := root.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, unavailable
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, normalUpload+1))
	if err != nil || len(data) > normalUpload || fmt.Sprintf("%x", sha256.Sum256(data)) != hashes[name] {
		return nil, unavailable
	}
	return data, nil
}

// Limit peak decoder memory across phones without locking chat reads.
var decoderSlot = make(chan struct{}, 1)

// Resolve queue membership on every request. The phone supplies neither
// a path nor the client ID used for upload manifest validation.
func (s *service) photoInput(ctx context.Context, q request) (item, error) {
	if q.Queued {
		if q.TurnID != "" {
			return item{}, unavailable
		}
		var result item
		err := s.visitQueue(ctx, q.ID, func(entry queuedInput) bool {
			if entry.ID != q.ItemID || (q.Revision != "" && q.Revision != entry.revision()) {
				return true
			}
			result = item{ID: entry.ID, ClientID: entry.ClientUserMessageID, Type: "userMessage", Content: entry.Input}
			return false
		})
		if err != nil || result.ID == "" {
			return item{}, unavailable
		}
		return result, nil
	}
	if q.TurnID == "" {
		return item{}, unavailable
	}
	var page struct{ Data []entry }
	err := s.call(ctx, "thread/items/read", object{"threadId": q.ID, "turnId": q.TurnID, "itemIds": []string{q.ItemID}, "deferImages": false}, &page)
	if err != nil || len(page.Data) != 1 {
		return item{}, unavailable
	}
	e := page.Data[0]
	if e.TurnID != q.TurnID || e.Item.ID != q.ItemID || e.Item.Type != "userMessage" && len(e.Item.viewedMedia()) == 0 {
		return item{}, unavailable
	}
	return e.Item, nil
}

// Video indices refer to file positions, independent of native image ordinals.
func framePath(thread, client string, index int) string {
	if !uuid.MatchString(thread) || !uuid.MatchString(client) || index < 0 || index >= 4 {
		return ""
	}
	root, err := attachmentRoot()
	if err != nil {
		return ""
	}
	return filepath.Join(root, thread, "message-"+client, frameName(index))
}

// A queue edit may move a video, or mix several batches. Its preview
// belongs to the original numbered file, never the current display index.
func videoPreviewPath(thread, path string) string {
	name := filepath.Base(path)
	if len(name) < 3 || name[0] < '1' || name[0] > '4' || name[1] != '-' {
		return ""
	}
	batch := strings.TrimPrefix(filepath.Base(filepath.Dir(path)), "message-")
	frame := framePath(thread, batch, int(name[0]-'1'))
	if frame == "" || !strings.EqualFold(filepath.Dir(path), filepath.Dir(frame)) {
		return ""
	}
	return frame
}

func documentPath(thread, path string) string {
	frame := videoPreviewPath(thread, path)
	if frame == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(frame), documentName(int(filepath.Base(path)[0]-'1')))
}

// Resolve the original slot against a queue revision or a specific sent item.
func (s *service) fileDocument(ctx context.Context, q request) (object, error) {
	if !uuid.MatchString(q.ID) || (q.Queued && q.Revision == "") || q.ItemID == "" || q.ImageIndex < 0 {
		return nil, unavailable
	}
	source, err := s.photoInput(ctx, q)
	var input []inputPart
	if err != nil || source.Type != "userMessage" || json.Unmarshal(source.Content, &input) != nil {
		return nil, unavailable
	}
	files, _ := messageFiles(input)
	if q.ImageIndex >= len(files) {
		return nil, unavailable
	}
	path := documentPath(q.ID, files[q.ImageIndex].path)
	if path == "" {
		return nil, unavailable
	}
	data, err := uploadedPhoto(q.ID, source.ClientID, path)
	var doc documentPreview
	if err != nil || json.Unmarshal(data, &doc) != nil {
		return nil, unavailable
	}
	return object{"pdf": doc.PDF, "jpeg": doc.JPEG, "text": doc.Text}, nil
}

func photoPreviewPath(thread, path string) string {
	frame := videoPreviewPath(thread, path)
	if frame == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(frame), photoFrameName(int(filepath.Base(path)[0]-'1')))
}

// Resolve preview-only images after matching native image parts. They must
// never consume an inline image or change the input retained by an edit.
func (f messageFile) photoPreview(thread string) string {
	if f.photo {
		return ""
	}
	path := photoPreviewPath(thread, f.path)
	if path != "" {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func addFilePreviews(m object, thread string, content json.RawMessage) {
	if m["attachments"] == nil {
		return
	}
	var parts []inputPart
	if json.Unmarshal(content, &parts) != nil {
		return
	}
	videos, _ := m["videos"].([]int)
	docs := object{}
	var photos []int
	files, _ := messageFiles(parts)
	for i, file := range files {
		if file.photo || file.photoPreview(thread) != "" {
			photos = append(photos, i)
			continue
		}
		path := videoPreviewPath(thread, file.path)
		if path != "" {
			if info, err := os.Lstat(documentPath(thread, file.path)); err == nil && info.Mode().IsRegular() {
				if original, err := os.Lstat(file.path); err == nil && original.Mode().IsRegular() {
					docs[fmt.Sprint(i)] = original.Size()
				}
				continue
			}
		}
		if path == "" || slices.Contains(videos, i) {
			continue
		}
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			videos = append(videos, i)
		}
	}
	if len(docs) > 0 {
		m["documents"] = docs
	}
	if len(photos) > 0 {
		m["photos"] = photos
	}
	if len(videos) > 0 {
		m["videos"] = videos
	}
}

type inputPart struct{ Type, Text, Name, Path, URL string }
type messageFile struct {
	attachmentRef
	image *inputPart
}

// Android addresses photos by photo ordinal and videos by attachment position.
// Use the same association for the list, queue and on-demand reads.
func messageFiles(input []inputPart) ([]messageFile, []string) {
	var files []messageFile
	var images []*inputPart
	var parts []string
	for i := range input {
		v := &input[i]
		switch v.Type {
		case "text":
			refs, body := fileContext(v.Text)
			for _, ref := range refs {
				files = append(files, messageFile{attachmentRef: ref})
			}
			if body != "" {
				parts = append(parts, body)
			}
		case "image", "localImage":
			images = append(images, v)
		case "audio", "localAudio":
			if len(files) == 0 {
				parts = append(parts, "[Audio]")
			}
		case "mention", "skill":
			parts = append(parts, "@"+v.Name)
		}
	}
	// Prefer explicit path matches when the desktop supplies them. File-only
	// attachments must not consume another photo's embedded image.
	matched := make(map[*inputPart]bool)
	for _, v := range images {
		if v.Type != "localImage" || v.Path == "" {
			continue
		}
		for i, f := range files {
			if f.image == nil && strings.EqualFold(f.path, filepath.Clean(v.Path)) {
				files[i].image, files[i].photo = v, true
				matched[v] = true
				break
			}
		}
	}
	for n, v := range images {
		if matched[v] {
			continue
		}
		idx := -1
		for i, f := range files {
			if f.photo && f.image == nil {
				idx = i
				break
			}
		}
		if idx < 0 {
			idx = len(files)
			files = append(files, messageFile{attachmentRef: attachmentRef{name: fmt.Sprintf("Image %d", n+1)}})
		}
		files[idx].image = v
		files[idx].photo = true
	}
	for i := range files {
		f := &files[i]
		ext := strings.ToLower(filepath.Ext(f.path))
		if !f.photo && strings.EqualFold(filepath.Base(f.path), f.name) && strings.HasPrefix(assetTypes[ext], "image/") && ext != ".svg" && !privateUpload(f.path) {
			f.photo = true
		}
	}
	return files, parts
}

// A desktop header must never bypass upload manifest checks, even after expiry.
func privateUpload(path string) bool {
	base, err := attachmentRoot()
	if err != nil {
		return true
	}
	legacy := filepath.Join(filepath.Dir(filepath.Dir(base)), "DirectCodex", "attachments")
	return underDir(base, path) || underDir(legacy, path)
}
func (f messageFile) desktopVideo() bool {
	return !f.photo && strings.EqualFold(filepath.Base(f.path), f.name) && strings.HasPrefix(linkedMIME(f.path), "video/") && !privateUpload(f.path)
}

func (s *service) thumbnail(ctx context.Context, q request) (object, error) {
	if !uuid.MatchString(q.ID) || q.ItemID == "" || q.ImageIndex < 0 {
		return nil, unavailable
	}
	source, err := s.photoInput(ctx, q)
	if err != nil {
		return nil, err
	}
	select {
	case decoderSlot <- struct{}{}:
		defer func() { <-decoderSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	limit := 480
	if q.Large {
		limit = 2560
	}
	if source.Type != "userMessage" {
		media := source.viewedMedia()
		if q.ImageIndex >= len(media) || media[q.ImageIndex].video != q.Video {
			return nil, unavailable
		}
		v := media[q.ImageIndex]
		result, err := v.preview(ctx, q.ID, limit)
		if err != nil && source.Type == "imageView" && !v.video && localDrive(v.path) && !privateUpload(v.path) && ctx.Err() == nil {
			if saved := s.savedView(ctx, q, v.path); saved.data != "" {
				return saved.preview(ctx, q.ID, limit)
			}
		}
		return result, err
	}
	var input []inputPart
	if json.Unmarshal(source.Content, &input) != nil {
		return nil, unavailable
	}
	files, _ := messageFiles(input)
	if q.Video {
		if q.ImageIndex >= len(files) {
			return nil, unavailable
		}
		file := files[q.ImageIndex]
		if file.desktopVideo() {
			return desktopFrame(ctx, file.path, limit, true)
		}
		data, err := uploadedPhoto(q.ID, source.ClientID, videoPreviewPath(q.ID, file.path))
		if err != nil {
			return nil, unavailable
		}
		if q.Large {
			return object{"jpeg": data}, nil
		}
		return previewJPEG(data, limit)
	}
	for _, file := range files {
		preview := file.photoPreview(q.ID)
		if !file.photo && preview == "" {
			continue
		}
		if q.ImageIndex > 0 {
			q.ImageIndex--
			continue
		}
		path := file.path
		if preview != "" {
			path = preview
		}
		if part := file.image; part != nil {
			if part.Type == "image" && part.URL != "" {
				prefix, b64, ok := strings.Cut(part.URL, ",")
				if !ok || !strings.HasPrefix(prefix, "data:image/") || !strings.HasSuffix(prefix, ";base64") || len(b64) > base64.StdEncoding.EncodedLen(32<<20) {
					return nil, unavailable
				}
				data, err := base64.StdEncoding.DecodeString(b64)
				if err != nil {
					return nil, unavailable
				}
				return previewJPEG(data, limit)
			}
			if part.Path != "" {
				path = filepath.Clean(part.Path)
			}
		}
		if privateUpload(path) {
			data, err := uploadedPhoto(q.ID, source.ClientID, path)
			if err != nil {
				return nil, unavailable
			}
			return previewJPEG(data, limit)
		}
		if file.image == nil && !strings.EqualFold(filepath.Base(path), file.name) {
			return nil, unavailable
		}
		return desktopFrame(ctx, path, limit, false)
	}
	return nil, unavailable
}

// Decode the verified open handle. FFmpeg's fd input keeps MP4 seekable
// without letting the demuxer reopen a filename or fetch external resources.
func desktopFrame(ctx context.Context, path string, limit int, video bool) (object, error) {
	f, st, err := openLocal(path)
	if err != nil {
		return nil, unavailable
	}
	defer f.Close()
	formats := "mov,matroska,webm,avi,ogg"
	if !video {
		if st.Size() > 32<<20 {
			return nil, unavailable
		}
		data, err := io.ReadAll(io.LimitReader(f, (32<<20)+1))
		if err != nil || len(data) > 32<<20 {
			return nil, unavailable
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			return previewJPEG(data, limit)
		}
		formats = "webp_pipe,gif,bmp_pipe,tiff_pipe,avif,mov"
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	scale := fmt.Sprintf("scale=w=min(iw\\,%d):h=min(ih\\,%d):force_original_aspect_ratio=decrease", limit, limit)
	cmd := exec.CommandContext(ctx, "ffmpeg.exe", "-nostdin", "-v", "error", "-protocol_whitelist", "fd", "-format_whitelist", formats, "-threads", "2", "-max_pixels", "24000000", "-i", "fd:", "-map", "0:V:0", "-frames:v", "1", "-vf", scale, "-threads", "2", "-c:v", "mjpeg", "-q:v", "3", "-f", "image2pipe", "pipe:1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, unavailable
	}
	cmd.Stdin = f
	data, err := cmd.Output()
	if err != nil || len(data) > 8<<20 {
		return nil, unavailable
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || max(cfg.Width, cfg.Height) > limit {
		return nil, unavailable
	}
	return object{"jpeg": data}, nil
}

func previewJPEG(data []byte, limit int) (object, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
		return nil, unavailable
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, unavailable
	}
	edge := max(limit, cfg.Width, cfg.Height)
	w, h := max(1, cfg.Width*limit/edge), max(1, cfg.Height*limit/edge)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, src.At(x*cfg.Width/w, y*cfg.Height/h))
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85}) != nil {
		return nil, unavailable
	}
	if out.Len() > 8<<20 {
		return nil, unavailable
	}
	return object{"jpeg": out.Bytes()}, nil
}

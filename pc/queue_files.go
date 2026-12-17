package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Positions are the same as the attachment list shown to the phone. The
// original input, including all paths and media, stays on the computer.
type queueFiles struct {
	names  []string
	blocks []string
	owners []int
}

func (e queuedInput) attachmentsForEdit() *queueFiles {
	var parts []inputPart
	a := &queueFiles{}
	if json.Unmarshal(e.Input, &parts) != nil {
		return nil
	}
	files, _ := messageFiles(parts)
	images := map[*inputPart]int{}
	for i, file := range files {
		a.names = append(a.names, file.name)
		if file.image != nil {
			images[file.image] = i
		}
	}
	audio := map[int]bool{}
	for i, p := range parts {
		owner := -1
		switch p.Type {
		case "text":
			refs, _ := fileContext(p.Text)
			if len(refs) > 0 {
				prefix, _, _ := strings.Cut(p.Text, "\n"+requestHeading+"\n")
				body, ok := strings.CutSuffix(strings.TrimSpace(prefix), fileBoundary)
				if !ok {
					return nil
				}
				chunks := strings.Split(strings.TrimSpace(body), "\n## ")
				if len(chunks) != len(refs)+1 || strings.TrimSpace(chunks[0]) != fileHeading {
					return nil
				}
				for _, chunk := range chunks[1:] {
					a.blocks = append(a.blocks, "## "+strings.TrimRight(chunk, "\r\n"))
				}
			} else if strings.HasPrefix(strings.TrimSpace(p.Text), fileHeading) {
				return nil
			}
		case "localImage", "image":
			idx, ok := images[&parts[i]]
			if !ok {
				return nil
			}
			owner = idx
			if p.Type == "localImage" && files[idx].path != "" && !strings.EqualFold(files[idx].path, filepath.Clean(p.Path)) {
				return nil
			}
		case "audio", "localAudio":
			for j, file := range files {
				if !audio[j] && file.path != "" && (p.Type == "localAudio" && strings.EqualFold(file.path, filepath.Clean(p.Path)) || p.Type == "audio" && desktopAudio.MatchString(file.name)) {
					owner = j
					audio[j] = true
					break
				}
			}
			if owner < 0 {
				owner = len(a.names)
				a.names = append(a.names, "Audio")
			}
		default:
			return nil
		}
		a.owners = append(a.owners, owner)
	}
	return a
}

func (s *service) editQueueFiles(ctx context.Context, q request, target queuedInput) (json.RawMessage, error) {
	plan, err := s.prepareFiles(ctx, q, target)
	if err != nil {
		return nil, err
	}
	input, err := plan.apply(target.Input)
	if err != nil {
		return nil, err
	}
	// Upload preparation takes time. Never overwrite a change observed since opening.
	fresh := false
	err = s.visitQueue(ctx, q.ID, func(e queuedInput) bool {
		if e.ID != target.ID {
			return true
		}
		fresh = e.revision() == q.Revision
		return false
	})
	if err != nil {
		return nil, err
	}
	if !fresh {
		return nil, queueChanged
	}
	return input, nil
}

// History reads can defer image bytes. Keep media by ordinal and take their
// actual payloads from the native submission, never from the mobile preview.
type filePlan struct {
	text   string
	keep   []bool
	added  []object
	client string
}

func (s *service) prepareFiles(ctx context.Context, q request, target queuedInput) (*filePlan, error) {
	a := target.attachmentsForEdit()
	if _, _, ok := target.queueText(nil); !ok || a == nil || len(q.Text) > 64<<10 {
		return nil, changed
	}
	removed := make(map[int]bool)
	for _, i := range q.RemoveAttachments {
		if i < 0 || i >= len(a.names) || removed[i] {
			return nil, changed
		}
		removed[i] = true
	}
	count := len(a.names) - len(removed) + len(q.Files)
	if count == 0 && strings.TrimSpace(q.Text) == "" {
		return nil, errors.New("Enter a message or attach a file.")
	}
	if count > 4 && len(q.Files) > 0 {
		return nil, errors.New("Choose up to four files.")
	}
	var blocks []string
	for i, block := range a.blocks {
		if !removed[i] {
			blocks = append(blocks, block)
		}
	}
	var added []object
	if len(q.Files) > 0 {
		if err := validateUploads(q); err != nil {
			return nil, err
		}
		var modalities []string
		for _, file := range q.Files {
			if desktopAudio.MatchString(file.Name) {
				t, err := s.read(ctx, q.ID)
				if err != nil {
					return nil, err
				}
				modalities = s.modalities(ctx, t)
				break
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		input, err := saveBatch(q, modalities, &target.ClientUserMessageID)
		if err != nil {
			return nil, err
		}
		header, _, _ := strings.Cut(input[0]["text"].(string), "\n"+fileBoundary+"\n")
		blocks = append(blocks, strings.TrimSpace(strings.TrimPrefix(header, "\n"+fileHeading)))
		added = input[1:]
	}
	text := q.Text
	if len(blocks) > 0 {
		text = "\n" + fileHeading + "\n\n" + strings.Join(blocks, "\n\n") + "\n\n" + fileBoundary + "\n\n" + requestHeading + "\n" + q.Text + "\n"
	}
	plan := &filePlan{text: text, added: added, client: target.ClientUserMessageID}
	for _, owner := range a.owners {
		if owner >= 0 {
			plan.keep = append(plan.keep, !removed[owner])
		}
	}
	return plan, nil
}

func (p *filePlan) apply(raw json.RawMessage) (json.RawMessage, error) {
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return nil, changed
	}
	var input []any
	var media []json.RawMessage
	var textPart json.RawMessage
	for _, part := range parts {
		var kind struct{ Type string }
		if json.Unmarshal(part, &kind) != nil {
			return nil, changed
		}
		if kind.Type == "text" {
			textPart = part
		} else {
			media = append(media, part)
		}
	}
	if len(media) != len(p.keep) {
		return nil, changed
	}
	if p.text != "" {
		part := object{"type": "text", "text_elements": []any{}}
		if textPart != nil && json.Unmarshal(textPart, &part) != nil {
			return nil, changed
		}
		part["text"] = p.text
		input = append(input, part)
	}
	for i, keep := range p.keep {
		if keep {
			input = append(input, media[i])
		}
	}
	for _, part := range p.added {
		input = append(input, part)
	}
	return json.Marshal(input)
}

// Desktop may choose a fresh client ID for a revised message. Extend preview
// access only for retained files already owned by the original submission.
const previewGrant = ".edited-"

func previewKey(client, name string) string {
	return fmt.Sprintf("%s%x", previewGrant, sha256.Sum256([]byte(client+"\x00"+name)))
}
func ownsPreview(hashes map[string]string, batch, client, name string) bool {
	if client != "" && hashes[previewKey(client, name)] != "" && hashes[previewKey(client, name)] == hashes[name] {
		return true
	}
	if owner, ok := hashes[queueOwner]; ok {
		return owner == fmt.Sprintf("%x", sha256.Sum256([]byte(client)))
	}
	return batch == client
}
func (p *filePlan) bindPreviews(thread, client string) {
	if client == p.client || client == "" || !uuid.MatchString(thread) {
		return
	}
	base, err := attachmentRoot()
	if err != nil {
		return
	}
	root, err := os.OpenRoot(filepath.Join(base, thread))
	if err != nil {
		return
	}
	defer root.Close()
	refs, _ := fileContext(p.text)
	for _, ref := range refs {
		frame := videoPreviewPath(thread, ref.path)
		if frame == "" {
			continue
		}
		dir := filepath.Base(filepath.Dir(frame))
		path := filepath.Join(dir, manifest)
		raw, err := root.ReadFile(path)
		var hashes map[string]string
		if err != nil || json.Unmarshal(raw, &hashes) != nil {
			continue
		}
		dirty := false
		for _, name := range []string{filepath.Base(ref.path), filepath.Base(frame), filepath.Base(photoPreviewPath(thread, ref.path)), filepath.Base(documentPath(thread, ref.path))} {
			if hashes[name] != "" && ownsPreview(hashes, strings.TrimPrefix(dir, "message-"), p.client, name) {
				hashes[previewKey(client, name)] = hashes[name]
				dirty = true
			}
		}
		if dirty {
			data, _ := json.Marshal(hashes)
			tmp := path + ".new"
			file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				continue
			}
			_, err = file.Write(data)
			if file.Close() != nil || err != nil || root.Rename(tmp, path) != nil {
				root.Remove(tmp)
			}
		}
	}
}

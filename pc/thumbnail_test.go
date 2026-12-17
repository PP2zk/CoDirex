package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type savedVideo struct {
	rpc
	data entry
}

func (v savedVideo) call(ctx context.Context, method string, params object, out any) error {
	if method == "thread/queue/list" {
		raw, _ := json.Marshal(object{"data": []queuedInput{{ID: v.data.Item.ID, ClientUserMessageID: v.data.Item.ClientID, Input: v.data.Item.Content}}})
		return json.Unmarshal(raw, out)
	}
	if method != "thread/items/read" && method != "thread/items/list" {
		return fmt.Errorf("unexpected %s", method)
	}
	raw, _ := json.Marshal(object{"data": []entry{v.data}})
	return json.Unmarshal(raw, out)
}

func TestQueueDocument(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 12, 12)), nil)
	q := request{Queued: true, ID: fixtureThread, RequestID: "22222222-2222-4222-8222-222222222222", ItemID: "doc", Text: "test test"}
	q.Files = []upload{{Name: "1.heic", Data: []byte("image"), Frame: b.Bytes(), PhotoPreview: true}, {Name: "论文 review.pdf", Data: []byte("file"), Document: &documentPreview{PDF: true, JPEG: b.Bytes()}}, {Name: "notes.md", Data: []byte("original"), Document: &documentPreview{Text: "# snippet"}}}
	parts, err := attachmentInput(q, nil)
	raw, _ := json.Marshal(parts)
	if err != nil || strings.Contains(string(raw), "snippet") || strings.Contains(string(raw), ".codirex-") {
		t.Fatal(err, string(raw))
	}
	s := service{rpc: savedVideo{data: entry{TurnID: "turn", Item: item{Type: "userMessage", ID: q.ItemID, Content: raw, ClientID: q.RequestID}}}}
	rows, err := s.queuedMessages(t.Context(), q.ID)
	if err != nil || len(rows) != 1 || fmt.Sprint(rows[0]["documents"]) != "map[1:4 2:8]" || rows[0]["caption"] != "test test" || fmt.Sprint(rows[0]["photos"]) != "[0]" {
		t.Fatal(rows, err)
	}
	q.Revision = rows[0]["revision"].(string)
	for i := 0; i < 4; i++ {
		q.ImageIndex = i
		doc, err := s.fileDocument(t.Context(), q)
		if i == 1 {
			if err != nil || !bytes.Equal(doc["jpeg"].([]byte), b.Bytes()) {
				t.Fatal(err)
			}
		} else if i == 2 {
			if err != nil || doc["text"] != "# snippet" {
				t.Fatal(err)
			}
		} else if err == nil {
			t.Fatal("unexpected preview")
		}
	}
	q.ImageIndex = 1
	q.Revision = "stale"
	if _, err := s.fileDocument(t.Context(), q); err == nil {
		t.Fatal("stale")
	}
	q.TurnID = "turn"
	q.Queued = false
	q.Revision = ""
	q.ImageIndex = 2
	if doc, err := s.fileDocument(t.Context(), q); err != nil || doc["text"] != "# snippet" {
		t.Fatal("sent", err)
	}
	rows, err = s.appendTurn(t.Context(), q.ID, q.TurnID, nil)
	if err != nil || len(rows) != 1 || fmt.Sprint(rows[0]["documents"]) != "map[1:4 2:8]" {
		t.Fatal(rows, err)
	}
}

func TestPhotoFileHistory(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 72, 120)), nil); err != nil {
		t.Fatal(err)
	}
	q := request{ID: fixtureThread, RequestID: "22222222-2222-4222-8222-222222222222", ItemID: "saved", TurnID: "turn"}
	q.Files = []upload{
		{Name: "picture 1.heic", Data: []byte("original"), Frame: frame.Bytes(), PhotoPreview: true},
		{Name: "picture 2.heic", Data: []byte("no preview")},
		{Name: "video.mp4", Data: []byte("video"), Frame: frame.Bytes()},
	}
	parts, err := attachmentInput(q, nil)
	raw, _ := json.Marshal(parts)
	if err != nil || len(parts) != 1 || strings.Contains(string(raw), ".codirex-") {
		t.Fatal("preview leaked", err)
	}
	s := service{rpc: savedVideo{data: entry{TurnID: q.TurnID, Item: item{Type: "userMessage", ID: q.ItemID, ClientID: q.RequestID, Content: raw}}}}
	rows, err := s.appendTurn(t.Context(), q.ID, q.TurnID, nil)
	if err != nil || len(rows) != 1 || fmt.Sprint(rows[0]["photos"]) != "[0]" || fmt.Sprint(rows[0]["videos"]) != "[2]" {
		t.Fatal(rows, err)
	}
	if _, err = s.thumbnail(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	q.ImageIndex = 1
	if _, err = s.thumbnail(t.Context(), q); err == nil {
		t.Fatal("invented preview")
	}
	sweep := service{rpc: retentionRPC{state: "idle"}}
	sweep.expireFiles(t.Context(), time.Now().Add(retention+time.Hour))
	if _, err = os.Stat(filepath.Join(filepath.Dir(framePath(q.ID, q.RequestID, 0)), photoFrameName(0))); !os.IsNotExist(err) {
		t.Fatal("preview retained", err)
	}
}

func TestVideoHistoryAndExpiry(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 72, 120)), nil); err != nil {
		t.Fatal(err)
	}
	q := request{ID: fixtureThread, RequestID: "22222222-2222-4222-8222-222222222222", ItemID: "saved", TurnID: "turn", Video: true}
	for i := 0; i < 4; i++ {
		q.Files = append(q.Files, upload{Name: "clip.mp4", Data: []byte("test"), Frame: frame.Bytes()})
	}
	parts, err := attachmentInput(q, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(parts)
	if len(parts) != 1 || strings.Contains(string(raw), ".codirex-frame") {
		t.Fatal("frame leaked to user input")
	}
	s := service{rpc: savedVideo{data: entry{TurnID: q.TurnID, Item: item{Type: "userMessage", ID: q.ItemID, ClientID: q.RequestID, Content: raw}}}}
	ctx := context.Background()
	rows, err := s.appendTurn(ctx, q.ID, q.TurnID, nil)
	if err != nil || len(rows) != 1 || fmt.Sprint(rows[0]["videos"]) != "[0 1 2 3]" {
		t.Fatal(rows, err)
	}
	q.ImageIndex = 3
	q.Large = true
	dir := filepath.Dir(framePath(q.ID, q.RequestID, 3))
	check := func() {
		if _, err := os.Stat(filepath.Join(dir, "4-clip.mp4")); err != nil {
			t.Fatal(err)
		}
		v, err := s.thumbnail(ctx, q)
		if err != nil || !bytes.Equal(v["jpeg"].([]byte), frame.Bytes()) {
			t.Fatal(err)
		}
	}
	sweep := service{rpc: retentionRPC{state: "idle"}}
	sweep.expireFiles(ctx, time.Now().Add(retention-time.Hour))
	check()
	sweep.rpc = retentionRPC{state: "idle", queued: true}
	sweep.expireFiles(ctx, time.Now().Add(retention+time.Hour))
	check()
	sweep.rpc = retentionRPC{state: "idle"}
	sweep.expireFiles(ctx, time.Now().Add(retention+time.Hour))
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("video or preview left behind", err)
	}
	if _, err := s.thumbnail(ctx, q); err != unavailable {
		t.Fatal("expired preview accessible")
	}
}

func TestNativeImageRows(t *testing.T) {
	for _, typ := range []string{"image", "localImage"} {
		raw, _ := json.Marshal([]object{{"type": "text", "text": "caption"}, {"type": typ}, {"type": typ}})
		row := item{Type: "userMessage", Content: raw}.message()
		if row["text"] != "caption" || fmt.Sprint(row["photos"]) != "[0 1]" || fmt.Sprint(row["attachments"]) != "[Image 1 Image 2]" {
			t.Fatal(row)
		}
	}
}

func TestDesktopMediaOrder(t *testing.T) {
	text := fileHeading + "\n\n## a.png: C:/a.png\n\n## b.mp4: C:/b.mp4\n\n## c.png: C:/c.png\nImage attachment: true\n\n" + fileBoundary + "\n\n" + requestHeading + "\n"
	files, _ := messageFiles([]inputPart{{Type: "text", Text: text}, {Type: "localImage", Path: "C:/c.png"}, {Type: "localImage", Path: "C:/a.png"}})
	if len(files) != 3 || files[0].image == nil || files[0].image.Path != "C:/a.png" || !files[1].desktopVideo() || files[2].image == nil || files[2].image.Path != "C:/c.png" {
		t.Fatal(files)
	}
}

func TestDesktopMedia(t *testing.T) {
	dir := t.TempDir()
	photo := filepath.Join(dir, "clipboard test.jpg")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 320, 640)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(photo, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, path string, native bool, video bool) {
		name := filepath.Base(path)
		text := "\n" + fileHeading + "\n\n## note.txt: " + filepath.Join(dir, "note.txt") + "\n\n## " + name + ": " + filepath.ToSlash(path) + "\n"
		if !video {
			text += "Image attachment: true\n"
		}
		text += "\n" + fileBoundary + "\n\n" + requestHeading + "\nhello\n"
		parts := []object{{"type": "text", "text": text}}
		if native {
			parts = append(parts, object{"type": "localImage", "path": path})
		}
		raw, _ := json.Marshal(parts)
		e := entry{TurnID: "turn", Item: item{Type: "userMessage", ID: "item", Content: raw}}
		s := service{rpc: savedVideo{data: e}}
		ctx := context.Background()
		rows, err := s.appendTurn(ctx, fixtureThread, "turn", nil)
		key, index := "photos", 0
		if video {
			key, index = "videos", 1
		}
		if err != nil || len(rows) != 1 || fmt.Sprint(rows[0][key]) != "[1]" || rows[0]["text"] != "hello" {
			t.Fatal(rows, err)
		}
		q := request{ID: fixtureThread, TurnID: "turn", ItemID: "item", Video: video, ImageIndex: index}
		for _, edge := range []int{480, 640} {
			q.Large = edge > 480
			result, err := s.thumbnail(ctx, q)
			if err != nil {
				t.Fatal(name, err)
			}
			img, err := jpeg.Decode(bytes.NewReader(result["jpeg"].([]byte)))
			if err != nil || img.Bounds().Dx() != edge/2 || img.Bounds().Dy() != edge {
				t.Fatal(err, edge)
			}
			if video {
				r, _, b, _ := img.At(5, 5).RGBA()
				if r <= b {
					t.Fatal("not the red first frame")
				}
			}
		}
		queued := q
		queued.Queued = true
		queued.TurnID = ""
		queue, err := s.queuedMessages(ctx, fixtureThread)
		if err != nil || len(queue) != 1 || fmt.Sprint(queue[0][key]) != "[1]" || queue[0]["caption"] != "hello" {
			t.Fatal(queue, err)
		}
		if _, err := s.thumbnail(ctx, queued); err != nil {
			t.Fatal(err)
		}
		q.ImageIndex = 1 - index
		if _, err := s.thumbnail(ctx, q); err != unavailable {
			t.Fatal("incorrect index accepted")
		}
		q.ImageIndex = index
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, err := s.thumbnail(ctx, q); err != unavailable {
			t.Fatal("missing file accepted")
		}
	}
	check(t, photo, true, false)
	if err := os.WriteFile(photo, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	check(t, photo, false, false)
	t.Run("manifest", func(t *testing.T) {
		t.Setenv("LOCALAPPDATA", dir)
		base, _ := attachmentRoot()
		if err := os.MkdirAll(base, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(base, "unverified.jpg")
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal([]object{{"type": "localImage", "path": path}})
		s := service{rpc: savedVideo{data: entry{TurnID: "turn", Item: item{Type: "userMessage", ID: "item", Content: raw}}}}
		if _, err := s.thumbnail(context.Background(), request{ID: fixtureThread, TurnID: "turn", ItemID: "item"}); err != unavailable {
			t.Fatal("accepted unverified upload")
		}
	})
	t.Run("MP4", func(t *testing.T) {
		if _, err := exec.LookPath("ffmpeg.exe"); err != nil {
			t.Skip("FFmpeg unavailable")
		}
		clip := filepath.Join(dir, "test movie.mp4")
		cmd := exec.Command("ffmpeg.exe", "-v", "error", "-f", "lavfi", "-i", "color=red:s=320x640:d=0.2", "-f", "lavfi", "-i", "color=blue:s=320x640:d=1", "-filter_complex", "concat=n=2:v=1:a=0", "-c:v", "mpeg4", clip)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
		check(t, clip, false, true)
	})
}

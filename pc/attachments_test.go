package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type retentionRPC struct {
	rpc
	state  string
	queued bool
}

func (r retentionRPC) call(ctx context.Context, method string, p object, dest any) error {
	switch method {
	case "thread/read":
		return json.Unmarshal([]byte(fmt.Sprintf(
			`{"thread":{"id":"%s","status":{"type":"%s"}}}`, p["threadId"], r.state)), dest)
	case "thread/queue/list":
		if r.queued {
			return json.Unmarshal([]byte(`{"data":[{}]}`), dest)
		}
		return nil
	case "thread/turns/list":
		return nil
	}
	return fmt.Errorf("unexpected %s", method)
}

func TestAttachmentLifetime(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	q := request{ID: "11111111-1111-4111-8111-111111111111", RequestID: "22222222-2222-4222-8222-222222222222", Text: "review", Files: []upload{
		{Name: "doc one.pdf", Data: []byte("first")}, {Name: "song.wav", Data: []byte("second")}}}
	input, err := attachmentInput(q, []string{"audio"})
	if err != nil || len(input) != 2 || input[1]["type"] != "localAudio" {
		t.Fatal(input, err)
	}
	raw, _ := json.Marshal(input)
	msg := item{Type: "userMessage", Content: raw}.message()
	if msg["text"] != "review" || strings.Join(msg["attachments"].([]string), ",") != "doc one.pdf,song.wav" {
		t.Fatal(msg)
	}
	dir := filepath.Dir(input[1]["path"].(string))
	var files map[string]string
	data, err := os.ReadFile(filepath.Join(dir, manifest))
	if err != nil || json.Unmarshal(data, &files) != nil {
		t.Fatal(err)
	}
	first := filepath.Join(dir, "1-doc one.pdf")
	second := filepath.Join(dir, "2-song.wav")
	check := func(path string, want bool) {
		t.Helper()
		_, err := os.Stat(path)
		if want && err != nil || !want && !os.IsNotExist(err) {
			t.Fatal(path, want, err)
		}
	}
	// Evidence comes from saved bytes and remaining references, irrespective of extension.
	content := func(text string) []byte {
		b, _ := json.Marshal([]object{{"type": "text", "text": text}, {"type": "file", "url": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(q.Files[0].Data)}})
		return b
	}
	releaseEmbedded(dir, files, content(first))
	check(first, true)
	releaseEmbedded(dir, files, content(second))
	check(first, false)
	check(second, true)
	ctx := context.Background()
	sweep := func(state string, queue bool, age time.Duration) {
		s := service{rpc: retentionRPC{state: state, queued: queue}}
		s.expireFiles(ctx, time.Now().Add(age))
	}
	sweep("idle", false, retention-time.Hour)
	check(second, true)
	sweep("active", false, retention+time.Hour)
	check(second, true)
	sweep("idle", true, retention+time.Hour)
	check(second, true)
	if err := os.WriteFile(second, []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	sweep("idle", false, retention+time.Hour)
	check(second, true)
	if err := os.WriteFile(second, q.Files[1].Data, 0600); err != nil {
		t.Fatal(err)
	}
	sweep("idle", false, retention+time.Hour)
	check(second, false)
}

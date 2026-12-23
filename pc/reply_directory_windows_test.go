package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

type replyFixture struct {
	rpc
	chat thread
	msg  entry
}

func (f replyFixture) call(_ context.Context, method string, p object, out any) error {
	var result object
	switch method {
	case "thread/list":
		result = object{"data": []thread{f.chat}}
	case "thread/items/read":
		result = object{"data": []entry{f.msg}}
	default:
		return fmt.Errorf("unexpected %s", method)
	}
	b, _ := json.Marshal(result)
	return json.Unmarshal(b, out)
}

func (f replyFixture) open(home, ref string, resource ...string) *httptest.ResponseRecorder {
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: f, projectionHome: home}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	v := url.Values{"thread": {f.chat.ID}, "turn": {f.msg.TurnID}, "item": {f.msg.Item.ID}, "path": {ref}}
	if len(resource) > 0 {
		v.Set("resource", resource[0])
	}
	r := httptest.NewRequest("GET", "/file?"+v.Encode(), nil)
	r.Header.Set("Authorization", "Bearer phone")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

func TestReplyDirectory(t *testing.T) {
	home := t.TempDir()
	original, current := filepath.Join(home, "first"), filepath.Join(home, "second")
	for _, dir := range []string{original, current, filepath.Join(home, "sessions")} {
		if err := os.MkdirAll(filepath.Join(dir, "docs"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "docs", "report.md"), []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(home, "sessions", "rollout-test-"+fileThread+".jsonl")
	const ref = "docs/report.md#part"
	f := replyFixture{chat: thread{ID: fileThread, Path: path, Cwd: current}, msg: entry{TurnID: hiddenFileThread, Item: item{Type: "agentMessage", ID: "a", Text: "[report](" + ref + ") [outside](../second/docs/report.md)"}}}
	write := func(turnID, itemID string) {
		out, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		enc := json.NewEncoder(out)
		enc.Encode(object{"type": "session_meta", "payload": object{"id": fileThread, "cwd": current}})
		enc.Encode(object{"type": "turn_context", "payload": object{"turn_id": turnID, "cwd": original}})
		enc.Encode(object{"type": "event_msg", "payload": object{"type": "item_completed", "turn_id": hiddenFileThread, "item": object{"id": itemID, "type": "AgentMessage"}}})
		enc.Encode(object{"type": "turn_context", "payload": object{"turn_id": hiddenFileThread, "cwd": current}})
	}
	write(hiddenFileThread, "a")
	if w := f.open(home, ref); w.Code != 200 || w.Body.String() != original {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, bad := range []string{"docs/report.md", "../second/docs/report.md", "docs/other.md"} {
		if w := f.open(home, bad); w.Code != 403 {
			t.Fatal(bad, w.Code)
		}
	}
	html := f
	html.msg.Item.Text = "[page](page.html)"
	if err := os.WriteFile(filepath.Join(original, "page.html"), []byte("page"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "image.png"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := html.open(home, "page.html", filepath.Join(current, "image.png")); w.Code != 403 {
		t.Fatal("outside resource", w.Code)
	}
	f.chat.ProjectID = "unknown"
	if w := f.open(home, ref); w.Code != 403 {
		t.Fatal("unresolved project", w.Code)
	}
	f.chat.ProjectID = ""
	write(mismatchedFileThread, "a")
	if w := f.open(home, ref); w.Code != 403 {
		t.Fatal("wrong turn", w.Code)
	}
	write(hiddenFileThread, "other")
	if w := f.open(home, ref); w.Code != 403 {
		t.Fatal("wrong message", w.Code)
	}
}

// Read-only replay against a caller-selected original message and its history.
func TestRecordedReplyLinks(t *testing.T) {
	raw := os.Getenv("CODIREX_REPLY_FIXTURE")
	if raw == "" {
		t.Skip("no captured reply")
	}
	var data struct {
		Home, Dir string
		Chat      thread
		Msg       entry
		Refs      []string
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil || len(data.Refs) == 0 {
		t.Fatal("invalid fixture")
	}
	f := replyFixture{chat: data.Chat, msg: data.Msg}
	for _, ref := range data.Refs {
		w := f.open(data.Home, ref)
		want, err := os.ReadFile(filepath.Join(data.Dir, fileRef(ref)))
		if err != nil || w.Code != 200 || w.Body.String() != string(want) {
			t.Fatalf("unexpected file response %d", w.Code)
		}
		t.Log("Matched", len(want), "bytes")
	}
}

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

type attachmentEditRPC struct {
	rpc
	first entry
}

func (f *attachmentEditRPC) call(_ context.Context, method string, p object, out any) error {
	switch method {
	case "thread/items/list":
		data, _ := json.Marshal(object{"data": []entry{f.first}})
		return json.Unmarshal(data, out)
	case "thread/turns/list":
		return json.Unmarshal([]byte("{\"data\":[{\"id\":\"latest\",\"status\":\"completed\"}]}"), out)
	}
	return fmt.Errorf("unexpected request %s", method)
}

func checkAttachmentEdit(t *testing.T, original, revised json.RawMessage, body string) {
	t.Helper()
	ctx := context.Background()
	row := entry{TurnID: "turn", Item: item{ID: "user", Type: "userMessage", Content: original}}
	f := &attachmentEditRPC{first: row}
	s := &service{rpc: f}
	rows, err := s.appendTurn(ctx, fixtureThread, row.TurnID, nil)
	if err != nil || len(rows) != 1 || rows[0]["editable"] != true || rows[0]["text"] != body || rows[0]["attachments"] == nil {
		t.Fatal("attachment edit not offered", err)
	}
	receipt := &editReceipt{text: "Revised", settings: &turnSettings{}}
	q := request{ID: fixtureThread, ItemID: "user", TurnID: "turn", HeadID: "latest", OriginalHash: fmt.Sprintf("%x", sha256.Sum256([]byte(body))), receipt: receipt}
	if err = s.validateEdit(ctx, q, thread{}); err != nil {
		t.Fatal(err)
	}
	f.first.Item.Content = json.RawMessage(`[{"type":"text","text":"Original"}]`)
	if err = s.validateEdit(ctx, q, thread{}); err != changed {
		t.Fatal("changed attachments passed final check")
	}
	receipt.reverted = true
	if settings, _, _ := receipt.request("start", "turn/start", "", "edit_user_message", revised); settings != receipt.settings {
		t.Fatal("missed revised request")
	}
	receipt.reverted = true
	if settings, _, _ := receipt.request("wrong", "turn/start", "", "edit_user_message", json.RawMessage("[{\"type\":\"text\",\"text\":\"Revised\"}]")); settings != nil {
		t.Fatal("accepted lost attachment")
	}
}

func TestAttachmentEdit(t *testing.T) {
	for _, kind := range []string{"file", "image", "localImage", "localAudio"} {
		makeInput := func(body, space string) json.RawMessage {
			path := "C:\\Files with spaces\\图片 (1).jpg"
			text := "\n# Files mentioned by the user:\n\n## 图片 (1).jpg: " + path + "\n\n" + fileBoundary + space + "## My request:\n" + body + "\n"
			parts := []object{{"type": "text", "text": text}}
			if kind != "file" {
				parts = append(parts, object{"type": kind, "path": path})
			}
			b, _ := json.Marshal(parts)
			return b
		}
		checkAttachmentEdit(t, makeInput("Original", "\n\n"), makeInput("Revised", "\n"), "Original")
	}
	for _, kind := range []string{"skill", "mention", "text", "unknown"} {
		data, _ := json.Marshal([]object{{"type": "text", "text": "caption"}, {"type": kind, "text": "more"}})
		if _, ok := editParts(data); ok {
			t.Fatal(kind)
		}
	}
	if raw := os.Getenv("CODIREX_TEST_ATTACHMENT_EDIT"); raw != "" {
		var sample struct {
			Original, Revised json.RawMessage
			Body              string
		}
		if json.Unmarshal([]byte(raw), &sample) != nil || strings.TrimSpace(sample.Body) == "" {
			t.Fatal("invalid replay")
		}
		checkAttachmentEdit(t, sample.Original, sample.Revised, sample.Body)
	}
}

func TestSentDetachNativeMedia(t *testing.T) {
	original := json.RawMessage(`[{"type":"text","text":"original"},{"type":"image"},{"type":"image"}]`)
	row := entry{TurnID: "old", Item: item{ID: "user", Type: "userMessage", Content: original}}
	s := &service{rpc: &attachmentEditRPC{first: row}}
	m := row.Item.message()
	row.offerFileEdit(m)
	for _, remove := range [][]int{{0}, {0, 1}} {
		r := &editReceipt{thread: fixtureThread, target: "old", head: "latest", text: "updated"}
		q := request{ID: fixtureThread, TurnID: "old", ItemID: "user", HeadID: "latest", Action: "edit", Text: r.text, OriginalHash: fmt.Sprintf("%x", sha256.Sum256([]byte("original"))), RemoveAttachments: remove, Revision: m["fileRevision"].(string), receipt: r}
		if err := s.validateEdit(t.Context(), q, thread{}); err != nil {
			t.Fatal(err)
		}
		var out, reply bytes.Buffer
		b := &broker{dest: &out, desktop: &reply}
		b.editReceipt.Store(r)
		start, _ := json.Marshal(object{"id": 9007199254740993, "method": "turn/start", "params": object{"threadId": fixtureThread, "turnTrigger": "edit_user_message", "input": json.RawMessage(`[{"type":"text","text":"updated"},{"type":"image","url":"data:image/png;base64,AAAA"},{"type":"image","url":"data:image/png;base64,BBBB"}]`)}})
		r.reverted = true
		if err := b.forwardDesktop(start); err != nil {
			t.Fatal(err)
		}
		if reply.Len() != 0 || !strings.Contains(out.String(), "9007199254740993") || strings.Contains(out.String(), "AAAA") || strings.Contains(out.String(), "BBBB") != (len(remove) == 1) {
			t.Fatal(out.String(), reply.String())
		}
		// A different payload after revert must never silently resend removed data.
		other := &editReceipt{thread: r.thread, original: r.original, plan: r.plan, reverted: true, text: r.text}
		b.editReceipt.Store(other)
		out.Reset()
		if err := b.forwardDesktop(bytes.Replace(start, []byte("updated"), []byte("different"), 1)); err != nil || out.Len() != 0 || reply.Len() == 0 {
			t.Fatal("mismatch forwarded", err)
		}
	}
}

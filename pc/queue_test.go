package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
)

const queueThread = "11111111-1111-1111-1111-111111111111"

type queueFixture struct {
	rpc
	entries     []queuedInput
	interrupted string
	steers      int
	lists       int
}

func (f *queueFixture) call(_ context.Context, method string, p object, out any) error {
	var result object
	switch method {
	case "thread/read":
		result = object{"thread": object{"id": queueThread, "status": object{"type": "active"}}}
	case "thread/turns/list":
		result = object{"data": []object{{"id": "current", "status": "inProgress"}}}
	case "thread/queue/list":
		f.lists++
		if f.interrupted == "externalEdit" && f.lists == 2 {
			f.entries[0].Input = json.RawMessage(`[{"type":"text","text":"desktop edit"}]`)
		}
		result = object{"data": f.entries}
	case "thread/queue/delete", "thread/queue/update":
		for i, e := range f.entries {
			if e.ID != p["queuedSubmissionId"] {
				continue
			}
			if method == "thread/queue/update" {
				e.Input = p["input"].(json.RawMessage)
				f.entries[i] = e
				result = object{"queuedSubmission": e}
			} else {
				f.entries = append(f.entries[:i], f.entries[i+1:]...)
				if f.interrupted == "delete" {
					return context.DeadlineExceeded
				}
				result = object{"deleted": f.interrupted != "claimed"}
			}
			break
		}
	case "turn/steer", "thread/queue/add":
		if p["clientUserMessageId"] != "phone" || p["responsesapiClientMetadata"].(map[string]string)["abc"] != "xyz" || string(p["input"].(json.RawMessage)) != `[{"type":"text","text":"secret message"}]` {
			return errors.New("lost submission context")
		}
		if method == "turn/steer" {
			f.steers++
			if p["expectedTurnId"] != "current" || len(f.entries) != 0 {
				return errors.New("incorrect handoff")
			}
			if f.interrupted == "steer" {
				return context.DeadlineExceeded
			}
			result = object{"turnId": "current"}
		} else {
			e := queuedInput{ID: "restored", ClientUserMessageID: "phone", Input: p["input"].(json.RawMessage)}
			f.entries = append(f.entries, e)
			result = object{"queuedSubmission": e}
		}
	default:
		return errors.New(method)
	}
	raw, _ := json.Marshal(result)
	return json.Unmarshal(raw, out)
}

type steerFixture struct {
	queueFixture
	ids []string
}

func (*steerFixture) live(string, string) object { return nil }
func (f *steerFixture) call(ctx context.Context, method string, p object, out any) error {
	switch method {
	case "turn/steer":
		if p["expectedTurnId"] != "current" {
			return errors.New("wrong turn")
		}
		f.ids = append(f.ids, p["clientUserMessageId"].(string))
		return nil
	case "thread/items/list":
		return json.Unmarshal([]byte(`{"data":[{"turnId":"current","item":{"type":"userMessage","id":"u","clientId":"11111111-1111-1111-1111-111111111111","content":[{"type":"text","text":"same"}]}}]}`), out)
	}
	return f.queueFixture.call(ctx, method, p, out)
}

func TestSteerBeforeHistoryEcho(t *testing.T) {
	f := &steerFixture{}
	s := service{rpc: f}
	for i, id := range []string{queueThread, "22222222-2222-2222-2222-222222222222"} {
		q := request{ID: queueThread, TurnID: "current", Action: "steer", RequestID: id, Text: "same"}
		ack, err := s.action(t.Context(), q)
		if err != nil || ack["steerId"] != id || len(f.ids) != i+1 || f.ids[i] != id {
			t.Fatal(err, ack, f.ids)
		}
		if _, err = s.action(t.Context(), q); err == nil {
			t.Fatal("replayed steer")
		}
	}
	page, err := s.chatPage(t.Context(), request{ID: queueThread}, true)
	if err != nil {
		t.Fatal(err)
	}
	rows := page["messages"].([]object)
	if len(rows) != 1 || rows[0]["clientId"] != queueThread || rows[0]["sourceTurn"] != "current" {
		t.Fatal(rows)
	}
}

func TestQueueSteer(t *testing.T) {
	for _, failure := range []string{"success", "claimed", "stale", "externalEdit", "steer", "delete"} {
		t.Run(failure, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			e := queuedInput{ID: "22222222-2222-2222-2222-222222222222", ClientUserMessageID: "phone", ResponsesAPIClientMetadata: map[string]string{"abc": "xyz"}, Input: json.RawMessage(`[{"type":"text","text":"secret message"}]`)}
			f := &queueFixture{entries: []queuedInput{e}, interrupted: failure}
			s := &service{rpc: f}
			q := request{ID: queueThread, ItemID: e.ID, RequestID: queueThread, TurnID: "current", Action: "steer", Revision: e.revision()}
			if failure == "stale" {
				q.TurnID = "previous"
			}
			ack, err := s.queueAction(t.Context(), q)
			if failure == "success" && ack["steerId"] != "phone" {
				t.Fatal(ack)
			}
			if (err != nil) != (failure != "success") {
				t.Fatal(err)
			}
			if _, err = s.queueAction(t.Context(), q); err == nil {
				t.Fatal("replay")
			}
			if failure == "success" || failure == "steer" {
				if f.steers != 1 {
					t.Fatal(f.steers)
				}
			} else if f.steers != 0 {
				t.Fatal("unexpected steer")
			}
			if (len(f.entries) == 1) != (failure == "stale" || failure == "externalEdit") {
				t.Fatal("wrong queue state")
			}
			if failure != "steer" && failure != "delete" {
				if len(queueRecoveries(q.ID)) != 0 {
					t.Fatal("orphan recovery")
				}
				return
			}
			raw, err := os.ReadFile(recoveryPath(q.ID, e.ID))
			if err != nil || strings.Contains(string(raw), "secret message") {
				t.Fatal("missing or unencrypted backup", err)
			}
			recovered := queueRecoveries(q.ID)
			if len(recovered) != 1 || recovered[0]["revision"] != e.revision() {
				t.Fatal("missing recovery")
			}
			q.Action = "restore"
			q.RequestID = e.ID
			f.entries = []queuedInput{{ID: "already", ClientUserMessageID: "phone"}}
			if _, err = s.queueAction(t.Context(), q); err == nil {
				t.Fatal("duplicate restored")
			}
			f.entries = nil
			q.RequestID = "33333333-3333-3333-3333-333333333333"
			if _, err = s.queueAction(t.Context(), q); err != nil || len(f.entries) != 1 || len(queueRecoveries(q.ID)) != 0 {
				t.Fatal("restore", err)
			}
		})
	}
}

func TestQueueEditAndCancel(t *testing.T) {
	prefix := fileHeading + "\n\n## a.png: C:/a.png\nImage attachment: true\n\n" + fileBoundary + "\n\n" + requestHeading + "\n"
	draft := strings.Repeat("x", 50<<10)
	input, _ := json.Marshal([]object{{"type": "text", "text": prefix + draft + "\n"}, {"type": "image", "url": "data:image/png;base64,AA=="}})
	f := &queueFixture{entries: []queuedInput{{ID: "first", Input: input}, {ID: "second", Input: input}}}
	s := &service{rpc: f}
	list, err := s.queuedMessages(t.Context(), queueThread)
	if err != nil || list[1]["clipped"] != true {
		t.Fatal("expected clipped preview", err)
	}
	q := request{ID: queueThread, ItemID: "second", Action: "view", Revision: list[1]["revision"].(string)}
	view, err := s.queueAction(t.Context(), q)
	if err != nil || view["draft"] != draft {
		t.Fatal("missing full draft", err)
	}
	q.Action = "edit"
	q.RequestID = queueThread
	q.Text = "updated"
	if _, err := s.queueAction(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	var parts []inputPart
	if json.Unmarshal(f.entries[1].Input, &parts) != nil || len(parts) != 2 || parts[0].Text != prefix+"updated\n" || parts[1].URL != "data:image/png;base64,AA==" || string(f.entries[0].Input) != string(input) {
		t.Fatal("attachment, order or duplicate changed")
	}
	q.Action = "cancel"
	q.RequestID = "22222222-2222-2222-2222-222222222222"
	if _, err := s.queueAction(t.Context(), q); err != queueChanged || len(f.entries) != 2 {
		t.Fatal("stale delete", err)
	}
	q.RequestID = "33333333-3333-3333-3333-333333333333"
	q.Revision = f.entries[1].revision()
	if _, err := s.queueAction(t.Context(), q); err != nil || len(f.entries) != 1 || f.entries[0].ID != "first" {
		t.Fatal("wrong delete", err)
	}
}

func TestQueueAttachmentEdits(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	photo := func(w int) upload {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, 10))); err != nil {
			t.Fatal(err)
		}
		return upload{Name: "same name.png", Data: b.Bytes(), Image: true}
	}
	first, second, newFile := photo(9), photo(11), photo(13)
	input, err := attachmentInput(request{ID: queueThread, RequestID: queueThread, Files: []upload{first, second}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(input)
	e := queuedInput{ID: "q", ClientUserMessageID: queueThread, Input: raw}
	f := &queueFixture{entries: []queuedInput{e}}
	s := &service{rpc: f}
	q := request{ID: queueThread, ItemID: "q", Action: "edit", RequestID: "22222222-2222-4222-8222-222222222222", Revision: e.revision(), RemoveAttachments: []int{0}, Files: []upload{newFile}}
	if _, err = s.queueAction(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	var parts []inputPart
	if err = json.Unmarshal(f.entries[0].Input, &parts); err != nil {
		t.Fatal(err)
	}
	files, _ := messageFiles(parts)
	if len(files) != 2 {
		t.Fatal(len(files))
	}
	for i, want := range []upload{second, newFile} {
		got, err := uploadedPhoto(queueThread, queueThread, files[i].path)
		if err != nil || !bytes.Equal(got, want.Data) || files[i].image.Path != files[i].path {
			t.Fatal("wrong photo", i, err)
		}
	}
	if _, err := uploadedPhoto(queueThread, "different", files[1].path); err == nil {
		t.Fatal("wrong owner")
	}
	if _, err := s.photoInput(t.Context(), request{ID: queueThread, ItemID: "q", Queued: true, Revision: q.Revision}); err == nil {
		t.Fatal("stale preview")
	}
	if _, err = os.Stat(input[1]["path"].(string)); err != nil {
		t.Fatal(err)
	}
	q.Revision = f.entries[0].revision()
	for _, bad := range [][]int{{0, 0}, {2}, {-1}, {0, 1}} {
		q.Files = nil
		q.RemoveAttachments = bad
		if _, err = s.editQueueFiles(t.Context(), q, f.entries[0]); err == nil {
			t.Fatal("invalid or empty", bad)
		}
	}
	q.Text = "Keep this"
	q.RemoveAttachments = []int{0, 1}
	clean, err := s.editQueueFiles(t.Context(), q, f.entries[0])
	if err != nil || strings.Contains(string(clean), "same name") || !strings.Contains(string(clean), q.Text) {
		t.Fatal(string(clean), err)
	}
	f.lists = 0
	f.interrupted = "externalEdit"
	q.RequestID = "33333333-3333-4333-8333-333333333333"
	if _, err = s.queueAction(t.Context(), q); err != queueChanged || !strings.Contains(string(f.entries[0].Input), "desktop edit") {
		t.Fatal("concurrent edit", err)
	}
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestRejectPartialAttachments(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	first := upload{Name: "note.txt", Data: []byte("keep together")}
	for _, bad := range []upload{
		{Name: "../escape", Data: []byte("bad")},
		{Name: "empty.txt"},
		{Name: "broken.png", Image: true, Data: []byte("not an image")},
		{Name: "large.bin", Data: make([]byte, normalUpload)},
	} {
		if _, err := attachmentInput(request{Files: []upload{first, bad}}, nil); err == nil {
			t.Fatal("accepted", bad.Name)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
		t.Fatal("Partial write", entries, err)
	}
}
func TestSelectedListeners(t *testing.T) {
	listeners, err := listenSelected("127.0.0.1:0,127.0.0.2:0")
	if err != nil {
		t.Fatal(err)
	}
	defer closeSelected(listeners)
	if len(listeners) != 2 {
		t.Fatal("expected two listeners")
	}
	for i, ln := range listeners {
		if ln.Addr().(*net.TCPAddr).IP.String() != []string{"127.0.0.1", "127.0.0.2"}[i] {
			t.Fatal(ln.Addr())
		}
		conn, err := net.Dial("tcp4", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
	}
	for _, addr := range []string{"0.0.0.0:0", "127.0.0.1:0,0.0.0.0:0", "[::]:0", "localhost:0"} {
		if l, err := listenSelected(addr); err == nil {
			closeSelected(l)
			t.Fatal("accepted", addr)
		}
	}
}

func TestDesktopHandshake(t *testing.T) {
	for _, id := range []string{`"__codex_initialize__"`, "0"} {
		var h handshake
		success := []byte(`{"id":` + id + `,"result":{"userAgent":"desktop"}}`)
		if ready, _ := h.reply(success); ready {
			t.Fatal("reply before request")
		}
		h.request([]byte(`{"method":"initialized"}`))
		h.request([]byte(`{"id":` + id + `,"method":"initialize","params":{}}`))
		for _, msg := range []string{
			`{"id":"0","result":{}}`,
			`{"id":` + id + `,"method":"server/request","params":{}}`,
			`{"id":` + id + `,"result":null}`,
		} {
			if ready, err := h.reply([]byte(msg)); ready || err != nil {
				t.Fatal("unexpected handshake", msg)
			}
		}
		if ready, err := h.reply(success); !ready || err != nil {
			t.Fatal("missed matching reply", id)
		}
		h.request([]byte(`{"method":"initialized"}`))
		if ready, _ := h.reply(success); ready {
			t.Fatal("started a second listener")
		}
	}
	var failed handshake
	failed.request([]byte(`{"method":"initialize","id":7}`))
	if ready, err := failed.reply([]byte(`{"id":7,"error":{"code":-1,"message":"failed"}}`)); ready || err == nil {
		t.Fatal("startup error not reported")
	}
}

func TestPhoneBoundary(t *testing.T) {
	// Any call reaching the backend without a valid pairing is a failure.
	a := api{&service{}, &pairing{}}
	for _, path := range []string{"/chat", "/chat/slice", "/thumbnail", "/threads", "/action", "/answer", "/message", "/read"} {
		req := httptest.NewRequest("POST", path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer wrong")
		if code, _ := a.route(req); code != 401 {
			t.Fatal(path, code)
		}
	}
	if code, _ := a.pair(pairRequest{Token: "short"}, "127.0.0.1"); code != 400 {
		t.Fatal(code)
	}
	for _, q := range []request{
		{Action: "send", Text: "hello", TurnID: "active"},
		{Action: "stop"},
		{Action: "resume"}, {Action: "edit", Text: "edited", TurnID: "t"},
		{Action: "steer", Text: "hi"},
		{Action: "queue", Text: " "},
		{Action: "command/exec", Text: "test"},
	} {
		q.RequestID = "11111111-1111-4111-8111-111111111111"
		if _, err := a.action(context.Background(), q); err == nil {
			t.Fatal(q.Action)
		}
	}
}
func TestDesktopTraffic(t *testing.T) {
	b := newBroker(io.Discard)
	for _, line := range []string{
		"{\"id\":1,\"result\":{}}",
		"{\"id\":2,\"method\":\"item/commandExecution/requestApproval\"}",
		"{\"method\":\"item/agentMessage/delta\",\"params\":{\"threadId\":\"test\",\"turnId\":\"turn\",\"itemId\":\"msg\",\"delta\":\"hello\"}}",
	} {
		if b.consume([]byte(line)) {
			t.Fatal("Intercepted desktop traffic")
		}
	}
	if b.live("test", "turn")["text"] != "hello" || b.live("test", "other") != nil {
		t.Fatal("Live message attribution")
	}
	b.consume([]byte("{\"method\":\"turn/completed\",\"params\":{\"threadId\":\"test\"}}"))
	if b.live("test", "turn") != nil {
		t.Fatal("Stale delta")
	}
	late, _ := json.Marshal(object{"id": b.prefix + "1", "result": object{}})
	if !b.consume(late) {
		t.Fatal("Leaked phone response to desktop")
	}
}
func TestHeterogeneousHistory(t *testing.T) {
	var page []item
	err := json.Unmarshal([]byte("[{\"type\":\"reasoning\",\"content\":[\"private\"]},{\"type\":\"userMessage\",\"content\":[{\"type\":\"text\",\"text\":\"Hello\"}]}]"), &page)
	if err != nil || page[0].message() != nil || page[1].message()["text"] != "Hello" {
		t.Fatal(page, err)
	}
}

func TestStateProjection(t *testing.T) {
	denied := false
	th := thread{CanAcceptDirectInput: &denied}
	th.Status.Type = "active"
	for _, flags := range [][]string{{"waitingOnApproval", "waitingOnUserInput"}, {"waitingOnUserInput", "waitingOnApproval"}} {
		th.Status.ActiveFlags = flags
		row := th.view()
		if row["canAcceptDirectInput"] != false || row["status"] != "waitingOnApproval" || len(row["activeFlags"].([]string)) != 2 {
			t.Fatal(row)
		}
	}
	th.CanAcceptDirectInput = nil
	if _, ok := th.view()["canAcceptDirectInput"]; ok {
		t.Fatal("unknown input capability reported as false")
	}
	tool := item{Type: "dynamicToolCall", Tool: "a long label", Status: "inProgress"}.display(4)
	if tool["toolStatus"] != "inProgress" || tool["clipped"] != true {
		t.Fatal(tool)
	}
	for _, kind := range []string{"threadStart", "turn", "unknown"} {
		var r receipt
		data, _ := json.Marshal(object{"firstUnread": object{"type": kind}})
		if err := json.Unmarshal(data, &r); err != nil || r.unread() != (kind != "unknown") {
			t.Fatal(kind, err)
		}
	}
}

type longTurnFixture struct {
	hiddenFirst bool
	rpc
	repeat bool
}

func (f longTurnFixture) call(_ context.Context, method string, p object, out any) error {
	if method != "thread/items/list" || p["turnId"] != "long" || p["limit"] != 100 || p["sortDirection"] != "desc" {
		return fmt.Errorf("unexpected request %s %v", method, p)
	}
	start := 203
	if c, ok := p["cursor"].(string); ok {
		if _, err := fmt.Sscan(c, &start); err != nil {
			return err
		}
	}
	var data []entry
	for n := start; n > 0 && n > start-100; n-- {
		i := item{ID: fmt.Sprint(n), Type: "commandExecution", Command: "echo"}
		if n == 1 || n == 203 {
			i.Type = "userMessage"
			i.Content = json.RawMessage(`[{"type":"text","text":"prompt"}]`)
		}
		data = append(data, entry{TurnID: "long", Item: i})
		if f.hiddenFirst && n == 1 {
			data = append(data, entry{TurnID: "long", Item: item{Type: "hookPrompt", ID: "hidden"}})
		}
	}
	response := object{"data": data}
	if start > 100 {
		response["nextCursor"] = fmt.Sprint(start - 100)
	}
	if f.repeat {
		response["nextCursor"] = "103"
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func TestLongTurn(t *testing.T) {
	s := service{rpc: longTurnFixture{}}
	msgs, err := s.appendTurn(context.Background(), "chat", "long", nil)
	if err != nil || len(msgs) != 203 {
		t.Fatal(len(msgs), err)
	}
	for i, m := range msgs {
		if m["id"] != fmt.Sprint(203-i) || (m["editable"] == true) != (i == 202) {
			t.Fatal(i, m)
		}
	}
	s.rpc = longTurnFixture{hiddenFirst: true}
	var opening string
	msgs, err = s.appendTurn(context.Background(), "chat", "long", &opening)
	if err != nil || opening != "hookPrompt" || len(msgs) != 203 || msgs[202]["editable"] == true {
		t.Fatal("Hidden first item must prevent edit", opening, err)
	}
	s.rpc = longTurnFixture{repeat: true}
	if partial, err := s.appendTurn(context.Background(), "chat", "long", nil); err == nil || partial != nil {
		t.Fatal("Accepted incomplete turn")
	}
}

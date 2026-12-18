package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func openFeed(t *testing.T, s *service, id string, preview ...bool) *websocket.Conn {
	t.Helper()
	hash := sha256.Sum256([]byte("test"))
	server := httptest.NewTLSServer(api{s, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}})
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(server.URL, "https")+"/live",
		&websocket.DialOptions{HTTPClient: server.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer test"}, "X-CoDirex-Phone-Reads": {"1"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	if err := wsjson.Write(ctx, conn, object{"id": id, "preview": len(preview) > 0 && preview[0]}); err != nil {
		t.Fatal(err)
	}
	return conn
}

func readFeed(t *testing.T, conn *websocket.Conn) object {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var frame object
	if err := wsjson.Read(ctx, conn, &frame); err != nil || frame["error"] != nil {
		t.Fatal(frame, err)
	}
	return frame
}

func TestCompactionLifecycle(t *testing.T) {
	b := newBroker(nil)
	start := []byte(`{"method":"item/started","params":{"threadId":"a","turnId":"t","item":{"type":"contextCompaction","id":"c"}}}`)
	b.observe(start)
	b.observe([]byte(`{"method":"item/completed","params":{"threadId":"a","turnId":"t","item":{"type":"contextCompaction","id":"previous"}}}`))
	if !b.compacting("a", "t") || b.compacting("a", "other") || b.compacting("b", "t") {
		t.Fatal("compaction isolation")
	}
	for _, end := range []string{
		`{"method":"item/completed","params":{"threadId":"a","turnId":"t","item":{"type":"contextCompaction","id":"c"}}}`,
		`{"method":"turn/completed","params":{"threadId":"a","turn":{"id":"t","status":"interrupted"}}}`,
		`{"method":"thread/status/changed","params":{"threadId":"a","status":{"type":"idle"}}}`,
		`{"method":"thread/compacted","params":{"threadId":"a","turnId":"t"}}`,
	} {
		b.observe(start)
		b.observe([]byte(end))
		if b.compacting("a", "t") {
			t.Fatal("stuck", end)
		}
	}
}

func TestLiveFeed(t *testing.T) {
	f := &notificationFixture{}
	f.b = newBroker(f)
	s := &service{rpc: f.b}
	f.completed.Store(time.Now().Unix())
	list := openFeed(t, s, "")
	first := readFeed(t, list)["data"].([]any)[0].(object)
	if first["completion"] != "done" {
		t.Fatal("desktop read suppressed phone dot", first)
	}
	if _, present := first["cwd"]; present {
		t.Fatal("cwd in live list")
	}
	chat := openFeed(t, s, fixtureThread)
	snapshot := readFeed(t, chat)
	if _, present := snapshot["cwd"]; present {
		t.Fatal("cwd in live chat")
	}
	if snapshot["headId"] != "done" {
		t.Fatal("no head")
	}
	calls := f.calls.Load()
	f.b.broadcast("other", "item/started")
	for _, d := range []string{"hello", " world"} {
		f.b.observe([]byte(`{"method":"item/agentMessage/delta","params":{"threadId":"` + fixtureThread + `","itemId":"reply","turnId":"done","delta":"` + d + `"}}`))
	}
	for {
		msg := readFeed(t, chat)["partial"].(object)
		if msg["text"] == "hello world" {
			break
		}
	}
	time.Sleep(1350 * time.Millisecond)
	if calls != f.calls.Load() {
		t.Fatal("idle, unrelated thread or delta issued a new query")
	}
	f.b.observe([]byte(`{"method":"item/started","params":{"threadId":"` + fixtureThread + `"}}`))
	if readFeed(t, chat)["slice"] != true {
		t.Fatal("no tool refresh")
	}
	chat.CloseNow()
	f.complete()
	if readFeed(t, list)["data"].([]any)[0].(object)["completion"] != "done" {
		t.Fatal("list not updated")
	}
	if readFeed(t, openFeed(t, s, fixtureThread))["id"] != fixtureThread {
		t.Fatal("no reconnect snapshot")
	}
}

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type titleFixture struct{ queueFixture }

func (*titleFixture) live(string, string) object { return nil }
func (f *titleFixture) call(ctx context.Context, method string, p object, out any) error {
	if method == "thread/items/list" {
		return json.Unmarshal([]byte(`{"data":[{"turnId":"current","item":{"type":"reasoning","id":"r","summary":["**核对文件**\n\nbody"],"content":["private"]}},{"turnId":"current","item":{"type":"commandExecution","id":"call","command":"check","status":"completed"}}]}`), out)
	}
	return f.queueFixture.call(ctx, method, p, out)
}
func TestDesktopActivity(t *testing.T) {
	s := service{rpc: &titleFixture{}}
	key := activityKey{queueThread, "current"}
	labels := map[string]activityLabel{"call": {"local:call", "Validating candidate replays", "Validated candidate replays", false}}
	read := func() object {
		page, err := s.chatPage(t.Context(), request{ID: queueThread}, true)
		raw, _ := json.Marshal(page)
		if err != nil || page["thinkingTitle"] != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "body") {
			t.Fatal(page, err)
		}
		return page["messages"].([]object)[0]
	}
	s.activities.update(activityKey{queueThread, "other"}, labels)
	if read()["activityGroup"] != nil {
		t.Fatal("foreign turn")
	}
	if !s.activities.update(key, labels) || s.activities.update(key, labels) {
		t.Fatal("notification deduplication")
	}
	if row := read(); row["activityLive"] != nil || row["activitySummary"] != "Validating candidate replays" {
		t.Fatal(row)
	}
	if s.activities.update(key, nil) {
		t.Fatal("lost retained label")
	}
	if row := read(); row["activityLive"] != nil || row["activityPast"] != "Validated candidate replays" {
		t.Fatal(row)
	}
}

func TestActivityPipeNotification(t *testing.T) {
	ln := newQuestionPipe(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var c activityCache
	signal := make(chan struct{}, 1)
	go c.watch(ctx, ln.Addr().String(), queueThread, queueThread, signal, nil)
	previous := ""
	for _, past := range []string{"Validated", "Validated replays"} {
		conn, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		var q editInput
		if json.NewDecoder(conn).Decode(&q) != nil || !q.Activity || q.Prediction || q.ID != queueThread || q.Previous != previous {
			t.Fatal("unexpected activity request")
		}
		msg, _ := json.Marshal(object{"call": object{"group": "local:call", "summary": "Validating", "past": past}})
		previous = string(msg)
		if err := json.NewEncoder(conn).Encode(previous); err != nil {
			t.Fatal(err)
		}
		conn.Close()
		select {
		case <-signal:
			rows := []object{{"sourceTurn": queueThread, "role": "tool", "id": "call"}}
			c.attach(queueThread, rows)
			if rows[0]["activityPast"] != past || rows[0]["activityLive"] != nil {
				t.Fatal(rows)
			}
		case <-ctx.Done():
			t.Fatal("missing desktop activity notification")
		}
	}
}

func TestCachedActivityBoundaries(t *testing.T) {
	var c activityCache
	c.update(activityKey{"chat", "turn"}, map[string]activityLabel{"a:0": {Group: "local:a:0", Summary: "Checking", Past: "Checked", Cached: true}})
	rows := []object{{"role": "tool", "id": "a", "sourceTurn": "turn"}, {"role": "tool", "id": "b", "sourceTurn": "turn"}}
	c.attach("chat", rows)
	if rows[1]["activityGroup"] != "local:a:0" || rows[0]["activityPast"] != "Checked" {
		t.Fatal(rows)
	}
	rows = append(rows, object{"role": "assistant", "sourceTurn": "turn"}, object{"role": "tool", "sourceTurn": "turn", "id": "c"})
	c.attach("chat", rows)
	if rows[1]["activityLive"] != nil || rows[3]["activityGroup"] != nil {
		t.Fatal(rows)
	}
}

func TestLocalActivityWhileNextToolAwaitsProjection(t *testing.T) {
	var c activityCache
	key := activityKey{"chat", "turn"}
	label := activityLabel{Group: "local:a", Summary: "Checking", Past: "Checked"}
	c.update(key, map[string]activityLabel{"a": label})
	rows := []object{{"role": "tool", "id": "a", "sourceTurn": "turn"}, {"role": "tool", "id": "b", "sourceTurn": "turn", "toolStatus": "inProgress"}, {"role": "tool", "id": "c", "sourceTurn": "other"}}
	c.attach("chat", rows)
	if rows[1]["activityGroup"] != "local:a" || rows[2]["activityGroup"] != nil {
		t.Fatal(rows)
	}
	label.Group = "local:b"
	c.update(key, map[string]activityLabel{"b": label})
	c.attach("chat", rows)
	if rows[1]["activityGroup"] != "local:b" {
		t.Fatal(rows)
	}
}

func TestToolFailureSignals(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"type":"commandExecution","command":"test","exitCode":1,"status":"completed"}`: true,
		`{"type":"commandExecution","command":"test","exitCode":0}`:                      false,
		`{"type":"commandExecution","command":"test"}`:                                   false,
		`{"type":"dynamicToolCall","tool":"test","success":false}`:                       true,
		`{"type":"mcpToolCall","tool":"test","result":{"isError":true}}`:                 true,
		`{"type":"mcpToolCall","tool":"test","error":{"message":"failed"}}`:              true,
		`{"type":"mcpToolCall","tool":"test","error":null,"result":{"isError":false}}`:   false,
	} {
		var i item
		if json.Unmarshal([]byte(raw), &i) != nil {
			t.Fatal(raw)
		}
		row := i.display(100)
		if row["role"] != "tool" || (row["toolFailed"] == true) != want {
			t.Fatal(raw, row)
		}
	}
}

type watchedFixture struct {
	titleFixture
	paused bool
}

func (f *watchedFixture) call(ctx context.Context, method string, p object, out any) error {
	switch method {
	case "thread/read":
		flags := []string{}
		if f.paused {
			flags = append(flags, "waitingOnApproval")
		}
		body, _ := json.Marshal(object{"thread": object{"id": queueThread, "modelProvider": "openai", "status": object{"type": "active", "activeFlags": flags}}})
		return json.Unmarshal(body, out)
	case "thread/items/list":
		return json.Unmarshal([]byte(`{"data":[{"turnId":"current","item":{"type":"commandExecution","id":"second","command":"private","status":"inProgress"}},{"turnId":"current","item":{"type":"commandExecution","id":"first","command":"private","status":"completed"}},{"turnId":"current","item":{"type":"reasoning","content":["private"]}},{"turnId":"current","item":{"type":"agentMessage","phase":"commentary","id":"note","text":"Checking tests"}}]}`), out)
	}
	return f.titleFixture.call(ctx, method, p, out)
}
func TestActivityFromWatchedTurn(t *testing.T) {
	f := &watchedFixture{}
	s := service{rpc: f}
	for _, paused := range []bool{false, true} {
		f.paused = paused
		var h *activityHint
		_, err := s.chatSnapshot(t.Context(), request{ID: queueThread}, true, nil, &h)
		if err != nil {
			t.Fatal(err)
		}
		if paused {
			if h != nil {
				t.Fatal("approval was ignored")
			}
			continue
		}
		if h == nil || h.Key != "first" || h.Context != "Checking tests" || h.Turn != "current" || h.Tool != "shell command" {
			t.Fatalf("%+v", h)
		}
		raw, _ := json.Marshal(h)
		if strings.Contains(string(raw), "private") {
			t.Fatal("raw input exposed")
		}
	}
}

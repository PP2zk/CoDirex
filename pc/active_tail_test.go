package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestTailRecovery(t *testing.T) {
	var b broker
	var rows []entry
	for i := 0; i <= 64; i++ {
		id := fmt.Sprint(i)
		for _, method := range []string{"item/started", "item/completed"} {
			if i == 0 && method == "item/completed" {
				continue
			}
			b.observe([]byte(fmt.Sprintf(`{"method":"%s","params":{"threadId":"thread","turnId":"turn","item":{"id":"%s","type":"commandExecution","status":"inProgress","command":"work"}}}`, method, id)))
		}
		rows = append(rows, entry{TurnID: "turn", Item: item{ID: id, Type: "commandExecution"}, CompletedAtMs: 7})
	}
	merge := func(r []entry, want string) []entry {
		got, reason := b.tail.merge("thread", "turn", r)
		if reason != want {
			t.Fatalf("reason %q, want %q", reason, want)
		}
		return got
	}
	for range 2 {
		got := merge(rows[1:], "")
		if len(got) != 65 || got[0].Item.ID != "0" || got[0].Item.Status != "inProgress" || got[0].Item.Command != "work" {
			t.Fatal("missing live command")
		}
	}
	rows[0].CompletedAtMs = 0
	if merge(rows, "tail_pending_incomplete") != nil {
		t.Fatal("unverified completion")
	}
	rows[0].CompletedAtMs = 7
	rows[0].Item.Type = "agentMessage"
	if merge(rows, "tail_type_mismatch") != nil {
		t.Fatal("wrong type")
	}
	rows[0].Item.Type = "commandExecution"
	if got := merge(rows, ""); len(got) != len(rows) {
		t.Fatalf("recovered %d of %d", len(got), len(rows))
	}
}

func TestTailLateCompletion(t *testing.T) {
	var a activeTail
	for i := 0; i < 65; i++ {
		a.observe("thread", "turn", i != 0, []byte(fmt.Sprintf(`{"params":{"turnId":"turn","item":{"id":"%d","type":"agentMessage"}}}`, i)))
	}
	a.observe("thread", "turn", true, []byte(`{"params":{"turnId":"turn","item":{"id":"0","type":"agentMessage"}}}`))
	if got, why := a.merge("thread", "turn", nil); len(got) != 64 || why != "" || got[63].Item.ID != "0" || got[0].Item.ID != "64" {
		t.Fatal("late completion missing before index commit", why)
	}
	row := entry{TurnID: "turn", Item: item{ID: "0", Type: "agentMessage"}, CompletedAtMs: 10}
	got, why := a.merge("thread", "turn", []entry{row})
	if why != "" || len(got) != 64 || got[0].Item.ID != "64" || got[63].Item.ID != "0" {
		t.Fatal("lost or duplicated live events", len(got), why)
	}
	if _, why := a.merge("thread", "other", nil); why != "tail_turn_mismatch" {
		t.Fatal(why)
	}
	a.clear("thread")
	if got, why := a.merge("thread", "other", []entry{row}); len(got) != 1 || why != "" {
		t.Fatal("not cleared")
	}
}

type nativeHistoryProbe struct{ rpc }

func (nativeHistoryProbe) call(_ context.Context, method string, _ object, _ any) error {
	if method != "thread/items/list" {
		return fmt.Errorf("unexpected method %s", method)
	}
	time.Sleep(5 * time.Millisecond)
	return nil
}

func TestMobileHistoryTiming(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	dir := filepath.Join(root, "CoDirex")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	historyLogging = true
	defer func() { historyLogging = false }()
	s := service{rpc: nativeHistoryProbe{}}
	_, err := s.turnMessages(context.Background(), thread{ID: "private-id"}, turn{ID: "secret", Status: "inProgress"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "history.log"))
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	if !regexp.MustCompile(`client=mobile path=metadata elapsed_ms=[0-9]+ retry= native_ms=[1-9][0-9]* native_error=false`).MatchString(line) || strings.Contains(line, "private-id") || strings.Contains(line, "secret") {
		t.Fatal(line)
	}
}

func TestLongCommandsAcrossHistoryReads(t *testing.T) {
	var a activeTail
	observe := func(id string, done bool) {
		status := "inProgress"
		if done {
			status = "completed"
		}
		a.observe("chat", "turn", done, []byte(fmt.Sprintf(`{"params":{"turnId":"turn","item":{"id":"%s","type":"commandExecution","status":"%s","command":"test"}}}`, id, status)))
	}
	observe("first", false)
	observe("second", false)
	for i := range 160 {
		id := fmt.Sprint(i)
		observe(id, false)
		observe(id, true)
	}
	check := func(rows []entry, want ...string) {
		t.Helper()
		got, why := a.merge("chat", "turn", rows)
		if why != "" || len(got) != len(rows)+len(want) {
			t.Fatalf("got %d, reason %s", len(got), why)
		}
		for i, id := range want {
			if got[i].Item.ID != id {
				t.Fatalf("index %d: %s", i, got[i].Item.ID)
			}
		}
	}
	// Completed window retains its own 64 slots regardless of live work.
	got, why := a.merge("chat", "turn", nil)
	if why != "" || len(got) != 66 || got[0].Item.ID != "159" || got[63].Item.ID != "96" {
		t.Fatal(why, len(got))
	}
	rows := got[:64:64]
	check(rows, "second", "first")
	observe("first", true)
	observe("first", false)
	check(rows, "second", "first")
	if out, _ := a.merge("chat", "turn", rows); out[1].Item.Status != "completed" {
		t.Fatal("late start replaced completion")
	}
	rows = append(rows, entry{TurnID: "turn", Item: item{ID: "first", Type: "commandExecution"}, CompletedAtMs: 11})
	check(rows, "second")
	// Missing completion notification, but the index is authoritative.
	rows = append(rows, entry{TurnID: "turn", Item: item{ID: "second", Type: "commandExecution"}, CompletedAtMs: 12})
	check(rows)
	check(nil)
	for i := range 65 {
		observe(fmt.Sprint(i), false)
	}
	if got, why := a.merge("chat", "turn", rows); why != "tail_pending_limit" || got != nil {
		t.Fatal("unsafe overflow", why)
	}
	a.clear("chat")
	check(nil)
}

func TestEmptyHeadDoesNotReplaceObservedItems(t *testing.T) {
	var a activeTail
	a.observe("chat", "turn", true, []byte(`{"params":{"turnId":"turn","item":{"id":"first","type":"userMessage"}}}`))
	for range 2 {
		if rows, why := a.merge("chat", "turn", []entry{}); rows != nil || why != "empty_head_conflict" {
			t.Fatal(rows, why)
		}
		if rows, why := a.merge("chat", "turn", []entry{{Item: item{ID: "first", Type: "userMessage"}}}); len(rows) != 1 || why != "" {
			t.Fatal(rows, why)
		}
	}
}

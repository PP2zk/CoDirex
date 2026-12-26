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
			b.observe([]byte(fmt.Sprintf(`{"method":"%s","params":{"threadId":"thread","turnId":"turn","item":{"id":"%s","type":"commandExecution"}}}`, method, id)))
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
	if merge(rows[1:], "tail_pending_missing") != nil {
		t.Fatal("lost pending start")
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
	if got, why := a.merge("thread", "turn", nil); got != nil || why != "tail_pending_missing" {
		t.Fatal("premature recovery", why)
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

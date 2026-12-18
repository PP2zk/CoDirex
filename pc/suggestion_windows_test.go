package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDesktopSuggestionPersistence(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789010"
	const turn = "12345678-1234-1234-1234-123456789011"
	const next = "12345678-1234-1234-1234-123456789012"
	const text = "Check files with spaces 测试"
	dir := t.TempDir()
	var server, desktop bytes.Buffer
	open := func(owner, confirmed string) *broker {
		b := newBroker(&server)
		b.desktop = &desktop
		b.suggestions = &suggestionStore{dir: dir, pending: map[string]*savedSuggestion{}, probe: func(thread, source string, attempt bool) suggestionScope {
			return suggestionScope{Owner: owner, Text: confirmed, ResponseID: "resp"}
		}}
		return b
	}
	request := func(b *broker, rpc, source, kind string, hit bool) {
		t.Helper()
		server.Reset()
		desktop.Reset()
		msg, _ := json.Marshal(object{"id": "thread/sample:" + rpc, "method": "thread/sample", "params": object{
			"threadId": id, "expectedTurnId": source, "threadSource": kind, "turnTrigger": kind, "responsesapiClientMetadata": object{"prediction_trigger": "catch_up"}}})
		if err := b.forwardDesktop(msg); err != nil {
			t.Fatal(err)
		}
		if !hit {
			if !bytes.Equal(server.Bytes(), msg) || desktop.Len() != 0 {
				t.Fatal("unexpected replay", rpc)
			}
			return
		}
		var got response
		if server.Len() != 0 || json.Unmarshal(desktop.Bytes(), &got) != nil || got.ID != "thread/sample:"+rpc || !bytes.Contains(got.Result, []byte(text)) {
			t.Fatal("expected local reply with current request ID", rpc)
		}
	}
	event := func(b *broker, method, kind string) {
		msg, _ := json.Marshal(object{"method": method, "params": object{"threadId": id, "turnId": next, "item": object{"type": kind}}})
		b.consume(msg)
	}
	answer := func(b *broker, rpc string) {
		body, _ := json.Marshal(object{"suggestion": text, "confidence_score": 0.8})
		msg, _ := json.Marshal(object{"id": "thread/sample:" + rpc, "result": object{"sourceTurnId": turn, "responseId": "resp", "text": string(body)}})
		if b.consume(msg) {
			t.Fatal("must still deliver real result to Desktop")
		}
	}
	const kind = "composer_predictions"
	path := suggestionPath(dir, id, turn)
	save := func() {
		b := open("account", text)
		request(b, "live", turn, kind, false)
		answer(b, "live")
		deadline := time.Now().Add(3 * time.Second)
		for {
			data, err := os.ReadFile(path)
			if err == nil {
				if bytes.Contains(data, []byte(text)) {
					t.Fatal("unprotected suggestion")
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("not persisted", err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// A raw sample that never appears in the filtered query must not be saved.
	suppressed := open("account", "")
	request(suppressed, "hidden", turn, kind, false)
	answer(suppressed, "hidden")
	time.Sleep(240 * time.Millisecond)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unconfirmed prediction was persisted")
	}
	event(suppressed, "account/updated", "")
	save()
	// Cold launch can expose the previous turn before the latest page arrives.
	lookups := 0
	evaluate := func(args ...any) string {
		if args[2] == "lookup" {
			lookups++
			target := next
			if lookups > 1 {
				target = turn
			}
			key, _ := json.Marshal(object{"owner": "other", "turn": target, "stamp": "revision"})
			return string(key)
		}
		if args[3].(object)["owner"] != "other" || args[1] != turn || args[3].(object)["text"] != text {
			t.Fatal("wrong restore target")
		}
		return "restored"
	}
	if got := retrySuggestion(context.Background(), nil, dir, id, evaluate, []time.Duration{0, 0}); got != "restored" || lookups != 2 {
		t.Fatal(got, lookups)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := retrySuggestion(ctx, nil, dir, id, func(...any) string { cancel(); return "busy" }, []time.Duration{0, time.Hour})
	if got != "left-busy" {
		t.Fatal(got)
	}
	saved := readSavedSuggestion(dir, id, turn)
	candidate := restoredCandidate(saved, "account", "revision")
	if candidate["text"] != text || candidate["responseId"] != "resp" || len(candidate) != 4 {
		t.Fatal("missing or excessive renderer payload")
	}
	saved.Text = "changed"
	if restoredCandidate(saved, "account", "revision") != nil {
		t.Fatal("restored unconfirmed text")
	}
	old := time.Now().Add(-365 * 24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	b := open("account", "")
	// A fresh launcher has no in-process cache. Resolve its owner through
	// the real named pipe and do not submit another generation.
	ln := newQuestionPipe(t)
	store := newSuggestionStore(ln.Addr().String())
	store.dir = dir
	b.suggestions = store
	done := make(chan bool, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- false
			return
		}
		defer conn.Close()
		var q editInput
		done <- json.NewDecoder(conn).Decode(&q) == nil && q.PredictionAttempt && q.PredictionScope && q.Prediction && q.ID == id && q.TurnID == turn && json.NewEncoder(conn).Encode(object{"owner": "account"}) == nil
	}()
	request(b, "restart", turn, kind, true)
	if !<-done {
		t.Fatal("missing scope probe")
	}
	b = open("account", "")
	request(open("other", ""), "other", turn, kind, true)
	request(open("", ""), "signed-out", turn, kind, false)
	request(b, "other-turn", next, kind, false)
	request(b, "unrelated", turn, "activity_labels", false)
	for _, m := range []string{"thread/closed", "account/updated", "turn/started", "turn/failed", "thread/unarchived", "item/completed"} {
		event(b, m, "agentMessage")
	}
	request(b, "retained", turn, kind, true)
	// Simulate a pre-0.3.5 sample saved by another account.
	legacyHash := sha256.Sum256([]byte("account"))
	legacy := filepath.Join(dir, id, fmt.Sprintf("%s-%x.bin", turn, legacyHash))
	original := readSavedSuggestion(dir, id, turn)
	raw, _ := json.Marshal(original)
	if err := os.WriteFile(legacy, sealSuggestion(raw, legacyHash, false), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	request(open("other", ""), "legacy", turn, kind, true)
	request(open("other", ""), "legacy-next", next, kind, false)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("passive legacy read rewrote cache")
	}
	if err := os.Chtimes(legacy, old, old); err != nil {
		t.Fatal(err)
	}
	secondHash := sha256.Sum256([]byte("second"))
	second := filepath.Join(dir, id, fmt.Sprintf("%s-%x.bin", turn, secondHash))
	newer := bytes.ReplaceAll(raw, []byte(`"resp"`), []byte(`"newer"`))
	if err := os.WriteFile(second, sealSuggestion(newer, secondHash, false), 0600); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(readSavedSuggestion(dir, id, turn).Result, []byte("newer")) {
		t.Fatal("newest legacy suggestion not selected")
	}
	if err := os.WriteFile(second, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	request(open("other", ""), "legacy-fallback", turn, kind, true)
	event(b, "item/completed", "userMessage")
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("legacy file survived send")
	}
	save()
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	request(b, "corrupt", turn, kind, false)
	save()
	event(b, "item/completed", "userMessage")
	request(b, "sent", turn, kind, false)
	save()
	event(b, "thread/archived", "")
	request(b, "archive", turn, kind, false)
	// Cancel a pending post-filter write on send.
	b = open("account", text)
	request(b, "late", turn, kind, false)
	answer(b, "late")
	event(b, "item/completed", "userMessage")
	time.Sleep(250 * time.Millisecond)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("late response restored stale file")
	}
}

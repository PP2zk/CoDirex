package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type slowHistory struct {
	rpc
	reads   atomic.Int32
	blocked chan struct{}
}

func (r *slowHistory) live(string, string) object { return nil }
func (r *slowHistory) call(ctx context.Context, method string, p object, out any) error {
	var res object
	switch method {
	case "thread/read":
		res = object{"thread": object{"id": p["threadId"], "status": object{"type": "notLoaded"}}}
	case "thread/turns/list":
		if p["limit"] != 1 {
			return fmt.Errorf("oversized page")
		}
		id := "head"
		if p["cursor"] != nil {
			id = "older"
		}
		res = object{"data": []turn{{ID: id, Status: "completed", CompletedAt: 100}}, "nextCursor": "older"}
	case "thread/items/list":
		r.reads.Add(1)
		if p["turnId"] == "older" {
			close(r.blocked)
			<-ctx.Done()
			return ctx.Err()
		}
		res = object{"data": []entry{{TurnID: "head", Item: item{Type: "agentMessage", ID: "m", Text: "latest"}}}}
	default:
		return fmt.Errorf("unexpected %s", method)
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func TestIndependentHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r := &slowHistory{blocked: make(chan struct{})}
	s := &service{rpc: r}
	q := request{ID: "11111111-1111-4111-8111-111111111111"}
	head := func() {
		page, err := s.chatPage(ctx, q, true)
		if err != nil || page["messages"].([]object)[0]["text"] != "latest" || page["opensWithUser"] != false ||
			page["completion"] != "head" || page["completedAt"] != int64(100) {
			t.Fatal(err)
		}
	}
	head()
	past := q
	past.Cursor = "older"
	older, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { _, err := s.chatPage(older, past, true); done <- err }()
	select {
	case <-r.blocked:
	case <-ctx.Done():
		t.Fatal("history did not start")
	}
	head()
	stop()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	head()
	if r.reads.Load() != 2 {
		t.Fatal("live poll reread completed history")
	}
	key := turnKey{q.ID, "head", 100}
	v := s.history.entries[key]
	v.used = time.Now().Add(-59 * time.Minute)
	s.history.entries[key] = v
	head()
	if r.reads.Load() != 2 || time.Since(s.history.entries[key].used) > time.Minute {
		t.Fatal("sliding TTL")
	}
	v.used = time.Now().Add(-time.Hour)
	s.history.entries[key] = v
	head()
	if r.reads.Load() != 3 {
		t.Fatal("expired turn reused")
	}
	for i := 0; i < 2; i++ {
		if _, err := s.turnMessages(ctx, thread{ID: q.ID}, turn{ID: "head", Status: "inProgress", CompletedAt: 100}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if r.reads.Load() != 5 {
		t.Fatal("active turn cached")
	}
	for i := 0; i < 140; i++ {
		s.history.put(turnKey{id: fmt.Sprint(i)}, turnContent{})
	}
	if len(s.history.entries) != 128 {
		t.Fatal("unbounded cache")
	}
}

func TestFinalReply(t *testing.T) {
	for _, status := range []string{"inProgress", "completed", "failed", "interrupted"} {
		msgs := []object{
			{"id": "b", "role": "assistant", "replyPhase": "final_answer", "timeMs": int64(10)},
			{"id": "a", "role": "assistant", "replyPhase": "final_answer", "timeMs": int64(5)},
			{"id": "c", "role": "assistant", "timeMs": int64(2)},
			{"id": "u", "role": "user", "timeMs": int64(1)},
		}
		markFinal(msgs, turn{Status: status})
		for i, m := range msgs {
			final := status == "completed" && i == 0
			if (m["finalReply"] == true) != final || (m["timeMs"] != nil) != (final || i == 3) {
				t.Fatal(status, m)
			}
		}
	}
}

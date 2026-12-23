package main

import (
	"encoding/json"
	"testing"
	"time"
)

// Warmup can finish after the initial prediction lookup without generating
// a new sample or another chat event. Keep the original socket open.
func TestLiveSuggestionAfterColdMiss(t *testing.T) {
	ln := newQuestionPipe(t)
	f := &notificationFixture{}
	f.b = newBroker(f)
	f.completed.Store(time.Now().Unix())
	s := &service{rpc: f.b, questionPipe: ln.Addr().String()}
	go func() {
		reads := 0
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var q editInput
			if json.NewDecoder(conn).Decode(&q) == nil && q.Prediction && q.ID == fixtureThread && q.TurnID == "done" {
				reads++
				var value any
				if reads > 1 {
					value = "Next step"
				}
				json.NewEncoder(conn).Encode(value)
			}
			conn.Close()
		}
	}()
	chat := openFeed(t, s, fixtureThread)
	first := readFeed(t, chat)
	if first["headId"] != "done" || first["suggestion"] != nil {
		t.Fatal("expected initial miss")
	}
	next := readFeed(t, chat)
	if next["suggestion"] != "Next step" || next["headId"] != "done" {
		t.Fatal("missing suggestion on same turn")
	}
}

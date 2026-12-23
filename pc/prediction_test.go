package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPredictionMatching(t *testing.T) {
	var cache predictionCache
	put := func(turn, result string) {
		cache.observe("thread/prediction/updated", "chat", []byte(`{"params":{"threadId":"chat","sourceTurnId":"`+turn+`","result":`+result+`}}`))
	}
	check := func(chat, turn, want string) {
		t.Helper()
		v := object{}
		cache.attach(nil, "", v, chat, turn)
		got, _ := v["suggestion"].(string)
		if got != want {
			t.Fatalf("%s/%s got %q, want %q", chat, turn, got, want)
		}
	}
	put("head", `{"type":"completed","text":"Continue"}`)
	put("old", `{"type":"completed","text":"Wrong"}`)
	check("chat", "head", "Continue")
	check("other", "head", "")
	check("chat", "new", "")
	for _, result := range []string{`{"type":"failed","text":"Wrong"}`, `{"type":"completed","text":"  "}`, `{"type":"completed","text":null}`} {
		put("head", result)
		check("chat", "head", "Continue")
	}
	cache.observe("thread/closed", "chat", nil)
	check("chat", "head", "Continue")
	cache.observe("turn/started", "chat", nil)
	check("chat", "head", "")
	check("chat", "old", "")
	put("head", `{"type":"completed","text":"Private"}`)
	cache.observe("account/updated", "", nil)
	check("chat", "head", "")
	cache.sampleReply(nil, []byte(`{"id":"thread/sample:abc","result":{"sourceTurnId":"old","text":"Do not expose"}}`))
	check("chat", "old", "")
}

func TestInterruptedComposerSuggestion(t *testing.T) {
	b := new(broker)
	b.predictions.observe("thread/prediction/updated", "chat", []byte(`{"params":{"sourceTurnId":"latest","result":{"type":"completed","text":"Check timing"}}}`))
	for _, tc := range []struct {
		state, status, id string
		want              bool
	}{
		{"idle", "interrupted", "latest", true},
		{"notLoaded", "interrupted", "latest", true},
		{"idle", "completed", "latest", true},
		{"active", "interrupted", "latest", false},
		{"idle", "interrupted", "new", false},
		{"idle", "inProgress", "latest", false},
		{"idle", "failed", "latest", false},
	} {
		th := thread{ID: "chat"}
		th.Status.Type = tc.state
		view := object{}
		b.attachSuggestion("", view, th, turn{ID: tc.id, Status: tc.status})
		if (view["suggestion"] == "Check timing") != tc.want {
			t.Errorf("%+v: %v", tc, view)
		}
	}
}

func TestPredictionRefreshDuringRemount(t *testing.T) {
	ln := newQuestionPipe(t)
	b := new(broker)
	cache := &b.predictions
	p := &prediction{id: "chat", turn: "turn", pipe: ln.Addr().String(), checked: time.Now()}
	cache.put("chat:turn", p)
	for _, tc := range []struct {
		response any
		want     string
	}{
		{nil, ""}, {"Next", "Next"}, {nil, "Next"}, {nil, "Next"},
		{"Updated", "Updated"}, {"", "Updated"}, {nil, "Updated"},
	} {
		done := make(chan bool, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				done <- false
				return
			}
			defer conn.Close()
			var q editInput
			done <- json.NewDecoder(conn).Decode(&q) == nil && q.Prediction && q.ID == "chat" && q.TurnID == "turn" && json.NewEncoder(conn).Encode(tc.response) == nil
		}()
		cache.refresh(b, p, 0, 0)
		if !<-done {
			t.Fatal("unexpected desktop request")
		}
		for _, turn := range []string{"turn", "other"} {
			view := object{}
			cache.attach(b, "", view, "chat", turn)
			got, _ := view["suggestion"].(string)
			want := tc.want
			if turn != "turn" {
				want = ""
			}
			if got != want {
				t.Fatalf("%v %s: got %q want %q", tc.response, turn, got, want)
			}
		}
	}
}

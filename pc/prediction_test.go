package main

import "testing"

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
		check("chat", "head", "")
	}
	cache.observe("turn/started", "chat", nil)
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

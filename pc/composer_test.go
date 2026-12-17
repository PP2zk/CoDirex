package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type selectionFixture struct {
	modelFixture
	current  thread
	defaults object
	calls    []string
	edits    []object
	fail     string
	name     string
}

func (m *selectionFixture) call(ctx context.Context, method string, p object, out any) error {
	switch method {
	case "config/read":
		data, _ := json.Marshal(object{"config": m.defaults})
		return json.Unmarshal(data, out)
	case "thread/read":
		data, _ := json.Marshal(object{"thread": m.current})
		return json.Unmarshal(data, out)
	case "thread/settings/update", "config/batchWrite", "thread/name/set":
		m.calls = append(m.calls, method)
		if method == m.fail {
			return errors.New("injected")
		}
		if method == "thread/name/set" {
			m.name = p["name"].(string)
		}
		if method == "thread/settings/update" && (p["threadId"] != m.current.ID || p["model"] != "C" || p["effort"] != "high") {
			return changed
		}
		if method == "config/batchWrite" {
			if p["reloadUserConfig"] != true {
				return changed
			}
			m.edits = p["edits"].([]object)
			return json.Unmarshal([]byte(`{"status":"ok"}`), out)
		}
		return nil
	}
	return m.modelFixture.call(ctx, method, p, out)
}
func TestSelectionScope(t *testing.T) {
	for _, tc := range []struct {
		name, model, fail string
		newChat           bool
		want              []string
	}{
		{"draft effort", "C", "", true, []string{"config/batchWrite"}},
		{"draft model", "B", "", true, []string{"config/batchWrite"}},
		{"thread effort", "C", "", false, []string{"thread/settings/update"}},
		{"thread model", "B", "", false, []string{"thread/settings/update", "config/batchWrite"}},
		{"reject", "B", "thread/settings/update", false, []string{"thread/settings/update"}},
		{"partial", "B", "config/batchWrite", false, []string{"thread/settings/update", "config/batchWrite"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			m := &selectionFixture{fail: tc.fail, current: thread{ID: chatID, ModelProvider: "test", Model: tc.model, ReasoningEffort: "low"}, defaults: object{"model_provider": "test", "model": tc.model, "profile": "work", "model_reasoning_effort": "low"}}
			m.current.Status.Type = "active"
			s := &service{rpc: m}
			q := request{ID: chatID, Action: "select", RequestID: "11111111-1111-4111-8111-111111111111", Settings: &turnSettings{"C", "high", "default"}, SettingsProvider: "test"}
			if tc.newChat {
				q.Action = "new"
				q.ID = ""
			}
			menu, err := s.models(ctx, q)
			if err != nil || len(m.calls) > 0 {
				t.Fatal(err, m.calls)
			}
			q.Revision = "stale"
			if _, err = s.applySelection(ctx, q); err == nil || len(m.calls) > 0 {
				t.Fatal("stale picker")
			}
			q.Revision = menu["selectionRevision"].(string)
			got, err := s.applySelection(ctx, q)
			if (err != nil) != (tc.name == "reject") || (got["warning"] != nil) != (tc.name == "partial") {
				t.Fatal(got, err)
			}
			if _, err = s.applySelection(ctx, q); err == nil || !reflect.DeepEqual(m.calls, tc.want) {
				t.Fatal(m.calls)
			}
			if m.edits != nil && (len(m.edits) != 2 || m.edits[0]["keyPath"] != "profiles.work.model" || m.edits[1]["keyPath"] != "profiles.work.model_reasoning_effort" || m.edits[0]["value"] != "C" || m.edits[1]["value"] != "high") {
				t.Fatal(m.edits)
			}
		})
	}
}
func TestNativeInitialTitle(t *testing.T) {
	for _, manual := range []string{"", "User title"} {
		ln := newQuestionPipe(t)
		m := &selectionFixture{current: thread{ID: chatID, ModelProvider: "test", Name: manual}}
		s := &service{rpc: m, questionPipe: ln.Addr().String()}
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			var q editInput
			if json.NewDecoder(c).Decode(&q) == nil && q.Composer != nil && q.Composer.Text == "hello" && q.ID == chatID {
				json.NewEncoder(c).Encode("Generated")
			}
		}()
		s.initialTitle(m.current, "hello")
		if manual == "" && m.name != "Generated" || manual != "" && m.name != "" {
			t.Fatal(manual, m.name)
		}
	}
}

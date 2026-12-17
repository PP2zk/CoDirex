package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func selectionRevision(t thread) string {
	data, _ := json.Marshal([]string{t.ID, t.ModelProvider, t.Model, t.ReasoningEffort, t.ConfigProfile})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Apply is the only selection event. Replaying a turn or loading a catalog
// must never change the default. The phone cannot choose config keys or paths.
func (s *service) applySelection(ctx context.Context, q request) (object, error) {
	s.actions.Lock()
	defer s.actions.Unlock()
	if q.Settings == nil || !uuid.MatchString(q.RequestID) || q.Revision == "" ||
		(q.Action != "select" && q.Action != "new") || (q.Action == "new") != (q.ID == "") {
		return nil, changed
	}
	if _, ok := s.seen[q.RequestID]; ok || q.ID != "" && q.ID == s.editing {
		return nil, changed
	}
	var t thread
	var err error
	if q.ID == "" {
		cwd, e := s.newChatCwd(ctx, q.ProjectID)
		if e != nil {
			return nil, e
		}
		t, err = s.newChatDefaults(ctx, cwd)
	} else {
		t, err = s.read(ctx, q.ID)
	}
	if err != nil {
		return nil, err
	}
	if q.SettingsProvider != t.ModelProvider || selectionRevision(t) != q.Revision {
		return nil, changed
	}
	v := q.Settings
	check := q
	check.Action = "select"
	if err = s.validateSettings(ctx, t, check); err != nil {
		return nil, err
	}
	if s.seen == nil {
		s.seen = map[string]time.Time{}
	}
	for id, at := range s.seen {
		if time.Since(at) > 30*time.Minute {
			delete(s.seen, id)
		}
	}
	s.seen[q.RequestID] = time.Now()
	modelChanged := t.Model != v.Model
	persist := (modelChanged || q.ID == "" && t.ReasoningEffort != v.Effort) && v.Effort != "persistent"
	defaults := t
	if q.ID != "" {
		if t.Status.Type == "notLoaded" {
			var r struct{ Thread thread }
			if err = s.call(ctx, "thread/resume", object{"threadId": q.ID, "excludeTurns": true}, &r); err != nil {
				return nil, err
			}
			if r.Thread.ID != q.ID || r.Thread.ModelProvider != t.ModelProvider || r.Thread.Model != t.Model && r.Thread.Model != "" {
				return nil, changed
			}
		}
		params := object{"threadId": q.ID, "model": v.Model}
		if v.Effort != "" {
			params["effort"] = v.Effort
		}
		if v.Speed == "default" {
			params["serviceTier"] = nil
		} else {
			params["serviceTier"] = v.Speed
		}
		if err = s.call(ctx, "thread/settings/update", params, nil); err != nil {
			return nil, err
		}
		if b, ok := s.rpc.(*broker); ok {
			b.broadcast(q.ID, "thread/settings/updated")
		}
		if persist {
			defaults, err = s.newChatDefaults(ctx, t.Cwd)
			if err != nil || defaults.ModelProvider != t.ModelProvider {
				return object{"warning": "Chat updated. Check the default provider and model on the computer."}, nil
			}
		}
	}
	if !persist {
		return object{"ok": true}, nil
	}
	prefix := ""
	if profile := defaults.ConfigProfile; profile != "" {
		prefix = "profiles." + profile + "."
	}
	var effort any
	if v.Effort != "" {
		effort = v.Effort
	}
	edits := []object{
		{"keyPath": prefix + "model", "value": v.Model, "mergeStrategy": "upsert"},
		{"keyPath": prefix + "model_reasoning_effort", "value": effort, "mergeStrategy": "upsert"},
	}
	var result struct{ Status string }
	err = s.call(ctx, "config/batchWrite", object{"edits": edits, "reloadUserConfig": true, "expectedVersion": nil, "filePath": nil}, &result)
	if err != nil {
		if q.ID != "" {
			return object{"warning": "Chat updated. The computer default could not be confirmed."}, nil
		}
		return nil, errors.New("Check the computer default before trying again.")
	}
	if s.questionPipe != "" {
		go s.refreshDefaults(q.RequestID)
	}
	if result.Status == "okOverridden" {
		return object{"warning": "A higher-priority configuration overrides the saved default."}, nil
	}
	return object{"ok": true}, nil
}

// Generation is asynchronous. Serialize the final check and write with phone
// renames, and never retry the initial turn if metadata generation fails.
func (s *service) initialTitle(t thread, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	name := strings.TrimSpace(s.composerRequest(ctx, t.ID, composerTask{Text: text, Provider: t.ModelProvider, Cwd: t.Cwd}))
	if name == "" || len(name) > 1024 || strings.ContainsAny(name, "\r\n") {
		return
	}
	s.actions.Lock()
	defer s.actions.Unlock()
	current, err := s.read(ctx, t.ID)
	if err != nil || current.Name != "" || current.ModelProvider != t.ModelProvider {
		return
	}
	if s.call(ctx, "thread/name/set", object{"threadId": t.ID, "name": name}, nil) == nil {
		if b, ok := s.rpc.(*broker); ok {
			b.broadcast(t.ID, "thread/name/updated")
		}
	}
}

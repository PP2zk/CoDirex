package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// Only Desktop's authenticated, post-filter query can authorize persistence.
// Replay goes back through the native controller, including its current filters.
type suggestionScope struct{ Owner, Text, ResponseID string }
type savedSuggestion struct {
	Thread, Turn, Text string
	Result             json.RawMessage
}
type suggestionStore struct {
	mu      sync.Mutex
	dir     string
	probe   func(string, string, bool) suggestionScope
	pending map[string]*savedSuggestion
}

func suggestionDir() string {
	home, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "CoDirex", "suggestions")
}
func newSuggestionStore(pipe string) *suggestionStore {
	dir := suggestionDir()
	if dir == "" || pipe == "" {
		return nil
	}
	return &suggestionStore{dir: dir, pending: make(map[string]*savedSuggestion), probe: func(id, turn string, attempt bool) suggestionScope {
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		defer cancel()
		conn, err := winio.DialPipeContext(ctx, pipe)
		if err != nil {
			return suggestionScope{}
		}
		defer conn.Close()
		deadline, _ := ctx.Deadline()
		conn.SetDeadline(deadline)
		var scope suggestionScope
		if json.NewEncoder(conn).Encode(editInput{Prediction: true, PredictionScope: true, PredictionAttempt: attempt, ID: id, TurnID: turn}) != nil || json.NewDecoder(conn).Decode(&scope) != nil {
			return suggestionScope{}
		}
		return scope
	}}
}

func suggestionPath(dir, owner, id, turn string) string {
	return filepath.Join(dir, id, fmt.Sprintf("%s-%x.bin", turn, sha256.Sum256([]byte(owner))))
}

func sealSuggestion(data []byte, owner string, decrypt bool) []byte {
	if len(data) == 0 || len(data) > 256<<10 || owner == "" {
		return nil
	}
	hash := sha256.Sum256([]byte(owner))
	entropy := windows.DataBlob{Size: 32, Data: &hash[0]}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return bytes.Clone(unsafe.Slice(out.Data, out.Size))
}

func readSavedSuggestion(dir, owner, id, turn string) savedSuggestion {
	var saved savedSuggestion
	if dir == "" || owner == "" || !uuid.MatchString(id) || !uuid.MatchString(turn) {
		return saved
	}
	data, err := os.ReadFile(suggestionPath(dir, owner, id, turn))
	if err != nil || json.Unmarshal(sealSuggestion(data, owner, true), &saved) != nil || saved.Thread != id || saved.Turn != turn || predictionText(saved.Text) == "" || saved.Result == nil {
		return savedSuggestion{}
	}
	return saved
}

var suggestionFilename = regexp.MustCompile(`^[a-fA-F0-9-]{36}-[a-f0-9]{64}\.bin$`)

func (s *suggestionStore) reset(id string) {
	if s == nil || (id != "" && !uuid.MatchString(id)) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, p := range s.pending {
		if id == "" || p.Thread == id {
			delete(s.pending, key)
		}
	}
	// An account change cancels pending writes but keeps each owner's files.
	if id == "" {
		return
	}
	dir := filepath.Join(s.dir, id)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && suggestionFilename.MatchString(e.Name()) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	os.Remove(dir)
}

func (s *suggestionStore) request(line []byte) json.RawMessage {
	var req struct {
		ID     string
		Params struct{ ThreadID, ExpectedTurnID, ThreadSource, TurnTrigger string }
	}
	if json.Unmarshal(line, &req) != nil || !strings.HasPrefix(req.ID, "thread/sample:") {
		return nil
	}
	p := req.Params
	if p.ThreadSource != "composer_predictions" || p.TurnTrigger != "composer_predictions" || !uuid.MatchString(p.ThreadID) || !uuid.MatchString(p.ExpectedTurnID) {
		return nil
	}
	entry := &savedSuggestion{Thread: p.ThreadID, Turn: p.ExpectedTurnID}
	s.mu.Lock()
	// A cancelled request may never produce a response. Bound the in-flight
	// bookkeeping independently of the lifetime of saved suggestions.
	if len(s.pending) >= 128 {
		s.mu.Unlock()
		return nil
	}
	s.pending[req.ID] = entry
	s.mu.Unlock()
	if _, err := os.Stat(filepath.Join(s.dir, entry.Thread)); err != nil {
		return nil
	}
	scope := s.probe(entry.Thread, entry.Turn, true)
	saved := readSavedSuggestion(s.dir, scope.Owner, entry.Thread, entry.Turn)
	if saved.Result == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending[req.ID] != entry {
		return nil
	}
	delete(s.pending, req.ID)
	return saved.Result
}

func (s *suggestionStore) cancel(line []byte) {
	var req struct{ Params struct{ RequestID string } }
	if json.Unmarshal(line, &req) == nil {
		s.mu.Lock()
		delete(s.pending, req.Params.RequestID)
		s.mu.Unlock()
	}
}

func (s *suggestionStore) reply(line []byte) {
	if s == nil || !bytes.Contains(line, []byte(`"thread/sample:`)) {
		return
	}
	var r response
	if json.Unmarshal(line, &r) != nil {
		return
	}
	s.mu.Lock()
	entry := s.pending[r.ID]
	s.mu.Unlock()
	if entry == nil {
		return
	}
	var result struct{ Text, ResponseID, SourceTurnID string }
	var prediction struct{ Suggestion string }
	if r.Error != nil || len(r.Result) > 96<<10 || json.Unmarshal(r.Result, &result) != nil ||
		(result.SourceTurnID != "" && result.SourceTurnID != entry.Turn) || json.Unmarshal([]byte(result.Text), &prediction) != nil || predictionText(prediction.Suggestion) == "" {
		s.mu.Lock()
		delete(s.pending, r.ID)
		s.mu.Unlock()
		return
	}
	// The controller receives the sample only after this reader returns.
	go func() {
		defer func() {
			s.mu.Lock()
			if s.pending[r.ID] == entry {
				delete(s.pending, r.ID)
			}
			s.mu.Unlock()
		}()
		for _, delay := range []time.Duration{100, 350, 1000, 2000} {
			time.Sleep(delay * time.Millisecond)
			s.mu.Lock()
			valid := s.pending[r.ID] == entry
			s.mu.Unlock()
			if !valid {
				return
			}
			scope := s.probe(entry.Thread, entry.Turn, false)
			if scope.Owner == "" || scope.Text != prediction.Suggestion || (result.ResponseID != "" && scope.ResponseID != result.ResponseID) {
				continue
			}
			entry.Text, entry.Result = scope.Text, r.Result
			data, err := json.Marshal(entry)
			if err != nil {
				return
			}
			sealed := sealSuggestion(data, scope.Owner, false)
			if len(sealed) == 0 {
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.pending[r.ID] != entry {
				return
			}
			path := suggestionPath(s.dir, scope.Owner, entry.Thread, entry.Turn)
			dir := filepath.Dir(path)
			if os.MkdirAll(dir, 0700) != nil {
				return
			}
			file, err := os.CreateTemp(dir, "*.tmp")
			if err != nil {
				return
			}
			defer os.Remove(file.Name())
			_, err = file.Write(sealed)
			if file.Close() == nil && err == nil {
				os.Rename(file.Name(), path)
			}
			return
		}
	}()
}

func restoredCandidate(saved savedSuggestion, owner, stamp string) object {
	var result struct{ Text, ResponseID, SourceTurnID string }
	var body struct{ Suggestion string }
	if saved.Text == "" || json.Unmarshal(saved.Result, &result) != nil ||
		(result.SourceTurnID != "" && result.SourceTurnID != saved.Turn) ||
		json.Unmarshal([]byte(result.Text), &body) != nil || body.Suggestion != saved.Text {
		return nil
	}
	return object{"owner": owner, "stamp": stamp, "responseId": result.ResponseID, "text": saved.Text}
}

// Follow desktop visits even without a phone. Authentication, the composer
// and a skipped catch-up query may settle at different times after boot.
func (d *desktopPipe) restoreSuggestion(ctx context.Context, target, id string) {
	dir := suggestionDir()
	if dir == "" || !uuid.MatchString(id) {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, id)); err != nil {
		return
	}
	evaluate := func(args ...any) string {
		call, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		data, _ := json.Marshal(args)
		return d.windowValue(call, target, predictionJS, data, "Suggested replies")
	}
	// A mounted timeline can still refer to an older turn. Re-resolve the
	// native target on every attempt, including after a disk miss.
	retrySuggestion(ctx, d.closed, dir, id, evaluate, []time.Duration{
		0, 250 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second,
	})
}

func retrySuggestion(ctx context.Context, closed <-chan struct{}, dir, id string, evaluate func(...any) string, delays []time.Duration) string {
	status := "waiting"
	for _, delay := range delays {
		select {
		case <-ctx.Done():
			return "left-" + status
		case <-closed:
			return "closed"
		case <-time.After(delay):
		}
		var key struct{ Owner, Turn, Stamp string }
		value := evaluate(id, "", "lookup")
		switch value {
		case "present", "sampled":
			return value
		case "unavailable", "busy", "inactive", "invalidated":
			status = value
			continue
		}
		if json.Unmarshal([]byte(value), &key) != nil || key.Stamp == "" {
			status = "waiting"
			continue
		}
		saved := readSavedSuggestion(dir, key.Owner, id, key.Turn)
		candidate := restoredCandidate(saved, key.Owner, key.Stamp)
		if candidate == nil {
			status = "disk-miss"
			continue
		}
		if ctx.Err() != nil {
			return "left"
		}
		status = "changed"
		switch evaluate(id, key.Turn, "restore", candidate) {
		case "restored-waiting":
			return "restored-waiting"
		case "restored":
			return "restored"
		case "disabled":
			return "disabled"
		}
	}
	return status
}

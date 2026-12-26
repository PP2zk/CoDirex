package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Local diagnostics contain only timestamps, fixed stage labels and elapsed
// milliseconds. Never persist RPC payloads, errors, IDs or message text.
type editTrace struct {
	mu     sync.Mutex
	start  time.Time
	stages strings.Builder
}

func (t *editTrace) mark(stage string) {
	if t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		fmt.Fprintf(&t.stages, " %s=%d", stage, time.Since(t.start).Milliseconds())
	}
}

var traceLock sync.Mutex

func (t *editTrace) save(err error) {
	state := "sent"
	switch {
	case errors.Is(err, uncertainEdit):
		state = "unconfirmed"
	case errors.Is(err, changed):
		state = "changed"
	case errors.Is(err, noEditor):
		state = "no-editor"
	case err != nil:
		state = "rejected"
	}
	t.mark(state)
	home, err := os.UserCacheDir()
	if err != nil {
		return
	}
	traceLock.Lock()
	defer traceLock.Unlock()
	path := filepath.Join(home, "CoDirex", "edit-timing.log")
	// Bound the log to a few dozen recent attempts.
	flag := os.O_APPEND
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return
		}
		if info.Size() > 8192 {
			flag = os.O_TRUNC
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|flag, 0600)
	if err == nil {
		defer f.Close()
		t.mu.Lock()
		stages := t.stages.String()
		t.mu.Unlock()
		fmt.Fprintln(f, t.start.Format(time.RFC3339Nano), stages)
	}
}

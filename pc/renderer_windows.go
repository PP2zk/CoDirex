package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed renderer.js
var rendererJS string

type rendererReply struct {
	Value         json.RawMessage
	Status, Build string
}

func (d *desktopPipe) evaluateRenderer(ctx context.Context, sid, feature, script string, arg []byte) (json.RawMessage, error) {
	var r struct {
		Result           struct{ Value rendererReply }
		ExceptionDetails json.RawMessage
	}
	expr := "(" + rendererJS + ")(" + script + "," + string(arg) + ")"
	err := d.call(ctx, sid, "Runtime.evaluate", object{"expression": expr, "returnByValue": true, "awaitPromise": true, "silent": true}, &r)
	v := r.Result.Value
	if err != nil || len(r.ExceptionDetails) > 0 {
		if ctx.Err() == nil {
			d.health.observe(feature, "", "evaluation")
		}
		return nil, err
	}
	if v.Status != "" {
		d.health.observe(feature, v.Build, v.Status)
	}
	return v.Value, nil
}

type rendererHealth struct {
	sync.Mutex
	states map[string]rendererState
	tray   io.WriteCloser
}
type rendererState struct {
	build, status string
	warned        bool
	cacheWarning  bool
	since         time.Time
}

var entryName = regexp.MustCompile("^[0-9]{1,12}[.][0-9a-f]{1,64}[.]js$")

// A missing window, an unused picker or a failed service request does not prove
// a renderer incompatibility. Warn once per feature until a verified recovery.
func (s *rendererState) update(now time.Time, build, status string) (changed, warn bool) {
	changed = s.status != status || s.build != build
	if changed {
		s.status = status
		s.build = build
		s.since = now
	}
	switch status {
	case "ready":
		s.warned = false
		s.cacheWarning = false
		return
	case "picker-pending", "evaluation", "service",
		"activity-empty", "activity-pending", "activity-ambiguous", "activity-read":
		return
	case "entry", "import", "runtime", "exception", "picker-missing":
		if now.Sub(s.since) < 30*time.Second {
			return
		}
	}
	s.cacheWarning = status == "activity-incompatible" || status == "activity-reserve-failed" || status == "activity-write-failed"
	if !s.warned {
		s.warned = true
		warn = true
	}
	return
}

func (h *rendererHealth) observe(feature, build, status string) {
	if feature == "" {
		return
	}
	if !entryName.MatchString(build) {
		build = "-"
	}
	switch status {
	case "cache_missing", "cache_unavailable", "cache_home", "manifest", "desktop_changed", "runtime_missing_or_changed", "helper_missing_or_changed", "launch_failed",
		"ready", "picker-pending", "evaluation", "service", "entry", "import", "runtime", "exception",
		"picker-cache", "picker-missing", "picker-api", "picker-labels", "audio-module", "audio-export", "permission-api",
		"relay-unavailable", "activity-service", "activity-empty", "activity-pending", "activity-ambiguous", "activity-read",
		"activity-incompatible", "activity-reserve-failed", "activity-write-failed", "activity-api", "prediction-api", "composer-api", "title-api":
	default:
		status = "exception"
	}
	h.Lock()
	defer h.Unlock()
	if h.states == nil {
		h.states = make(map[string]rendererState)
	}
	s := h.states[feature]
	now := time.Now()
	wasActive, wasCache := s.warned, s.cacheWarning
	changed, warn := s.update(now, build, status)
	h.states[feature] = s
	if wasActive != s.warned || wasCache != s.cacheWarning || (s.warned && h.tray == nil) {
		h.syncTray()
	}
	if !changed && !warn {
		return
	}
	logEnhancement(now, feature, build, status, "alert", warn)
}

func logEnhancement(now time.Time, fields ...any) {
	if home, err := os.UserCacheDir(); err == nil {
		path := filepath.Join(home, "CoDirex", "enhancements.log")
		flag := os.O_APPEND
		if info, err := os.Lstat(path); err == nil {
			if !info.Mode().IsRegular() {
				return
			}
			if info.Size() > 64<<10 {
				flag = os.O_TRUNC
			}
		}
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|flag, 0600); err == nil {
			fmt.Fprintln(f, append([]any{now.Format(time.RFC3339Nano)}, fields...)...)
			f.Close()
		}
	}
}

// Only fixed feature names cross the pipe. Closing it also removes the tray
// icon when the desktop companion exits, even after an unexpected shutdown.
func (h *rendererHealth) syncTray() {
	var active []string
	for name, state := range h.states {
		if state.warned {
			if state.cacheWarning {
				name = "Desktop activity title sync"
			}
			active = append(active, name)
		}
	}
	if len(active) == 0 {
		if h.tray != nil {
			h.tray.Close()
			h.tray = nil
		}
		return
	}
	sort.Strings(active)
	if h.tray == nil {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		cmd := exec.Command(filepath.Join(filepath.Dir(exe), "CoDirexLauncher.exe"), "-EnhancementTray")
		pipe, err := cmd.StdinPipe()
		if err != nil {
			return
		}
		if cmd.Start() != nil {
			pipe.Close()
			return
		}
		h.tray = pipe
		go func() {
			cmd.Wait()
			h.Lock()
			defer h.Unlock()
			if h.tray == pipe {
				h.tray = nil
			}
		}()
	}
	if _, err := fmt.Fprintln(h.tray, strings.Join(active, "\t")); err != nil {
		h.tray.Close()
		h.tray = nil
	}
}

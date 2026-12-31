package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

//go:embed warmup.js
var mountedChatJS string

//go:embed efforts.js
var effortDisplayJS string

// Run on window discovery and repeat the cheap installed check on navigation.
// The picker chunk may not exist until the user opens a composer.
var observeChatJS = "async function(previous,runtime,report){try{await (" + effortDisplayJS + ")(previous,runtime,report)}catch{report(\"picker-api\")}return (" + mountedChatJS + ")(previous)}"

// Owned by the process waiting for Desktop, not by individual app servers,
// phone connections or windows. Only confirmed timeline IDs enter the file.
type warmSession struct {
	sync.Mutex
	file    *os.File
	loaded  map[string]bool
	pending map[string]time.Time
}

func (w *warmSession) start() {
	w.loaded = make(map[string]bool)
	w.pending = make(map[string]time.Time)
	name := filepath.Join(os.TempDir(), "CoDirex-loaded-"+rand.Text()+".tmp")
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err == nil {
		w.file = os.NewFile(uintptr(h), name)
	}
}
func (w *warmSession) close() {
	w.Lock()
	defer w.Unlock()
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}
}
func (w *warmSession) record(id string) {
	if !uuid.MatchString(id) {
		return
	}
	w.Lock()
	defer w.Unlock()
	delete(w.pending, id)
	if w.loaded == nil || w.loaded[id] {
		return
	}
	w.loaded[id] = true
	if w.file != nil {
		w.file.WriteString(id + "\n")
	}
}
func (w *warmSession) skip(id string, unloaded bool) bool {
	w.Lock()
	defer w.Unlock()
	return w.loaded == nil || (w.loaded[id] && !unloaded) || time.Now().Before(w.pending[id])
}

// Only track requests from Desktop stdin. Phone reads and other app-server
// clients cannot establish whether Desktop still owns the local history.
type residencyRequest struct{ thread, method string }
type desktopResidency struct {
	sync.Mutex
	pending  map[string]residencyRequest
	unloaded map[string]bool
}

func (r *desktopResidency) track(method string, id json.RawMessage, thread string) {
	if (method != "thread/unsubscribe" && method != "thread/resume") || !uuid.MatchString(thread) || string(id) == "null" {
		return
	}
	r.Lock()
	defer r.Unlock()
	if r.pending == nil || len(r.pending) >= 256 {
		r.pending = make(map[string]residencyRequest)
	}
	r.pending[string(id)] = residencyRequest{thread, method}
}

func (r *desktopResidency) reply(line []byte) {
	r.Lock()
	defer r.Unlock()
	if len(r.pending) == 0 {
		return
	}
	var msg struct {
		ID     json.RawMessage
		Method string
		Result struct {
			Status string
			Thread struct{ ID string }
		}
	}
	if json.Unmarshal(line, &msg) != nil || msg.Method != "" {
		return
	}
	key := string(msg.ID)
	q, ok := r.pending[key]
	if !ok {
		return
	}
	delete(r.pending, key)
	if q.method == "thread/unsubscribe" && msg.Result.Status == "unsubscribed" {
		if r.unloaded == nil {
			r.unloaded = make(map[string]bool)
		}
		r.unloaded[q.thread] = true
	} else if q.method == "thread/resume" && msg.Result.Thread.ID == q.thread {
		delete(r.unloaded, q.thread)
	}
}

func (r *desktopResidency) resuming(id string) bool {
	r.Lock()
	defer r.Unlock()
	for _, q := range r.pending {
		if q.thread == id && q.method == "thread/resume" {
			return true
		}
	}
	return false
}

func (r *desktopResidency) needsResume(id string) bool {
	r.Lock()
	defer r.Unlock()
	return r.unloaded[id]
}

func (b *broker) requestWarmup(parent context.Context, pipe, id string) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, pipe)
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	enc := json.NewEncoder(conn)
	unloaded := b.residency.needsResume(id)
	if enc.Encode(editInput{ID: id, Warmup: true, Unloaded: unloaded}) != nil {
		return
	}
	var ready string
	if json.NewDecoder(conn).Decode(&ready) == nil && ready == "open" && ctx.Err() == nil && (!unloaded || b.residency.needsResume(id)) {
		enc.Encode("open")
	}
}

func (d *desktopPipe) warmOnce(parent context.Context, c net.Conn, id string, unloaded bool, open func(string) error) {
	// An unload expires the per-launch shortcut, not an outstanding navigation.
	if d.warm.skip(id, unloaded) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	targets, err := d.windows(ctx)
	if err != nil {
		return
	}
	for _, target := range targets {
		state := d.mounted(ctx, target, nil)
		d.warm.record(state)
		if state == "" || state == "navigating" || state == "loading:"+id || state == id {
			return
		}
	}
	// The phone may have navigated away while waiting behind an edit.
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	if json.NewEncoder(c).Encode("open") != nil {
		return
	}
	var reply string
	if json.NewDecoder(c).Decode(&reply) != nil || reply != "open" || ctx.Err() != nil || d.warm.skip(id, unloaded) {
		return
	}
	if open(id) == nil {
		d.warm.Lock()
		if unloaded || !d.warm.loaded[id] {
			d.warm.pending[id] = time.Now().Add(pipeTimeout)
		}
		d.warm.Unlock()
	}
}

func (d *desktopPipe) windows(ctx context.Context) ([]string, error) {
	var targets struct {
		TargetInfos []struct{ Type, URL, TargetID string }
	}
	if err := d.call(ctx, "", "Target.getTargets", object{}, &targets); err != nil {
		return nil, err
	}
	var ids []string
	for _, t := range targets.TargetInfos {
		if t.Type == "page" && desktopPage(t.URL) {
			ids = append(ids, t.TargetID)
		}
	}
	return ids, nil
}

func (d *desktopPipe) mounted(ctx context.Context, target string, previous *string) string {
	arg, _ := json.Marshal(previous)
	return d.windowValue(ctx, target, mountedChatJS, arg, "")
}

func (d *desktopPipe) windowValue(ctx context.Context, target, script string, arg []byte, feature string) string {
	var attached struct{ SessionID string }
	if d.call(ctx, "", "Target.attachToTarget", object{"targetId": target, "flatten": true}, &attached) != nil || attached.SessionID == "" {
		return ""
	}
	sid := attached.SessionID
	raw, _ := d.evaluateRenderer(ctx, sid, feature, script, arg)
	var value string
	_ = json.Unmarshal(raw, &value)
	cleanup, end := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer end()
	d.call(cleanup, "", "Target.detachFromTarget", object{"sessionId": sid}, &object{})
	return value
}

// Discover new windows independently of phone traffic, including manual visits.
func (d *desktopPipe) observeWindows(ctx context.Context) {
	var watching sync.Map
	// The window and React root appear separately during a cold launch.
	// Retry early discovery without changing the steady-state scan rate.
	started := time.Now()
	var discovered atomic.Bool
	for {
		query, end := context.WithTimeout(ctx, time.Second)
		ids, _ := d.windows(query)
		end()
		for _, id := range ids {
			if _, exists := watching.LoadOrStore(id, true); exists {
				continue
			}
			go func() {
				defer watching.Delete(id)
				previous := ""
				var cancelRestore context.CancelFunc
				defer func() {
					if cancelRestore != nil {
						cancelRestore()
					}
				}()
				for ctx.Err() == nil {
					wait, stop := context.WithTimeout(ctx, 34*time.Second)
					arg, _ := json.Marshal(previous)
					state := d.windowValue(wait, id, observeChatJS, arg, "Effort picker")
					stop()
					if state == "" {
						return
					}
					discovered.Store(true)
					d.warm.record(state)
					if state != previous {
						if cancelRestore != nil {
							cancelRestore()
						}
						if uuid.MatchString(state) {
							var visit context.Context
							visit, cancelRestore = context.WithCancel(ctx)
							go d.restoreSuggestion(visit, id, state)
						}
					}
					previous = state
				}
			}()
		}
		delay := 2 * time.Second
		if !discovered.Load() && time.Since(started) < 8*time.Second {
			delay = 250 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-d.closed:
			return
		case <-time.After(delay):
		}
	}
}

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"maps"
	"net"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Microsoft/go-winio"
)

//go:embed activity.js
var activityJS string

func (d *desktopPipe) waitActivity(c net.Conn, input editInput) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 28*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	go func() {
		var b [1]byte
		c.Read(b[:])
		cancel()
	}()
	d.readDesktopState(ctx, input, json.NewEncoder(c))
}

type activityLabel struct {
	Group, Summary, Past string
	Cached               bool
}

// Build the candidate from the phone subscription's native items, newest
// first. Keep only visible commentary and a coarse tool hint, never raw input.
type activityHint struct {
	Key, Context, Tool, Cwd, Turn string
	stopped, blocked              bool
}

var safeToolName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)

func (h *activityHint) observe(i item) {
	if h.stopped {
		return
	}
	var tool string
	switch i.Type {
	case "agentMessage":
		h.stopped = true
		if i.Phase == "commentary" && browserHeadline(i.Text) == "" {
			r := []rune(strings.TrimSpace(i.Text))
			if len(r) > 320 {
				r = r[len(r)-320:]
			}
			h.Context = string(r)
		}
		return
	case "userMessage", "steeringUserMessage", "steered", "userInputResponse":
		h.stopped = true
		return
	case "error", "permissionRequest":
		h.blocked = true
		h.stopped = true
		return
	case "commandExecution":
		tool = "shell command"
	case "webSearch":
		tool = "web search"
	case "dynamicToolCall", "mcpToolCall":
		if !safeToolName.MatchString(i.Tool) {
			return
		}
		tool = i.Tool
	default:
		return
	}
	if i.Status == "declined" || i.Status == "interrupted" {
		h.stopped = true
		return
	}
	if i.ID != "" && len(i.ID) <= 220 {
		h.Key = i.ID
		h.Tool = tool
	}
}

type activityKey struct{ thread, turn string }
type activityCache struct {
	sync.Mutex
	entries map[activityKey]map[string]activityLabel
	order   []activityKey
}

// Long-poll the local renderer only while the phone is watching this turn.
// The desktop responds on a change. The renderer can request a native label for a watched background turn.
func (c *activityCache) watch(ctx context.Context, pipe, id, turn string, notify chan struct{}, hint *atomic.Pointer[activityHint]) {
	q := editInput{ID: id, TurnID: turn, Activity: true}
	key := activityKey{id, turn}
	for ctx.Err() == nil {
		if hint != nil {
			q.ActivityHint = hint.Load()
			if q.ActivityHint != nil && q.ActivityHint.Turn != turn {
				q.ActivityHint = nil
			}
		}
		raw := readActivities(ctx, pipe, q)
		if ctx.Err() != nil {
			return
		}
		if raw != q.Previous || q.Previous == "" {
			labels := map[string]activityLabel{}
			if raw == "" || json.Unmarshal([]byte(raw), &labels) == nil {
				q.Previous = raw
				if c.update(key, labels) {
					signal(notify)
				}
			}
		}
		if q.ActivityHint != nil || raw == "" || raw != q.Previous {
			// The desktop may be showing a different thread.
			select {
			case <-ctx.Done():
				return
			case <-time.After(1500 * time.Millisecond):
			}
		}
	}
}

func readActivities(ctx context.Context, pipe string, q editInput) string {
	conn, err := winio.DialPipeContext(ctx, pipe)
	if err != nil {
		return ""
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	if json.NewEncoder(conn).Encode(q) != nil {
		return ""
	}
	var raw string
	if json.NewDecoder(conn).Decode(&raw) != nil || len(raw) > 180<<10 {
		return ""
	}
	return raw
}

func (c *activityCache) update(key activityKey, labels map[string]activityLabel) bool {
	c.Lock()
	defer c.Unlock()
	if c.entries == nil {
		c.entries = make(map[activityKey]map[string]activityLabel)
	}
	saved := c.entries[key]
	if saved == nil {
		if len(labels) == 0 {
			return false
		}
		if len(c.order) >= 64 {
			delete(c.entries, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, key)
		saved = make(map[string]activityLabel)
		c.entries[key] = saved
	}
	changed := false
	for id, label := range labels {
		if label.Group == "" || label.Summary == "" || label.Past == "" || saved[id] == label {
			continue
		}
		if len(saved) >= 512 && saved[id].Group == "" {
			for old := range saved {
				if _, ok := labels[old]; !ok {
					delete(saved, old)
					break
				}
			}
		}
		saved[id] = label
		changed = true
	}
	return changed
}

func (c *activityCache) attach(thread string, msgs []object) {
	c.Lock()
	defer c.Unlock()
	// The cached local phase names the first command in a run. A new
	// caption or a non-tool row ends that run. Explicit membership wins. Bridge new tools while the
	// renderer is still assigning them to their local group.
	var phase activityLabel
	var source string
	for i, m := range msgs {
		if m["role"] != "tool" {
			phase = activityLabel{}
			continue
		}
		turn, _ := m["sourceTurn"].(string)
		id, _ := m["id"].(string)
		records := c.entries[activityKey{thread, turn}]
		label, ok := records[id]
		// Desktop suffixes split command actions with their zero-based index.
		if !ok {
			label, ok = records[id+":0"]
			ok = ok && label.Cached
		}
		if ok {
			phase, source = label, turn
		} else if source != turn || (!phase.Cached && !strings.HasPrefix(phase.Group, "local:")) {
			continue
		}
		if phase.Group != "" {
			label := phase
			row := maps.Clone(m)
			row["activityGroup"] = label.Group
			row["activityPast"] = label.Past
			row["activitySummary"] = label.Summary
			msgs[i] = row
		}
	}
}

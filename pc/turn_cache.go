package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// Store only complete, projected messages. Each chat read still checks desktop
// access and membership via thread/read and thread/turns/list before reuse.
type turnKey struct {
	thread, id string
	completed  int64
}
type turnContent struct {
	emptyHead *emptyHeadWatch
	silent    bool
	activity  *activityHint
	changes   object
	messages  []object
	opening   string
}
type cachedTurn struct {
	turnContent
	size int
	used time.Time
}
type turnCache struct {
	sync.Mutex
	entries map[turnKey]cachedTurn
	bytes   int
}

const cacheBudget = 16 << 20
const cacheTTL = time.Hour

func (c *turnCache) sweep(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			c.Lock()
			for k, v := range c.entries {
				if time.Since(v.used) >= cacheTTL {
					c.bytes -= v.size
					delete(c.entries, k)
				}
			}
			c.Unlock()
		}
	}
}

func (c *turnCache) get(k turnKey) (turnContent, bool) {
	c.Lock()
	defer c.Unlock()
	v, ok := c.entries[k]
	if !ok || time.Since(v.used) >= cacheTTL {
		return turnContent{}, false
	}
	v.used = time.Now()
	c.entries[k] = v
	return v.turnContent, true
}

func (c *turnCache) put(k turnKey, content turnContent) {
	m := content.messages
	// Bound both serialized text and per-message overhead, even for tiny tools.
	b, err := json.Marshal(m)
	size := len(b) + len(m)*512
	if err != nil || size > cacheBudget {
		return
	}
	c.Lock()
	defer c.Unlock()
	if c.entries == nil {
		c.entries = make(map[turnKey]cachedTurn)
	}
	c.bytes -= c.entries[k].size
	delete(c.entries, k)
	for c.bytes+size > cacheBudget || len(c.entries) >= 128 {
		var oldest turnKey
		var when time.Time
		for key, v := range c.entries {
			if when.IsZero() || v.used.Before(when) {
				oldest, when = key, v.used
			}
		}
		c.bytes -= c.entries[oldest].size
		delete(c.entries, oldest)
	}
	c.entries[k] = cachedTurn{content, size, time.Now()}
	c.bytes += size
}

func (s *service) turnMessages(ctx context.Context, t thread, tr turn, preview func([]object)) (turnContent, error) {
	id := t.ID
	k := turnKey{id, tr.ID, tr.CompletedAt}
	if tr.Status == "completed" {
		if messages, ok := s.history.get(k); ok {
			return messages, nil
		}
	}
	var opening string
	var observed []item
	var hint activityHint
	var saved savedChanges
	// Items arrive newest first, so the last observed item is the opener.
	var automation string
	observers := []func(item){saved.observe, func(i item) { automation = automationID(i) }}
	b, ok := s.rpc.(*broker)
	if tr.Status == "inProgress" {
		observers = append(observers, hint.observe)
	}
	if ok && tr.Status == "inProgress" {
		observers = append(observers, func(i item) {
			if len(i.Questions) > 0 || i.Type == "userMessage" && len(inputReplies(i.Content)) > 0 {
				observed = append(observed, i)
			}
		})
	}
	start := time.Now()
	trace := &historyTrace{}
	projectionCtx := context.WithValue(ctx, historyTraceKey{}, trace)
	live := tr.Status == "inProgress" && t.Status.Type == "active" && s.projectionHome != "" && t.HistoryMode == "paginated" && ok
	indexed := stableTurnRows(projectionCtx, trace, live && tr.RootTurnID == tr.ID, func() []entry {
		return projectedItems(projectionCtx, s.projectionHome, t, tr)
	})
	if ctx.Err() != nil {
		return turnContent{}, ctx.Err()
	}
	if live {
		if indexed != nil && len(indexed) == 0 && (b.live(id, tr.ID) != nil || b.compacting(id, tr.ID)) {
			indexed, trace.reason = nil, "empty_head_conflict"
		} else if indexed != nil {
			indexed, trace.reason = b.tail.merge(id, tr.ID, indexed)
		}
	} else if tr.Status == "inProgress" {
		if indexed != nil {
			trace.reason = "tail_unavailable"
		}
		indexed = nil
	}
	readStart := time.Now()
	m, err := s.readTurnItems(ctx, id, tr.ID, &opening, indexed, preview, observers...)
	if indexed == nil {
		trace.native = time.Since(readStart)
		trace.nativeFailed = err != nil
	}
	trace.log("mobile", start, readStart.Sub(start), indexed != nil)
	content := turnContent{messages: m, opening: opening, changes: saved.report().summary()}
	if live && indexed != nil && len(indexed) == 0 {
		content.emptyHead = trace.emptyHead
	}
	if hint.Key != "" && !hint.blocked {
		hint.Cwd = t.Cwd
		hint.Turn = tr.ID
		content.activity = &hint
	}
	if err == nil {
		// Desktop lists newest first. Restore question items before their replies.
		for n := len(observed) - 1; n >= 0; n-- {
			b.questions.observeItem(id, tr.ID, observed[n])
		}
		markFinal(m, tr)
	}
	if err == nil && tr.Status == "completed" {
		for _, msg := range m {
			if msg["finalReply"] != true {
				continue
			}
			text, _ := msg["text"].(string)
			if automation == "" && strings.Contains(text, "<heartbeat>") {
				home := strings.TrimPrefix(s.projectionHome, `\\?\`)
				path, leaf := historyLeaf(home, t)
				_, automation = resumedTask(home, path, leaf, tr.ID)
			}
			if h, valid := parseHeartbeat(automation, text); valid {
				if h.Body == "" {
					msg["text"] = h.Message
				} else {
					msg["text"] = h.Body
					if h.Message != "" {
						msg["heartbeatSummary"] = h.Message
					}
				}
				content.silent = h.Silent
				s.decisions.Store(id, heartbeatState{tr.ID, automation, h.Silent})
			}
			break
		}
		s.history.put(k, content)
	}
	return content, err
}

// Items arrive newest first. Older app servers can omit phase entirely.
func markFinal(messages []object, tr turn) {
	var final, legacy object
	for _, m := range messages {
		phase, ok := m["replyPhase"]
		if !ok {
			continue
		}
		delete(m, "replyPhase")
		if phase == "final_answer" && final == nil {
			final = m
		}
		if phase == "" && legacy == nil {
			legacy = m
		}
	}
	if final == nil {
		final = legacy
	}
	for _, m := range messages {
		if m["role"] != "assistant" {
			continue
		}
		if tr.Status == "completed" && final != nil && m["id"] == final["id"] {
			m["finalReply"] = true
			if t, _ := m["timeMs"].(int64); t == 0 && tr.CompletedAt > 0 {
				m["timeMs"] = tr.CompletedAt * 1000
			}
		} else {
			delete(m, "timeMs")
		}
	}
}

// Discard a racing snapshot in full. A burst can span the first retry.
// Keep the original live retry for other misses and bound extra attempts
// to transient file/index races, including older turns in a growing leaf.
func stableTurnRows(ctx context.Context, trace *historyTrace, live bool, read func() []entry) []entry {
	start := time.Now()
	for attempt := 0; ; attempt++ {
		rows := read()
		if rows != nil || ctx.Err() != nil {
			return rows
		}
		race := trace.reason == "file_changed" || trace.reason == "index_lag"
		if !race && !(live && attempt == 0) || attempt >= 3 || attempt > 0 && time.Since(start) >= time.Second {
			return nil
		}
		delay := 35 * time.Millisecond
		if trace.reason == "file_changed" && attempt == 0 {
			delay = 0
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		trace.retried, trace.reason = trace.reason, ""
	}
}

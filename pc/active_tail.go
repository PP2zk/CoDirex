package main

import (
	"encoding/json"
	"slices"
	"sync"
)

// Native events can precede the SQLite commit. Keep a bounded recent window
// per active turn, discarding durable copies as soon as a reader sees them.
// The broker's existing stream handles text deltas separately.
type activeTail struct {
	sync.Mutex
	lanes map[string]*activeLane
}
type activeLane struct {
	turn    string
	events  []tailEvent
	size    int
	failure string
	// Retain only identity for evicted starts until the authorized index confirms completion.
	pending map[string]string
}
type tailEvent struct {
	entry
	done bool
	size int
}

func (a *activeTail) clear(thread string) {
	a.Lock()
	defer a.Unlock()
	if thread == "" {
		clear(a.lanes)
	} else {
		delete(a.lanes, thread)
	}
}

func (a *activeTail) observe(thread, turn string, done bool, line []byte) {
	if turn == "" {
		return
	}
	var event struct{ Params entry }
	valid := len(line) <= 2<<20 && json.Unmarshal(line, &event) == nil && event.Params.Item.ID != ""
	if valid {
		switch event.Params.Item.Type {
		case "reasoning", "subAgentActivity", "contextCompaction", "functionCallOutput", "imageView":
			return
		}
	}
	a.Lock()
	defer a.Unlock()
	if a.lanes == nil {
		a.lanes = make(map[string]*activeLane)
	}
	l := a.lanes[thread]
	if l == nil || l.turn != turn {
		if len(a.lanes) >= 64 && l == nil {
			return
		}
		l = &activeLane{turn: turn}
		a.lanes[thread] = l
	}
	if l.failure != "" {
		return
	}
	if !valid {
		l.failure = "tail_invalid"
		if len(line) > 2<<20 {
			l.failure = "tail_event_size"
		}
		return
	}
	v := tailEvent{event.Params, done, len(line)}
	for i, old := range l.events {
		if old.Item.ID == v.Item.ID {
			if old.done && !done {
				return
			}
			l.size -= old.size
			l.events[i] = v
			l.size += v.size
			if l.size > 2<<20 {
				l.failure = "tail_update_size"
				l.events = nil
			}
			return
		}
	}
	l.events = append(l.events, v)
	l.size += v.size
	for len(l.events) > 64 || l.size > 2<<20 {
		// A completed item can be recovered from the projection. Never
		// silently lose an outstanding start.
		if !l.events[0].done {
			v := l.events[0].Item
			if l.pending == nil {
				l.pending = make(map[string]string)
			}
			if old, ok := l.pending[v.ID]; ok && old != v.Type {
				l.failure = "tail_type_conflict"
			} else if !ok && (len(l.pending) >= 64 || len(v.ID)+len(v.Type) > 1024) {
				l.failure = "tail_pending_limit"
			} else {
				l.pending[v.ID] = v.Type
			}
		}
		l.size -= l.events[0].size
		l.events[0] = tailEvent{}
		l.events = l.events[1:]
	}
}

func (a *activeTail) merge(thread, turn string, rows []entry) ([]entry, string) {
	a.Lock()
	defer a.Unlock()
	l := a.lanes[thread]
	if l == nil {
		if len(a.lanes) >= 64 {
			return nil, "tail_lane_limit"
		}
		return rows, ""
	}
	if l.turn != turn {
		return nil, "tail_turn_mismatch"
	}
	if l.failure != "" {
		return nil, l.failure
	}
	seen := make(map[string]int, len(rows))
	for i, e := range rows {
		seen[e.Item.ID] = i
	}
	// Validate before compacting the slice. A stale snapshot must not mutate the lane.
	for id, typ := range l.pending {
		i, ok := seen[id]
		if !ok {
			return nil, "tail_pending_missing"
		}
		if rows[i].Item.Type != typ {
			return nil, "tail_type_mismatch"
		}
		if rows[i].CompletedAtMs <= 0 {
			return nil, "tail_pending_incomplete"
		}
	}
	for _, v := range l.events {
		if i, ok := seen[v.Item.ID]; ok && rows[i].Item.Type != v.Item.Type {
			return nil, "tail_type_mismatch"
		}
	}
	l.pending = nil
	var extra []entry
	keep := l.events[:0]
	for _, v := range l.events {
		if _, ok := seen[v.Item.ID]; ok {
			l.size -= v.size
			continue
		}
		keep = append(keep, v)
		extra = append(extra, v.entry)
	}
	clear(l.events[len(keep):])
	l.events = keep
	if len(extra) == 0 {
		return rows, ""
	}
	slices.Reverse(extra)
	return append(extra, rows...), ""
}

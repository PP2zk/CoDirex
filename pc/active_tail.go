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
	// Share arrival order and a byte budget, but count starts separately.
	pending  int
	sequence uint64
}
type tailEvent struct {
	entry
	done           bool
	completedOrder uint64
	size           int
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
	v := tailEvent{entry: event.Params, done: done, size: len(line)}
	if done {
		l.sequence++
		v.completedOrder = l.sequence
	}
	pos := len(l.events)
	for i, old := range l.events {
		if old.Item.ID != v.Item.ID {
			continue
		}
		if old.Item.Type != v.Item.Type {
			l.failure = "tail_type_conflict"
			return
		}
		if old.done && !done {
			return
		}
		l.size -= old.size
		if !old.done {
			l.pending--
		}
		// Keep parallel tools in start order, even if they finish out of order.
		pos = i
		break
	}
	if pos == len(l.events) {
		l.events = append(l.events, v)
	} else {
		l.events[pos] = v
	}
	l.size += v.size
	if !done {
		l.pending++
	}
	if l.pending > 64 {
		l.failure = "tail_pending_limit"
		l.events = nil
		return
	}
	// Only completed entries can be recovered from the projection. Never
	// discard a running item just because newer commands have finished.
	for len(l.events)-l.pending > 64 || l.size > 2<<20 {
		// Evict by completion order, not by display position.
		i := -1
		for j, e := range l.events {
			if e.done && (i < 0 || e.completedOrder < l.events[i].completedOrder) {
				i = j
			}
		}
		if i < 0 || l.events[i].Item.ID == v.Item.ID {
			l.failure = "tail_update_size"
			l.events = nil
			return
		}
		l.size -= l.events[i].size
		l.events = slices.Delete(l.events, i, i+1)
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
	// Even a drained lane means that this turn has already produced items.
	if rows != nil && len(rows) == 0 {
		return nil, "empty_head_conflict"
	}
	seen := make(map[string]int, len(rows))
	for i, e := range rows {
		seen[e.Item.ID] = i
	}
	// Validate before compacting the slice. A stale snapshot must not mutate the lane.
	for _, v := range l.events {
		if i, ok := seen[v.Item.ID]; ok {
			if rows[i].Item.Type != v.Item.Type {
				return nil, "tail_type_mismatch"
			}
			if !v.done && rows[i].CompletedAtMs <= 0 {
				return nil, "tail_pending_incomplete"
			}
		}
	}
	var extra []entry
	keep := l.events[:0]
	for _, v := range l.events {
		if _, ok := seen[v.Item.ID]; ok {
			l.size -= v.size
			if !v.done {
				l.pending--
			}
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

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Only native desktop metadata replies can authorize a short-lived read.
// Never use a path, status or completion time supplied by the requesting client.
type desktopHistory struct {
	enabled   atomic.Bool
	home      string
	mu        sync.Mutex
	pending   map[string]historyRequest
	snapshots map[string]*historySnapshot
}
type historyRequest struct {
	method, thread string
	snapshot       *historySnapshot
	page           *historyPage
}
type historySnapshot struct {
	thread      thread
	readID      string
	readAt      time.Time
	head, older historyPage
}
type historyPage struct {
	id    string
	at    time.Time
	turns map[string]turn
}

func (h *desktopHistory) enable(home string) {
	h.home = home
	h.pending = make(map[string]historyRequest)
	h.snapshots = make(map[string]*historySnapshot)
	h.enabled.Store(true)
}

func (h *desktopHistory) request(method, id, key string, line []byte) object {
	if !uuid.MatchString(key) || id == "null" {
		return nil
	}
	h.mu.Lock()
	snap := h.snapshots[key]
	switch method {
	case "thread/read", "thread/resume", "thread/turns/list":
		if len(h.pending) >= 128 {
			clear(h.pending)
		}
		if snap == nil {
			if len(h.snapshots) >= 64 {
				clear(h.snapshots)
			}
			snap = &historySnapshot{}
			h.snapshots[key] = snap
		}
		q := historyRequest{method: method, thread: key, snapshot: snap}
		if method != "thread/turns/list" {
			snap.readID = id
			snap.readAt = time.Time{}
		} else {
			// A cursor scan runs concurrently with first paint. Keep its
			// authorization and expiry independent of the opening page.
			var r struct{ Params struct{ Cursor string } }
			if json.Unmarshal(line, &r) != nil {
				break
			}
			q.page = &snap.head
			if r.Params.Cursor != "" {
				q.page = &snap.older
			}
			*q.page = historyPage{id: id}
		}
		h.pending[id] = q
	case "thread/rollback", "thread/revert", "thread/archive", "thread/unarchive", "thread/close", "turn/start", "thread/unsubscribe":
		delete(h.snapshots, key)
	case "thread/items/list":
		start := time.Now()
		trace := &historyTrace{}
		if snap != nil {
			trace.reason = "read_missing_or_expired"
		}
		if snap != nil && time.Since(snap.readAt) < time.Minute {
			trace.reason = "turn_missing_or_expired"
			var r struct{ Params struct{ TurnID string } }
			if json.Unmarshal(line, &r) != nil {
				break
			}
			for _, page := range []historyPage{snap.head, snap.older} {
				if _, ok := page.turns[r.Params.TurnID]; ok && time.Since(page.at) < time.Minute {
					th := snap.thread
					h.mu.Unlock()
					result := tracedDesktopItems(h.home, th, page.turns, line, trace)
					trace.record("desktop", start, result != nil)
					return result
				}
			}
		}
		h.mu.Unlock()
		trace.record("desktop", start, false)
		return nil
	}
	h.mu.Unlock()
	return nil
}

func (h *desktopHistory) invalidate(threadID string) {
	if !h.enabled.Load() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if threadID == "" {
		clear(h.snapshots)
		clear(h.pending)
	} else {
		delete(h.snapshots, threadID)
	}
}

func (h *desktopHistory) reply(line []byte) {
	if !h.enabled.Load() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pending) == 0 {
		return
	}
	var envelope struct {
		ID, Result json.RawMessage
		Method     string
	}
	if json.Unmarshal(line, &envelope) != nil || envelope.Method != "" {
		return
	}
	id := string(envelope.ID)
	q, ok := h.pending[id]
	if !ok {
		return
	}
	delete(h.pending, id)
	snap := q.snapshot
	if h.snapshots[q.thread] != snap {
		return
	}
	if q.method != "thread/turns/list" {
		if snap.readID != id {
			return
		}
		var r struct{ Thread thread }
		if json.Unmarshal(envelope.Result, &r) == nil && r.Thread.ID == q.thread {
			snap.thread = r.Thread
			snap.readAt = time.Now()
		}
	} else {
		if q.page.id != id {
			return
		}
		var r struct{ Data []turn }
		if json.Unmarshal(envelope.Result, &r) != nil || len(r.Data) > 100 {
			return
		}
		turns := make(map[string]turn)
		for _, t := range r.Data {
			turns[t.ID] = t
		}
		q.page.turns = turns
		q.page.at = time.Now()
	}
}

type desktopItemPage struct {
	ThreadID, TurnID, SortDirection string
	Limit                           int
	Cursor                          *string
	DeferImages                     bool
	DeferOutput                     struct{ CommandExecution, McpToolCall bool }
	anchor, first, last             int64
	data                            []object
	more                            bool
}

func desktopItems(home string, th thread, turns map[string]turn, line []byte) object {
	return tracedDesktopItems(home, th, turns, line, &historyTrace{})
}
func tracedDesktopItems(home string, th thread, turns map[string]turn, line []byte, trace *historyTrace) object {
	trace.reason = "request_shape"
	var request struct{ Params json.RawMessage }
	if json.Unmarshal(line, &request) != nil {
		return nil
	}
	var p desktopItemPage
	decoder := json.NewDecoder(bytes.NewReader(request.Params))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil || p.ThreadID != th.ID || p.Limit < 1 || p.Limit > 100 ||
		(p.SortDirection != "asc" && p.SortDirection != "desc") || p.DeferImages {
		return nil
	}
	tr, ok := turns[p.TurnID]
	if !ok {
		return nil
	}
	if p.Cursor != nil {
		trace.reason = "cursor"
		var c struct{ RolloutOrdinal int64 }
		if json.Unmarshal([]byte(*p.Cursor), &c) != nil || c.RolloutOrdinal <= 0 || *p.Cursor != p.cursor(c.RolloutOrdinal, false) {
			return nil
		}
		p.anchor = c.RolloutOrdinal
	}
	// A cold SQLite lookup may outlive the old 250 ms deadline before the
	// first row. Keep one total budget, including a single transient retry.
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), historyTraceKey{}, trace), time.Second)
	defer cancel()
	original := p
	trace.reason = ""
	if len(projectionRows(ctx, home, th, tr, projectionTarget{}, &p)) == 0 || len(p.data) == 0 {
		switch trace.reason {
		case "file_changed", "sqlite", "index_lag", "turn_missing":
			trace.retried = trace.reason
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(35 * time.Millisecond):
			}
			p = original
			trace.reason = ""
			if len(projectionRows(ctx, home, th, tr, projectionTarget{}, &p)) == 0 || len(p.data) == 0 {
				return nil
			}
		default:
			return nil
		}
	}
	result := object{"data": p.data, "backwardsCursor": p.cursor(p.first, true), "nextCursor": nil}
	if p.more {
		result["nextCursor"] = p.cursor(p.last, false)
	}
	return result
}
func (p *desktopItemPage) cursor(pos int64, include bool) string {
	return fmt.Sprintf(`{"requestedThreadId":"%s","rolloutOrdinal":%d,"includeAnchor":%t,"scope":{"kind":"itemsByCreatedAtOrdinal"}}`, p.ThreadID, pos, include)
}
func (p *desktopItemPage) order() string {
	if p.SortDirection == "asc" {
		return fmt.Sprintf("ASC LIMIT %d", p.Limit+1)
	}
	return fmt.Sprintf("DESC LIMIT %d", p.Limit+1)
}
func (p *desktopItemPage) boundary() string {
	if p.anchor == 0 {
		return ""
	}
	op := "<"
	if p.SortDirection == "asc" {
		op = ">"
	}
	return fmt.Sprintf(` AND i.rollout_ordinal%s%d AND EXISTS (SELECT 1 FROM thread_items a
 WHERE a.thread_id=i.thread_id AND a.turn_id=i.turn_id AND a.rollout_ordinal=%d)`, op, p.anchor, p.anchor)
}

type projectedJSON = map[string]json.RawMessage

func fillNulls(item projectedJSON, names ...string) {
	for _, name := range names {
		if _, ok := item[name]; !ok {
			item[name] = json.RawMessage("null")
		}
	}
}

// Only plain text without metadata can be fetched separately by item ID.
// Even one annotated block or attachment must keep the entire result inline.
func deferMCPText(result projectedJSON) bool {
	if len(result) != 3 || string(result["structuredContent"]) != "null" || string(result["_meta"]) != "null" {
		return false
	}
	var blocks []projectedJSON
	if json.Unmarshal(result["content"], &blocks) != nil {
		return false
	}
	nonempty := false
	for _, block := range blocks {
		var text *string
		if len(block) != 2 || string(block["type"]) != `"text"` || json.Unmarshal(block["text"], &text) != nil || text == nil {
			return false
		}
		nonempty = nonempty || *text != ""
	}
	return nonempty
}

func projectMCP(item projectedJSON, row object, deferOutput bool) bool {
	fillNulls(item, "environmentId", "appContext", "mcpAppUi", "pluginId", "readOnlyHint", "result", "error", "durationMs")
	if string(item["mcpAppResourceUri"]) == "null" {
		delete(item, "mcpAppResourceUri")
	}
	if string(item["result"]) == "null" {
		return true
	}
	var result projectedJSON
	if json.Unmarshal(item["result"], &result) != nil || result["content"] == nil {
		return false
	}
	fillNulls(result, "structuredContent", "_meta")
	if deferOutput && string(item["error"]) == "null" && item["mcpAppResourceUri"] == nil &&
		string(item["mcpAppUi"]) == "null" && deferMCPText(result) {
		result["content"] = json.RawMessage("[]")
		row["outputDeferred"] = true
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return false
	}
	item["result"] = raw
	return true
}

// Preserve the full native item (including fields the phone never displays).
func (p *desktopItemPage) appendItem(e entry, raw, ordinal string) bool {
	if len(p.data) == p.Limit {
		p.more = true
		return true
	}
	pos, err := strconv.ParseInt(ordinal, 10, 64)
	if err != nil || pos <= 0 {
		return false
	}
	if len(p.data) == 0 {
		p.first = pos
	}
	p.last = pos
	var item map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &item) != nil {
		return false
	}
	item["startedAtMs"] = json.RawMessage(strconv.FormatInt(e.StartedAtMs, 10))
	item["completedAtMs"] = json.RawMessage(strconv.FormatInt(e.CompletedAtMs, 10))
	row := object{"turnId": e.TurnID, "item": item, "startedAtMs": e.StartedAtMs, "completedAtMs": e.CompletedAtMs}
	switch e.Item.Type {
	case "commandExecution":
		output := item["aggregatedOutput"]
		if p.DeferOutput.CommandExecution && e.Item.Status == "completed" && len(output) > 0 && string(output) != "null" {
			if string(output) == `""` {
				return false
			}
			item["aggregatedOutput"] = json.RawMessage("null")
			row["outputDeferred"] = true
		}
	case "mcpToolCall":
		if !projectMCP(item, row, p.DeferOutput.McpToolCall && e.Item.Status == "completed") {
			return false
		}
	case "dynamicToolCall":
		fillNulls(item, "namespace", "contentItems", "success", "durationMs")
	case "functionCallOutput":
		fillNulls(item, "namespace")
	case "imageGeneration":
		fillNulls(item, "revisedPrompt", "transparentBackground", "failure", "generationId")
		// Transitional rollouts can contain a file ID and an empty legacy result.
		if file := item["fileId"]; len(file) > 0 && file[0] == '"' {
			delete(item, "result")
		} else if result := item["result"]; len(result) > 0 && result[0] == '"' {
			delete(item, "fileId")
		} else {
			return false
		}
		if string(item["savedPath"]) == "null" {
			delete(item, "savedPath")
		}
		if string(item["imageMetadata"]) == "{}" {
			delete(item, "imageMetadata")
		}
		if string(item["inputImages"]) == "[]" {
			delete(item, "inputImages")
		}
	default:
		if !supportedHistoryItem(e.Item.Type) {
			return false
		}
	}
	p.data = append(p.data, row)
	return true
}

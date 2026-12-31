package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only the native initialization response supplies the local projection root.
func localProjectionHome(line []byte) string {
	var init struct {
		Result struct{ CodexHome string }
	}
	if json.Unmarshal(line, &init) != nil {
		return ""
	}
	// The CLI version does not establish the format of a particular leaf.
	// Resolve only a local home here. Each read verifies its own projection.
	if !localDrive(strings.TrimPrefix(init.Result.CodexHome, `\\?\`)) {
		return ""
	}
	return init.Result.CodexHome
}

type historyBase struct {
	ID     string `json:"thread_id"`
	Floor  int64  `json:"end_ordinal_exclusive"`
	Offset int64  `json:"end_byte_offset"`
}

type rolloutHeader struct {
	Type    string
	Payload struct {
		ID   string
		Mode string      `json:"history_mode"`
		Fork string      `json:"forked_from_id"`
		Base historyBase `json:"history_base"`
	}
}

func projectedItems(ctx context.Context, home string, t thread, tr turn) []entry {
	return projectionRows(ctx, home, t, tr, projectionTarget{}, nil)
}

// Select only the opening row, including for a turn earlier in this leaf.
// The caller still checks the live head and the desktop validates the target.
func projectedOpening(ctx context.Context, home string, t thread, id string) []entry {
	return projectionRows(ctx, home, t, turn{ID: id}, projectionTarget{opening: true}, nil)
}

// A subagent lifecycle event is a standalone item, not a tool call. Keep
// its original payload and defer unfamiliar lifecycle formats to Desktop.
func validSubAgentActivity(raw string) bool {
	var a struct{ Kind, AgentThreadID, AgentPath *string }
	if json.Unmarshal([]byte(raw), &a) != nil || a.Kind == nil || a.AgentThreadID == nil || a.AgentPath == nil {
		return false
	}
	switch *a.Kind {
	case "started", "interacted", "interrupted", "completed":
		return true
	}
	return false
}

// Both clients read the same history. The phone renders only its usual
// display fields, just as it does for native thread/items/list responses.
func supportedHistoryItem(kind string) bool {
	switch kind {
	case "userMessage", "agentMessage", "reasoning", "contextCompaction", "fileChange", "collabAgentToolCall", "subAgentActivity", "webSearch",
		"hookPrompt", "plan", "imageView", "sleep", "enteredReviewMode", "exitedReviewMode",
		"commandExecution", "mcpToolCall", "dynamicToolCall", "functionCallOutput", "imageGeneration":
		return true
	}
	return false
}

func historyLeaf(home string, t thread) (string, string) {
	if !uuid.MatchString(t.ID) {
		return "", ""
	}
	home = strings.TrimPrefix(home, `\\?\`)
	path := strings.TrimPrefix(t.Path, `\\?\`)
	if !localDrive(home) || !underDir(filepath.Join(home, "sessions"), path) || !strings.HasSuffix(path, ".jsonl") {
		return "", ""
	}
	stem := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	// A fresh desktop fork stores its own items under the thread ID.
	// Later revisions use a separate leaf.
	leaf := t.ID
	if !strings.HasSuffix(stem, "-"+t.ID) {
		if len(stem) < 37 || !strings.HasSuffix(stem[:len(stem)-36], t.ID+"_") {
			return "", ""
		}
		leaf = stem[len(stem)-36:]
		if !uuid.MatchString(leaf) {
			return "", ""
		}
	}
	return path, leaf
}

// A zero target reads a turn or desktop page. Single-message reads use
// persisted completed turns and never infer membership from the visible tail.
type projectionTarget struct {
	opening bool
	itemID  string
}

func projectionRows(ctx context.Context, home string, t thread, tr turn, target projectionTarget, page *desktopItemPage) []entry {
	if home == "" || t.HistoryMode != "paginated" ||
		!uuid.MatchString(t.ID) || !uuid.MatchString(tr.ID) {
		return historyMiss(ctx, "metadata")
	}
	// Only the mobile reader can join an open root turn to broker events.
	whole := !target.opening && target.itemID == ""
	active := whole && page == nil && tr.Status == "inProgress" && tr.CompletedAt == 0 && t.Status.Type == "active"
	finished := (tr.Status == "completed" || tr.Status == "interrupted") && tr.CompletedAt > 0
	if whole && (tr.RootTurnID != tr.ID || (!active && !finished)) {
		return historyMiss(ctx, "turn_state_or_split")
	}
	home = strings.TrimPrefix(home, `\\?\`)
	path, leaf := historyLeaf(home, t)
	if leaf == "" {
		return historyMiss(ctx, "leaf_path")
	}
	return readSegment(ctx, home, path, t.ID, leaf, tr, target, active, page, historyBase{}, 0)
}

// Follow only a verified header reference. UUIDv7 dates narrow lookup to one
// session directory. Unknown naming, duplicate matches and moved files fall back.
func basePath(home string, meta rolloutHeader) (string, string) {
	b := meta.Payload.Base
	if !uuid.MatchString(b.ID) || b.ID[14] != '7' || b.Offset <= 0 {
		return "", ""
	}
	ms, err := strconv.ParseInt(b.ID[:8]+b.ID[9:13], 16, 64)
	if err != nil {
		return "", ""
	}
	dir := filepath.Join(home, "sessions", time.UnixMilli(ms).Format("2006/01/02"))
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	var path, owner string
	for _, f := range files {
		name := f.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, b.ID+".jsonl") {
			continue
		}
		if path != "" {
			return "", ""
		}
		prefix := strings.TrimSuffix(name, b.ID+".jsonl")
		owner = b.ID
		if strings.HasSuffix(prefix, "_") && len(prefix) >= 38 {
			owner = prefix[len(prefix)-37 : len(prefix)-1]
			prefix = prefix[:len(prefix)-37]
		}
		if !strings.HasSuffix(prefix, "-") || !uuid.MatchString(owner) || (owner != meta.Payload.ID && owner != meta.Payload.Fork) {
			return "", ""
		}
		path = filepath.Join(dir, name)
	}
	return path, owner
}

func readSegment(ctx context.Context, home, path, owner, leaf string, tr turn, target projectionTarget, active bool, page *desktopItemPage, limit historyBase, depth int) []entry {
	if ctx.Err() != nil {
		return historyMiss(ctx, "deadline")
	}
	file, before, err := openLocal(path)
	if err != nil {
		return historyMiss(ctx, "file_open")
	}
	defer file.Close()
	raw, err := bufio.NewReader(io.LimitReader(file, 1<<20)).ReadBytes('\n')
	var meta rolloutHeader
	if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Type != "session_meta" ||
		meta.Payload.ID != owner || meta.Payload.Mode != "paginated" || meta.Payload.Base.Floor <= 0 {
		return historyMiss(ctx, "header")
	}
	if depth > 0 {
		// The child points to an exclusive ordinal and a complete JSONL prefix.
		var end [1]byte
		if limit.Floor <= meta.Payload.Base.Floor || limit.Offset > before.Size() {
			return historyMiss(ctx, "base_offset")
		}
		if _, err := file.ReadAt(end[:], limit.Offset-1); err != nil || end[0] != '\n' {
			return historyMiss(ctx, "base_boundary")
		}
	}
	// Only validated UUIDs, hex bytes, fixed enum literals and integers enter the queries.
	predicate := "t.status IN ('completed','interrupted') AND t.completed_at>0 AND t.first_user_item_id=i.item_id AND NOT EXISTS (SELECT 1 FROM thread_items prev WHERE prev.thread_id=i.thread_id AND prev.turn_id=i.turn_id AND prev.rollout_ordinal<=i.rollout_ordinal AND prev.item_id<>i.item_id)"
	order := "ASC LIMIT 1"
	if target.itemID != "" {
		// Encode arbitrary item IDs as bytes, never interpolate phone text.
		predicate = fmt.Sprintf("t.status IN ('completed','interrupted') AND t.completed_at>0 AND i.item_id=CAST(X'%x' AS TEXT) AND i.updated_at_ordinal<=t.rollout_end_ordinal AND i.rollout_ordinal<=t.rollout_end_ordinal", target.itemID)
		order = "ASC LIMIT 2"
	} else if !target.opening {
		predicate = fmt.Sprintf("t.status='%s' AND t.completed_at=%d", tr.Status, tr.CompletedAt)
		order = "DESC"
	}
	if active {
		predicate = `t.status='inProgress' AND t.completed_at IS NULL
 AND t.rollout_end_ordinal IS NULL AND t.rollout_end_byte_offset IS NULL
 AND (t.first_user_item_id IS NULL OR t.first_user_item_id=(SELECT first.item_id FROM thread_items first WHERE first.thread_id=t.thread_id AND first.turn_id=t.turn_id ORDER BY first.rollout_ordinal LIMIT 1))
 AND NOT EXISTS (SELECT 1 FROM thread_turns newer WHERE newer.thread_id=t.thread_id AND newer.rollout_ordinal>t.rollout_ordinal)`
	} else {
		predicate += fmt.Sprintf(" AND t.rollout_end_ordinal BETWEEN t.rollout_ordinal AND p.next_rollout_ordinal-1 AND t.rollout_end_byte_offset BETWEEN 1 AND %d", before.Size())
	}
	if depth > 0 {
		predicate += fmt.Sprintf(` AND p.next_rollout_ordinal>=%[1]d AND t.rollout_end_ordinal<%[1]d AND t.rollout_end_byte_offset<=%[2]d
 AND NOT EXISTS (SELECT 1 FROM thread_items j WHERE j.thread_id=t.thread_id AND j.turn_id=t.turn_id
 AND (j.rollout_ordinal>=%[1]d OR j.updated_at_ordinal>=%[1]d))`, limit.Floor, limit.Offset)
	}
	boundary := ""
	if page != nil {
		boundary = page.boundary()
		order = page.order()
	}
	// Preparing the indexed query checks required tables, columns and index.
	// Check migration completion in the same snapshot, allowing additive upgrades.
	guard := fmt.Sprintf(` AND EXISTS (SELECT 1 FROM _sqlx_migrations)
 AND NOT EXISTS (SELECT 1 FROM _sqlx_migrations WHERE success IS NOT 1)
 AND EXISTS (SELECT 1 FROM thread_turns t JOIN thread_history_projection_state p USING(thread_id)
 WHERE t.thread_id='%[1]s' AND t.turn_id='%[2]s' AND t.root_turn_id=t.turn_id
 AND %[3]s AND t.rollout_ordinal>%[4]d
 AND (t.first_user_item_id IS NULL OR EXISTS (SELECT 1 FROM thread_items u WHERE u.thread_id=t.thread_id AND u.turn_id=t.turn_id AND u.item_id=t.first_user_item_id))
 AND (t.final_agent_item_id IS NULL OR EXISTS (SELECT 1 FROM thread_items a WHERE a.thread_id=t.thread_id AND a.turn_id=t.turn_id AND a.item_id=t.final_agent_item_id))
 AND p.next_rollout_byte_offset=%[5]d AND p.items_revision_byte_offset=%[5]d
 AND NOT EXISTS (SELECT 1 FROM thread_items j WHERE j.thread_id=t.thread_id AND j.turn_id=t.turn_id
 AND (typeof(j.rollout_ordinal)<>'integer' OR typeof(j.updated_at_ordinal)<>'integer'
 OR j.rollout_ordinal<t.rollout_ordinal OR j.rollout_ordinal>=p.next_rollout_ordinal OR j.updated_at_ordinal>=p.next_rollout_ordinal)))
 AND NOT EXISTS (SELECT 1 FROM thread_history_projection_state s WHERE s.thread_id<>'%[1]s'
 AND (EXISTS (SELECT 1 FROM thread_turns a WHERE a.thread_id=s.thread_id AND a.turn_id='%[2]s')
 OR EXISTS (SELECT 1 FROM thread_items b WHERE b.thread_id=s.thread_id AND b.turn_id='%[2]s')))`, leaf, tr.ID, predicate, meta.Payload.Base.Floor, before.Size())
	sql := fmt.Sprintf(`SELECT i.item_json,i.started_at_ms,i.completed_at_ms,i.item_id,i.rollout_ordinal,
 (SELECT first_user_item_id IS NULL FROM thread_turns x WHERE x.thread_id=i.thread_id AND x.turn_id=i.turn_id)
 FROM thread_items i INDEXED BY idx_thread_items_by_turn_page
 WHERE i.thread_id='%[1]s' AND i.turn_id='%[2]s'
 %[3]s %[4]s ORDER BY i.rollout_ordinal %[5]s`, leaf, tr.ID, guard, boundary, order)
	var rows []entry
	size := 0
	seen := map[string]bool{}
	var previousOrdinal string
	failure := "sqlite"
	var missingOpener bool
	ok := readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool {
		if len(cols) != 6 || ctx.Err() != nil {
			failure = "row_or_deadline"
			return false
		}
		missingOpener = cols[5] == "1"
		size += len(cols[0])
		if size > 32<<20 {
			failure = "size"
			return false
		}
		e := entry{TurnID: tr.ID}
		var err error
		if e.StartedAtMs, err = strconv.ParseInt(cols[1], 10, 64); err != nil {
			failure = "start_timestamp"
			return false
		}
		if e.CompletedAtMs, err = strconv.ParseInt(cols[2], 10, 64); err != nil {
			failure = "end_timestamp"
			return false
		}
		if json.Unmarshal([]byte(cols[0]), &e.Item) != nil || e.Item.ID == "" || e.Item.ID != cols[3] {
			failure = "item_decode"
			return false
		}
		// A cursor contains only the ordinal, so tied rows cannot be paged safely.
		if seen[e.Item.ID] || previousOrdinal == cols[4] {
			failure = "duplicate_ordinal"
			return false
		}
		previousOrdinal = cols[4]
		seen[e.Item.ID] = true
		if e.Item.Type == "subAgentActivity" && !validSubAgentActivity(cols[0]) {
			failure = "subagent_schema"
			return false
		}
		if !supportedHistoryItem(e.Item.Type) {
			failure = "unknown_item"
			return false
		}
		if page != nil && !page.appendItem(e, cols[0], cols[4]) {
			failure = "desktop_mapping"
			return false
		}
		rows = append(rows, e)
		return true
	})
	// Exact lookups may follow verified revisions of this same thread.
	// Only desktop pages can cross a fork. Never join split turns.
	if ok && len(rows) == 0 && (page != nil || target.itemID != "") && depth < 8 && ctx.Err() == nil {
		b := meta.Payload.Base
		if next, parent := basePath(home, meta); next != "" && (page != nil || parent == owner) && canFollowBase(home, leaf, tr.ID, b.Floor, limit.Floor, before.Size()) {
			rows = readSegment(ctx, home, next, parent, b.ID, tr, target, false, page, b, depth+1)
		}
	}
	if ctx.Err() != nil {
		return historyMiss(ctx, "deadline")
	}
	if !ok {
		return historyMiss(ctx, failure)
	}
	// nil means unavailable. A non-nil empty slice is a verified active
	// prefix, never a completed page or an assumption from a missing row.
	if active && len(rows) == 0 && verifiedEmptyTurn(home, file, before.Size(), leaf, tr.ID, guard) {
		rows = []entry{}
	}
	if rows == nil {
		if trc, ok := ctx.Value(historyTraceKey{}).(*historyTrace); ok && trc.reason != "" {
			return nil
		}
		if depth > 0 {
			return historyMiss(ctx, "base_unavailable")
		}
		reason := "index_or_turn_mismatch"
		if trc, ok := ctx.Value(historyTraceKey{}).(*historyTrace); ok && trc != nil {
			q := fmt.Sprintf(`SELECT CASE WHEN p.next_rollout_byte_offset<>%[1]d OR p.items_revision_byte_offset<>%[1]d THEN 'index_lag'
 WHEN t.turn_id IS NULL THEN 'turn_missing'
 WHEN t.root_turn_id<>t.turn_id THEN 'split_turn'
 WHEN %[5]t AND coalesce(t.completed_at,0)<>%[2]d THEN 'turn_changed'
 ELSE 'index_or_turn_mismatch' END FROM thread_history_projection_state p
 LEFT JOIN thread_turns t ON t.thread_id=p.thread_id AND t.turn_id='%[3]s' WHERE p.thread_id='%[4]s'`, before.Size(), tr.CompletedAt, tr.ID, leaf, target.itemID == "")
			readProjection(filepath.Join(home, "thread_history_1.sqlite"), q, func(cols []string) bool { reason = cols[0]; return true })
		}
		return historyMiss(ctx, reason)
	}
	if active && len(rows) > 0 {
		first := rows[len(rows)-1].Item
		if missingOpener || (first.Type != "userMessage" && automationID(first) == "") {
			if resumed, _ := resumedTask(home, path, leaf, tr.ID); !resumed {
				return historyMiss(ctx, "unverified_opener")
			}
		}
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return historyMiss(ctx, "file_changed")
	}
	if active && len(rows) == 0 {
		if trc, ok := ctx.Value(historyTraceKey{}).(*historyTrace); ok {
			trc.emptyHead = &emptyHeadWatch{path, before}
		}
	}
	return rows
}

// A missing page can also mean a stale index, an invalid cursor or a
// split turn. Continue only across fully indexed, unrelated segments.
func canFollowBase(home, leaf, turnID string, floor, ceiling, size int64) bool {
	sql := fmt.Sprintf(`SELECT 1 FROM thread_history_projection_state
 WHERE thread_id='%[1]s' AND next_rollout_byte_offset=%[2]d AND items_revision_byte_offset=%[2]d
 AND next_rollout_ordinal>%[3]d AND next_rollout_ordinal>=%[4]d
 AND NOT EXISTS (SELECT 1 FROM thread_turns WHERE thread_id='%[1]s' AND turn_id='%[5]s')
 AND NOT EXISTS (SELECT 1 FROM thread_items WHERE thread_id='%[1]s' AND turn_id='%[5]s')`, leaf, size, floor, ceiling, turnID)
	found := false
	ok := readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func([]string) bool { found = true; return true })
	return ok && found
}

// Windows ships SQLite. Keep the callback registered once, and pass only a
// numeric handle across the ABI. SQLite owns the strings until callback exit.
var (
	winSQL        = windows.NewLazySystemDLL("winsqlite3.dll")
	sqlOpen       = winSQL.NewProc("sqlite3_open_v2")
	sqlExec       = winSQL.NewProc("sqlite3_exec")
	sqlClose      = winSQL.NewProc("sqlite3_close")
	querySeq      atomic.Uintptr
	queries       sync.Map
	queryCallback = windows.NewCallbackCDecl(func(id, n uintptr, values **byte, names **byte) uintptr {
		fn, ok := queries.Load(id)
		if !ok || n > 8 {
			return 1
		}
		cols := make([]string, int(n))
		for i, p := range unsafe.Slice(values, n) {
			if p != nil {
				cols[i] = windows.BytePtrToString(p)
			}
		}
		if !fn.(func([]string) bool)(cols) {
			return 1
		}
		return 0
	})
)

func readProjection(path, sql string, visit func([]string) bool) bool {
	if sqlOpen.Find() != nil || sqlExec.Find() != nil || sqlClose.Find() != nil {
		return false
	}
	name, err := windows.BytePtrFromString(path)
	if err != nil {
		return false
	}
	query, err := windows.BytePtrFromString(sql)
	if err != nil {
		return false
	}
	var db uintptr
	rc, _, _ := sqlOpen.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db)), 1, 0) // SQLITE_OPEN_READONLY
	if db != 0 {
		defer sqlClose.Call(db)
	}
	if rc != 0 || db == 0 {
		return false
	}
	id := querySeq.Add(1)
	queries.Store(id, visit)
	defer queries.Delete(id)
	rc, _, _ = sqlExec.Call(db, uintptr(unsafe.Pointer(query)), queryCallback, id, 0)
	return rc == 0
}

// Run the same membership, completeness and uniqueness checks in the
// snapshot that proves absence. Inspect only the indexed suffix, then
// readSegment checks file identity, size and modification time again.
func verifiedEmptyTurn(home string, file *os.File, size int64, leaf, id, guard string) bool {
	sql := fmt.Sprintf(`SELECT h.rollout_byte_offset,h.rollout_ordinal,s.next_rollout_ordinal
 FROM thread_turns h JOIN thread_history_projection_state s USING(thread_id)
 WHERE h.thread_id='%s' AND h.turn_id='%s' AND h.first_user_item_id IS NULL AND h.final_agent_item_id IS NULL
 AND NOT EXISTS (SELECT 1 FROM thread_items i WHERE i.thread_id=h.thread_id AND i.turn_id=h.turn_id)
 AND NOT EXISTS (SELECT 1 FROM thread_items i WHERE i.thread_id=h.thread_id AND i.rollout_ordinal>=h.rollout_ordinal)
 %s`, leaf, id, guard)
	var row []string
	if !readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool {
		if row != nil {
			return false
		}
		row = cols
		return true
	}) || len(row) != 3 {
		return false
	}
	offset, e1 := strconv.ParseInt(row[0], 10, 64)
	ordinal, e2 := strconv.ParseInt(row[1], 10, 64)
	next, e3 := strconv.ParseInt(row[2], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || offset <= 0 || offset >= size || size-offset > 1<<20 || ordinal <= 0 || next <= ordinal || next-ordinal > 4 {
		return false
	}
	var end [1]byte
	if _, err := file.ReadAt(end[:], offset-1); err != nil || end[0] != '\n' {
		return false
	}
	r := bufio.NewReader(io.NewSectionReader(file, offset, size-offset))
	stage := 0
	for n := ordinal; n < next; n++ {
		line, err := r.ReadBytes('\n')
		var event struct {
			Ordinal int64
			Type    string
			Payload struct {
				Type, Role  string
				ID          string `json:"turn_id"`
				Root        string `json:"root_turn_id"`
				Attribution struct {
					ID      string          `json:"turn_id"`
					Root    string          `json:"root_turn_id"`
					Trigger json.RawMessage `json:"turn_trigger"`
				} `json:"turn_attribution"`
				Full  *bool
				State *struct{}
			}
		}
		if err != nil || json.Unmarshal(line, &event) != nil || event.Ordinal != n {
			return false
		}
		p := event.Payload
		switch {
		case stage == 0 && event.Type == "event_msg" && p.Type == "task_started" && p.ID == id && p.Root == id &&
			p.Attribution.ID == id && p.Attribution.Root == id && string(p.Attribution.Trigger) == "null":
			stage = 1
		case stage == 1 && event.Type == "response_item" && p.Type == "message" && p.Role == "developer":
			stage = 2
		case stage == 2 && event.Type == "world_state" && p.Full != nil && p.State != nil:
			stage = 3
		case (stage == 1 || stage == 3) && event.Type == "turn_context" && p.ID == id:
			stage = 4
		default:
			return false
		}
	}
	_, err := r.Peek(1)
	return err == io.EOF
}

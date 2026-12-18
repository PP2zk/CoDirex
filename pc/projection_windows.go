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
	"unsafe"

	"golang.org/x/sys/windows"
)

// Read only the projection corresponding to the file named by thread/read.
// No discovery by phone-supplied path, no ancestor file reads, no migrations.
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

type rolloutHeader struct {
	Type    string
	Payload struct {
		ID   string
		Mode string `json:"history_mode"`
		Base struct {
			Floor int64 `json:"end_ordinal_exclusive"`
		} `json:"history_base"`
	}
}

func projectedItems(ctx context.Context, home string, t thread, tr turn) []entry {
	return projectionRows(ctx, home, t, tr, false, nil)
}

// Select only the opening row, including for a turn earlier in this leaf.
// The caller still checks the live head and the desktop validates the target.
func projectedOpening(ctx context.Context, home string, t thread, id string) []entry {
	return projectionRows(ctx, home, t, turn{ID: id}, true, nil)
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

func projectionRows(ctx context.Context, home string, t thread, tr turn, opening bool, page *desktopItemPage) []entry {
	if home == "" || t.HistoryMode != "paginated" ||
		!uuid.MatchString(t.ID) || !uuid.MatchString(tr.ID) {
		return nil
	}
	if !opening && (tr.RootTurnID != tr.ID ||
		(tr.Status != "completed" && tr.Status != "interrupted") || tr.CompletedAt <= 0) {
		return nil
	}
	home = strings.TrimPrefix(home, `\\?\`)
	path := strings.TrimPrefix(t.Path, `\\?\`)
	if !localDrive(home) || !underDir(filepath.Join(home, "sessions"), path) || !strings.HasSuffix(path, ".jsonl") {
		return nil
	}
	stem := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if len(stem) < 37 || !strings.HasSuffix(stem[:len(stem)-36], t.ID+"_") {
		return nil
	}
	leaf := stem[len(stem)-36:]
	if !uuid.MatchString(leaf) {
		return nil
	}
	file, before, err := openLocal(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	raw, err := bufio.NewReader(io.LimitReader(file, 1<<20)).ReadBytes('\n')
	var meta rolloutHeader
	if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Type != "session_meta" ||
		meta.Payload.ID != t.ID || meta.Payload.Mode != "paginated" || meta.Payload.Base.Floor <= 0 {
		return nil
	}
	// Only UUIDs, fixed enum literals and integers enter this single SELECT.
	predicate := "t.status IN ('completed','interrupted') AND t.completed_at>0 AND t.first_user_item_id=i.item_id AND NOT EXISTS (SELECT 1 FROM thread_items prev WHERE prev.thread_id=i.thread_id AND prev.turn_id=i.turn_id AND prev.rollout_ordinal<=i.rollout_ordinal AND prev.item_id<>i.item_id)"
	order := "ASC LIMIT 1"
	if !opening {
		predicate = fmt.Sprintf("t.status='%s' AND t.completed_at=%d", tr.Status, tr.CompletedAt)
		order = "DESC"
	}
	boundary := ""
	if page != nil {
		boundary = page.boundary()
		order = page.order()
	}
	// Preparing the indexed query checks required tables, columns and index.
	// Check migration completion in the same snapshot, allowing additive upgrades.
	sql := fmt.Sprintf(`SELECT i.item_json,i.started_at_ms,i.completed_at_ms,i.item_id,i.rollout_ordinal
 FROM thread_items i INDEXED BY idx_thread_items_by_turn_page
 WHERE i.thread_id='%[1]s' AND i.turn_id='%[2]s'
 AND EXISTS (SELECT 1 FROM _sqlx_migrations)
 AND NOT EXISTS (SELECT 1 FROM _sqlx_migrations WHERE success IS NOT 1)
 AND EXISTS (SELECT 1 FROM thread_turns t JOIN thread_history_projection_state p USING(thread_id)
 WHERE t.thread_id='%[1]s' AND t.turn_id='%[2]s' AND t.root_turn_id=t.turn_id
 AND %[3]s AND t.rollout_ordinal>%[5]d
 AND t.rollout_end_ordinal BETWEEN t.rollout_ordinal AND p.next_rollout_ordinal-1
 AND t.rollout_end_byte_offset BETWEEN 1 AND %[6]d
 AND (t.first_user_item_id IS NULL OR EXISTS (SELECT 1 FROM thread_items u WHERE u.thread_id=t.thread_id AND u.turn_id=t.turn_id AND u.item_id=t.first_user_item_id))
 AND (t.final_agent_item_id IS NULL OR EXISTS (SELECT 1 FROM thread_items a WHERE a.thread_id=t.thread_id AND a.turn_id=t.turn_id AND a.item_id=t.final_agent_item_id))
 AND p.next_rollout_byte_offset=%[6]d AND p.items_revision_byte_offset=%[6]d
 AND NOT EXISTS (SELECT 1 FROM thread_items j WHERE j.thread_id=t.thread_id AND j.turn_id=t.turn_id
 AND (typeof(j.rollout_ordinal)<>'integer' OR typeof(j.updated_at_ordinal)<>'integer'
 OR j.rollout_ordinal<t.rollout_ordinal OR j.rollout_ordinal>=p.next_rollout_ordinal OR j.updated_at_ordinal>=p.next_rollout_ordinal)))
 AND NOT EXISTS (SELECT 1 FROM thread_history_projection_state s WHERE s.thread_id<>'%[1]s'
 AND (EXISTS (SELECT 1 FROM thread_turns a WHERE a.thread_id=s.thread_id AND a.turn_id='%[2]s')
 OR EXISTS (SELECT 1 FROM thread_items b WHERE b.thread_id=s.thread_id AND b.turn_id='%[2]s')))
 %[7]s ORDER BY i.rollout_ordinal %[4]s`, leaf, tr.ID, predicate, order, meta.Payload.Base.Floor, before.Size(), boundary)
	var rows []entry
	size := 0
	seen := map[string]bool{}
	var previousOrdinal string
	ok := readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool {
		if len(cols) != 5 || ctx.Err() != nil {
			return false
		}
		size += len(cols[0])
		if size > 32<<20 {
			return false
		}
		e := entry{TurnID: tr.ID}
		var err error
		if e.StartedAtMs, err = strconv.ParseInt(cols[1], 10, 64); err != nil {
			return false
		}
		if e.CompletedAtMs, err = strconv.ParseInt(cols[2], 10, 64); err != nil {
			return false
		}
		if json.Unmarshal([]byte(cols[0]), &e.Item) != nil || e.Item.ID == "" || e.Item.ID != cols[3] {
			return false
		}
		// A cursor contains only the ordinal, so tied rows cannot be paged safely.
		if seen[e.Item.ID] || previousOrdinal == cols[4] {
			return false
		}
		previousOrdinal = cols[4]
		seen[e.Item.ID] = true
		if e.Item.Type == "subAgentActivity" && !validSubAgentActivity(cols[0]) {
			return false
		}
		if page != nil {
			// Desktop preserves the entire item. Mobile has a narrower decoder.
			if !page.appendItem(e, cols[0], cols[4]) {
				return false
			}
		} else {
			switch e.Item.Type {
			case "userMessage", "agentMessage", "reasoning", "commandExecution", "contextCompaction", "fileChange", "collabAgentToolCall", "subAgentActivity", "webSearch", "imageView", "functionCallOutput":
			default:
				return false
			}
		}
		rows = append(rows, e)
		return true
	})
	after, err := os.Stat(path)
	if !ok || len(rows) == 0 || err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil
	}
	return rows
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

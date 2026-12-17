package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Opt-in read-only check against an explicitly selected historical leaf.
func TestEditLeaf(t *testing.T) {
	path := os.Getenv("CODIREX_TEST_EDIT_LEAF")
	if path == "" {
		t.Skip("No edit leaf provided")
	}
	var th thread
	var tr turn
	if json.Unmarshal([]byte(os.Getenv("CODIREX_TEST_EDIT_THREAD")), &th) != nil || json.Unmarshal([]byte(os.Getenv("CODIREX_TEST_EDIT_TURN")), &tr) != nil {
		t.Fatal("Invalid test metadata")
	}
	th.Path = path
	start := time.Now()
	rows := projectedOpening(context.Background(), os.Getenv("CODIREX_TEST_EDIT_HOME"), th, tr.ID)
	if len(rows) == 0 || !rows[len(rows)-1].editable() {
		t.Fatal("No verified editable opening")
	}
	t.Log("Verified opening in", time.Since(start))
}

func testProjectionHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "Codex home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	init, _ := json.Marshal(object{"result": object{"codexHome": home, "userAgent": "Codex Desktop/0.178.0-alpha.5 (Windows 10.0.19045; x86_64) dumb (direct_test; 0.1)"}})
	got := localProjectionHome(init)
	if got != home {
		t.Fatalf("resolved home %q, want %q", got, home)
	}
	return got
}

func TestProjectionVersion(t *testing.T) {
	for agent, want := range map[string]string{
		"desktop/0.178.0-alpha.5 (Windows)":             "home",
		"Codex Desktop/0.178.0-alpha.50 (Windows)":      "",
		"desktop/unknown Codex Desktop/0.178.0-alpha.5": "",
		"/0.178.0-alpha.5":                              "",
		"Codex Desktop":                                 "",
	} {
		line, _ := json.Marshal(object{"result": object{"codexHome": "home", "userAgent": agent}})
		if got := localProjectionHome(line); got != want {
			t.Errorf("%q resolved %q", agent, got)
		}
	}
}

func TestProjectionBoundaries(t *testing.T) {
	const leaf = "22222222-2222-4222-8222-222222222222"
	const id = "33333333-3333-4333-8333-333333333333"
	home := testProjectionHome(t)
	path := filepath.Join(home, "sessions", "rollout-"+fixtureThread+"_"+leaf+".jsonl")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"type":"session_meta","payload":{"id":"` + fixtureThread + `","history_mode":"paginated","history_base":{"end_ordinal_exclusive":20}}}` + "\n")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	th := thread{ID: fixtureThread, Path: path, CLIVersion: "0.178.0-alpha.5", HistoryMode: "paginated"}
	tr := turn{ID: id, RootTurnID: id, Status: "completed", CompletedAt: 100}
	get := func() []entry { return projectedItems(context.Background(), home, th, tr) }
	dbpath := filepath.Join(home, "thread_history_1.sqlite")
	if get() != nil {
		t.Fatal("missing database")
	}
	if _, err := os.Stat(dbpath); !os.IsNotExist(err) {
		t.Fatal("unexpected database creation")
	}
	// Only the isolated test fixture is opened with write/create flags.
	name, _ := windows.BytePtrFromString(dbpath)
	var db uintptr
	if rc, _, _ := sqlOpen.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db)), 6, 0); rc != 0 {
		t.Fatal(rc)
	}
	defer sqlClose.Call(db)
	exec := func(sql string) {
		q, _ := windows.BytePtrFromString(sql)
		if rc, _, _ := sqlExec.Call(db, uintptr(unsafe.Pointer(q)), 0, 0, 0); rc != 0 {
			t.Fatal(sql, rc)
		}
	}
	exec(fmt.Sprintf(`CREATE TABLE _sqlx_migrations(version);INSERT INTO _sqlx_migrations VALUES(11);
 CREATE TABLE thread_history_projection_state(thread_id,next_rollout_byte_offset,items_revision_byte_offset,next_rollout_ordinal);
 CREATE TABLE thread_turns(thread_id,turn_id,root_turn_id,status,completed_at,rollout_ordinal,rollout_end_ordinal,rollout_end_byte_offset,first_user_item_id,final_agent_item_id);
 CREATE TABLE thread_items(thread_id,turn_id,item_json,item_id,started_at_ms,completed_at_ms,rollout_ordinal,updated_at_ordinal);
 CREATE INDEX idx_thread_items_by_turn_page ON thread_items(thread_id,turn_id,rollout_ordinal);
 INSERT INTO thread_history_projection_state VALUES('%[1]s',%[3]d,%[3]d,30);
 INSERT INTO thread_turns VALUES('%[1]s','%[2]s','%[2]s','completed',100,21,28,100,'ask','reply');
 INSERT INTO thread_items VALUES('%[1]s','%[2]s','{"id":"ask","type":"userMessage","content":[{"type":"image","url":"data:image/png;base64,AA=="}]}','ask',1,2,22,22);
 INSERT INTO thread_items VALUES('%[1]s','%[2]s','{"id":"reply","type":"agentMessage","text":"hi"}','reply',3,4,25,25);`, leaf, id, len(raw)))
	opening := projectedOpening(context.Background(), home, th, id)
	if len(opening) != 1 || opening[0].Item.ID != "ask" {
		t.Fatal("wrong opening")
	}
	rows := get()
	if len(rows) != 2 || rows[0].Item.ID != "reply" || rows[0].CompletedAtMs != 4 || rows[1].Item.message()["photos"] == nil {
		t.Fatal(rows)
	}
	checkDesktopPages(t, home, th, tr)
	for _, change := range []string{
		"UPDATE _sqlx_migrations SET version=12",
		"UPDATE thread_turns SET rollout_ordinal=20",
		"UPDATE thread_turns SET root_turn_id='other'",
		"UPDATE thread_turns SET completed_at=99",
		"DELETE FROM thread_items WHERE item_id='reply'",
		"UPDATE thread_history_projection_state SET next_rollout_byte_offset=0",
		"UPDATE thread_items SET item_json='{}' WHERE item_id='ask'",
		"INSERT INTO thread_history_projection_state VALUES('other',0,0,30);INSERT INTO thread_items SELECT 'other',turn_id,item_json,item_id,1,2,1,2 FROM thread_items",
	} {
		exec("SAVEPOINT base;" + change)
		// An uncommitted write is invisible to the independent reader.
		if len(get()) != 2 {
			t.Fatal("dirty read", change)
		}
		exec("ROLLBACK TO base; RELEASE base")
		// Apply on a disposable copy to exercise the committed change.
		exec("CREATE TEMP TABLE backup AS SELECT * FROM thread_items;CREATE TEMP TABLE turns AS SELECT * FROM thread_turns;CREATE TEMP TABLE states AS SELECT * FROM thread_history_projection_state;" + change)
		if get() != nil || (change != "UPDATE thread_turns SET completed_at=99" && projectedOpening(context.Background(), home, th, id) != nil) {
			t.Fatal("accepted", change)
		}
		exec("DELETE FROM thread_items;INSERT INTO thread_items SELECT * FROM backup;DROP TABLE backup;DELETE FROM thread_turns;INSERT INTO thread_turns SELECT * FROM turns;DROP TABLE turns;DELETE FROM thread_history_projection_state;INSERT INTO thread_history_projection_state SELECT * FROM states;DROP TABLE states;UPDATE _sqlx_migrations SET version=11")
	}
	exec(`UPDATE thread_items SET item_json='{"id":"ask","type":"userMessage","content":[{"type":"text","text":"test"}]}' WHERE item_id='ask'`)
	rpc := &slowHistory{}
	svc := &service{rpc: rpc, projectionHome: home}
	q := request{ID: fixtureThread, TurnID: id, HeadID: "head", ItemID: "ask", OriginalHash: fmt.Sprintf("%x", sha256.Sum256([]byte("test")))}
	if err := svc.validateEdit(context.Background(), q, th); err != nil || rpc.reads.Load() != 0 {
		t.Fatal("older edit did not use opening", err)
	}
	q.HeadID = "stale"
	if svc.validateEdit(context.Background(), q, th) != changed {
		t.Fatal("stale head")
	}
	exec("INSERT INTO thread_items VALUES('" + leaf + "','" + id + "','{}','earlier',1,1,21,21)")
	if projectedOpening(context.Background(), home, th, id) != nil {
		t.Fatal("non-opening user item")
	}
	if err := os.WriteFile(path, append(raw, 'x'), 0600); err != nil || get() != nil {
		t.Fatal("pending append", err)
	}
}

type previewFixture struct{ b *broker }

func (f *previewFixture) Write(line []byte) (int, error) {
	var q struct {
		ID, Method string
		Params     struct {
			Cursor      string
			Limit       int
			DeferImages bool
		}
	}
	if err := json.Unmarshal(line, &q); err != nil {
		return 0, err
	}
	result := object{}
	switch q.Method {
	case "thread/read":
		result["thread"] = object{"id": fixtureThread, "status": object{"type": "active"}}
	case "thread/turns/list":
		result["data"] = []turn{{ID: "live", Status: "inProgress"}}
		result["nextCursor"] = "older"
	case "thread/items/list":
		if !q.Params.DeferImages {
			return 0, fmt.Errorf("missing deferImages")
		}
		latest := entry{TurnID: "live", Item: item{ID: "tail", Type: "agentMessage", Text: "latest"}}
		first := entry{TurnID: "live", Item: item{ID: "start", Type: "userMessage", Content: json.RawMessage(`[{"type":"text","text":"prompt"}]`)}}
		switch {
		case q.Params.Cursor == "next":
			result["data"] = []entry{first}
		case q.Params.Limit == 16:
			result["data"] = []entry{latest}
			result["nextCursor"] = "next"
		default:
			result["data"] = []entry{latest, first}
		}
	}
	response, _ := json.Marshal(object{"id": q.ID, "result": result})
	f.b.consume(response)
	return len(line), nil
}
func TestInitialPreview(t *testing.T) {
	f := &previewFixture{}
	f.b = newBroker(f)
	s := &service{rpc: f.b}
	ws := openFeed(t, s, fixtureThread, true)
	p := readFeed(t, ws)
	if p["previewOnly"] != true || p["revision"] != nil || p["nextCursor"] != "older" || len(p["messages"].([]any)) != 1 {
		t.Fatal(p)
	}
	full := readFeed(t, ws)
	legacy := readFeed(t, openFeed(t, s, fixtureThread))
	check := func(frame object) {
		rows := frame["messages"].([]any)
		if len(rows) != 2 || rows[0].(object)["id"] != "start" || rows[1].(object)["id"] != "tail" || frame["previewOnly"] != nil {
			t.Fatal(frame)
		}
	}
	check(full)
	check(legacy)
	f.b.broadcast(fixtureThread, "item/completed")
	check(readFeed(t, ws))
}

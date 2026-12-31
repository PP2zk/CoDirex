package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	init, _ := json.Marshal(object{"result": object{"codexHome": home, "userAgent": "Codex Desktop/0.199.0 (Windows 10.0.19045; x86_64) dumb (direct_test; 0.1)"}})
	got := localProjectionHome(init)
	if got != home {
		t.Fatalf("resolved home %q, want %q", got, home)
	}
	return got
}

func TestProjectionHome(t *testing.T) {
	for _, home := range []string{"C:\\Codex home", "\\\\?\\C:\\Codex home", "relative", "\\\\server\\share", ""} {
		line, _ := json.Marshal(object{"result": object{"codexHome": home}})
		want := home
		if home == "relative" || home == "\\\\server\\share" {
			want = ""
		}
		if got := localProjectionHome(line); got != want {
			t.Errorf("home %q resolved %q", home, got)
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
	exec(fmt.Sprintf(`CREATE TABLE _sqlx_migrations(version,success);INSERT INTO _sqlx_migrations VALUES(11,1);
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
	t.Run("exact message and file authorization", func(t *testing.T) {
		ctx := context.Background()
		q := request{ID: th.ID, TurnID: id, ItemID: "reply", Action: "copy"}
		f := replyFixture{chat: th, msg: entry{TurnID: id, Item: item{ID: "reply", Type: "agentMessage", Text: "native"}}}
		svc := service{rpc: f, projectionHome: home}
		copyText := func(want string) {
			t.Helper()
			m, err := svc.message(ctx, q)
			if err != nil || m["text"] != want {
				t.Fatal(m, err)
			}
		}
		copyText("hi")
		path := filepath.Join(home, "note.md")
		if err := os.WriteFile(path, []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
		ref := filepath.ToSlash(path) + ":59"
		if w := f.open(home, ref); w.Code != 403 {
			t.Fatal("unmentioned path", w.Code)
		}
		setReply := func(text string) {
			data, _ := json.Marshal(object{"id": "reply", "type": "agentMessage", "text": text})
			exec(fmt.Sprintf("UPDATE thread_items SET item_json=CAST(X'%x' AS TEXT) WHERE item_id='reply'", data))
		}
		setReply("[doc](" + ref + ")")
		if w := f.open(home, ref); w.Code != 200 || w.Body.String() != "example" {
			t.Fatal("verified link", w.Code)
		}
		f.msg.Item.ID = "wrong"
		if w := f.open(home, ref); w.Code != 403 {
			t.Fatal("wrong item", w.Code)
		}
		exec("UPDATE thread_history_projection_state SET items_revision_byte_offset=0")
		copyText("native")
		exec(fmt.Sprintf("UPDATE thread_history_projection_state SET items_revision_byte_offset=%d", len(raw)))
		exec("UPDATE thread_turns SET root_turn_id='other'")
		copyText("native")
		exec("UPDATE thread_turns SET root_turn_id=turn_id")
		setReply("hi")
		copyText("hi")
	})
	checkDesktopPages(t, home, th, tr)
	t.Run("temporary index lag and fallback diagnostics", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("LOCALAPPDATA", root)
		dir := filepath.Join(root, "CoDirex")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		historyLogging = true
		defer func() { historyLogging = false }()
		line, _ := json.Marshal(object{"params": object{"threadId": th.ID, "turnId": id, "limit": 1, "sortDirection": "desc"}})
		exec("UPDATE thread_history_projection_state SET items_revision_byte_offset=0")
		trace := &historyTrace{}
		page := tracedDesktopItems(home, th, map[string]turn{id: tr}, line, trace)
		trace.record("desktop", time.Now(), page != nil)
		data, err := os.ReadFile(filepath.Join(dir, "history.log"))
		if page != nil || err != nil || !bytes.Contains(data, []byte("path=index_lag")) || !bytes.Contains(data, []byte("retry=index_lag")) || bytes.Contains(data, []byte(id)) {
			t.Fatal(err, string(data))
		}
		exec("UPDATE thread_history_projection_state SET items_revision_byte_offset=next_rollout_byte_offset")
		if desktopItems(home, th, map[string]turn{id: tr}, line) == nil {
			t.Fatal("failed after recovery")
		}
	})
	t.Run("automation and interrupted continuation", func(t *testing.T) {
		const next = "44444444-4444-4444-8444-444444444444"
		defer func() {
			exec(`DROP TABLE thread_turns;DROP TABLE thread_items;
 ALTER TABLE saved_turns RENAME TO thread_turns;ALTER TABLE saved_items RENAME TO thread_items;
 CREATE INDEX idx_thread_items_by_turn_page ON thread_items(thread_id,turn_id,rollout_ordinal);
 DELETE FROM thread_history_projection_state; INSERT INTO thread_history_projection_state SELECT * FROM saved_projection; DROP TABLE saved_projection;`)
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
		}()
		exec(`CREATE TABLE saved_turns AS SELECT * FROM thread_turns;
 CREATE TABLE saved_items AS SELECT * FROM thread_items;
 CREATE TABLE saved_projection AS SELECT * FROM thread_history_projection_state;
 ALTER TABLE thread_turns ADD COLUMN rollout_byte_offset;ALTER TABLE thread_items ADD COLUMN item_type;
 UPDATE thread_items SET item_json='{"type":"functionCallOutput","id":"ask","name":"automation_run","namespace":"agent","kind":"automation","output":"<heartbeat><automation_id>job</automation_id>"}',item_type='functionCallOutput' WHERE item_id='ask';
 UPDATE thread_turns SET status='inProgress',completed_at=NULL,rollout_end_ordinal=NULL,rollout_end_byte_offset=NULL,final_agent_item_id=NULL;`)
		live := th
		live.Status.Type = "active"
		active := turn{ID: id, RootTurnID: id, Status: "inProgress"}
		if len(projectedItems(context.Background(), home, live, active)) != 2 {
			t.Fatal("automation fell back")
		}
		event := func(trigger string) {
			line := fmt.Sprintf(`{"ordinal":29,"type":"event_msg","payload":{"type":"task_started","turn_id":"%[1]s","root_turn_id":"%[1]s","turn_attribution":{"turn_id":"%[1]s","root_turn_id":"%[1]s","turn_trigger":"%[2]s"}}}`, next, trigger)
			data := append(bytes.Clone(raw), []byte(line+"\n")...)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			exec(fmt.Sprintf("UPDATE thread_history_projection_state SET next_rollout_byte_offset=%d,items_revision_byte_offset=%d,next_rollout_ordinal=35", len(data), len(data)))
		}
		exec(fmt.Sprintf(`UPDATE thread_turns SET status='interrupted',completed_at=101,rollout_end_ordinal=28,rollout_end_byte_offset=100;
 INSERT INTO thread_turns VALUES('%s','%s','%s','inProgress',NULL,29,NULL,NULL,NULL,NULL,%d);
 INSERT INTO thread_items VALUES('%s','%s','{"type":"commandExecution","id":"cmd","command":"check"}','cmd',6,7,30,30,'commandExecution');`, leaf, next, next, len(raw), leaf, next))
		active.ID, active.RootTurnID = next, next
		event("composer")
		if projectedItems(context.Background(), home, live, active) != nil {
			t.Fatal("accepted unrelated task")
		}
		event("resume_interrupted_task")
		if len(projectedItems(context.Background(), home, live, active)) != 1 {
			t.Fatal("resume fell back")
		}
		// Native resume after an ordinary user turn must not synthesize a
		// second copy of the question or inherit an automation identity.
		exec(fmt.Sprintf(`UPDATE thread_turns SET rollout_end_byte_offset=%d WHERE status='interrupted';
 UPDATE thread_items SET item_json='{"type":"userMessage","id":"ask"}',item_type='userMessage' WHERE item_id='ask';`, len(raw)))
		if rows := projectedItems(context.Background(), home, live, active); len(rows) != 1 || rows[0].Item.ID != "cmd" {
			t.Fatal("ordinary resume lost or duplicated items")
		}
		if ok, job := resumedTask(home, path, leaf, next); !ok || job != "" {
			t.Fatal("wrong ordinary resume classification")
		}
		event("composer")
		if projectedItems(context.Background(), home, live, active) != nil {
			t.Fatal("not a resume")
		}
		event("resume_interrupted_task")
		exec("UPDATE thread_turns SET rollout_end_byte_offset=100 WHERE status='interrupted'")
		if projectedItems(context.Background(), home, live, active) != nil {
			t.Fatal("discontinuous resume")
		}
		exec(`UPDATE thread_items SET item_json='{"type":"functionCallOutput","id":"ask","name":"automation_run","namespace":"agent","kind":"automation","output":"<heartbeat><automation_id>job</automation_id>"}',item_type='functionCallOutput' WHERE item_id='ask';`)
		exec(fmt.Sprintf(`UPDATE thread_turns SET status='completed',completed_at=105,rollout_end_ordinal=33,rollout_end_byte_offset=200,final_agent_item_id='end' WHERE turn_id='%s';
 INSERT INTO thread_items VALUES('%s','%s','{"id":"end","type":"agentMessage","phase":"final_answer","text":"Body\n<heartbeat><automation_id>job</automation_id><decision>DONT_NOTIFY</decision><message>summary</message></heartbeat>"}','end',8,9,32,32,'agentMessage');`, next, leaf, next))
		svc := &service{projectionHome: home}
		if !svc.silentTurn(th, next) {
			t.Fatal("resumed silent completion leaked")
		}
		active.Status, active.CompletedAt = "completed", 105
		part, err := svc.turnMessages(context.Background(), th, active, nil)
		if err != nil || !part.silent || part.messages[0]["heartbeatSummary"] != "summary" || part.messages[0]["text"] != "Body" {
			t.Fatal("resumed render", err)
		}
		exec("UPDATE thread_items SET item_type='userMessage' WHERE item_id='cmd'")
		if ok, _ := resumedTask(home, path, leaf, next); ok {
			t.Fatal("crossed user input")
		}
		t.Run("verified empty active head", func(t *testing.T) {
			exec("DELETE FROM thread_items WHERE item_id IN ('cmd','end'); UPDATE thread_turns SET status='inProgress',completed_at=NULL,rollout_end_ordinal=NULL,rollout_end_byte_offset=NULL,final_agent_item_id=NULL WHERE turn_id='" + next + "'")
			start := fmt.Sprintf(`{"ordinal":29,"type":"event_msg","payload":{"type":"task_started","turn_id":"%[1]s","root_turn_id":"%[1]s","turn_attribution":{"turn_id":"%[1]s","root_turn_id":"%[1]s","turn_trigger":null}}}`, next) + "\n"
			contextLine := fmt.Sprintf(`{"ordinal":30,"type":"turn_context","payload":{"turn_id":"%s"}}`, next) + "\n"
			write := func(body string) {
				data := append(bytes.Clone(raw), body...)
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				exec(fmt.Sprintf("UPDATE thread_history_projection_state SET next_rollout_byte_offset=%d,items_revision_byte_offset=%d,next_rollout_ordinal=%d", len(data), len(data), 29+strings.Count(body, "\n")))
			}
			head := turn{ID: next, RootTurnID: next, Status: "inProgress"}
			check := func(want bool) {
				t.Helper()
				rows := projectedItems(context.Background(), home, live, head)
				if (rows != nil) != want || len(rows) != 0 {
					t.Fatalf("empty=%v want %v", rows != nil, want)
				}
			}
			write(start)
			check(true)
			metadata := `{"ordinal":30,"type":"response_item","payload":{"type":"message","role":"developer"}}` + "\n" +
				`{"ordinal":31,"type":"world_state","payload":{"full":true,"state":{}}}` + "\n"
			write(start + metadata + strings.Replace(contextLine, "30", "32", 1))
			check(true)
			for _, bad := range []string{
				strings.Replace(start, next, id, 1),
				start + strings.Replace(contextLine, next, id, 1),
				start + strings.Replace(contextLine, "30", "32", 1),
				start + strings.Replace(metadata, "developer", "user", 1),
				start + `{"ordinal":30,"type":"unknown"}` + "\n",
				start + "{",
			} {
				write(bad)
				check(false)
			}
			write(start + contextLine)
			check(true)
			exec("UPDATE thread_history_projection_state SET items_revision_byte_offset=1")
			check(false)
			write(start + contextLine)
			exec("INSERT INTO thread_history_projection_state VALUES('other',1,1,2); INSERT INTO thread_items VALUES('other','" + next + "','{}','elsewhere',1,1,1,1,'agentMessage')")
			check(false)
			exec("DELETE FROM thread_items WHERE thread_id='other'; DELETE FROM thread_history_projection_state WHERE thread_id='other'")
			b := &leafReplay{th: live, tr: head}
			b.b = newBroker(b)
			svc := &service{rpc: b.b, projectionHome: home}
			ws := openFeed(t, svc, live.ID)
			defer ws.CloseNow()
			first := readFeed(t, ws)
			if first["turnId"] != next || first["status"] != "active" || len(first["messages"].([]any)) != 0 || first["verifiedEmptyHead"] != nil {
				t.Fatal(first)
			}
			// Simulate a missed notification. The socket must recover without a new subscription.
			write(start + contextLine + `{"ordinal":31,"type":"event_msg","payload":{"type":"item_completed"}}` + "\n")
			exec("UPDATE thread_turns SET first_user_item_id='fresh' WHERE turn_id='" + next + "'; INSERT INTO thread_items VALUES('" + leaf + "','" + next + `','{"type":"userMessage","id":"fresh","content":[{"type":"text","text":"sent"}]}','fresh',1,2,31,31,'userMessage')`)
			rows := readFeed(t, ws)["messages"].([]any)
			if len(rows) != 1 || rows[0].(object)["id"] != "fresh" {
				t.Fatal(rows)
			}
			ws.CloseNow()
			reconnect := openFeed(t, svc, live.ID)
			rows = readFeed(t, reconnect)["messages"].([]any)
			if len(rows) != 1 || rows[0].(object)["id"] != "fresh" {
				t.Fatal("reconnect lost or duplicated the opener")
			}

		})

	})
	t.Run("desktop inherited history", func(t *testing.T) {
		const parent = "00000000-0000-7000-8000-000000000001"
		const child = "00000000-0000-7000-8000-000000000002"
		dir := filepath.Join(home, "sessions", time.UnixMilli(0).Format("2006/01/02"))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		write := func(path string, body []byte) {
			t.Helper()
			if err := os.WriteFile(path, body, 0600); err != nil {
				t.Fatal(err)
			}
		}
		write(filepath.Join(dir, "rollout-example-"+fixtureThread+"_"+parent+".jsonl"), raw)
		for _, table := range []string{"thread_items", "thread_turns", "thread_history_projection_state"} {
			exec("UPDATE " + table + " SET thread_id='" + parent + "'")
		}
		defer func() {
			exec("DELETE FROM thread_history_projection_state WHERE thread_id='" + child + "'; UPDATE thread_history_projection_state SET items_revision_byte_offset=next_rollout_byte_offset; UPDATE thread_items SET updated_at_ordinal=rollout_ordinal")
			for _, table := range []string{"thread_items", "thread_turns", "thread_history_projection_state"} {
				exec("UPDATE " + table + " SET thread_id='" + leaf + "'")
			}
		}()
		branch := thread{ID: child, Path: filepath.Join(dir, "rollout-example-"+child+".jsonl"), HistoryMode: "paginated"}
		header := func(cut, offset int, owner string) {
			body := []byte(fmt.Sprintf(`{"type":"session_meta","payload":{"id":"%s","forked_from_id":"%s","history_mode":"paginated","history_base":{"thread_id":"%s","end_ordinal_exclusive":%d,"end_byte_offset":%d}}}`+"\n", child, owner, parent, cut, offset))
			write(branch.Path, body)
			exec(fmt.Sprintf("DELETE FROM thread_history_projection_state WHERE thread_id='%s'; INSERT INTO thread_history_projection_state VALUES('%s',%d,%d,35)", child, child, len(body), len(body)))
		}
		check := func(want bool) {
			t.Helper()
			line := []byte(fmt.Sprintf(`{"params":{"threadId":"%s","turnId":"%s","limit":1,"sortDirection":"desc"}}`, child, id))
			r := desktopItems(home, branch, map[string]turn{id: tr}, line)
			if (r != nil) != want {
				t.Fatalf("inherited page eligibility want %t", want)
			}
		}
		header(29, len(raw), fixtureThread)
		check(true)
		// A revision of the same thread can use its verified prefix, but
		// the same turn beyond a rollback boundary must use Desktop.
		revision := branch
		revision.ID = fixtureThread
		revision.Path = filepath.Join(dir, "rollout-example-"+fixtureThread+"_"+child+".jsonl")
		for _, cut := range []int{29, 28} {
			body := []byte(fmt.Sprintf(`{"type":"session_meta","payload":{"id":"%s","history_mode":"paginated","history_base":{"thread_id":"%s","end_ordinal_exclusive":%d,"end_byte_offset":%d}}}`+"\n", fixtureThread, parent, cut, len(raw)))
			write(revision.Path, body)
			exec(fmt.Sprintf("UPDATE thread_history_projection_state SET items_revision_byte_offset=%d,next_rollout_byte_offset=%d WHERE thread_id='%s'", len(body), len(body), child))
			matches := projectionRows(context.Background(), home, revision, turn{ID: id}, projectionTarget{itemID: "reply"}, nil)
			if (len(matches) == 1) != (cut == 29) {
				t.Fatalf("revision boundary %d: %d matches", cut, len(matches))
			}
		}
		header(29, len(raw), fixtureThread)
		checkDesktopPages(t, home, branch, tr)
		if projectionRows(context.Background(), home, branch, turn{ID: id}, projectionTarget{itemID: "reply"}, nil) != nil || projectedItems(context.Background(), home, branch, tr) != nil || projectedOpening(context.Background(), home, branch, id) != nil {
			t.Fatal("non-desktop path crossed fork")
		}
		exec("UPDATE thread_items SET updated_at_ordinal=29 WHERE item_id='ask'")
		check(false)
		exec("UPDATE thread_items SET updated_at_ordinal=22 WHERE item_id='ask'")
		exec("UPDATE thread_history_projection_state SET items_revision_byte_offset=0 WHERE thread_id='" + child + "'")
		check(false)
		header(28, len(raw), fixtureThread)
		check(false)
		header(29, len(raw)-1, fixtureThread)
		check(false)
		header(29, len(raw), leaf)
		check(false)
		header(29, len(raw), fixtureThread)
		exec("UPDATE thread_history_projection_state SET items_revision_byte_offset=0 WHERE thread_id='" + parent + "'")
		check(false)
	})
	// A newly branched thread has no separate revision suffix.
	fork := th
	fork.ID = leaf
	fork.Path = filepath.Join(home, "sessions", "rollout-2026-12-23T15-43-11-"+leaf+".jsonl")
	checkFork := func(header []byte, want int) {
		t.Helper()
		if err := os.WriteFile(fork.Path, header, 0600); err != nil {
			t.Fatal(err)
		}
		if got := len(projectedItems(context.Background(), home, fork, tr)); got != want {
			t.Fatalf("fork rows %d want %d", got, want)
		}
	}
	checkFork(raw, 0) // Parent metadata cannot authorize a branch read.
	forkHeader := bytes.Replace(raw, []byte(fixtureThread), []byte(leaf), 1)
	checkFork(bytes.Replace(forkHeader, []byte(":20"), []byte(":21"), 1), 0)
	checkFork(forkHeader, 2)
	exec("UPDATE thread_turns SET status='inProgress',completed_at=NULL,rollout_end_ordinal=NULL,rollout_end_byte_offset=NULL")
	th.Status.Type = "active"
	tr.Status = "inProgress"
	tr.CompletedAt = 0
	fork.Status = th.Status
	checkFork(forkHeader, 2)
	if len(get()) != 2 {
		t.Fatal("missing active projection")
	}
	if desktopItems(home, th, map[string]turn{id: tr}, []byte(fmt.Sprintf(`{"params":{"threadId":"%s","turnId":"%s","limit":20,"sortDirection":"desc"}}`, fixtureThread, id))) != nil {
		t.Fatal("active desktop page was intercepted")
	}
	b := newBroker(nil)
	svcLive := &service{rpc: b, projectionHome: home}
	readIDs := func(want string) {
		t.Helper()
		part, err := svcLive.turnMessages(context.Background(), th, tr, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, m := range part.messages {
			got += m["id"].(string) + " "
		}
		if got != want {
			t.Fatalf("messages %q want %q", got, want)
		}
	}
	emit := func(method, status string) {
		ev, _ := json.Marshal(object{"method": method, "params": object{"threadId": th.ID, "turnId": id, "item": object{"id": "tool", "type": "commandExecution", "command": "test", "status": status}}})
		b.observe(ev)
	}
	readIDs("reply ask ")
	emit("item/started", "inProgress")
	readIDs("tool reply ask ")
	b.observe([]byte(fmt.Sprintf(`{"method":"item/started","params":{"threadId":"%s","turnId":"%s","item":{"type":"commandExecution","command":"parallel","id":"parallel"}}}`, th.ID, id)))
	emit("item/completed", "completed")
	readIDs("parallel tool reply ask ")
	b.observe([]byte(fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":"%s","turn":{"id":"%s"}}}`, th.ID, id)))
	readIDs("reply ask ")
	emit("item/completed", "completed")
	readIDs("tool reply ask ")
	exec(`INSERT INTO thread_items VALUES('` + leaf + `','` + id + `','{"type":"commandExecution","id":"tool","command":"test","status":"completed"}','tool',4,5,26,26)`)
	readIDs("tool reply ask ")
	exec("DELETE FROM thread_items WHERE item_id='tool'")
	readIDs("reply ask ")
	th.Status.Type = "idle"
	if get() != nil {
		t.Fatal("idle status accepted")
	}
	th.Status.Type = "active"
	exec("UPDATE thread_history_projection_state SET items_revision_byte_offset=0")
	if get() != nil {
		t.Fatal("stale active projection accepted")
	}
	native := &leafReplay{th: th, tr: tr}
	native.b = newBroker(native)
	svcLive.rpc = native.b
	if _, err := svcLive.turnMessages(context.Background(), th, tr, nil); err == nil || err.Error() != "unexpected native fallback: thread/items/list" {
		t.Fatal("missing native fallback", err)
	}
	exec(fmt.Sprintf("UPDATE thread_history_projection_state SET items_revision_byte_offset=%d", len(raw)))
	exec("UPDATE thread_turns SET status='completed',completed_at=100,rollout_end_ordinal=28,rollout_end_byte_offset=100")
	if get() != nil {
		t.Fatal("completion race accepted")
	}
	tr.Status = "completed"
	tr.CompletedAt = 100
	th.Status.Type = ""
	// Exercise both projection filtering and the full broker pagination path.
	for _, item := range []string{
		`{"type":"subAgentActivity","model":"test","reasoningEffort":"medium","id":"reply","kind":"started","agentThreadId":"child","agentPath":"/root/child"}`,
		`{"type":"hookPrompt","id":"reply","fragments":[{"hookRunId":"run","text":"note"}]}`,
		`{"type":"plan","id":"reply","text":"next"}`,
		`{"type":"functionCallOutput","id":"reply","name":"test","output":"ok"}`,
		`{"type":"mcpToolCall","id":"reply","server":"s","tool":"t","arguments":{},"status":"completed","result":{"content":[{"type":"text","text":"ok"}]}}`,
		`{"type":"dynamicToolCall","id":"reply","tool":"t","arguments":{},"status":"completed"}`,
		`{"type":"imageView","id":"reply","path":"demo file.png"}`,
		`{"type":"imageGeneration","id":"reply","status":"completed","fileId":"file","result":""}`,
		`{"type":"sleep","id":"reply","durationMs":42}`,
		`{"type":"enteredReviewMode","id":"reply","review":"start"}`,
		`{"type":"exitedReviewMode","id":"reply","review":"done"}`,
	} {
		exec(`UPDATE thread_items SET item_json='` + item + `' WHERE item_id='reply'`)
		if len(projectedItems(context.Background(), home, th, tr)) != 2 {
			t.Fatalf("mobile fallback for %s", item)
		}
		checkDesktopPages(t, home, th, tr)
	}
	exec(`UPDATE thread_items SET item_json='{"id":"reply","type":"agentMessage","text":"hi"}' WHERE item_id='reply'`)
	// A later native CLI, a different rollout producer and additive migrations
	// must remain eligible when the leaf and pagination contract still match.
	th.CLIVersion = "0.198.0"
	exec("INSERT INTO _sqlx_migrations VALUES(12,1); ALTER TABLE thread_turns ADD COLUMN optional_metadata TEXT")
	checkDesktopPages(t, home, th, tr)
	for _, change := range []string{
		"UPDATE _sqlx_migrations SET success=0 WHERE version=12",
		"UPDATE thread_items SET rollout_ordinal=NULL WHERE item_id='ask'",
		"UPDATE thread_items SET rollout_ordinal=22 WHERE item_id='reply'",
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
		exec("DELETE FROM thread_items;INSERT INTO thread_items SELECT * FROM backup;DROP TABLE backup;DELETE FROM thread_turns;INSERT INTO thread_turns SELECT * FROM turns;DROP TABLE turns;DELETE FROM thread_history_projection_state;INSERT INTO thread_history_projection_state SELECT * FROM states;DROP TABLE states;UPDATE _sqlx_migrations SET success=1")
	}
	exec(`UPDATE thread_items SET item_json='{"id":"ask","type":"userMessage","content":[{"type":"text","text":"test"}]}' WHERE item_id='ask'`)
	exec("DROP INDEX idx_thread_items_by_turn_page")
	if get() != nil {
		t.Fatal("incompatible schema")
	}
	exec("CREATE INDEX idx_thread_items_by_turn_page ON thread_items(thread_id,turn_id,rollout_ordinal)")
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

// Exercise the actual mobile WebSocket, with read-only metadata supplied by
// the operator. No CLI instance, model call or phone pairing is required.
type leafReplay struct {
	b  *broker
	th thread
	tr turn
}

func (r *leafReplay) Write(line []byte) (int, error) {
	var q struct{ ID, Method string }
	if err := json.Unmarshal(line, &q); err != nil {
		return 0, err
	}
	result := object{}
	switch q.Method {
	case "thread/read":
		result["thread"] = r.th
	case "thread/turns/list":
		result["data"] = []turn{r.tr}
	case "thread/queue/list":
	default:
		return 0, fmt.Errorf("unexpected native fallback: %s", q.Method)
	}
	reply, _ := json.Marshal(object{"id": q.ID, "result": result})
	r.b.consume(reply)
	return len(line), nil
}

func TestActiveLeafReplay(t *testing.T) {
	raw := os.Getenv("CODIREX_ACTIVE_LEAF")
	if raw == "" {
		t.Skip("No active leaf selected")
	}
	var input struct {
		Body, Summary string
		Silent        bool
		Home          string
		Thread        thread
		Turn          turn
		IDs           []string
	}
	if json.Unmarshal([]byte(raw), &input) != nil || len(input.IDs) == 0 {
		t.Fatal("invalid metadata")
	}
	r := &leafReplay{th: input.Thread, tr: input.Turn}
	r.b = newBroker(r)
	s := &service{rpc: r.b, projectionHome: input.Home}
	for n := 0; n < 3; n++ {
		start := time.Now()
		if n == 0 && s.silentTurn(r.th, r.tr.ID) != input.Silent {
			t.Fatal("unexpected cold notification decision")
		}
		ws := openFeed(t, s, r.th.ID)
		ws.SetReadLimit(32 << 20)
		frame := readFeed(t, ws)
		elapsed := time.Since(start)
		ws.CloseNow()
		msgs := frame["messages"].([]any)
		if len(msgs) != len(input.IDs) {
			t.Fatalf("visible count %d want %d", len(msgs), len(input.IDs))
		}
		if input.Body != "" {
			last := msgs[len(msgs)-1].(map[string]any)
			if last["text"] != input.Body || last["heartbeatSummary"] != input.Summary || last["finalReply"] != true {
				t.Fatal("incorrect body or summary")
			}
			if !input.Silent && frame["completion"] != r.tr.ID {
				t.Fatal("missing completion")
			}
		}
		if input.Silent {
			if frame["silentTurn"] != r.tr.ID || frame["completion"] != nil {
				t.Fatal("silent completion leaked")
			}
			text, _ := msgs[len(msgs)-1].(map[string]any)["text"].(string)
			if text == "" || strings.Contains(text, "<heartbeat>") {
				t.Fatal("heartbeat not rendered")
			}
		}
		for i, m := range msgs {
			if m.(map[string]any)["id"] != input.IDs[i] {
				t.Fatalf("wrong item at %d", i)
			}
		}
		t.Logf("first full frame %s, %d ordered messages", elapsed, len(msgs))
	}
}

func TestStableTurnRows(t *testing.T) {
	for _, tc := range []struct {
		name     string
		live     bool
		failures []string
		attempts int
		hit      bool
	}{
		{"active burst", true, []string{"file_changed", "index_lag", "file_changed"}, 4, true},
		{"earlier turn", false, []string{"file_changed", "file_changed"}, 3, true},
		{"still changing", true, []string{"file_changed", "file_changed", "file_changed", "file_changed"}, 4, false},
		{"invalid after race", true, []string{"file_changed", "duplicate_ordinal"}, 2, false},
		{"unknown completed item", false, []string{"unknown_item"}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := &historyTrace{}
			ctx := context.WithValue(context.Background(), historyTraceKey{}, trace)
			n := 0
			rows := stableTurnRows(ctx, trace, tc.live, func() []entry {
				n++
				if n <= len(tc.failures) {
					return historyMiss(ctx, tc.failures[n-1])
				}
				return []entry{{TurnID: "fresh"}}
			})
			if n != tc.attempts || (rows != nil) != tc.hit || tc.hit && trace.reason != "" {
				t.Fatal(n, trace)
			}
		})
	}
}

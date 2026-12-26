package main

import (
	"context"
	"fmt"
	"golang.org/x/sys/windows"
	"path/filepath"
	"testing"
	"unsafe"
)

type recentSource struct {
	rpc
	rows []thread
}

func (f *recentSource) call(_ context.Context, method string, p object, out any) error {
	if method != "thread/list" {
		return fmt.Errorf("unexpected RPC %s", method)
	}
	page := out.(*threadPage)
	if p["cursor"] == "second" {
		page.Data = append(page.Data, f.rows[40:]...)
		return nil
	}
	if len(f.rows) > 40 {
		cursor := "second"
		page.NextCursor = &cursor
		page.Data = append(page.Data, f.rows[:40]...)
	} else {
		page.Data = append(page.Data, f.rows...)
	}
	return nil
}

func TestRecentActivityOrder(t *testing.T) {
	home := testProjectionHome(t)
	name, _ := windows.BytePtrFromString(filepath.Join(home, "thread_history_1.sqlite"))
	var db uintptr
	if rc, _, _ := sqlOpen.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db)), 6, 0); rc != 0 {
		t.Fatal(rc)
	}
	defer sqlClose.Call(db)
	exec := func(sql string) {
		t.Helper()
		q, _ := windows.BytePtrFromString(sql)
		if rc, _, _ := sqlExec.Call(db, uintptr(unsafe.Pointer(q)), 0, 0, 0); rc != 0 {
			t.Fatal(rc, sql)
		}
	}
	exec(`CREATE TABLE thread_turns(thread_id,turn_id,status,completed_at,rollout_ordinal,final_agent_item_id);
 CREATE TABLE thread_items(thread_id,turn_id,item_id,item_type,started_at_ms,completed_at_ms,rollout_ordinal);`)
	f := &recentSource{}
	svc := service{rpc: f, projectionHome: home}
	add := func(n int, ms int64) string {
		id := fmt.Sprintf("10000000-1234-4321-8111-%012d", n)
		leaf := fmt.Sprintf("20000000-1234-4321-8111-%012d", n)
		row := thread{ID: id, Name: fmt.Sprintf("Chat %d", n), UpdatedAt: 999, Path: filepath.Join(home, "sessions", "rollout-"+id+"_"+leaf+".jsonl")}
		row.Status.Type = "active"
		f.rows = append(f.rows, row)
		if ms > 0 {
			exec(fmt.Sprintf("INSERT INTO thread_items VALUES('%s','turn','start','userMessage',%d,%d,1)", leaf, ms, ms))
		}
		return leaf
	}
	read := func(q request) ([]object, *string) {
		t.Helper()
		page, err := svc.list(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		return page["data"].([]object), page["nextCursor"].(*string)
	}
	if rows, _ := read(request{}); len(rows) != 0 {
		t.Fatal(rows)
	}
	a := add(1, 10500)
	b := add(2, 10100)
	add(3, 0)
	exec(fmt.Sprintf(`INSERT INTO thread_turns VALUES('%[1]s','old','completed',11,1,'final'),('%[1]s','turn','inProgress',NULL,2,'progress');
 INSERT INTO thread_items VALUES('%[1]s','old','final','agentMessage',10600,11111,2),('%[1]s','turn','progress','agentMessage',20000,21000,3),('%[1]s','turn','tool','commandExecution',23000,26000,4);`, b))
	check := func(title string, stamp int64) {
		t.Helper()
		rows, _ := read(request{})
		if rows[0]["title"] != title || rows[0]["activityAtMs"] != stamp || rows[0]["updatedAt"] != stamp/1000 || rows[2]["updatedAt"] != int64(0) {
			t.Fatal(rows)
		}
	}
	check("Chat 2", 11111)
	f.rows[0].UpdatedAt++
	f.rows[0].Status.ActiveFlags = []string{"waitingOnApproval"}
	check("Chat 2", 11111)
	exec(fmt.Sprintf("INSERT INTO thread_items VALUES('%s','turn','steer','userMessage',11222,11222,5)", a))
	check("Chat 1", 11222)
	exec("UPDATE thread_turns SET status='completed',completed_at=21 WHERE turn_id='turn'")
	check("Chat 2", 21000)
	exec("ALTER TABLE thread_items RENAME TO unavailable")
	check("Chat 2", 21000)
	exec("ALTER TABLE unavailable RENAME TO thread_items")
	for n := 4; n <= 42; n++ {
		add(n, 12000)
	}
	first, cursor := read(request{Search: "chat"})
	if len(first) != 40 || cursor == nil || first[39]["title"] != "Chat 42" {
		t.Fatal(len(first), cursor)
	}
	f.rows[0], f.rows[40] = f.rows[40], f.rows[0]
	last, end := read(request{Cursor: *cursor, Search: "chat"})
	if end != nil || len(last) != 2 || last[0]["title"] != "Chat 1" || last[1]["title"] != "Chat 3" {
		t.Fatal(last)
	}
}

func TestRecentSteerWake(t *testing.T) {
	var b broker
	f := &liveFeed{state: make(chan struct{}, 1), settle: make(chan struct{}, 1)}
	b.feeds.Store(f, true)
	for _, kind := range []string{"commandExecution", "agentMessage", "userMessage"} {
		b.observe([]byte(fmt.Sprintf(`{"method":"item/completed","params":{"threadId":"thread","turnId":"turn","item":{"id":"%s","type":"%s"}}}`, kind, kind)))
		if (len(f.state) > 0) != (kind == "userMessage") || len(f.settle) != len(f.state) {
			t.Fatal(kind)
		}
	}
}

package main

import (
	"context"
	"encoding/json"
	"testing"
)

func TestDiffSnapshots(t *testing.T) {
	b := &broker{}
	s := &service{rpc: b}
	emit := func(raw string) {
		data, _ := json.Marshal(object{"method": "turn/diff/updated", "params": object{"threadId": "t", "turnId": "a", "diff": raw}})
		b.observe(data)
	}
	emit("diff --git a/f b/f\n@@ -1 +1 @@\n-old\n+new")
	emit("diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -1 +1,2 @@\n-old\n+++new\n+next")
	if v := s.summary("t", "a", nil); v["count"] != 1 || v["added"] != 2 || v["removed"] != 1 || s.summary("u", "a", nil) != nil {
		t.Fatal(v)
	}
	emit("")
	if s.summary("t", "a", object{"count": 1}) != nil {
		t.Fatal("stale diff")
	}
	r := parseSnapshot("diff --git a/f b/g\nrename from f\nrename to g\ndiff --git a/a b/a\nBinary files a/a and b/a differ")
	if len(r.Files) != 2 || r.Files[0].Path != "f → g" || r.Files[1].Known || r.summary()["added"] != nil {
		t.Fatal(r)
	}
}

type diffHistory struct{ slowHistory }

func (r *diffHistory) call(ctx context.Context, method string, p object, out any) error {
	if method != "thread/items/list" {
		return r.slowHistory.call(ctx, method, p, out)
	}
	id := p["turnId"].(string)
	body := "first\n"
	if id == "head" {
		body += "second\n"
	}
	data, _ := json.Marshal(object{"data": []object{
		{"turnId": id, "item": object{"type": "agentMessage", "id": "a", "text": "ok", "phase": "final_answer"}},
		{"turnId": id, "item": object{"type": "fileChange", "id": "c", "status": "completed", "changes": []object{{"path": "same.txt", "kind": object{"type": "add"}, "diff": body}}}},
	}})
	return json.Unmarshal(data, out)
}
func TestDiffHistory(t *testing.T) {
	s := &service{rpc: &diffHistory{}}
	ctx := context.Background()
	for _, cursor := range []string{"", "older", ""} {
		q := request{ID: "11111111-1111-4111-8111-111111111111", Cursor: cursor}
		page, err := s.chatPage(ctx, q, true)
		if err != nil {
			t.Fatal(err)
		}
		ms := page["messages"].([]object)
		n := 2
		if cursor != "" {
			n = 1
		}
		if len(ms) != 2 || ms[0]["changes"] != nil || ms[1]["changes"].(object)["added"] != n {
			t.Fatal(ms)
		}
		q.TurnID = ms[1]["sourceTurn"].(string)
		got, err := s.turnDiff(ctx, q)
		if err != nil || got["files"].([]patch)[0].Added != n {
			t.Fatal(got, err)
		}
	}
}

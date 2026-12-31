package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestNoDesktop(t *testing.T) {
	var dest bytes.Buffer
	b := newBroker(&dest)
	for _, msg := range []string{
		`{"method":"turn/started","params":{"turn":{"id":"nested"}}}`,
		`{"id":1,"result":{"codexHome":"C:/example"}}`,
		`{"method":"item/agentMessage/delta","params":{"delta":"text"}}`,
	} {
		if err := b.noDesktop([]byte(msg)); err != nil || dest.Len() != 0 {
			t.Fatal(msg, err)
		}
	}
	if err := b.noDesktop([]byte(`{"method":"item/commandExecution/requestApproval","id":"approval-1","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	var msg struct {
		ID     string
		Error  struct{ Code int }
		Result json.RawMessage
	}
	if json.Unmarshal(dest.Bytes(), &msg) != nil || msg.ID != "approval-1" || msg.Error.Code != -32601 || msg.Result != nil {
		t.Fatal(dest.String())
	}
}

func TestHomeApprovalRouting(t *testing.T) {
	for _, method := range []string{commandApproval, permissionsApproval, fileApproval} {
		for _, action := range []string{"allow", "deny"} {
			w, s, q := questionFixture()
			w.b.standalone = true
			params := object{"threadId": q.ID, "turnId": q.TurnID, "itemId": "one"}
			switch method {
			case commandApproval:
				params["command"] = "echo test"
			case permissionsApproval:
				params["permissions"] = object{"network": object{"enabled": true}}
			case fileApproval:
				w.event("item/started", object{"item": object{"id": "one", "type": "fileChange", "changes": []object{{"path": "demo.txt", "kind": object{"type": "add"}}}}})
			}
			line, _ := json.Marshal(object{"id": 42, "method": method, "params": params})
			if !w.b.consume(line) || len(w.writes) != 0 {
				t.Fatal("approval not held", method)
			}
			cards := w.b.approvals.pending(q.ID, q.TurnID)
			if len(cards) != 1 {
				t.Fatal(cards)
			}
			q.ItemID, q.Action = cards[0].ID, action
			if _, err := s.approval(context.Background(), q); err != nil {
				t.Fatal(err)
			}
			if _, err := s.approval(context.Background(), q); err == nil || len(w.writes) != 1 {
				t.Fatal("duplicate", method)
			}
			var reply struct {
				ID     int
				Result struct {
					Decision, Scope string
					Permissions     map[string]any
				}
			}
			raw, _ := json.Marshal(w.writes[0])
			if json.Unmarshal(raw, &reply) != nil || reply.ID != 42 {
				t.Fatal(string(raw))
			}
			if method == permissionsApproval {
				if reply.Result.Scope != "turn" || (len(reply.Result.Permissions) > 0) != (action == "allow") {
					t.Fatal(reply)
				}
			} else if reply.Result.Decision != map[string]string{"allow": "accept", "deny": "decline"}[action] {
				t.Fatal(reply)
			}
		}
	}
}

func TestHomeSandboxMetadata(t *testing.T) {
	b := &broker{standalone: true}
	for _, tc := range []struct{ box, policy, want string }{
		{`{"type":"workspaceWrite","networkAccess":false,"writableRoots":[]}`, "on-request", "default"},
		{`{"type":"workspaceWrite","networkAccess":true}`, "on-request", ""},
		{`{"type":"workspaceWrite","networkAccess":false,"writableRoots":["extra"]}`, "on-request", ""},
		{`{"type":"dangerFullAccess"}`, "never", "full"},
		{`{"type":"readOnly","networkAccess":false}`, "on-request", "read"},
		{`{"type":"readOnly","networkAccess":false}`, "never", "read-never"},
	} {
		var info accessMetadata
		if json.Unmarshal([]byte(tc.box), &info.Sandbox) != nil {
			t.Fatal(tc)
		}
		info.ApprovalPolicy, _ = json.Marshal(tc.policy)
		info.ApprovalsReviewer = "user"
		if got := b.accessMode(info.access()); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}

func TestHomeApprovalFallback(t *testing.T) {
	for _, tc := range []struct {
		home    bool
		command string
		cards   int
	}{
		{true, "", 0}, {false, "echo test", 1},
	} {
		w, _, q := questionFixture()
		w.b.standalone = tc.home
		raw, _ := json.Marshal(object{"id": 42, "method": commandApproval, "params": object{"threadId": q.ID, "turnId": q.TurnID, "itemId": "cmd", "command": tc.command}})
		if w.b.consume(raw) || len(w.b.approvals.pending(q.ID, q.TurnID)) != tc.cards {
			t.Fatal(tc)
		}
		if tc.home {
			if err := w.b.noDesktop(raw); err != nil || len(w.writes) != 1 || w.writes[0]["error"] == nil {
				t.Fatal(w.writes, err)
			}
		} else if len(w.writes) != 0 {
			t.Fatal("desktop should handle its own request")
		}
	}
}

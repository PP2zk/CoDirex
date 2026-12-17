package main

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestApprovalDecision(t *testing.T) {
	for _, choice := range []string{"allow", "deny", "desktop", "expired", "resolved"} {
		w, s, q := questionFixture()
		w.event(commandApproval, object{"itemId": "shell", "command": "git status", "availableDecisions": []string{"accept", "decline"}})
		page, err := s.chat(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		cards := page["approvals"].([]approvalCard)
		if len(cards) != 1 || cards[0].Details != "git status" {
			t.Fatal(cards)
		}
		if w.b.approvals.pending(q.ID, q.TurnID)[0].ID != cards[0].ID {
			t.Fatal("reconnect lost pending ID")
		}
		q.ItemID = cards[0].ID
		q.Action = "allow"
		desktop := []byte(`{"id":42,"result":{"decision":"decline"}}`)
		switch choice {
		case "deny":
			q.Action = "deny"
		case "desktop":
			w.b.forwardDesktop(desktop)
		case "expired":
			w.event("turn/completed", object{"turn": object{"id": "turn"}})
		case "resolved":
			w.event("serverRequest/resolved", object{"requestId": 42})
		}
		_, err = s.approval(context.Background(), q)
		if choice == "expired" || choice == "resolved" {
			if err == nil || len(w.writes) != 0 {
				t.Fatal(choice, err, w.writes)
			}
			continue
		}
		if (err != nil) != (choice == "desktop") {
			t.Fatal(choice, err)
		}
		if choice != "desktop" {
			w.b.forwardDesktop(desktop)
		}
		if _, err := s.approval(context.Background(), q); err == nil || len(w.writes) != 1 {
			t.Fatal(choice, w.writes)
		}
		got := w.writes[0]["result"].(map[string]any)["decision"]
		want := "decline"
		if choice == "allow" {
			want = "accept"
		}
		if got != want {
			t.Fatal(choice, w.writes)
		}
	}
}

func TestDesktopManualReview(t *testing.T) {
	w, s, q := questionFixture()
	flags := object{"sandbox_approval": false, "rules": false, "skill_approval": false, "request_permissions": true, "mcp_elicitations": true}
	settings := object{"activePermissionProfile": object{"id": ":workspace"}, "approvalsReviewer": "user", "approvalPolicy": object{"granular": flags}}
	check := func(want string) {
		t.Helper()
		raw, err := json.Marshal(object{"method": "thread/settings/updated", "params": object{"threadId": q.ID, "threadSettings": settings}})
		if err != nil {
			t.Fatal(err)
		}
		w.b.observe(raw)
		page, err := s.chat(context.Background(), request{ID: q.ID})
		if err != nil || page["permissionMode"] != want {
			t.Fatal(page["permissionMode"], err)
		}
	}
	check("default")
	flags["rules"] = true
	check("")
	flags["rules"] = false
	settings["approvalsReviewer"] = "guardian_subagent"
	check("")
	settings["approvalsReviewer"] = "user"
	settings["approvalPolicy"] = "on-request"
	check("default")
}

func TestDesktopPermissionReview(t *testing.T) {
	w, s, q := questionFixture()
	path := `C:\Users\Test User\Documents\审批 test.tmp`
	profile := object{"fileSystem": object{"read": nil, "write": []string{path}, "entries": []object{
		{"path": object{"type": "path", "path": path}, "access": "write"},
		{"path": object{"type": "path", "path": "D:\\Other"}, "access": "read"},
	}}, "network": object{"enabled": true}}
	w.event(permissionsApproval, object{"itemId": "perm", "permissions": profile, "environmentId": "local", "reason": "Testing"})
	card := w.b.approvals.pending(q.ID, q.TurnID)[0]
	want := "Write access\n" + path + "\n\nRead access\nD:\\Other\n\nNetwork access: enabled\n\nEnvironment: local\n\nReason: Testing"
	if card.Details != want {
		t.Fatal(card.Details)
	}
	q.ItemID = card.ID
	q.Action = "allow"
	if _, err := s.approval(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	original, _ := json.Marshal(profile)
	var expected object
	json.Unmarshal(original, &expected)
	if !reflect.DeepEqual(w.writes[0]["result"], object{"scope": "turn", "permissions": expected}) {
		t.Fatal(w.writes)
	}
	unknown := `{"fileSystem":{"write":["a"],"future":true}}`
	if permissionDetails([]byte(unknown)) != unknown {
		t.Fatal("unknown scope hidden")
	}
	special := `{"fileSystem":{"entries":[{"path":{"type":"special","value":{"kind":"project_roots","subpath":"test data"}},"access":"read"},{"path":{"type":"glob_pattern","pattern":"**/.git"},"access":"deny"}]}}`
	if got := permissionDetails([]byte(special)); got != "Read access\nProject roots (subpath: test data)\n\nDenied paths\nPattern: **/.git" {
		t.Fatal(got)
	}
	w.event(commandApproval, object{"itemId": "cmd", "command": "check", "networkApprovalContext": object{"host": "example.org", "protocol": "https"}, "additionalPermissions": profile})
	cards := w.b.approvals.pending(q.ID, q.TurnID)
	if len(cards) != 1 || !strings.Contains(cards[0].Details, "Network host: example.org\nProtocol: https\n\nWrite access\n"+path) {
		t.Fatal(cards)
	}
}

func TestApprovalScope(t *testing.T) {
	w, s, q := questionFixture()
	w.event(commandApproval, object{"itemId": "cmd", "command": "test", "availableDecisions": []string{"acceptForSession", "decline"}})
	w.event(fileApproval, object{"itemId": "unseen"})
	if len(w.b.approvals.pending(q.ID, q.TurnID)) != 0 {
		t.Fatal("ambiguous approval exposed")
	}
	w.event("item/started", object{"item": object{"type": "fileChange", "id": "f", "changes": []object{{"path": "a", "kind": object{"type": "update", "move_path": "b"}}}}})
	w.event(fileApproval, object{"itemId": "f"})
	if got := w.b.approvals.pending(q.ID, q.TurnID)[0].Details; got != "update a → b" {
		t.Fatal(got)
	}
	w.event("serverRequest/resolved", object{"requestId": 42})
	w.event(permissionsApproval, object{"itemId": "perm", "permissions": object{"network": object{"enabled": true}, "fileSystem": nil}})
	q.ItemID = w.b.approvals.pending(q.ID, q.TurnID)[0].ID
	q.Action = "allow"
	if _, err := s.approval(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	reply := w.writes[0]["result"].(map[string]any)
	if reply["scope"] != "turn" || len(reply["permissions"].(map[string]any)) != 1 {
		t.Fatal(reply)
	}
}

type profileWire struct {
	b            *broker
	state        string
	updates      []object
	requirements object
	profiles     []profileOption
}

func (w *profileWire) Write(line []byte) (int, error) {
	var msg struct {
		ID     string
		Method string
		Params object
	}
	json.Unmarshal(line, &msg)
	result := object{}
	switch msg.Method {
	case "thread/read", "thread/resume":
		if msg.Method == "thread/resume" {
			w.state = "idle"
			result["serviceTier"] = nil
			result["activePermissionProfile"] = object{"id": ":read-only"}
			result["approvalPolicy"] = "on-request"
		}
		result["thread"] = object{"id": chatID, "cwd": "project", "status": object{"type": w.state}}
	case "configRequirements/read":
		result["requirements"] = w.requirements
	case "permissionProfile/list":
		if w.profiles != nil {
			result["data"] = w.profiles
			break
		}
		if msg.Params["cwd"] == "project" {
			result["data"] = []profileOption{{ID: ":workspace", Allowed: true}, {ID: ":danger-full-access"}}
		}
	case "thread/settings/update":
		w.updates = append(w.updates, msg.Params)
	}
	data, _ := json.Marshal(object{"id": msg.ID, "result": result})
	w.b.consume(data)
	return len(line), nil
}

func TestChatPermissionProfile(t *testing.T) {
	w := &profileWire{state: "notLoaded"}
	w.b = newBroker(w)
	s := service{rpc: w.b}
	q := request{ID: chatID}
	read := func(action string) object {
		q.Action = action
		v, err := s.permissions(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if read("")["needsLoad"] != true || w.state != "notLoaded" {
		t.Fatal("implicit load")
	}
	if read("load")["current"] != ":read-only" {
		t.Fatal("missing active profile")
	}
	q.Action = "set"
	q.PreviousProfile = ":read-only"
	q.Profile = ":danger-full-access"
	if _, err := s.permissions(context.Background(), q); err == nil {
		t.Fatal("restricted")
	}
	q.Profile = ":workspace"
	w.state = "active"
	if _, err := s.permissions(context.Background(), q); err == nil {
		t.Fatal("active")
	}
	w.state = "idle"
	read("set")
	if len(w.updates) != 1 || len(w.updates[0]) != 2 || w.updates[0]["threadId"] != chatID || w.updates[0]["permissions"] != ":workspace" {
		t.Fatal(w.updates)
	}
	w.b.observe([]byte(`{"method":"thread/settings/updated","params":{"threadId":"` + chatID + `","threadSettings":{"approvalPolicy":"on-request","activePermissionProfile":{"id":":workspace"}}}}`))
	if _, err := s.permissions(context.Background(), q); err == nil {
		t.Fatal("stale change")
	}
	if read("")["current"] != ":workspace" {
		t.Fatal("missed update")
	}
}

func TestPermissionModes(t *testing.T) {
	ctx := context.Background()
	w := &profileWire{state: "idle", profiles: []profileOption{
		{ID: ":workspace", Allowed: true}, {ID: ":read-only", Allowed: true}, {ID: ":danger-full-access", Allowed: true}, {ID: "custom", Allowed: true},
	}}
	w.b = newBroker(w)
	s := service{rpc: w.b}
	menu, err := s.permissions(ctx, request{Action: "new"})
	if err != nil || len(menu["modes"].([]permissionMode)) != 5 {
		t.Fatal(menu, err)
	}
	for _, tc := range []struct{ id, profile, policy, reviewer string }{
		{"read", ":read-only", "on-request", "user"},
		{"full", ":danger-full-access", "never", "user"},
		{"default", ":workspace", "on-request", "user"},
		{"auto", ":workspace", "on-request", "guardian_subagent"},
	} {
		params, err := s.newChatPermissions(ctx, "project", request{Profile: tc.id})
		if err != nil || params["permissions"] != tc.profile || params["approvalPolicy"] != tc.policy || params["approvalsReviewer"] != tc.reviewer {
			t.Fatal(params, err)
		}
	}
	w.b.accessProfiles.Store(chatID, currentAccess{":workspace", "on-request", "auto_review"})
	if view, err := s.chat(ctx, request{ID: chatID}); err != nil || view["permissionMode"] != "auto" {
		t.Fatal(view, err)
	}
	menu, err = s.permissions(ctx, request{ID: chatID, Action: "modes"})
	if err != nil || menu["current"] != "auto" {
		t.Fatal(menu, err)
	}
	change := request{ID: chatID, Action: "setMode", Profile: "default", PreviousProfile: menu["revision"].(string)}
	if _, err = s.permissions(ctx, change); err != nil || len(w.updates) != 1 || w.updates[0]["approvalsReviewer"] != "user" || w.updates[0]["approvalPolicy"] != "on-request" || w.updates[0]["permissions"] != ":workspace" {
		t.Fatal(w.updates, err)
	}
	w.b.accessProfiles.Store(chatID, currentAccess{":workspace", "on-request", "user"})
	if _, err = s.permissions(ctx, change); err == nil {
		t.Fatal("accepted stale reviewer")
	}
	w.requirements = object{"allowedApprovalsReviewers": []string{"user"}, "allowedApprovalPolicies": []string{"on-request"}}
	w.profiles[1].Allowed = false
	for _, mode := range []string{"auto", "full", "read", "unknown"} {
		if _, err = s.newChatPermissions(ctx, "project", request{Profile: mode}); err == nil {
			t.Fatal("accepted", mode)
		}
	}
	if p, err := s.newChatPermissions(ctx, "project", request{Profile: "profile:custom"}); err != nil || len(p) != 1 || p["permissions"] != "custom" {
		t.Fatal(p, err)
	}
}

// Simulate the local renderer only. The normal pipe, policy and start paths
// still run, including the independent read at submission time.
func preferencePipe(t *testing.T, choices ...string) string {
	t.Helper()
	ln := newQuestionPipe(t)
	go func() {
		for _, choice := range choices {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(5 * time.Second))
			var input editInput
			if json.NewDecoder(c).Decode(&input) == nil && input.ID == "" && input.Composer != nil && input.Composer.PermissionPreference {
				json.NewEncoder(c).Encode(choice)
			}
			c.Close()
		}
	}()
	return ln.Addr().String()
}

func TestComputerDefault(t *testing.T) {
	ctx := context.Background()
	w := &profileWire{profiles: []profileOption{{ID: ":workspace", Allowed: true}, {ID: ":read-only", Allowed: true}, {ID: ":danger-full-access", Allowed: true}, {ID: "work", Allowed: true}}}
	w.b = newBroker(w)
	s := &service{rpc: w.b, workspaceBase: t.TempDir(), questionPipe: preferencePipe(t, "agent:full-access", "agent:read-only", "agent:full-access", "agent:guardian-approvals", "agent:granular", "profile:work", "server-default", "agent:unknown", "agent:full-access")}
	menu, err := s.permissions(ctx, request{Action: "new"})
	if err != nil || menu["defaultMode"] != "full" {
		t.Fatal(menu, err)
	}
	cases := []struct{ profile, want string }{
		{"full", "full"}, // manual choice must not consume the changed preference
		{"", "read"}, {"", "full"}, {"", "auto"}, {"", "default"}, {"", "profile:work"}, {"", ""},
	}
	for i, tc := range cases {
		p, err := s.startParams(ctx, request{Profile: tc.profile})
		if err != nil {
			t.Fatal(i, err)
		}
		if tc.want == "" {
			if p["permissions"] != nil || p["approvalPolicy"] != nil {
				t.Fatal(p)
			}
			continue
		}
		policy, _ := json.Marshal(p["approvalPolicy"])
		info := accessMetadata{ApprovalPolicy: policy, ActivePermissionProfile: &struct{ ID string }{p["permissions"].(string)}}
		info.ApprovalsReviewer, _ = p["approvalsReviewer"].(string)
		if info.access().modeID() != tc.want || i == 4 && info.access().policy != "desktop-ask" {
			t.Fatal(i, p)
		}
	}
	if _, err = s.startParams(ctx, request{}); err == nil {
		t.Fatal("accepted unknown selection")
	}
	w.profiles[2].Allowed = false
	if _, err = s.startParams(ctx, request{}); err == nil {
		t.Fatal("accepted restricted full access")
	}
}

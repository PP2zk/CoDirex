package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Runs against TestDesktop's isolated app-server and loopback Responses fixture.
func checkSessionActions(t *testing.T, ctx context.Context, s *service, project string, waitFor func(string)) {
	t.Helper()
	seq := 0
	next := func() string {
		seq++
		return fmt.Sprintf("aa111111-1111-4111-8111-%012d", seq)
	}
	// Keep generated workspaces in the same disposable test environment.
	s = &service{rpc: s.rpc, workspaceBase: t.TempDir()}
	defaults, err := s.models(ctx, request{Action: "new", ProjectID: project})
	if err != nil || defaults["modelProvider"] != "fixture" || defaults["current"] != "gpt-5.4" {
		t.Fatal("new chat defaults", defaults, err)
	}
	inherited := func(projectID string) string {
		menu, err := s.permissions(ctx, request{Action: "new", ProjectID: projectID})
		if err != nil || menu["defaultMode"] == "" {
			t.Fatal("missing default", menu, err)
		}
		return menu["defaultMode"].(string)
	}
	checkMode := func(id, want string) {
		got, err := s.permissions(ctx, request{ID: id, Action: "modes"})
		if err != nil || got["current"] != want {
			t.Fatal("inherited permission mismatch", want, got, err)
		}
	}
	noProject := inherited("")
	if files, err := os.ReadDir(s.workspaceBase); err != nil || len(files) != 0 {
		t.Fatal("preview created a workspace", err)
	}
	standalone, err := s.session(ctx, request{Action: "create", RequestID: next(), Text: "Revised from phone standalone"})
	if err != nil || standalone["warning"] != nil {
		t.Fatal(standalone, err)
	}
	waitFor("turn/completed")
	checkMode(standalone["id"].(string), noProject)
	expected := inherited(project)
	inheritedChat, err := s.session(ctx, request{Action: "create", RequestID: next(), ProjectID: project, Text: "Revised from phone inherited"})
	if err != nil || inheritedChat["warning"] != nil {
		t.Fatal(inheritedChat, err)
	}
	waitFor("turn/completed")
	checkMode(inheritedChat["id"].(string), expected)
	t.Log("Matched preview with actual standalone and project permissions", noProject, expected)
	// The desktop host preference must win even when the native default is read-only.
	for _, projectID := range []string{"", project} {
		s.questionPipe = preferencePipe(t, "agent:full-access", "agent:full-access")
		mode := inherited(projectID)
		params, err := s.startParams(ctx, request{ProjectID: projectID})
		if err != nil || mode != "full" {
			t.Fatal(mode, err)
		}
		params["ephemeral"] = true
		var result struct{ accessMetadata }
		if err = s.call(ctx, "thread/start", params, &result); err != nil || result.access().modeID() != mode {
			t.Fatal("desktop preference mismatch", result.access(), err)
		}
		t.Log("Desktop preference preview and ephemeral start", mode)
	}
	s.questionPipe = ""
	if standaloneThread, err := s.read(ctx, standalone["id"].(string)); err != nil || standaloneThread.ProjectID != "" {
		t.Fatal("standalone", standaloneThread.ProjectID, err)
	}
	if _, err := s.session(ctx, request{Action: "create", RequestID: next(), ProjectID: "removed", Text: "test"}); err == nil {
		t.Fatal("accepted removed project")
	}
	if _, err := s.session(ctx, request{Action: "rename", ID: standalone["id"].(string), RequestID: next(), Text: "   "}); err == nil {
		t.Fatal("accepted blank title")
	}
	projects, err := s.session(ctx, request{Action: "projects"})
	if err != nil || len(projects["projects"].([]object)) == 0 {
		t.Fatal(projects, err)
	}
	q := request{Action: "create", ProjectID: project, RequestID: next(), Text: "Revised from phone one", Profile: "read", Files: []upload{{Name: "sample.txt", Data: []byte("test")}}}
	for _, option := range defaults["models"].([]modelOption) {
		if option.Default != "" {
			q.Settings = &turnSettings{option.Model, option.Default, "default"}
			q.SettingsProvider = "fixture"
			break
		}
	}
	if q.Settings == nil {
		t.Fatal("no selectable model in fixture catalog")
	}
	row, err := s.session(ctx, q)
	if err != nil || row["warning"] != nil {
		t.Fatal(row, err)
	}
	id := row["id"].(string)
	if _, err := s.session(ctx, q); err == nil {
		t.Fatal("duplicate create")
	}
	waitFor("turn/completed")
	th, err := s.read(ctx, id)
	if err != nil || th.ProjectID != project || th.Model != q.Settings.Model || th.ReasoningEffort != q.Settings.Effort {
		t.Fatal(th.ProjectID, th.Model, th.ReasoningEffort, err)
	}
	permissions, err := s.permissions(ctx, request{Action: "modes", ID: id})
	if err != nil || permissions["current"] != "read" {
		t.Fatal("new chat permissions", permissions, err)
	}
	snapshot, err := s.chat(ctx, request{ID: id})
	if err != nil || !strings.Contains(fmt.Sprint(snapshot["messages"]), "attachments:[sample.txt]") {
		t.Fatal("first turn attachment", snapshot, err)
	}
	first, err := s.latest(ctx, id)
	if err != nil || first.Status != "completed" {
		t.Fatal(first, err)
	}
	if _, err := s.action(ctx, request{Action: "send", ID: id, RequestID: next(), Text: "Revised from phone two"}); err != nil {
		t.Fatal(err)
	}
	waitFor("turn/completed")
	last, err := s.latest(ctx, id)
	if err != nil || last.Status != "completed" || last.ID == first.ID {
		t.Fatal(last, err)
	}
	const title = "Test branch"
	if _, err := s.session(ctx, request{ID: id, RequestID: next(), Action: "rename", Text: title}); err != nil {
		t.Fatal(err)
	}
	var children []string
	for i, boundary := range []turn{first, last} {
		q = request{Action: "branch", ID: id, TurnID: boundary.ID, RequestID: next()}
		branch, err := s.session(ctx, q)
		if err != nil {
			t.Fatal("branch", i, err)
		}
		if _, err := s.session(ctx, q); err == nil {
			t.Fatal("duplicate fork")
		}
		child := branch["id"].(string)
		children = append(children, child)
		want := fmt.Sprintf("%s (%d)", title, i+2)
		if saved, err := s.read(ctx, child); err != nil || saved.Name != want || branch["title"] != want {
			t.Fatalf("branch title %q stored %q want %q: %v", branch["title"], saved.Name, want, err)
		}
		var page struct{ Data []turn }
		if err := s.call(ctx, "thread/turns/list", object{"threadId": child, "itemsView": "notLoaded"}, &page); err != nil || len(page.Data) != i+1 {
			t.Fatal("branch history", i, page, err)
		}
		if _, err := s.action(ctx, request{ID: child, Action: "send", Text: "Revised from phone child", RequestID: next()}); err != nil {
			t.Fatal(err)
		}
		waitFor("turn/completed")
		if original, err := s.latest(ctx, id); err != nil || original.ID != last.ID {
			t.Fatal(original, err)
		}
	}
	if original, err := s.read(ctx, id); err != nil || original.Name != title {
		t.Fatal("source renamed", original.Name, err)
	}
	if got, err := s.branchName(ctx, children[0]); err != nil || got != "Test branch (4)" {
		t.Fatal("nested branch", got, err)
	}
	nested, err := s.session(ctx, request{Action: "branch", ID: children[0], TurnID: first.ID, RequestID: next()})
	if err != nil || nested["title"] != "Test branch (4)" {
		t.Fatal("nested fork", nested, err)
	}
	children = append(children, nested["id"].(string))
	for _, child := range children {
		if _, err := s.session(ctx, request{ID: child, RequestID: next(), Action: "rename", Text: "Branch name"}); err != nil {
			t.Fatal(err)
		}
		if renamed, err := s.read(ctx, child); err != nil || renamed.Name != "Branch name" {
			t.Fatal(renamed.Name, err)
		}
		if _, err := s.session(ctx, request{ID: child, RequestID: next(), Action: "archive"}); err != nil {
			t.Fatal(err)
		}
	}
	// Exercise actual app-server writes only against TestDesktop's disposable CODEX_HOME.
	for _, scope := range []string{"select", "new"} {
		pick := request{Action: scope, RequestID: next(), SettingsProvider: "fixture"}
		if scope == "select" {
			pick.ID = id
		}
		menu, e := s.models(ctx, pick)
		if e != nil {
			t.Fatal(e)
		}
		current := menu["desktopSettings"].(turnSettings)
		pick.Revision = menu["selectionRevision"].(string)
		for _, option := range menu["models"].([]modelOption) {
			if scope == "select" && option.Model != current.Model {
				continue
			}
			for _, effort := range option.Efforts {
				if effort != current.Effort && effort != "persistent" {
					pick.Settings = &turnSettings{option.Model, effort, "default"}
					break
				}
			}
			if pick.Settings != nil {
				break
			}
		}
		if pick.Settings == nil {
			t.Fatal("fixture has no alternate effort", scope, current)
		}
		saved, e := s.applySelection(ctx, pick)
		if e != nil || saved["warning"] != nil {
			t.Fatal(scope, saved, e)
		}
		menu, e = s.models(ctx, pick)
		if e != nil || menu["desktopSettings"].(turnSettings).Effort != pick.Settings.Effort || menu["desktopSettings"].(turnSettings).Model != pick.Settings.Model {
			t.Fatal("effort readback", scope, menu["desktopSettings"], e)
		}
	}
	t.Log("Verified standalone and project creation, inclusive old and latest forks, follow-up isolation, duplicate rejection, rename and archive")
}

type branchFixture struct {
	rpc
	forks int
}

func (f *branchFixture) call(_ context.Context, method string, p object, out any) error {
	var reply object
	switch method {
	case "thread/turns/list":
		reply = object{"data": []turn{{ID: "boundary", Status: "completed"}}}
	case "thread/read":
		reply = object{"thread": thread{ID: fixtureThread, Name: "Demo"}}
	case "thread/list":
		if p["currentAccountOnly"] != nil || p["archived"] != false {
			return fmt.Errorf("branch names must cover all active local chats")
		}
		if p["cursor"] == nil {
			reply = object{"data": []thread{{Name: "Demo (4)"}}, "nextCursor": "more"}
		} else {
			reply = object{"data": []thread{{Name: "Demo (2)"}}}
		}
	case "thread/fork":
		f.forks++
		reply = object{"thread": thread{ID: "33333333-3333-4333-8333-333333333333", Name: "Demo"}}
	case "thread/name/set":
		return fmt.Errorf("rename unavailable")
	default:
		return fmt.Errorf("unexpected call %s", method)
	}
	data, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func TestBranchNamingFailure(t *testing.T) {
	f := new(branchFixture)
	s := service{rpc: f}
	ctx := context.Background()
	if got, err := s.branchName(ctx, fixtureThread); err != nil || got != "Demo (3)" {
		t.Fatal(got, err)
	}
	q := request{ID: fixtureThread, TurnID: "boundary", RequestID: "22222222-2222-4222-8222-222222222222", Action: "branch"}
	row, err := s.session(ctx, q)
	if err != nil || row["warning"] == nil || row["id"] != "33333333-3333-4333-8333-333333333333" || row["title"] != "Demo" {
		t.Fatal(row, err)
	}
	if _, err = s.session(ctx, q); err == nil || f.forks != 1 {
		t.Fatal("repeated fork after rename failure")
	}
}

func TestBranchTitleDisplay(t *testing.T) {
	long := strings.Repeat("项目", 80)
	for _, suffix := range []string{" (2)", " (10)"} {
		row := thread{Name: long + suffix}
		if got := row.view()["title"].(string); !strings.HasSuffix(got, "…"+suffix) || strings.Contains(got, "�") {
			t.Fatal(got)
		}
	}
}

func TestSessionEvents(t *testing.T) {
	b := new(broker)
	list := &liveFeed{state: make(chan struct{}, 1)}
	chat := &liveFeed{id: "a", archived: make(chan struct{}, 1), state: make(chan struct{}, 1)}
	other := &liveFeed{id: "b", archived: make(chan struct{}, 1), state: make(chan struct{}, 1)}
	for _, f := range []*liveFeed{list, chat, other} {
		b.feeds.Store(f, true)
	}
	b.broadcast("a", "thread/name/updated")
	if b.sessionRevision.Load() == 0 || len(chat.state) != 1 || len(other.state) != 0 || len(list.state) != 1 {
		t.Fatal("rename routing")
	}
	<-list.state
	b.broadcast("a", "thread/archived")
	if len(chat.archived) != 1 || len(other.archived) != 0 || len(list.state) != 1 {
		t.Fatal("archive routing")
	}
}

type draftFixture struct {
	modelFixture
	created object
}

func (m *draftFixture) call(ctx context.Context, method string, p object, out any) error {
	switch method {
	case "config/read":
		return json.Unmarshal([]byte(`{"config":{"model_provider":"test","model":"C","model_reasoning_effort":"high","service_tier":"fast"}}`), out)
	case "thread/start":
		m.created = p
		return json.Unmarshal([]byte(`{"thread":{"id":"11111111-1111-4111-8111-111111111111","modelProvider":"test","model":"C"}}`), out)
	}
	return m.modelFixture.call(ctx, method, p, out)
}

func TestNewChatFileOnly(t *testing.T) {
	ctx := context.Background()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	m := &draftFixture{}
	s := &service{rpc: m, workspaceBase: t.TempDir()}
	settings := turnSettings{"C", "high", "fast"}
	defaults, err := s.models(ctx, request{Action: "new"})
	if err != nil || defaults["desktopSettings"] != settings || m.created != nil {
		t.Fatal(defaults, err)
	}
	q := request{Action: "create", RequestID: "22222222-2222-4222-8222-222222222222", Settings: &settings, SettingsProvider: "test", Files: []upload{{Name: "empty.txt"}}}
	if _, err := s.session(ctx, q); err == nil || m.created != nil {
		t.Fatal("invalid file created chat")
	}
	q.Files[0] = upload{Name: "notes.txt", Data: []byte("test")}
	q.SettingsProvider = "stale"
	if _, err := s.session(ctx, q); err == nil || m.created != nil {
		t.Fatal("wrong provider created chat")
	}
	q.SettingsProvider = "test"
	row, err := s.session(ctx, q)
	if err != nil || row["warning"] != nil || m.started["threadId"] != row["id"] || m.started["serviceTierForTurn"] != "fast" || m.started["effort"] != "high" || m.started["model"] != "C" || !strings.Contains(fmt.Sprint(m.started["input"]), "notes.txt") {
		t.Fatal(row, err, m.started)
	}
}

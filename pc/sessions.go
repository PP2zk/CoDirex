package main

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Only IDs and labels leave the computer. Resolve roots again at send time.
func (s *service) sessionProjects(ctx context.Context) (object, error) {
	options := []object{}
	params := object{"limit": 100}
	seen := map[string]bool{}
	for {
		var page struct {
			Data       []struct{ ID, Name string }
			NextCursor string
		}
		if err := s.call(ctx, "project/list", params, &page); err != nil {
			return nil, err
		}
		for _, p := range page.Data {
			if p.ID != "" {
				options = append(options, object{"id": p.ID, "name": p.Name})
			}
		}
		if page.NextCursor == "" {
			return object{"projects": options}, nil
		}
		if seen[page.NextCursor] {
			return nil, errors.New("Invalid project list cursor.")
		}
		seen[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
}

func (s *service) projectRoots(ctx context.Context, id string) ([]string, error) {
	var roots []string
	if id != "" {
		var page struct {
			Project struct {
				ID    string
				Roots []struct{ Path string }
			}
		}
		if err := s.call(ctx, "project/read", object{"projectId": id}, &page); err != nil || page.Project.ID != id {
			return nil, errors.New("Project unavailable. Select a project again.")
		}
		for _, r := range page.Project.Roots {
			if !filepath.IsAbs(r.Path) {
				return nil, errors.New("Project folder unavailable.")
			}
			roots = append(roots, r.Path)
		}
	}
	return roots, nil
}

func (s *service) workspaceParent() (string, error) {
	docs := s.workspaceBase
	if docs == "" {
		path, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
		if err != nil {
			return "", err
		}
		docs = path
	}
	return filepath.Join(docs, "Codex", time.Now().Format("2006-01-02")), nil
}

func workspaceParams(project string, roots []string) object {
	p := object{"historyMode": "paginated", "projectId": nil, "cwd": roots[0], "runtimeWorkspaceRoots": roots}
	if project != "" {
		p["projectId"] = project
	}
	return p
}

// Reading a draft's choices must not create a workspace or a thread.
func (s *service) newChatCwd(ctx context.Context, projectID string) (string, error) {
	roots, err := s.projectRoots(ctx, projectID)
	if len(roots) == 0 {
		return "", err
	}
	return roots[0], nil
}

func (s *service) startParams(ctx context.Context, q request) (object, error) {
	p := object{}
	roots, err := s.projectRoots(ctx, q.ProjectID)
	if err != nil {
		return nil, err
	}
	var cwd string
	if len(roots) > 0 {
		cwd = roots[0]
	}
	if q.Settings != nil {
		t, err := s.newChatDefaults(ctx, cwd)
		if err != nil {
			return nil, err
		}
		if err := s.validateSettings(ctx, t, q); err != nil {
			return nil, err
		}
		p["model"] = q.Settings.Model
		if t.ModelProvider != "" {
			p["modelProvider"] = t.ModelProvider
		}
	}
	if len(roots) == 0 {
		// Do not use the companion's process directory as the workspace.
		base, err := s.workspaceParent()
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(base, 0700); err != nil {
			return nil, err
		}
		dir, err := os.MkdirTemp(base, "chat-")
		if err != nil {
			return nil, err
		}
		roots = []string{dir}
	}
	if q.Profile != "" || s.questionPipe != "" {
		fields, err := s.newChatPermissions(ctx, roots[0], q)
		if err != nil {
			if cwd == "" {
				_ = os.Remove(roots[0]) // Only the empty directory just created.
			}
			return nil, err
		}
		maps.Copy(p, fields)
	}
	maps.Copy(p, workspaceParams(q.ProjectID, roots))
	return p, nil
}

var branchSuffix = regexp.MustCompile(" [(]([2-9]|[1-9][0-9]+)[)]$")

// Use the account's active title index, without loading other chats' history.
func (s *service) branchName(ctx context.Context, id string) (string, error) {
	source, err := s.read(ctx, id)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(source.Name) == "" {
		_, source.Preview = splitFileContext(source.Preview)
	}
	title := source.title()
	title = strings.NewReplacer("\r", " ", "\n", " ").Replace(title)
	// Leave room under the rename limit for an ellipsis and a decimal counter.
	base := clip(branchSuffix.ReplaceAllString(title, ""), 1000)
	params := object{"searchTerm": base, "currentAccountOnly": true, "useStateDbOnly": true, "modelProviders": []string{}, "limit": 100}
	used := map[string]bool{title: true}
	seen := map[string]bool{}
	for {
		var page threadPage
		if err := s.call(ctx, "thread/list", params, &page); err != nil {
			return "", err
		}
		for _, row := range page.Data {
			used[row.title()] = true
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		next := *page.NextCursor
		if seen[next] {
			return "", errors.New("Desktop repeated a search cursor.")
		}
		seen[next] = true
		params["cursor"] = next
	}
	// Preserve literal titles such as "Report (2026)" without an unsuffixed sibling.
	if !used[base] {
		base = clip(title, 1000)
	}
	for n := 2; ; n++ {
		candidate := base + " (" + strconv.Itoa(n) + ")"
		if !used[candidate] {
			return candidate, nil
		}
	}
}

func (s *service) completedBoundary(ctx context.Context, id, boundary string) error {
	p := object{"threadId": id, "limit": 100, "itemsView": "notLoaded", "sortDirection": "desc"}
	seen := map[string]bool{}
	for {
		var page struct {
			Data       []turn
			NextCursor string
		}
		if err := s.call(ctx, "thread/turns/list", p, &page); err != nil {
			return err
		}
		for _, tr := range page.Data {
			if tr.ID == boundary && tr.Status == "completed" {
				return nil
			}
		}
		if page.NextCursor == "" || seen[page.NextCursor] {
			return errors.New("Choose a completed reply still in this chat.")
		}
		seen[page.NextCursor] = true
		p["cursor"] = page.NextCursor
	}
}

func (s *service) session(ctx context.Context, q request) (object, error) {
	if q.Action == "projects" {
		return s.sessionProjects(ctx)
	}
	if !uuid.MatchString(q.RequestID) {
		return nil, errors.New("Missing request ID.")
	}
	s.actions.Lock()
	defer s.actions.Unlock()
	if s.seen == nil {
		s.seen = map[string]time.Time{}
	}
	for id, at := range s.seen {
		if time.Since(at) > 30*time.Minute {
			delete(s.seen, id)
		}
	}
	if _, ok := s.seen[q.RequestID]; ok {
		return nil, errors.New("Already submitted. Check Recent chats.")
	}
	if q.Action != "create" && !uuid.MatchString(q.ID) {
		return nil, errors.New("Invalid chat ID.")
	}
	if s.editing != "" && s.editing == q.ID {
		return nil, errors.New("Wait for the pending edit.")
	}
	p := object{"threadId": q.ID}
	var method, branchTitle string
	switch q.Action {
	case "rename":
		name := strings.TrimSpace(q.Text)
		if name == "" || len(name) > 1024 || strings.ContainsAny(name, "\r\n") {
			return nil, errors.New("Enter a short, single-line name.")
		}
		method = "thread/name/set"
		p["name"] = name
	case "archive":
		th, err := s.read(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		if th.Status.Type != "idle" && th.Status.Type != "notLoaded" {
			return nil, errors.New("Wait for this chat to finish before archiving it.")
		}
		method = "thread/archive"
	case "branch":
		if q.TurnID == "" {
			return nil, changed
		}
		if err := s.completedBoundary(ctx, q.ID, q.TurnID); err != nil {
			return nil, err
		}
		var err error
		branchTitle, err = s.branchName(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		method = "thread/fork"
		p["lastTurnId"] = q.TurnID
		p["excludeTurns"] = true
		p["deferGoalContinuation"] = true
	case "create":
		if (strings.TrimSpace(q.Text) == "" && len(q.Files) == 0) || len(q.Text) > 64<<10 {
			return nil, errors.New("Enter a message up to 64 KB.")
		}
		if err := validateUploads(q); err != nil {
			return nil, err
		}
		var err error
		p, err = s.startParams(ctx, q)
		if err != nil {
			return nil, err
		}
		method = "thread/start"
	default:
		return nil, errors.New("Unknown session action.")
	}
	s.seen[q.RequestID] = time.Now()
	var result struct{ Thread thread }
	if err := s.call(ctx, method, p, &result); err != nil {
		return nil, err
	}
	if q.Action == "archive" || q.Action == "rename" {
		return object{"ok": true}, nil
	}
	th := result.Thread
	if !uuid.MatchString(th.ID) || th.ID == q.ID {
		return nil, errors.New("Unable to confirm the new chat. Check Recent chats.")
	}
	if q.Action == "branch" {
		// The fork already exists. Return its identity even if naming fails.
		if err := s.call(ctx, "thread/name/set", object{"threadId": th.ID, "name": branchTitle}, nil); err != nil {
			view := th.view()
			view["warning"] = "Branch created. Check its name in Recent chats."
			return view, nil
		}
		th.Name = branchTitle
	}
	view := th.view()
	if q.Action == "create" {
		if th.ProjectID != q.ProjectID {
			return nil, errors.New("Project assignment changed. Message not sent. Check Recent chats.")
		}
		if provider, ok := p["modelProvider"].(string); ok && provider != th.ModelProvider {
			return nil, errors.New("The provider changed. Message not sent. Check Recent chats.")
		}
		q.ID = th.ID
		start := object{"threadId": th.ID, "clientUserMessageId": q.RequestID, "input": []object{{"type": "text", "text": q.Text, "text_elements": []any{}}}}
		if err := s.applyMessageOptions(ctx, th, q, start); err != nil {
			return nil, err
		}
		if err := s.call(ctx, "turn/start", start, nil); err != nil {
			view["warning"] = "Chat created. Check whether the first message arrived before retrying."
		} else if s.questionPipe != "" && th.Name == "" && strings.TrimSpace(q.Text) != "" {
			go s.initialTitle(th, q.Text)
		}
	}
	return view, nil
}

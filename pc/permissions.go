package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sync"
)

type accessMetadata struct {
	ActivePermissionProfile *struct{ ID string }
	ApprovalPolicy          json.RawMessage
	ApprovalsReviewer       string
}
type profileOption struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Allowed     bool   `json:"allowed"`
}
type currentAccess struct{ profile, policy, reviewer string }

func (b *broker) rememberProfile(id string, info accessMetadata) {
	if info.ApprovalPolicy == nil {
		return
	}
	b.accessProfiles.Store(id, info.access())
}

func (info accessMetadata) access() currentAccess {
	v := currentAccess{reviewer: info.ApprovalsReviewer}
	if info.ActivePermissionProfile != nil {
		v.profile = info.ActivePermissionProfile.ID
	}
	if json.Unmarshal(info.ApprovalPolicy, &v.policy) != nil {
		v.policy = "custom"
		// Keep the desktop preset distinct from on-request for stale-update checks.
		var policy map[string]map[string]any
		if json.Unmarshal(info.ApprovalPolicy, &policy) == nil && len(policy) == 1 {
			flags := policy["granular"]
			if _, exists := flags["skill_approval"]; flags != nil && !exists {
				flags["skill_approval"] = false
			}
			if maps.Equal(flags, map[string]any{
				"sandbox_approval": false, "rules": false, "skill_approval": false,
				"request_permissions": true, "mcp_elicitations": true,
			}) {
				v.policy = "desktop-ask"
			}
		}
	}
	return v
}

func (s *service) profiles(ctx context.Context, cwd string) ([]profileOption, error) {
	params := object{"limit": 100}
	if cwd != "" {
		params["cwd"] = cwd
	}
	var out []profileOption
	seen := map[string]bool{}
	for {
		var page struct {
			Data       []profileOption
			NextCursor string
		}
		if err := s.call(ctx, "permissionProfile/list", params, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Data...)
		if page.NextCursor == "" {
			return out, nil
		}
		if seen[page.NextCursor] {
			return nil, errors.New("Repeated permission profile cursor.")
		}
		seen[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
}

// The desktop distinguishes manual and automatic approval within the same sandbox.
type permissionMode struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Allowed     bool   `json:"allowed"`
	access      currentAccess
}

func (v currentAccess) canonical() currentAccess {
	if v.reviewer == "auto_review" {
		v.reviewer = "guardian_subagent"
	}
	return v
}

func standardModes() []permissionMode {
	return []permissionMode{
		{"default", "Default permissions", "Run in the workspace sandbox. Ask you for elevated access.", false, currentAccess{":workspace", "on-request", "user"}},
		{"auto", "Auto-review", "Automatically review requests for elevated access.", false, currentAccess{":workspace", "on-request", "guardian_subagent"}},
		{"read", "Read only", "Require approval to edit files or run restricted commands.", false, currentAccess{":read-only", "on-request", "user"}},
		{"full", "Full access", "Allow unrestricted file and network access without approval.", false, currentAccess{":danger-full-access", "never", "user"}},
	}
}

func (v currentAccess) modeID() string {
	if v == (currentAccess{":workspace", "desktop-ask", "user"}) {
		return "default"
	}
	for _, m := range standardModes() {
		if v.canonical() == m.access {
			return m.ID
		}
	}
	switch v.profile {
	case "", ":workspace", ":danger-full-access", ":read-only":
		return ""
	default:
		return "profile:" + v.profile
	}
}

func (b *broker) permissionMode(id string) string {
	if raw, ok := b.accessProfiles.Load(id); ok {
		return raw.(currentAccess).modeID()
	}
	return ""
}

func (s *service) permissionModes(ctx context.Context, cwd string) ([]permissionMode, error) {
	profiles, err := s.profiles(ctx, cwd)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Requirements struct {
			AllowedApprovalPolicies   []json.RawMessage
			AllowedApprovalsReviewers []string
		}
	}
	if err := s.call(ctx, "configRequirements/read", nil, &cfg); err != nil {
		return nil, err
	}
	modes := standardModes()
	rules := cfg.Requirements
	for i := range modes {
		m := &modes[i]
		if rules.AllowedApprovalPolicies != nil && !slices.ContainsFunc(rules.AllowedApprovalPolicies, func(raw json.RawMessage) bool {
			var policy string
			return json.Unmarshal(raw, &policy) == nil && policy == m.access.policy
		}) {
			continue
		}
		if reviewers := rules.AllowedApprovalsReviewers; reviewers != nil && !slices.Contains(reviewers, m.access.reviewer) {
			if m.ID != "auto" || !slices.Contains(reviewers, "auto_review") {
				continue
			}
			m.access.reviewer = "auto_review"
		}
		m.Allowed = slices.ContainsFunc(profiles, func(p profileOption) bool { return p.ID == m.access.profile && p.Allowed })
	}
	for _, p := range profiles {
		if p.ID != "" && p.ID != ":workspace" && p.ID != ":read-only" && p.ID != ":danger-full-access" {
			modes = append(modes, permissionMode{"profile:" + p.ID, p.ID, p.Description, p.Allowed, currentAccess{profile: p.ID}})
		}
	}
	return modes, nil
}

func modeParams(modes []permissionMode, id string) (object, error) {
	for _, m := range modes {
		if m.ID == id && m.Allowed {
			p := object{"permissions": m.access.profile}
			if m.access.policy != "" {
				p["approvalPolicy"] = m.access.policy
				p["approvalsReviewer"] = m.access.reviewer
			}
			return p, nil
		}
	}
	return nil, errors.New("Permission mode unavailable or restricted by policy.")
}

func (s *service) newChatPermissions(ctx context.Context, cwd, profile string) (object, error) {
	modes, err := s.permissionModes(ctx, cwd)
	if err != nil {
		return nil, err
	}
	return modeParams(modes, profile)
}

// thread/read does not report the permission profile. Use the server's
// start/resume/settings metadata; never infer it from global configuration.
func (s *service) permissions(ctx context.Context, q request) (object, error) {
	if q.Action == "new" {
		roots, err := s.projectRoots(ctx, q.ProjectID)
		if err != nil {
			return nil, err
		}
		if len(roots) == 0 {
			base, err := s.workspaceParent()
			if err != nil {
				return nil, err
			}
			roots = []string{filepath.Join(base, "chat-"+rand.Text())}
		}
		modes, err := s.permissionModes(ctx, roots[0])
		if err != nil {
			return nil, err
		}
		return object{"modes": modes, "idle": true, "defaultMode": s.previewMode(ctx, q.ProjectID, roots)}, nil
	}
	b, ok := s.rpc.(*broker)
	if !ok {
		return nil, errors.New("Permission settings require the desktop companion.")
	}
	t, err := s.read(ctx, q.ID)
	if err != nil {
		return nil, err
	}
	value, known := b.accessProfiles.Load(t.ID)
	if t.Status.Type == "notLoaded" || !known {
		if q.Action != "load" && q.Action != "loadModes" {
			return object{"needsLoad": true}, nil
		}
		if t.Status.Type != "idle" && t.Status.Type != "notLoaded" {
			return nil, errors.New("Wait until this chat is idle.")
		}
		var result struct {
			Thread thread
			accessMetadata
		}
		if err := s.call(ctx, "thread/resume", object{"threadId": q.ID, "excludeTurns": true}, &result); err != nil {
			return nil, err
		}
		if result.Thread.ID != q.ID {
			return nil, changed
		}
		t = result.Thread
		value, known = b.accessProfiles.Load(q.ID)
		if !known {
			return nil, errors.New("Desktop did not report permissions.")
		}
	}
	v := value.(currentAccess)
	if q.Action == "modes" || q.Action == "loadModes" || q.Action == "setMode" {
		modes, err := s.permissionModes(ctx, t.Cwd)
		if err != nil {
			return nil, err
		}
		current := v.modeID()
		revision, _ := json.Marshal([]string{v.profile, v.policy, v.reviewer})
		if q.Action == "setMode" {
			if t.Status.Type != "idle" {
				return nil, errors.New("Wait until this chat is idle.")
			}
			params, err := modeParams(modes, q.Profile)
			if err != nil {
				return nil, err
			}
			if now, _ := b.accessProfiles.Load(q.ID); string(revision) != q.PreviousProfile || now != value {
				return nil, changed
			}
			params["threadId"] = q.ID
			if err := s.call(ctx, "thread/settings/update", params, nil); err != nil {
				return nil, err
			}
			return object{"ok": true}, nil
		}
		return object{"modes": modes, "current": current, "revision": string(revision), "idle": t.Status.Type == "idle"}, nil
	}
	// Older paired phones only request sandbox changes. Preserve the approval policy.
	profiles, err := s.profiles(ctx, t.Cwd)
	if err != nil {
		return nil, err
	}
	if q.Action == "set" {
		if t.Status.Type != "idle" {
			return nil, errors.New("Wait until this chat is idle.")
		}
		allowed := false
		for _, profile := range profiles {
			if profile.ID == q.Profile && profile.Allowed {
				allowed = true
			}
		}
		if !allowed || q.Profile == "" {
			return nil, errors.New("Profile unavailable or restricted by policy.")
		}
		if now, _ := b.accessProfiles.Load(q.ID); v.profile != q.PreviousProfile || now != value {
			return nil, changed
		}
		if err := s.call(ctx, "thread/settings/update", object{"threadId": q.ID, "permissions": q.Profile}, nil); err != nil {
			return nil, err
		}
		return object{"ok": true}, nil
	}
	return object{"profiles": profiles, "current": v.profile, "policy": v.policy, "idle": t.Status.Type == "idle"}, nil
}

type approvalCard struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Details string `json:"details"`
}
type approvalEntry struct {
	approvalCard
	thread, turn string
	allow, deny  object
}
type fileKey struct{ thread, turn, item string }
type approvalState struct {
	sync.Mutex
	requests map[string]approvalEntry
	files    map[fileKey]string
	answered []string
}

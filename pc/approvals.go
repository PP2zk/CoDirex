package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const commandApproval = "item/commandExecution/requestApproval"
const fileApproval = "item/fileChange/requestApproval"
const permissionsApproval = "item/permissions/requestApproval"

// Format the review copy only. Keep the original payload for the reply.
// Preserve the entire request if a newer schema has fields we don't understand.
func permissionDetails(raw []byte) string {
	var profile struct {
		Network    *struct{ Enabled *bool }
		FileSystem *struct {
			Read, Write      []string
			GlobScanMaxDepth *int
			Entries          []struct {
				Access string
				Path   struct {
					Type, Path, Pattern string
					Value               *struct{ Kind, Path, Subpath string }
				}
			}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&profile) != nil {
		return string(raw)
	}
	var sections []string
	if fs := profile.FileSystem; fs != nil {
		paths := map[string][]string{"read": fs.Read, "write": fs.Write}
		for _, entry := range fs.Entries {
			p := entry.Path
			var target string
			switch p.Type {
			case "path":
				target = p.Path
			case "glob_pattern":
				target = "Pattern: " + p.Pattern
			case "special":
				if p.Value == nil || p.Value.Path != "" {
					return string(raw)
				}
				target = map[string]string{
					"root": "Filesystem root", "minimal": "Minimal system paths",
					"project_roots": "Project roots", "tmpdir": "Temporary directory", "slash_tmp": "/tmp",
				}[p.Value.Kind]
				if target == "" {
					return string(raw)
				}
				if p.Value.Subpath != "" {
					target += " (subpath: " + p.Value.Subpath + ")"
				}
			default:
				return string(raw)
			}
			switch entry.Access {
			case "read", "write", "deny":
				paths[entry.Access] = append(paths[entry.Access], target)
			default:
				return string(raw)
			}
		}
		for _, group := range []struct{ key, title string }{{"write", "Write access"}, {"read", "Read access"}, {"deny", "Denied paths"}} {
			seen := map[string]bool{}
			lines := []string{group.title}
			for _, path := range paths[group.key] {
				if path == "" || strings.ContainsAny(path, "\r\n") {
					return string(raw)
				}
				if !seen[path] {
					lines = append(lines, path)
					seen[path] = true
				}
			}
			if len(lines) > 1 {
				sections = append(sections, strings.Join(lines, "\n"))
			}
		}
		if fs.GlobScanMaxDepth != nil {
			sections = append(sections, fmt.Sprintf("Maximum glob depth: %d", *fs.GlobScanMaxDepth))
		}
	}
	if n := profile.Network; n != nil && n.Enabled != nil {
		label := "Network access: disabled"
		if *n.Enabled {
			label = "Network access: enabled"
		}
		sections = append(sections, label)
	}
	if len(sections) == 0 {
		return string(raw)
	}
	return strings.Join(sections, "\n\n")
}

func (s *approvalState) observe(method, thread, turn, head, kind, item string, line []byte) (pending bool) {
	switch method {
	case "turn/started", "turn/completed", "thread/closed", "thread/archived", "thread/reverted":
		s.Lock()
		defer s.Unlock()
		expired := func(id, tid string) bool {
			if id != thread {
				return false
			}
			if method == "turn/completed" {
				return tid == head
			}
			return method != "turn/started" || tid != head
		}
		for key, a := range s.requests {
			if expired(a.thread, a.turn) {
				delete(s.requests, key)
			}
		}
		for k := range s.files {
			if expired(k.thread, k.turn) {
				delete(s.files, k)
			}
		}
		return
	case "item/started":
		if kind != "fileChange" || item == "" {
			return
		}
		var v struct {
			Params struct {
				Item struct {
					Changes []struct {
						Path string
						Kind struct {
							Type     string
							MovePath string `json:"move_path"`
						}
					}
				}
			}
		}
		if json.Unmarshal(line, &v) != nil {
			return
		}
		var paths []string
		for _, c := range v.Params.Item.Changes {
			if c.Path == "" {
				return
			}
			path := c.Kind.Type + " " + c.Path
			if c.Kind.MovePath != "" {
				path += " → " + c.Kind.MovePath
			}
			paths = append(paths, path)
		}
		s.Lock()
		defer s.Unlock()
		if s.files == nil {
			s.files = map[fileKey]string{}
		}
		s.files[fileKey{thread, turn, item}] = strings.Join(paths, "\n")
		return
	case commandApproval, fileApproval, permissionsApproval, "serverRequest/resolved":
	default:
		return
	}
	var r struct {
		ID     json.RawMessage
		Params struct {
			RequestID                                                    json.RawMessage
			ItemID, Kind, Reason, Command, GrantRoot, EnvironmentID, Cwd string
			NetworkApprovalContext, AdditionalPermissions, Permissions   json.RawMessage
			AvailableDecisions                                           []json.RawMessage
		}
	}
	if json.Unmarshal(line, &r) != nil {
		return
	}
	p := r.Params
	s.Lock()
	defer s.Unlock()
	if method == "serverRequest/resolved" {
		if key := string(p.RequestID); s.requests[key].thread == thread {
			delete(s.requests, key)
		}
		return
	}
	key := string(r.ID)
	if key == "" || key == "null" || p.ItemID == "" || turn == "" || !uuid.MatchString(thread) {
		return
	}
	if _, exists := s.requests[key]; exists {
		return
	}
	a := approvalEntry{thread: thread, turn: turn, allow: object{"decision": "accept"}, deny: object{"decision": "decline"}}
	a.ID = rand.Text()
	switch method {
	case commandApproval:
		if p.Kind != "" && p.Kind != "command" || strings.TrimSpace(p.Command) == "" {
			return
		}
		if p.AvailableDecisions != nil {
			allow, deny := false, false
			for _, d := range p.AvailableDecisions {
				allow = allow || string(d) == `"accept"`
				deny = deny || string(d) == `"decline"`
			}
			if !allow || !deny {
				return
			}
		}
		a.Title = "Run command once?"
		a.Details = p.Command
		if p.Cwd != "" {
			a.Details += "\n\nIn: " + p.Cwd
		}
		if p.EnvironmentID != "" {
			a.Details += "\nEnvironment: " + p.EnvironmentID
		}
		if raw := p.NetworkApprovalContext; len(raw) > 0 && string(raw) != "null" {
			var network map[string]string
			if json.Unmarshal(raw, &network) == nil && len(network) == 2 && network["host"] != "" && network["protocol"] != "" {
				a.Details += "\n\nNetwork host: " + network["host"] + "\nProtocol: " + network["protocol"]
			} else {
				a.Details += "\n\n" + string(raw)
			}
		}
		if raw := p.AdditionalPermissions; len(raw) > 0 && string(raw) != "null" {
			a.Details += "\n\n" + permissionDetails(raw)
		}
	case fileApproval:
		a.Title = "Allow file changes once?"
		a.Details = s.files[fileKey{thread, turn, p.ItemID}]
		if a.Details == "" {
			return
		}
		if p.GrantRoot != "" {
			a.Details += "\n\nRequested root: " + p.GrantRoot
		}
	case permissionsApproval:
		var requested map[string]json.RawMessage
		if json.Unmarshal(p.Permissions, &requested) != nil {
			return
		}
		for k, v := range requested {
			if k != "network" && k != "fileSystem" {
				return
			}
			if string(v) == "null" {
				delete(requested, k)
			}
		}
		if len(requested) == 0 {
			return
		}
		text, _ := json.MarshalIndent(requested, "", "  ")
		a.Title = "Allow for this turn?"
		if len(text) > 32<<10 {
			return
		}
		a.Details = permissionDetails(text)
		if p.EnvironmentID != "" {
			a.Details += "\n\nEnvironment: " + p.EnvironmentID
		}
		a.allow = object{"scope": "turn", "permissions": requested}
		a.deny = object{"scope": "turn", "permissions": object{}}
	}
	if p.Reason != "" {
		a.Details += "\n\nReason: " + p.Reason
	}
	if len(a.Details) > 32<<10 {
		return
	}
	if s.requests == nil {
		s.requests = map[string]approvalEntry{}
	}
	s.answered = slices.DeleteFunc(s.answered, func(id string) bool { return id == key })
	s.requests[key] = a
	return true
}

func (s *approvalState) pending(thread, turn string) []approvalCard {
	s.Lock()
	defer s.Unlock()
	var out []approvalCard
	for _, a := range s.requests {
		if a.thread == thread && a.turn == turn {
			out = append(out, a.approvalCard)
		}
	}
	slices.SortFunc(out, func(a, b approvalCard) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (s *approvalState) desktopAnswered(key string) (string, bool) {
	s.Lock()
	defer s.Unlock()
	thread := s.requests[key].thread
	delete(s.requests, key)
	return thread, slices.Contains(s.answered, key)
}

var approvalExpired = errors.New("This approval has expired or was already answered.")

func (s *service) approval(ctx context.Context, q request) (object, error) {
	b, ok := s.rpc.(*broker)
	if !ok || !uuid.MatchString(q.ID) || q.TurnID == "" || q.ItemID == "" || (q.Action != "allow" && q.Action != "deny") {
		return nil, approvalExpired
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	state := &b.approvals
	state.Lock()
	for key, a := range state.requests {
		if a.thread != q.ID || a.turn != q.TurnID || a.ID != q.ItemID {
			continue
		}
		result := a.deny
		if q.Action == "allow" {
			result = a.allow
		}
		id := json.RawMessage(key)
		line, err := json.Marshal(object{"id": id, "result": result})
		if err != nil {
			state.Unlock()
			return nil, err
		}
		delete(state.requests, key)
		state.answered = append(state.answered, key)
		if len(state.answered) > 256 {
			state.answered = state.answered[1:]
		}
		state.Unlock()
		if err := b.send(append(line, '\n')); err != nil {
			return nil, err
		}
		b.broadcast(q.ID, "serverRequest/resolved")
		return object{"ok": true}, nil
	}
	state.Unlock()
	return nil, approvalExpired
}

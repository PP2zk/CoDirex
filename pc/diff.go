package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

type fileUpdate struct {
	Path, Diff string
	Kind       struct {
		Type string
		Move string `json:"move_path"`
	}
}
type patch struct {
	Path    string `json:"path"`
	Text    string `json:"text"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Known   bool   `json:"known"`
}
type diffReport struct {
	Files []patch
	Note  string
}

const diffLimit = 2 << 20

func (r *diffReport) summary() object {
	if r == nil {
		return nil
	}
	if len(r.Files) == 0 && r.Note == "" {
		return nil
	}
	total := object{"count": len(r.Files)}
	plus, minus := 0, 0
	known := len(r.Files) > 0
	for _, f := range r.Files {
		plus += f.Added
		minus += f.Removed
		known = known && f.Known
	}
	if known {
		total["added"] = plus
		total["removed"] = minus
	}
	if r.Note != "" {
		total["note"] = r.Note
	}
	return total
}

type diffKey struct{ thread, turn string }
type diffSnapshot struct {
	raw      string
	at       time.Time
	tooLarge bool
}
type diffCache struct {
	sync.Mutex
	data map[diffKey]diffSnapshot
	size int
}

// Each notification replaces the entire turn. An empty snapshot means the
// changes were undone, and must suppress older fileChange items.
func (c *diffCache) replace(id, tr, raw string) {
	c.Lock()
	defer c.Unlock()
	k := diffKey{id, tr}
	if c.data == nil {
		c.data = make(map[diffKey]diffSnapshot)
	}
	c.size -= len(c.data[k].raw)
	delete(c.data, k)
	d := diffSnapshot{at: time.Now(), tooLarge: len(raw) > diffLimit}
	if !d.tooLarge {
		d.raw = raw
	}
	for len(c.data) >= 128 || c.size+len(d.raw) > 8<<20 {
		var oldest diffKey
		var at time.Time
		for key, v := range c.data {
			if at.IsZero() || v.at.Before(at) {
				oldest = key
				at = v.at
			}
		}
		c.size -= len(c.data[oldest].raw)
		delete(c.data, oldest)
	}
	c.data[k] = d
	c.size += len(d.raw)
}
func (s *service) liveDiff(id, tr string) *diffReport {
	b, ok := s.rpc.(*broker)
	if !ok {
		return nil
	}
	c := &b.diffs
	c.Lock()
	d, ok := c.data[diffKey{id, tr}]
	c.Unlock()
	if !ok {
		return nil
	}
	if d.tooLarge {
		return &diffReport{Note: "Diff too large. Open it on your computer."}
	}
	return parseSnapshot(d.raw)
}
func (s *service) summary(id, tr string, saved object) object {
	if r := s.liveDiff(id, tr); r != nil {
		return r.summary()
	}
	return saved
}

func cleanPath(p string) string {
	p = strings.TrimSpace(strings.SplitN(p, "\t", 2)[0])
	if u, err := strconv.Unquote(p); err == nil {
		p = u
	}
	return p
}
func parseSnapshot(raw string) *diffReport {
	r := &diffReport{}
	if strings.TrimSpace(raw) == "" {
		return r
	}
	if !strings.HasPrefix(raw, "diff --git ") {
		raw = "diff --git \n" + raw
	}
	for _, chunk := range strings.Split("\n"+raw, "\ndiff --git ")[1:] {
		if len(r.Files) >= 1024 {
			return &diffReport{Note: "Too many files. Open the diff on your computer."}
		}
		header, body, _ := strings.Cut(chunk, "\n")
		before, after, _ := strings.Cut(header, " b/")
		before = strings.TrimPrefix(before, "a/")
		var from, to string
		binary := false
		for lines := body; len(lines) > 0; {
			var l string
			l, lines, _ = strings.Cut(lines, "\n")
			if strings.HasPrefix(l, "@@ ") {
				break
			}
			switch {
			case strings.HasPrefix(l, "--- "):
				before = strings.TrimPrefix(cleanPath(l[4:]), "a/")
			case strings.HasPrefix(l, "+++ "):
				after = strings.TrimPrefix(cleanPath(l[4:]), "b/")
			case strings.HasPrefix(l, "rename from "):
				from = cleanPath(l[12:])
			case strings.HasPrefix(l, "rename to "):
				to = cleanPath(l[10:])
			case strings.HasPrefix(l, "Binary files "), l == "GIT binary patch":
				binary = true
			}
		}
		path := after
		if path == "" || path == "/dev/null" {
			path = before
		}
		if from != "" && to != "" {
			path = from + " → " + to
		}
		if path == "" {
			return &diffReport{Note: "Diff format unavailable on this phone."}
		}
		f := patch{Path: path, Text: body}
		if binary {
			f.Text = "Binary file changed."
		} else {
			f.count()
			if from != "" && to != "" && !strings.Contains(body, "@@ ") {
				f.Known = true
			}
		}
		r.Files = append(r.Files, f)
	}
	return r
}

// Count only hunk bodies. Header-looking source lines are valid additions.
func (f *patch) count() {
	for lines := f.Text; len(lines) > 0; {
		var l string
		l, lines, _ = strings.Cut(lines, "\n")
		if strings.HasPrefix(l, "@@ ") {
			f.Known = true
			continue
		}
		if f.Known && len(l) > 0 {
			switch l[0] {
			case '+':
				f.Added++
			case '-':
				f.Removed++
			}
		}
	}
}

type savedChanges struct {
	groups  [][]fileUpdate
	size    int
	missing bool
}

func (s *savedChanges) observe(i item) {
	if i.Type != "fileChange" || i.Status != "completed" {
		return
	}
	if len(i.Changes) == 0 {
		s.missing = true
	}
	for _, change := range i.Changes {
		s.size += len(change.Path) + len(change.Diff) + len(change.Kind.Move) + 128
	}
	if s.size <= diffLimit {
		s.groups = append(s.groups, i.Changes)
	}
}
func (s *savedChanges) report() *diffReport {
	if s.size > diffLimit {
		return &diffReport{Note: "Diff too large. Open it on your computer."}
	}
	r := &diffReport{}
	if s.missing {
		return &diffReport{Note: "Historical diff unavailable."}
	}
	paths := map[string]int{}
	pieces := map[int][]string{}
	for n := len(s.groups) - 1; n >= 0; n-- {
		for _, c := range s.groups[n] {
			path := c.Path
			if path == "" {
				return &diffReport{Note: "Historical diff unavailable."}
			}
			f := patch{Path: path, Text: c.Diff}
			if c.Kind.Move != "" {
				f.Path += " → " + c.Kind.Move
			}
			switch c.Kind.Type {
			case "add", "delete":
				if strings.IndexByte(c.Diff, 0) >= 0 {
					f.Text = "Binary file changed."
					break
				}
				prefix := "+"
				if c.Kind.Type == "delete" {
					prefix = "-"
				}
				if c.Diff != "" {
					f.Text = prefix + strings.ReplaceAll(strings.TrimSuffix(c.Diff, "\n"), "\n", "\n"+prefix)
					lines := strings.Count(f.Text, "\n") + 1
					if prefix == "+" {
						f.Added = lines
					} else {
						f.Removed = lines
					}
				} else {
					f.Text = "Empty file."
				}
				f.Known = true
			case "update":
				f.count()
				if f.Text == "" && c.Kind.Move != "" {
					f.Text = "Renamed"
					f.Known = true
				}
			}
			if f.Text == "" {
				f.Text = "Historical diff unavailable."
			}
			index, exists := paths[path]
			if exists {
				prior := &r.Files[index]
				if pieces[index] == nil {
					pieces[index] = []string{prior.Text}
				}
				pieces[index] = append(pieces[index], f.Text)
				prior.Known = false
				if c.Kind.Move != "" {
					prior.Path += " → " + c.Kind.Move
				}
				r.Note = "Multiple saved patches are shown in order. Net line counts are unavailable."
			} else {
				if len(r.Files) >= 1024 {
					return &diffReport{Note: "Too many files. Open the diff on your computer."}
				}
				index = len(r.Files)
				paths[path] = index
				r.Files = append(r.Files, f)
			}
			if c.Kind.Move != "" {
				delete(paths, path)
				paths[c.Kind.Move] = index
			}
		}
	}
	for i, p := range pieces {
		r.Files[i].Text = strings.Join(p, "\n\n")
	}
	return r
}

func (s *service) turnDiff(ctx context.Context, q request) (object, error) {
	if !uuid.MatchString(q.ID) || q.TurnID == "" {
		return nil, changed
	}
	if _, err := s.read(ctx, q.ID); err != nil {
		return nil, err
	}
	r := s.liveDiff(q.ID, q.TurnID)
	if r == nil {
		var saved savedChanges
		if _, err := s.appendTurn(ctx, q.ID, q.TurnID, nil, saved.observe); err != nil {
			return nil, err
		}
		r = saved.report()
	}
	if len(r.Files) == 0 {
		return nil, errors.New("Diff unavailable. Refresh the chat or check the desktop.")
	}
	return object{"files": r.Files, "note": r.Note}, nil
}

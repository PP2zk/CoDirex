package main

import (
	"context"
	"strings"
	"sync"
	"time"
)

type projectCache struct {
	sync.Mutex
	revision uint64
	expires  time.Time
	names    map[string]string
}

// Project membership comes only from thread.projectId. A directory may belong
// to multiple projects, or just be a generated workspace for a standalone chat.
func (s *service) projectNames(ctx context.Context) map[string]string {
	c := &s.projects
	c.Lock()
	defer c.Unlock()
	var revision uint64
	if b, ok := s.rpc.(*broker); ok {
		revision = b.projectRevision.Load()
	}
	if revision == c.revision && time.Now().Before(c.expires) {
		return c.names
	}

	// Bound the total lookup time, not the time per chat. Missing labels must
	// never prevent the user from reading the conversation.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	names := make(map[string]string)
	params := object{"limit": 100}
	ttl := time.Minute
	for {
		var page struct {
			Data       []struct{ ID, Name string }
			NextCursor string
		}
		if err := s.call(ctx, "project/list", params, &page); err != nil {
			ttl = 5 * time.Second
			break
		}
		for _, p := range page.Data {
			if p.ID != "" {
				names[p.ID] = strings.TrimSpace(p.Name)
			}
		}
		if page.NextCursor == "" || page.NextCursor == params["cursor"] {
			break
		}
		params["cursor"] = page.NextCursor
	}
	c.names, c.revision, c.expires = names, revision, time.Now().Add(ttl)
	return names
}

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Resolve only leaves returned by the authorized desktop list. Both lookups
// walk backwards on indexed ordinals, without reading transcripts or tool output.
func (s *service) activityTimes(ctx context.Context, threads []thread) {
	leaves := make([]string, len(threads))
	var values []string
	for i, t := range threads {
		_, leaf := historyLeaf(s.projectionHome, t)
		if leaf == "" {
			continue
		}
		leaves[i] = leaf
		values = append(values, fmt.Sprintf("(%d,'%s')", i, leaf))
	}
	if len(values) == 0 {
		return
	}
	sql := `WITH visible(pos,leaf) AS (VALUES ` + strings.Join(values, ",") + `)
 SELECT pos,
 (SELECT started_at_ms FROM thread_items
  WHERE thread_id=leaf AND item_type='userMessage' AND started_at_ms>0
  ORDER BY rollout_ordinal DESC LIMIT 1),
 (SELECT COALESCE(NULLIF(a.completed_at_ms,0),t.completed_at*1000)
  FROM thread_turns t JOIN thread_items a ON a.thread_id=t.thread_id
   AND a.turn_id=t.turn_id AND a.item_id=t.final_agent_item_id
  WHERE t.thread_id=leaf AND t.status='completed' AND a.item_type='agentMessage'
  ORDER BY t.rollout_ordinal DESC LIMIT 1)
 FROM visible`
	ok := readProjection(filepath.Join(s.projectionHome, "thread_history_1.sqlite"), sql, func(cols []string) bool {
		if len(cols) != 3 || ctx.Err() != nil {
			return false
		}
		i, err := strconv.Atoi(cols[0])
		if err != nil || i < 0 || i >= len(threads) {
			return false
		}
		sent, _ := strconv.ParseInt(cols[1], 10, 64)
		completed, _ := strconv.ParseInt(cols[2], 10, 64)
		threads[i].activityMs = max(sent, completed)
		return true
	})
	for i, leaf := range leaves {
		if leaf == "" {
			continue
		}
		if ok {
			s.recentTimes.Store(leaf, threads[i].activityMs)
		} else if old, found := s.recentTimes.Load(leaf); found {
			// A busy index must not promote a progress update.
			threads[i].activityMs = old.(int64)
		}
	}
}

func recentOrder(a, b thread) int {
	if a.activityMs > b.activityMs {
		return -1
	}
	if a.activityMs < b.activityMs {
		return 1
	}
	return strings.Compare(a.ID, b.ID)
}

// An older running chat can lead a native page. Re-rank before cutting
// mobile pages, using updated_at only as an upper bound for unseen events.
func (s *service) recentPage(ctx context.Context, q request) (threadPage, error) {
	const size = 40
	const prefix = "recent:"
	if s.projectionHome == "" {
		return s.threadPage(ctx, q)
	}
	var after thread
	if tail, ok := strings.CutPrefix(q.Cursor, prefix); ok {
		stamp, id, valid := strings.Cut(tail, ":")
		ms, err := strconv.ParseInt(stamp, 10, 64)
		if !valid || err != nil || ms < 0 || id == "" {
			return threadPage{}, errors.New("Invalid recent chat cursor.")
		}
		after.ID, after.activityMs = id, ms
		q.Cursor = ""
	}
	out := threadPage{ReadStates: map[string]receipt{}}
	seen := map[string]bool{}
	cursors := map[string]bool{}
	for {
		if cursors[q.Cursor] {
			return threadPage{}, errors.New("Desktop repeated a recent chat cursor.")
		}
		cursors[q.Cursor] = true
		page, err := s.threadPage(ctx, q)
		if err != nil {
			return threadPage{}, err
		}
		s.activityTimes(ctx, page.Data)
		if err := ctx.Err(); err != nil {
			return threadPage{}, err
		}
		for _, t := range page.Data {
			if seen[t.ID] || after.ID != "" && recentOrder(t, after) <= 0 {
				continue
			}
			seen[t.ID] = true
			out.Data = append(out.Data, t)
			out.ReadStates[t.ID] = page.ReadStates[t.ID]
		}
		slices.SortFunc(out.Data, recentOrder)
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		if len(out.Data) > size && len(page.Data) > 0 {
			last := page.Data[len(page.Data)-1].UpdatedAt
			if last > 0 && last < out.Data[size-1].activityMs/1000 {
				break
			}
		}
		q.Cursor = *page.NextCursor
	}
	if len(out.Data) > size {
		out.Data = out.Data[:size]
		last := out.Data[size-1]
		token := fmt.Sprintf("%s%d:%s", prefix, last.activityMs, last.ID)
		out.NextCursor = &token
	}
	return out, nil
}

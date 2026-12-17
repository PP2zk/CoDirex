package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// photoInput has already checked the current thread, turn and item. Only
// consult the local session file identified by the desktop, never a phone path.
func (s *service) savedView(ctx context.Context, q request, path string) viewedFile {
	home := strings.TrimPrefix(s.projectionHome, `\\?\`)
	if !localDrive(home) || !uuid.MatchString(q.TurnID) {
		return viewedFile{}
	}
	t, err := s.read(ctx, q.ID)
	if err != nil {
		return viewedFile{}
	}
	name := strings.TrimPrefix(t.Path, `\\?\`)
	if !underDir(filepath.Join(home, "sessions"), name) || filepath.Ext(name) != ".jsonl" {
		return viewedFile{}
	}
	f, info, err := openLocal(name)
	if err != nil {
		return viewedFile{}
	}
	defer f.Close()
	raw, err := bufio.NewReader(io.LimitReader(f, 1<<20)).ReadBytes('\n')
	var header rolloutHeader
	if err != nil || json.Unmarshal(raw, &header) != nil || header.Type != "session_meta" || header.Payload.ID != q.ID {
		return viewedFile{}
	}
	// Use the turn offset when available. Bound the fallback for live, unindexed turns.
	const budget = 64 << 20
	start := max(int64(0), info.Size()-budget)
	if start > 0 {
		stem := strings.TrimSuffix(filepath.Base(name), ".jsonl")
		_, leaf, _ := strings.Cut(stem, q.ID+"_")
		if uuid.MatchString(leaf) {
			sql := fmt.Sprintf("SELECT rollout_byte_offset FROM thread_turns WHERE thread_id='%s' AND turn_id='%s'", leaf, q.TurnID)
			readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool {
				if len(cols) == 1 {
					if n, e := strconv.ParseInt(cols[0], 10, 64); e == nil && n > 0 && n < info.Size() {
						start = n
					}
				}
				return true
			})
		}
	}
	return matchSavedView(ctx, io.NewSectionReader(f, start, budget), q, path)
}

// ImageView events precede the exec output in view order. Reject ambiguous
// batches, including tools that returned other images alongside the views.
func matchSavedView(ctx context.Context, r io.Reader, q request, path string) viewedFile {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 64<<10), 48<<20)
	var call string
	count, index := 0, -1
	for scan.Scan() && ctx.Err() == nil {
		line := scan.Bytes()
		if !bytes.Contains(line, []byte("custom_tool_call")) && !bytes.Contains(line, []byte("ImageView")) {
			continue
		}
		var row struct {
			Type    string
			Payload struct {
				Type, Name string
				Call       string `json:"call_id"`
				Thread     string `json:"thread_id"`
				Turn       string `json:"turn_id"`
				Item       struct{ ID, Type, Path string }
				Output     json.RawMessage
			}
		}
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		p := row.Payload
		switch {
		case row.Type == "response_item" && p.Type == "custom_tool_call":
			call, count, index = "", 0, -1
			if p.Name == "exec" {
				call = p.Call
			}
		case call != "" && row.Type == "event_msg" && p.Type == "item_completed" && p.Item.Type == "ImageView":
			if p.Thread != q.ID || p.Turn != q.TurnID {
				call = ""
				continue
			}
			if p.Item.ID == q.ItemID && strings.EqualFold(fileRef(p.Item.Path), path) {
				index = count
			}
			count++
		case row.Type == "response_item" && p.Type == "custom_tool_call_output":
			if index >= 0 && call == p.Call {
				media := (item{Type: "functionCallOutput", Output: p.Output}).viewedMedia()
				if len(media) == count {
					return media[index]
				}
				return viewedFile{}
			}
			call = ""
		}
	}
	return viewedFile{}
}

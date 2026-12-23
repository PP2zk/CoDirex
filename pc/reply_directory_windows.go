package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Only the original turn establishes the base. SQLite is a seek hint.
func replyDirectory(ctx context.Context, home string, t thread, q request) string {
	home = strings.TrimPrefix(home, `\\?\`)
	path := strings.TrimPrefix(t.Path, `\\?\`)
	if !localDrive(home) || !underDir(filepath.Join(home, "sessions"), path) || t.ID != q.ID || !uuid.MatchString(q.TurnID) {
		return ""
	}
	owner := t.ID
	var limit historyBase
	for depth := 0; depth <= 8 && ctx.Err() == nil; depth++ {
		dir, meta := replySegment(ctx, home, path, owner, q, limit)
		if dir != "" || meta.Payload.Base.ID == "" {
			return dir
		}
		path, owner = basePath(home, meta)
		if path == "" {
			return ""
		}
		limit = meta.Payload.Base
	}
	return ""
}

func replySegment(ctx context.Context, home, path, owner string, q request, limit historyBase) (string, rolloutHeader) {
	var empty rolloutHeader
	f, info, err := openLocal(path)
	if err != nil {
		return "", empty
	}
	defer f.Close()
	size := info.Size()
	if limit.ID != "" {
		var last [1]byte
		if _, err := f.ReadAt(last[:], limit.Offset-1); err != nil || last[0] != '\n' || limit.Offset <= 0 || limit.Offset > size {
			return "", empty
		}
		size = limit.Offset
	}
	line, err := bufio.NewReader(io.LimitReader(f, 1<<20)).ReadBytes('\n')
	var meta rolloutHeader
	if err != nil || json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" || meta.Payload.ID != owner {
		return "", empty
	}
	stem := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if len(stem) < 37 || !strings.HasSuffix(path, ".jsonl") {
		return "", empty
	}
	leaf := stem[len(stem)-36:]
	if !uuid.MatchString(leaf) || (limit.ID != "" && leaf != limit.ID) || (leaf != owner && !strings.HasSuffix(stem, owner+"_"+leaf)) {
		return "", empty
	}
	offset := int64(len(line))
	sql := fmt.Sprintf("SELECT rollout_byte_offset FROM thread_turns WHERE thread_id='%s' AND turn_id='%s'", leaf, q.TurnID)
	indexed := false
	ok := readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool {
		if len(cols) != 1 || indexed {
			return false
		}
		start, e := strconv.ParseInt(cols[0], 10, 64)
		if e != nil || start < offset || start >= size {
			return false
		}
		offset, indexed = start, true
		return true
	})
	if ok && !indexed && meta.Payload.Base.ID != "" && meta.Payload.Base.Floor > 0 {
		// A fork can inherit an earlier reply. Only read its recorded prefix.
		return "", meta
	}
	if !ok {
		offset = int64(len(line))
	}
	dir := scanReplyDirectory(ctx, io.NewSectionReader(f, offset, size-offset), q)
	if dir == "" || ctx.Err() != nil {
		return "", empty
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(info, after) || after.Size() < size {
		return "", empty
	}
	return dir, empty
}

func scanReplyDirectory(ctx context.Context, r io.Reader, q request) string {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 32<<20)
	var cwd string
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ""
		}
		line := scanner.Bytes()
		if !bytes.Contains(line, []byte(q.TurnID)) {
			continue
		}
		var record struct {
			Type    string
			Payload struct {
				Turn      string `json:"turn_id"`
				Type, Cwd string
				Item      struct{ Type, ID string }
			}
		}
		if json.Unmarshal(line, &record) != nil || record.Payload.Turn != q.TurnID {
			continue
		}
		p := record.Payload
		if record.Type == "turn_context" {
			cwd = strings.TrimPrefix(p.Cwd, `\\?\`)
		}
		if record.Type == "event_msg" && p.Type == "item_completed" && p.Item.ID == q.ItemID {
			if p.Item.Type != "AgentMessage" || !localDrive(cwd) {
				return ""
			}
			dir := filepath.Clean(cwd)
			if len(dir) <= 3 || !filepath.IsLocal(dir[3:]) {
				return ""
			}
			return dir
		}
	}
	return ""
}

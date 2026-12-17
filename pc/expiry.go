package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func frameName(index int) string      { return fmt.Sprintf(".codirex-frame-%d.jpg", index+1) }
func photoFrameName(index int) string { return fmt.Sprintf(".codirex-photo-%d.jpg", index+1) }
func documentName(index int) string   { return fmt.Sprintf(".codirex-document-%d.json", index+1) }
func isFrameName(name string) bool {
	for i := 0; i < 4; i++ {
		if name == frameName(i) || name == photoFrameName(i) || name == documentName(i) {
			return true
		}
	}
	return false
}

const manifest = ".codirex-files.json"
const retention = 7 * 24 * time.Hour

func attachmentRoot() (string, error) {
	home, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "CoDirex", "attachments"), nil
}

func (s *service) maintainFiles(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		s.expireFiles(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *service) safeToExpire(ctx context.Context, id string) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	t, err := s.read(ctx, id)
	if err != nil || (t.Status.Type != "idle" && t.Status.Type != "notLoaded") {
		return false
	}
	var queue struct {
		Data       []json.RawMessage
		NextCursor string
	}
	if s.call(ctx, "thread/queue/list", object{"threadId": id, "limit": 1}, &queue) != nil || len(queue.Data) > 0 || queue.NextCursor != "" {
		return false
	}
	last, err := s.latest(ctx, id)
	return err == nil && last.Status != "inProgress"
}

// Only registered batches in the new cache are eligible. Never walk legacy
// attachments, follow links, remove unrelated files or discard edited copies.
func (s *service) expireFiles(ctx context.Context, now time.Time) {
	expireIncoming(now)
	root, err := attachmentRoot()
	if err != nil {
		return
	}
	sessions, _ := os.ReadDir(root)
	for _, session := range sessions {
		if ctx.Err() != nil {
			return
		}
		id := session.Name()
		if !session.IsDir() || !uuid.MatchString(id) {
			continue
		}
		folder := filepath.Join(root, id)
		batches, _ := os.ReadDir(folder)
		for _, batch := range batches {
			if !batch.IsDir() || !strings.HasPrefix(batch.Name(), "message-") || !uuid.MatchString(strings.TrimPrefix(batch.Name(), "message-")) {
				continue
			}
			dir := filepath.Join(folder, batch.Name())
			path := filepath.Join(dir, manifest)
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() > 8192 || now.Sub(info.ModTime()) < retention {
				continue
			}
			raw, err := os.ReadFile(path)
			var files map[string]string
			if err != nil || json.Unmarshal(raw, &files) != nil {
				continue
			}
			delete(files, queueOwner)
			for key := range files {
				if strings.HasPrefix(key, previewGrant) {
					delete(files, key)
				}
			}
			if len(files) == 0 || len(files) > 8 {
				continue
			}
			if !s.safeToExpire(ctx, id) {
				break
			}
			removeBatch(dir, files, nil)
		}
	}
}

func removeBatch(dir string, files map[string]string, eligible map[string]bool) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	for name, digest := range files {
		if !isFrameName(name) && (filepath.Base(name) != name || len(name) < 3 || name[0] < '1' || name[0] > '4' || name[1] != '-' || strings.Contains(name, ":")) {
			return
		}
		info, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > chunkUpload {
			return
		}
		f, err := root.Open(name)
		if err != nil {
			return
		}
		h := sha256.New()
		_, err = io.Copy(h, io.LimitReader(f, chunkUpload+1))
		f.Close()
		if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != digest {
			return
		}
	}
	remaining := false
	for name := range files {
		if eligible != nil && !eligible[name] {
			remaining = true
			continue
		}
		if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
			return
		}
	}
	if !remaining && root.Remove(manifest) == nil {
		root.Close()
		os.Remove(dir)
	}
}

type savedMessage struct{ thread, turn, item, client string }

func (b *broker) watchUploads(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-b.uploads:
			b.checkSaved(ctx, m)
		}
	}
}

func (b *broker) checkSaved(ctx context.Context, m savedMessage) {
	base, err := attachmentRoot()
	if err != nil || !uuid.MatchString(m.thread) || !uuid.MatchString(m.client) {
		return
	}
	dir := filepath.Join(base, m.thread, "message-"+m.client)
	data, err := os.ReadFile(filepath.Join(dir, manifest))
	var files map[string]string
	if err != nil || json.Unmarshal(data, &files) != nil || len(files) == 0 || len(files) > 8 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var page struct{ Data []entry }
	if b.call(ctx, "thread/items/read", object{"threadId": m.thread, "turnId": m.turn, "itemIds": []string{m.item}, "deferImages": false}, &page) != nil || len(page.Data) != 1 {
		return
	}
	e := page.Data[0]
	if e.TurnID != m.turn || e.Item.ID != m.item || e.Item.Type != "userMessage" || e.Item.ClientID != m.client {
		return
	}
	releaseEmbedded(dir, files, e.Item.Content)
}

// A model request may include bytes while the persisted chat still needs a path.
// Require a byte-for-byte match and no surviving reference, per file.
func releaseEmbedded(dir string, files map[string]string, content json.RawMessage) {
	var parts []struct{ Text, Path, URL string }
	if json.Unmarshal(content, &parts) != nil {
		return
	}
	embedded := map[string]bool{}
	var refs strings.Builder
	for _, part := range parts {
		refs.WriteString(part.Text + "\n" + part.Path + "\n")
		header, encoded, ok := strings.Cut(part.URL, ",")
		if !ok || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") {
			refs.WriteString(part.URL + "\n")
			continue
		}
		if data, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			embedded[fmt.Sprintf("%x", sha256.Sum256(data))] = true
		}
	}
	if len(embedded) == 0 {
		return
	}
	paths := strings.ToLower(filepath.ToSlash(refs.String()))
	eligible := map[string]bool{}
	for name, digest := range files {
		if !isFrameName(name) && embedded[digest] && !strings.Contains(paths, strings.ToLower(filepath.ToSlash(filepath.Join(dir, name)))) {
			eligible[name] = true
			if len(name) > 1 && name[0] >= '1' && name[0] <= '4' {
				eligible[frameName(int(name[0]-'1'))] = true
				eligible[photoFrameName(int(name[0]-'1'))] = true
				eligible[documentName(int(name[0]-'1'))] = true
			}
		}
	}
	if len(eligible) > 0 {
		removeBatch(dir, files, eligible)
	}
}

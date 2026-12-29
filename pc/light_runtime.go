package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
)

type lightRuntime struct {
	launch, home, real string
	args               []string
	ctx                context.Context
	ready              chan struct{}
	closed             sync.Map
	editing            sync.Map
}

func cacheFiles(t *activationTiming) string {
	begin := time.Now()
	defer func() { t.prepare = time.Since(begin) }()
	if len(cacheLauncher) == 0 {
		return ""
	}
	root, e := os.UserCacheDir()
	if e != nil {
		return ""
	}
	dir := filepath.Join(root, "CoDirex", "history", fmt.Sprintf("%x", sha256.Sum256(bytes.Join([][]byte{cacheLauncher, cacheLibrary}, nil)))[:20])
	if len(dir) > 220 || strings.IndexFunc(dir, func(r rune) bool { return r > 127 }) >= 0 || os.MkdirAll(dir, 0700) != nil {
		return ""
	}
	for name, data := range map[string][]byte{"history.dll": cacheLibrary, "history.exe": cacheLauncher, "LICENSE.md": cacheLicense} {
		p := filepath.Join(dir, name)
		check := time.Now()
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		matched := fileMatches(p, hash)
		t.verify += time.Since(check)
		if matched {
			continue
		}
		staging := time.Now()
		t.staged++
		ok := stageHistoryFile(dir, p, data)
		t.stage += time.Since(staging)
		if !ok {
			return ""
		}
		check = time.Now()
		matched = fileMatches(p, hash)
		t.verify += time.Since(check)
		if !matched {
			return ""
		}
	}
	return filepath.Join(dir, "history.exe")
}

func stageHistoryFile(dir, p string, data []byte) bool {
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		return false
	}
	f, err := os.CreateTemp(dir, "stage-")
	if err != nil {
		return false
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if f.Close() != nil || err != nil {
		return false
	}
	// A concurrent launcher may have won. The caller verifies the final bytes.
	os.Rename(f.Name(), p)
	return true
}
func stdioServer(args []string) bool {
	for len(args) >= 2 && (args[0] == "-c" || args[0] == "--config") {
		args = args[2:]
	}
	if len(args) == 0 || args[0] != "app-server" {
		return false
	}
	for _, v := range args[1:] {
		if v == "--listen" || strings.HasPrefix(v, "--listen=") {
			return false
		}
	}
	return true
}

func lightServer(real string, args []string, t *activationTiming) *lightRuntime {
	if !stdioServer(args) || !filepath.IsAbs(real) || !strings.EqualFold(filepath.Base(real), "codex.exe") {
		return nil
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(user, ".codex")
	}
	home = cleanRoot(home)
	if !localDrive(home) || len(home) > 235 {
		return nil
	}
	launch := cacheFiles(t)
	if launch == "" {
		return nil
	}
	return &lightRuntime{real: real, home: home, launch: launch, args: args, ready: make(chan struct{})}
}
func cleanRoot(s string) string { return filepath.Clean(strings.TrimPrefix(s, `\\?\`)) }
func cacheSignal(cmd *exec.Cmd) windows.Handle {
	var key [16]byte
	rand.Read(key[:])
	name := fmt.Sprintf("Local\\CoDirexCache-%x", key)
	p, _ := windows.UTF16PtrFromString(name)
	handle, err := windows.CreateEvent(nil, 1, 0, p)
	if err != nil {
		return 0
	}
	cmd.Env = append(cmd.Env, "CODIREX_CACHE_READY="+name)
	return handle
}
func cacheAttached(h windows.Handle) bool {
	result, err := windows.WaitForSingleObject(h, 0)
	return err == nil && result == windows.WAIT_OBJECT_0
}
func (l *lightRuntime) command() *exec.Cmd {
	c := exec.Command(l.launch, append([]string{l.real}, l.args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	c.Stderr = os.Stderr
	c.Env = append(os.Environ(), "CODIREX_CACHE_ROOT="+l.home, "CODIREX_CACHE_PLAN=", "CODIREX_CACHE_EVENT=")
	return c
}

func historyID(name string) string {
	if !strings.HasSuffix(name, ".jsonl") && !strings.HasSuffix(name, ".jsonl.zst") {
		return ""
	}
	stem := strings.TrimSuffix(strings.TrimSuffix(name, ".zst"), ".jsonl")
	if !strings.HasPrefix(name, "rollout-") || len(stem) < 37 || !uuid.MatchString(stem[len(stem)-36:]) || stem == name {
		return ""
	}
	return stem[len(stem)-36:]
}

func readAncestor(path string) (rolloutHeader, bool) {
	var h rolloutHeader
	f, err := os.Open(path)
	if err != nil {
		return h, false
	}
	defer f.Close()
	var in io.Reader = f
	if strings.HasSuffix(path, ".zst") {
		d, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(64<<20))
		if err != nil {
			return h, false
		}
		defer d.Close()
		in = d
	}
	row, err := bufio.NewReader(io.LimitReader(in, 1<<20)).ReadBytes('\n')
	ok := err == nil && json.Unmarshal(row, &h) == nil && h.Type == "session_meta" && uuid.MatchString(h.Payload.ID)
	return h, ok
}

// Never suppress a name discovered after this inventory. Use a separate
// process for the scoped list. The desktop always gets complete listings.
func makeInventory(home, leaf, id string) []byte {
	entries := map[string]string{}
	var paths []string
	for _, root := range []string{"sessions", "archived_sessions"} {
		err := filepath.WalkDir(filepath.Join(home, root), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.Type()&os.ModeSymlink != 0 || len(paths) > 65536 {
				return os.ErrInvalid
			}
			paths = append(paths, p)
			if !d.IsDir() {
				if key := historyID(d.Name()); key != "" {
					if _, exists := entries[key]; exists {
						entries[key] = ""
					} else {
						entries[key] = p
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil
		}
	}
	keep := map[string]bool{}
	depth := 0
	for p := leaf; ; {
		if p == "" || keep[p] || depth >= 1024 || entries[historyID(filepath.Base(p))] != p {
			return nil
		}
		h, ok := readAncestor(p)
		if !ok || depth == 0 && h.Payload.ID != id {
			return nil
		}
		depth++
		for q := p; q != home; q = filepath.Dir(q) {
			keep[q] = true
		}
		if h.Payload.Base.ID == "" {
			break
		}
		p = entries[h.Payload.Base.ID]
	}
	if depth < 8 {
		return nil
	}
	var out bytes.Buffer
	for _, p := range paths {
		if !keep[p] {
			rel, err := filepath.Rel(home, p)
			if err == nil && strings.IndexFunc(rel, func(r rune) bool { return r > 127 || r < 32 }) < 0 {
				fmt.Fprintln(&out, rel)
			}
		}
	}
	return out.Bytes()
}

func (l *lightRuntime) leaf(id string) string {
	if !uuid.MatchString(id) {
		return ""
	}
	var path string
	ok := readProjection(filepath.Join(l.home, "state_5.sqlite"), "SELECT rollout_path FROM threads WHERE archived=0 AND id='"+id+"' AND EXISTS(SELECT 1 FROM backfill_state WHERE status='complete')", func(r []string) bool { path = cleanRoot(r[0]); return true })
	if !ok || !underDir(filepath.Join(l.home, "sessions"), path) {
		return ""
	}
	return path
}

func (l *lightRuntime) ineligibleReason(id string) string {
	select {
	case <-l.ready:
	default:
		return "not_ready"
	}
	path := l.leaf(id)
	if path == "" {
		return "leaf"
	}
	h, ok := readAncestor(path)
	if !ok || h.Payload.ID != id {
		return "metadata"
	}
	if h.Payload.Mode != "paginated" || h.Payload.Base.ID == "" {
		return "not_paginated"
	}
	if h.Payload.Base.Floor < 1000 {
		return "short_history"
	}
	return ""
}

func (l *lightRuntime) resumeOptions(line []byte, id string) []byte {
	if l.ineligibleReason(id) != "" {
		return line
	}
	var msg map[string]json.RawMessage
	var params, config map[string]json.RawMessage
	if json.Unmarshal(line, &msg) != nil || json.Unmarshal(msg["params"], &params) != nil || params == nil || params["history"] != nil && string(params["history"]) != "null" {
		return line
	}
	if raw := params["config"]; raw != nil && json.Unmarshal(raw, &config) != nil {
		return line
	}
	if config == nil {
		config = map[string]json.RawMessage{}
	}
	if _, set := config["thread_unload_delay_secs"]; set {
		return line
	}
	config["thread_unload_delay_secs"] = json.RawMessage("0")
	params["config"], _ = json.Marshal(config)
	msg["params"], _ = json.Marshal(params)
	data, _ := json.Marshal(msg)
	return append(data, '\n')
}

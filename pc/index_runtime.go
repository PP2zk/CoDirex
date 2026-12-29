package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
)

// Set together by Build-CoDirex. This is a full native runtime, so a matching
// RPC schema alone cannot prove compatibility with a different desktop CLI.
var indexedRuntime string

var nativeHelpers = []string{"codex-code-mode-host.exe", "codex-command-runner.exe", "codex-windows-sandbox-setup.exe"}

func fileMatches(path, digest string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && hex.EncodeToString(h.Sum(nil)) == digest
}

// The official helpers are resolved beside codex.exe. Keep the installed
// originals untouched and do not ship local copies in public archives.
func installHelper(source, dest, digest string) bool {
	if fileMatches(dest, digest) {
		return true
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return false
	}
	src, err := os.Open(source)
	if err != nil {
		return false
	}
	defer src.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".helper-*")
	if err != nil {
		return false
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, err = io.Copy(tmp, src)
	if tmp.Close() != nil || err != nil || !fileMatches(name, digest) {
		return false
	}
	if os.Rename(name, dest) != nil {
		return fileMatches(dest, digest)
	}
	return true
}

func selectRuntime(bridge, real, manifest string) (string, string) {
	parts := strings.Split(manifest, ",")
	if len(parts) != 2+len(nativeHelpers) {
		return real, "manifest"
	}
	for _, s := range parts {
		if len(s) != 64 {
			return real, "manifest"
		}
		if _, err := hex.DecodeString(s); err != nil {
			return real, "manifest"
		}
	}
	root := filepath.Dir(bridge)
	if strings.EqualFold(filepath.Base(root), "pending") {
		root = filepath.Dir(root)
	}
	dir := filepath.Join(root, "native-index", parts[1])
	candidate := filepath.Join(dir, "codex.exe")
	if !fileMatches(real, parts[0]) {
		return real, "desktop_changed"
	}
	if !fileMatches(candidate, parts[1]) {
		return real, "runtime_missing_or_changed"
	}
	for i, name := range nativeHelpers {
		if !installHelper(filepath.Join(filepath.Dir(real), name), filepath.Join(dir, name), parts[i+2]) {
			return real, "helper_missing_or_changed"
		}
	}
	return candidate, ""
}

func runtimeForServer(real string) (string, string) {
	disabled := os.Getenv("CODIREX_NATIVE_INDEX") == "off"
	os.Unsetenv("CODIREX_NATIVE_INDEX")
	if disabled || indexedRuntime == "" {
		return real, ""
	}
	started := time.Now()
	bridge, err := os.Executable()
	if err != nil {
		return real, "manifest"
	}
	selected, reason := selectRuntime(bridge, real, indexedRuntime)
	(&historyTrace{reason: reason}).log("runtime", started, time.Since(started), reason == "")
	return selected, reason
}

func startRuntime(cmd *exec.Cmd) (*exec.Cmd, io.WriteCloser, io.ReadCloser, error) {
	return startRuntimeTimed(cmd, nil)
}
func startRuntimeTimed(cmd *exec.Cmd, elapsed *time.Duration) (*exec.Cmd, io.WriteCloser, io.ReadCloser, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, nil, nil, err
	}
	start := time.Now()
	err = cmd.Start()
	if elapsed != nil {
		*elapsed = time.Since(start)
	}
	if err != nil {
		in.Close()
		out.Close()
		return nil, nil, nil, err
	}
	return cmd, in, out, nil
}

func sendIndexStatus(pipe, reason string) {
	if reason == "" {
		reason = "ready"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := winio.DialPipeContext(ctx, pipe)
	if err != nil {
		return
	}
	defer c.Close()
	c.SetWriteDeadline(time.Now().Add(time.Second))
	_ = json.NewEncoder(c).Encode(editInput{IndexStatus: reason})
}

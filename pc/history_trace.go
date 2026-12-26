package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Trace only fixed reason codes and timings. Never log request data or paths.
type historyTrace struct {
	reason       string
	retried      string
	native       time.Duration
	nativeFailed bool
}
type historyTraceKey struct{}

func historyMiss(ctx context.Context, reason string) []entry {
	if tr, ok := ctx.Value(historyTraceKey{}).(*historyTrace); ok {
		tr.reason = reason
	}
	return nil
}

func (tr *historyTrace) record(client string, start time.Time, hit bool) {
	tr.log(client, start, time.Since(start), hit)
}

func (tr *historyTrace) log(client string, start time.Time, elapsed time.Duration, hit bool) {
	if !historyLogging {
		return
	}

	if client == "mobile" && hit && tr.retried == "" && elapsed < 100*time.Millisecond {
		return
	}
	reason := tr.reason
	if hit {
		reason = "indexed"
	}
	if reason == "" {
		reason = "no_snapshot"
	}
	home, err := os.UserCacheDir()
	if err != nil {
		return
	}
	traceLock.Lock()
	defer traceLock.Unlock()
	path := filepath.Join(home, "CoDirex", "history.log")
	flag := os.O_APPEND
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return
		}
		if info.Size() >= 256<<10 {
			flag = os.O_TRUNC
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|flag, 0600)
	if err == nil {
		defer f.Close()
		extra := ""
		if client == "mobile" && !hit {
			extra = fmt.Sprintf(" native_ms=%d native_error=%t", tr.native.Milliseconds(), tr.nativeFailed)
		}
		fmt.Fprintf(f, "%s client=%s path=%s elapsed_ms=%d retry=%s%s\n", start.Format(time.RFC3339Nano), client, reason, elapsed.Milliseconds(), tr.retried, extra)
	}
}

var historyLogging bool

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestActivationFields(t *testing.T) {
	a := activationTiming{prepare: 12 * time.Millisecond, stage: 7 * time.Millisecond, verify: 4 * time.Millisecond, start: 30 * time.Second, fallback: 3 * time.Millisecond, initialize: 211 * time.Millisecond, staged: 2}
	if got := a.fields(); got != " prepare_ms=12 staged_files=2 stage_ms=7 verify_ms=4 start_ms=30000 fallback_start_ms=3 initialize_ms=211" {
		t.Fatal(got)
	}
}

func TestActivationCacheStages(t *testing.T) {
	if len(cacheLauncher) == 0 {
		t.Skip("requires historycache")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var cold, warm, invalid activationTiming
	path := cacheFiles(&cold)
	if path == "" || cold.staged != 3 || cold.stage <= 0 || cold.verify <= 0 || cold.prepare < cold.stage+cold.verify {
		t.Fatal(cold)
	}
	if cacheFiles(&warm) != path || warm.staged != 0 || warm.stage != 0 || warm.verify <= 0 {
		t.Fatal(warm)
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if cacheFiles(&invalid) != "" || invalid.verify <= 0 {
		t.Fatal(invalid)
	}
	if data, err := os.ReadFile(filepath.Clean(path)); err != nil || string(data) != "invalid" {
		t.Fatal("unexpected replacement")
	}
}

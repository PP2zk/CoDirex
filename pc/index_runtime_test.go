package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexedRuntime(t *testing.T) {
	root := t.TempDir()
	write := func(path, data string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	}
	real := filepath.Join(root, "host", "codex.exe")
	bridge := filepath.Join(root, "pending", "CoDirex.exe")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("indexed")))
	dir := filepath.Join(root, "native-index", digest)
	runtime := filepath.Join(dir, "codex.exe")
	parts := []string{write(real, "desktop"), write(runtime, "indexed")}
	for _, h := range nativeHelpers {
		parts = append(parts, write(filepath.Join(filepath.Dir(real), h), h))
	}
	manifest := strings.Join(parts, ",")
	check := func(want, reason string) {
		t.Helper()
		got, r := selectRuntime(bridge, real, manifest)
		if got != want || r != reason {
			t.Fatalf("selected %q %q, want %q %q", got, r, want, reason)
		}
	}
	write(real, "updated")
	check(real, "desktop_changed")
	write(real, "desktop")
	write(runtime, "changed")
	check(real, "runtime_missing_or_changed")
	write(runtime, "indexed")
	bad := filepath.Join(filepath.Dir(real), nativeHelpers[1])
	write(bad, "incompatible")
	check(real, "helper_missing_or_changed")
	write(bad, nativeHelpers[1])
	check(runtime, "")
	bridge = filepath.Join(root, "CoDirex.exe")
	check(runtime, "")
	for _, name := range nativeHelpers {
		if !fileMatches(filepath.Join(dir, name), fmt.Sprintf("%x", sha256.Sum256([]byte(name)))) {
			t.Fatalf("incorrect helper %s", name)
		}
	}
	write(filepath.Join(dir, nativeHelpers[0]), "different")
	check(real, "helper_missing_or_changed")
	manifest = "invalid"
	check(real, "manifest")
}

func TestNativeOptOut(t *testing.T) {
	original := indexedRuntime
	defer func() { indexedRuntime = original }()
	indexedRuntime = "invalid"
	t.Setenv("CODIREX_NATIVE_INDEX", "off")
	if got, reason := runtimeForServer("desktop"); got != "desktop" || reason != "" {
		t.Fatal(got, reason)
	}
	if _, ok := os.LookupEnv("CODIREX_NATIVE_INDEX"); ok {
		t.Fatal("nested CLI inherited opt-out")
	}
}

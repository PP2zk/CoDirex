package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDataUpgrade(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	old := filepath.Join(home, "DirectCodex")
	next := filepath.Join(home, "CoDirex")
	thread := "11111111-1111-4111-8111-111111111111"
	client := "22222222-2222-4222-8222-222222222222"
	batch := filepath.Join(thread, "message-"+client)
	dir := filepath.Join(old, "attachments", "v2", batch)
	mkdir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mkdir(dir)
	initial, err := updateDevices(filepath.Join(old, "pair.bin"), nil)
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(old, "adapters.json"), "settings")
	write(filepath.Join(old, "attachments", "untouched.txt"), "legacy")
	source := filepath.Join(dir, "1-image.jpg")
	write(source, "sample")
	write(filepath.Join(dir, manifest), fmt.Sprintf(`{"1-image.jpg":"%x"}`, sha256.Sum256([]byte("sample"))))
	stamp := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(dir, manifest), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	run := func(args string, want bool) {
		t.Helper()
		cmd := exec.Command("powershell.exe", "-NoProfile", "-Command", `$ErrorActionPreference='Stop'; . ./Network.ps1; Get-CoDirexDataPath `+args)
		if out, err := cmd.CombinedOutput(); (err == nil) != want {
			t.Fatal(err, string(out))
		}
	}
	run("", true)
	if _, err := os.Stat(source); err != nil {
		t.Fatal(err)
	}
	run("-Upgrade", true)
	run("-Upgrade", true)
	for _, path := range []string{old, filepath.Join(next, "attachments", "v2")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("obsolete path", path, err)
		}
	}
	for name, want := range map[string]string{"adapters.json": "settings", "attachments/untouched.txt": "legacy"} {
		if data, err := os.ReadFile(filepath.Join(next, name)); err != nil || string(data) != want {
			t.Fatal(name, err)
		}
	}
	pair, err := pairingPath()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := loadIdentity(pair)
	if err != nil || !bytes.Equal(saved.Cert, initial.Cert) {
		t.Fatal("identity changed", err)
	}
	root, err := attachmentRoot()
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(root, batch, manifest)); err != nil || !info.ModTime().Equal(stamp) {
		t.Fatal("expiry reset", err)
	}
	if data, err := uploadedPhoto(thread, client, source); err != nil || string(data) != "sample" {
		t.Fatal("old preview", err)
	}
	if _, err := uploadedPhoto(thread, client, filepath.Join(home, "other", "1-image.jpg")); err == nil {
		t.Fatal("accepted unrelated path")
	}
	mkdir(filepath.Join(root, "v2", batch))
	run("-Upgrade", false)
	mkdir(old)
	run("-Upgrade", false)
}

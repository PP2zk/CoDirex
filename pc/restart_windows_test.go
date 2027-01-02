package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDesktopBridgeMarker(t *testing.T) {
	t.Setenv("DIRECT_STATUS", filepath.Join(t.TempDir(), "startup.txt"))
	t.Setenv("CODIREX_SOURCE_VERSION", "26.1212.2500.0")
	t.Setenv("CODIREX_DESKTOP_BRIDGE", "")
	t.Setenv("DIRECT_EDIT_PIPE", "")
	t.Setenv("CODIREX_NATIVE_INDEX", "off")
	if takeDesktopMarker() {
		t.Fatal("version alone must not activate the bridge")
	}
	cmd := desktopCommand(newRestart(), "fixture-pipe")
	for _, entry := range cmd.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "CODIREX_DESKTOP_BRIDGE", "CODIREX_SOURCE_VERSION", "DIRECT_EDIT_PIPE", "CODIREX_NATIVE_INDEX":
			t.Setenv(key, value)
		}
	}
	if os.Getenv("CODIREX_SOURCE_VERSION") != "" || os.Getenv("DIRECT_EDIT_PIPE") != "fixture-pipe" ||
		os.Getenv("CODIREX_NATIVE_INDEX") != "off" || !takeDesktopMarker() || takeDesktopMarker() {
		t.Fatal("desktop must consume restart metadata and pass a single-use bridge marker with opt-out intact")
	}
	t.Setenv("CODIREX_DESKTOP_BRIDGE", "1")
	t.Setenv("DIRECT_EDIT_PIPE", "")
	if takeDesktopMarker() {
		t.Fatal("marker without desktop pipe")
	}
}

func TestDesktopRestart(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DIRECT_STATUS", filepath.Join(dir, "startup-unique.txt"))
	t.Setenv("CODIREX_SOURCE_VERSION", "26.1212.2500.0")
	t.Setenv("CODIREX_PORT", "8888")
	t.Setenv("CODIREX_ADDRESS", "127.0.0.1")
	r := newRestart()
	app := exec.Command("chatgpt-desktop.exe")
	r.configure(app)
	if !slices.Contains(app.Env, "CODEX_ELECTRON_DEV_RELAUNCH_MARKER_PATH="+r.marker) {
		t.Fatal("missing marker")
	}
	if r.request() != nil {
		t.Fatal("normal quit triggered restart")
	}
	for _, bad := range []string{"{", "{}", "null", `{"browserBackgroundNetworkingDisabled":"false"}`} {
		if err := os.WriteFile(r.marker, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if r.request() != nil {
			t.Fatal("accepted malformed request")
		}
	}
	for _, flag := range []string{"true", "false"} {
		if err := os.WriteFile(r.marker, []byte(`{"browserBackgroundNetworkingDisabled":`+flag+`,"desktopOpenEvents":"{}"}`), 0600); err != nil {
			t.Fatal(err)
		}
		req := r.request()
		if req == nil || *req.Disabled != (flag == "true") {
			t.Fatal("lost policy")
		}
		cmd := r.launcher(filepath.Join(dir, "CoDirex.exe"), req)
		if !slices.Equal(cmd.Args, []string{filepath.Join(dir, "CoDirexLauncher.exe"), "-Launch", "-Address", "127.0.0.1", "-Port", "8888"}) || !slices.Contains(cmd.Env, "CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS={}") {
			t.Fatal("lost restart options")
		}
	}
}

func TestUpdateHandoff(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Codex", "web", "chatgpt-desktop", "windows-updates", desktopFamily, "attempts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "aaaaaaaa-bbbb-cccc-dddd-012345678901"
	const data = `{"attempt":{"trigger":"idle","source":"store","preparation":"windows","from":"26.1212.2500.0","target":null,"family":"OpenAI.Codex_2p2nqsd0c76g0","id":"` + id + `","acceptedAtMs":1700000000000,"handoffAtMs":1700000000200},"outcome":"handoff"}`
	file := filepath.Join(dir, "1700000000000-"+id+".source.json")
	now := time.UnixMilli(1700000042000)
	r := desktopRestart{version: "26.1212.2500.0", started: now.Add(-time.Hour)}
	for _, tc := range []struct{ data, want string }{
		{data, id}, {strings.Replace(data, "idle", "user", 1), id},
		{strings.Replace(data, "2500", "5555", 1), ""}, {strings.Replace(data, "OpenAI", "Other", 1), ""},
		{strings.Replace(data, `"handoff"`, `"failed"`, 1), ""}, {"{", ""},
	} {
		if err := os.WriteFile(file, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		if req, got := r.handoff(root, now); got != tc.want || (req != nil) != (tc.want != "") {
			t.Fatalf("got %q for %s", got, tc.data)
		}
		if req, got := r.handoff(root, now); got != "" {
			t.Setenv("codex_desktop_relaunch_open_events", "stale")
			cmd := r.launcher("CoDirex.exe", req)
			for _, entry := range cmd.Environ() {
				key, _, _ := strings.Cut(entry, "=")
				if strings.EqualFold(key, "CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS") {
					t.Fatal("Store recovery passed empty or stale desktop open events")
				}
			}
		}
		if r.updateAttempt(root, now.Add(6*time.Minute)) != "" {
			t.Fatal("stale handoff")
		}
		fresh := r
		fresh.started = now
		if fresh.updateAttempt(root, now) != "" {
			t.Fatal("previous session")
		}
	}
}

func TestRelaunchEvents(t *testing.T) {
	const key = "CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS"
	t.Setenv(key, "stale")
	for _, events := range []string{"", "  ", "{", `{"filePaths":["a b"],"urls":[],"push":null}`} {
		req := &restartRequest{Disabled: new(bool), Events: events}
		cmd := desktopRestart{}.launcher("CoDirex.exe", req)
		var found []string
		for _, entry := range cmd.Environ() {
			k, v, _ := strings.Cut(entry, "=")
			if strings.EqualFold(k, key) {
				found = append(found, v)
			}
		}
		if strings.Contains(events, "filePaths") {
			if !slices.Equal(found, []string{events}) {
				t.Fatal("valid events changed")
			}
		} else if len(found) != 0 {
			t.Error("invalid or missing events must be absent")
		}
	}
}

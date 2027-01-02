package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Desktop writes its own relaunch request instead of spawning Electron with
// inherited (now stale) Chromium pipe numbers. Each launch gets a fresh path.
type desktopRestart struct {
	marker, address, port, version string
	started                        time.Time
}

func newRestart() desktopRestart {
	r := desktopRestart{started: time.Now(), address: os.Getenv("CODIREX_ADDRESS"), port: os.Getenv("CODIREX_PORT"), version: os.Getenv("CODIREX_SOURCE_VERSION")}
	if status := os.Getenv("DIRECT_STATUS"); status != "" && r.version != "" {
		r.marker = status + ".relaunch"
	}
	return r
}

func (r desktopRestart) configure(cmd *exec.Cmd) {
	if r.marker == "" {
		return
	}
	cmd.Env = append(cmd.Env, "CODEX_ELECTRON_DEV_RELAUNCH_MARKER_PATH="+r.marker)
	if os.Getenv("CODIREX_BROWSER_DISABLED") == "1" {
		cmd.Args = append(cmd.Args, "--codex-browser-background-networking-disabled")
	}
	cmd.Env = append(cmd.Env, "CODIREX_RESUMED_AT=", "CODIREX_BROWSER_DISABLED=", "CODIREX_PORT=", "CODIREX_ADDRESS=", "CODIREX_SOURCE_VERSION=")
}

type restartRequest struct {
	Disabled *bool  `json:"browserBackgroundNetworkingDisabled"`
	Events   string `json:"desktopOpenEvents"`
}

func (r desktopRestart) request() *restartRequest {
	var req restartRequest
	b, err := os.ReadFile(r.marker)
	if err != nil || json.Unmarshal(b, &req) != nil || req.Disabled == nil {
		return nil
	}
	return &req
}

func (r desktopRestart) launcher(exe string, req *restartRequest) *exec.Cmd {
	args := []string{"-Launch"}
	if r.address != "" {
		args = append(args, "-Address", r.address)
	}
	if r.port != "" {
		args = append(args, "-Port", r.port)
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), "CoDirexLauncher.exe"), args...)
	// Desktop treats an empty variable as a JSON payload. Never replay inherited events.
	const key = "CODEX_DESKTOP_RELAUNCH_OPEN_EVENTS"
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(name, key)
	})
	if json.Valid([]byte(req.Events)) {
		cmd.Env = append(cmd.Env, key+"="+req.Events)
	}
	cmd.Env = append(cmd.Env, "CODIREX_RESUME=1", "CODIREX_RESUMED_AT="+strconv.FormatInt(time.Now().Unix(), 10), "CODEX_CLI_PATH=", "DIRECT_REAL_CLI=", "DIRECT_BIND=", "DIRECT_STATUS=", "CODIREX_BROWSER_DISABLED=0")
	if *req.Disabled {
		cmd.Env = append(cmd.Env, "CODIREX_BROWSER_DISABLED=1")
	}
	return cmd
}

var errRelaunched = errors.New("desktop handed off to launcher")

func (r desktopRestart) handoff(roaming string, now time.Time) (*restartRequest, string) {
	if req := r.request(); req != nil {
		return req, ""
	}
	if id := r.updateAttempt(roaming, now); id != "" {
		return &restartRequest{Disabled: new(bool)}, id
	}
	return nil, ""
}

func (r desktopRestart) finish() error {
	if r.marker == "" {
		return nil
	}
	req, update := r.handoff(os.Getenv("APPDATA"), time.Now())
	if req == nil {
		return nil
	}
	if previous, err := strconv.ParseInt(os.Getenv("CODIREX_RESUMED_AT"), 10, 64); err == nil && time.Since(time.Unix(previous, 0)) < 15*time.Second {
		return errors.New("repeated desktop restart stopped; open ChatGPT with CoDirex manually")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := r.launcher(exe, req)
	cmd.Env = append(cmd.Env, "CODIREX_UPDATE_ATTEMPT="+update)
	if err = cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return errRelaunched
}

const desktopFamily = "OpenAI.Codex_2p2nqsd0c76g0"

// The Store restarts the package independently. Match a handoff issued during
// this desktop lifetime, never a version change or a recent quit by itself.
func (r desktopRestart) updateAttempt(roaming string, now time.Time) string {
	if roaming == "" || r.version == "" {
		return ""
	}
	var latest int64
	var id string
	for _, name := range []string{"chatgpt-desktop", "Codex"} {
		dir := filepath.Join(roaming, "Codex", "web", name, "windows-updates", desktopFamily, "attempts")
		files, _ := os.ReadDir(dir)
		for _, file := range files {
			if !strings.HasSuffix(file.Name(), ".source.json") {
				continue
			}
			var record struct {
				Outcome string
				Attempt struct {
					ID, Family, From string
					HandoffAtMs      int64
				}
			}
			b, err := os.ReadFile(filepath.Join(dir, file.Name()))
			if err != nil || json.Unmarshal(b, &record) != nil || record.Outcome != "handoff" {
				continue
			}
			a := record.Attempt
			if a.Family != desktopFamily || a.From != r.version || !validUpdateID.MatchString(a.ID) || !strings.HasSuffix(file.Name(), "-"+a.ID+".source.json") {
				continue
			}
			age := now.Sub(time.UnixMilli(a.HandoffAtMs))
			if age >= 0 && age <= 5*time.Minute && a.HandoffAtMs >= r.started.UnixMilli() && a.HandoffAtMs > latest {
				latest, id = a.HandoffAtMs, a.ID
			}
		}
	}
	return id
}

var validUpdateID = regexp.MustCompile("^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$")

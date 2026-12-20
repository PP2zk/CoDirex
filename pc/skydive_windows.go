package main

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type skyRoute struct{ Sky, Core, Port uint32 }

func systemProxyEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	return err == nil && enabled == 1
}

func readSkyRoute(dir string, parent int, expected *uint16) (r skyRoute, pid uint32) {
	dll, err := windows.LoadDLL(filepath.Join(dir, "CoDirexRoute.dll"))
	if err != nil {
		return
	}
	defer dll.Release()
	check, err := dll.FindProc("CheckRoute")
	if err != nil {
		return
	}
	check.Call(uintptr(parent), uintptr(unsafe.Pointer(&r)), 0)
	if live, err := dll.FindProc("RelayListener"); err == nil && expected != nil {
		owner, _, _ := live.Call(uintptr(unsafe.Pointer(expected)))
		pid = uint32(owner)
	}
	return
}

type skyWatch struct {
	previous           skyRoute
	declined           bool
	next, healthySince time.Time
	delay              time.Duration
}

func (s *skyWatch) failed(code int) {
	if code == int(windows.ERROR_CANCELLED) {
		s.declined = true
	}
}

func (s *skyWatch) action(r skyRoute, enabled, live bool, now time.Time) string {
	if !enabled {
		*s = skyWatch{}
		return ""
	}
	if s.declined {
		return ""
	}
	if r.Sky == 0 || r.Core == 0 || r.Port == 0 {
		s.previous = skyRoute{}
		s.healthySince = time.Time{}
		return ""
	}
	changed := s.previous != r
	if changed {
		*s = skyWatch{previous: r}
	}
	if live {
		if s.healthySince.IsZero() {
			s.healthySince = now
		}
		if now.Sub(s.healthySince) >= 30*time.Second {
			s.delay = 0
			s.next = time.Time{}
		}
		return ""
	}
	s.healthySince = time.Time{}
	if now.Before(s.next) {
		return ""
	}
	s.delay = min(time.Minute, max(2*time.Second, 2*s.delay))
	s.next = now.Add(s.delay)
	if changed {
		return "-StartSkydive"
	}
	return "-RecoverSkydive"
}

type relayProcess struct {
	pid    uint32
	handle windows.Handle
}

func (p *relayProcess) close() {
	if p.handle != 0 {
		windows.CloseHandle(p.handle)
	}
	*p = relayProcess{}
}

func (p *relayProcess) observe(pid uint32, r skyRoute, enabled bool) {
	if p.pid == pid {
		return
	}
	if p.pid != 0 {
		var code uint32
		reason := "status-unknown"
		if p.handle != 0 && windows.GetExitCodeProcess(p.handle, &code) == nil {
			switch code {
			case 0:
				reason = "normal"
			case 16:
				reason = "route-unavailable"
			case 17:
				reason = "route-changed"
			case 18:
				reason = "socket-error"
			case 259:
				reason = "listener-lost"
			default:
				reason = "unexpected-exit"
			}
		}
		logEnhancement(time.Now(), "Skydive relay", reason, "pid", p.pid, "exit", code, "proxy", enabled, "sky", r.Sky)
		p.close()
	}
	if pid != 0 {
		p.pid = pid
		p.handle, _ = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		logEnhancement(time.Now(), "Skydive relay listening pid", pid, "sky", r.Sky)
	}
}

func (d *desktopPipe) watchSkydive(ctx context.Context) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	d.monitorRelay(ctx, filepath.Dir(exe), os.Getpid())
}

func (d *desktopPipe) monitorRelay(ctx context.Context, dir string, parent int) {
	u, err := user.Current()
	if err != nil {
		return
	}
	expected, err := windows.UTF16PtrFromString(filepath.Join(os.Getenv("ProgramFiles"), "CoDirex-Skydive-"+u.Uid, "CoDirexSkydive.exe"))
	if err != nil {
		return
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var watch skyWatch
	var process relayProcess
	defer process.close()
	for {
		enabled := systemProxyEnabled()
		var r skyRoute
		var pid uint32
		if enabled {
			r, pid = readSkyRoute(dir, parent, expected)
		}
		process.observe(pid, r, enabled)
		if action := watch.action(r, enabled, pid != 0, time.Now()); action != "" {
			logEnhancement(time.Now(), "Skydive relay", action, "sky", r.Sky, "core", r.Core, "port", r.Port)
			cmd := exec.Command(filepath.Join(dir, "CoDirexLauncher.exe"), action, strconv.Itoa(parent))
			err := cmd.Run()
			code := -1
			if cmd.ProcessState != nil {
				code = cmd.ProcessState.ExitCode()
			}
			if err != nil {
				watch.failed(code)
			}
			enabled = systemProxyEnabled()
			if enabled {
				r, pid = readSkyRoute(dir, parent, expected)
			} else {
				r, pid = skyRoute{}, 0
			}
			process.observe(pid, r, enabled)
			logEnhancement(time.Now(), "Skydive relay", action, "result", code, "listener", pid)
			if pid != 0 {
				watch.action(r, enabled, true, time.Now())
			}
		}
		if r.Sky != 0 && pid == 0 {
			d.health.observe("Skydive relay", "", "relay-unavailable")
		} else {
			d.health.observe("Skydive relay", "", "ready")
		}
		select {
		case <-ctx.Done():
			return
		case <-d.closed:
			return
		case <-tick.C:
		}
	}
}

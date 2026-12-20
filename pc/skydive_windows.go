package main

import (
	"context"
	"os"
	"os/exec"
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

func readSkyRoute(dir string) (r skyRoute) {
	dll, err := windows.LoadDLL(filepath.Join(dir, "CoDirexRoute.dll"))
	if err != nil {
		return
	}
	defer dll.Release()
	check, err := dll.FindProc("CheckRoute")
	if err != nil {
		return
	}
	check.Call(uintptr(os.Getpid()), uintptr(unsafe.Pointer(&r)), 0)
	return
}

type skyWatch struct {
	previous skyRoute
	declined bool
}

func (s *skyWatch) failed(code int) {
	// Only an explicit UAC cancellation suppresses future route changes.
	// previous still prevents a retry loop while the same route is active.
	s.declined = code == int(windows.ERROR_CANCELLED)
}

func (s *skyWatch) start(r skyRoute, enabled bool) bool {
	if !enabled {
		*s = skyWatch{}
		return false
	}
	if s.declined || s.previous == r {
		return false
	}
	s.previous = r
	return r.Sky != 0 && r.Core != 0 && r.Port != 0
}

func (d *desktopPipe) watchSkydive(ctx context.Context) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var watch skyWatch
	for {
		enabled := systemProxyEnabled()
		var r skyRoute
		if enabled {
			r = readSkyRoute(dir)
		}
		if watch.start(r, enabled) {
			cmd := exec.Command(filepath.Join(dir, "CoDirexLauncher.exe"), "-StartSkydive", strconv.Itoa(os.Getpid()))
			if err := cmd.Run(); err != nil {
				if exit, ok := err.(*exec.ExitError); ok {
					watch.failed(exit.ExitCode())
				}
				d.health.observe("Skydive relay", "", "relay-unavailable")
			} else {
				d.health.observe("Skydive relay", "", "ready")
			}
		} else if !enabled {
			d.health.observe("Skydive relay", "", "ready")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

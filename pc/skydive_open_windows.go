package main

import (
	"context"
	_ "embed"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed skydive_open.js
var openSkydiveJS string

// Avoid toggling an existing launcher. The skill independently validates
// the executable and parent before using any child it finds.
func skyRunning() (bool, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = windows.Process32First(h, &p); err == nil; err = windows.Process32Next(h, &p) {
		if strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), "Skydive.exe") {
			return true, nil
		}
	}
	if err == windows.ERROR_NO_MORE_FILES {
		return false, nil
	}
	return false, err
}

func (d *desktopPipe) openSkydive(ctx context.Context) string {
	// Retry discovery only. A lost response after dispatch must not cause
	// a second call, even when the original renderer has been replaced.
	for {
		ids, err := d.windows(ctx)
		if err != nil {
			return "desktop-unavailable"
		}
		if len(ids) > 1 {
			return "ambiguous"
		}
		if len(ids) == 1 && d.windowValue(ctx, ids[0], openSkydiveJS, []byte("false"), "Skydive launcher") == "ready" {
			return d.requestSkydive(skyRunning, func() string {
				return d.windowValue(ctx, ids[0], openSkydiveJS, []byte("true"), "Skydive launcher")
			})
		}
		select {
		case <-ctx.Done():
			return "unavailable"
		case <-time.After(600 * time.Millisecond):
		}
	}
}

func (d *desktopPipe) requestSkydive(running func() (bool, error), open func() string) string {
	active, err := running()
	if err != nil {
		return "process-check-failed"
	}
	if active {
		return "existing"
	}
	if time.Since(d.skyOpening) < 40*time.Second {
		return "pending"
	}
	d.skyOpening = time.Now()
	result := open()
	if result == "" {
		return "unknown"
	}
	if result == "requested" || result == "no-service" || result == "no-runtime" || result == "rejected" {
		d.skyOpening = time.Time{}
	}
	return result
}

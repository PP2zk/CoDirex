package main

import (
	"bytes"
	"testing"

	"time"
)

func TestEnhancementAlerts(t *testing.T) {
	var state rendererState
	now := time.Now()
	check := func(code string, want bool) {
		t.Helper()
		if _, got := state.update(now, "348410.abcd.js", code); got != want {
			t.Fatalf("%s alert = %t", code, got)
		}
	}
	check("activity-cache", true)
	check("activity-cache", false)
	check("ready", false)
	check("entry", false)
	now = now.Add(time.Minute)
	check("entry", true)
	check("entry", false)
	check("ready", false)
	check("picker-pending", false)
	now = now.Add(time.Minute)
	check("picker-pending", false)
	check("picker-api", true)
	check("picker-api", false)
	check("service", false)
	check("picker-api", false)
	check("ready", false)
	check("picker-api", true)
}

func TestPickerMissingAfterMount(t *testing.T) {
	var state rendererState
	now := time.Now()
	state.update(now, "", "picker-pending")
	if _, warn := state.update(now.Add(time.Minute), "", "picker-missing"); warn {
		t.Fatal("alert during load")
	}
	if _, warn := state.update(now.Add(2*time.Minute), "", "picker-missing"); !warn {
		t.Fatal("missing picker not reported")
	}
}

type trayBuffer struct {
	bytes.Buffer
	closed bool
}

func (b *trayBuffer) Close() error { b.closed = true; return nil }

func TestTrayGroupsAndRemovesRecoveredFeatures(t *testing.T) {
	b := new(trayBuffer)
	h := rendererHealth{tray: b, states: map[string]rendererState{
		"Effort picker": {warned: true}, "Activity titles": {warned: true, status: "activity-cache"}, "Dictation": {},
	}}
	h.syncTray()
	h.states["Activity titles"] = rendererState{}
	h.syncTray()
	h.states["Effort picker"] = rendererState{}
	h.syncTray()
	if h.tray != nil || !b.closed || b.String() != "Desktop activity title sync\tEffort picker\nEffort picker\n" {
		t.Fatal(b.String())
	}
}

package main

import (
	"errors"
	"testing"
	"time"
)

func TestSkydiveNativeLaunch(t *testing.T) {
	var d desktopPipe
	calls := 0
	missing := func() (bool, error) { return false, nil }
	existing := func() (bool, error) { return true, nil }
	failed := func() (bool, error) { return false, errors.New("snapshot failed") }
	dispatch := func() string { calls++; return "" }
	if d.requestSkydive(existing, dispatch) != "existing" || d.requestSkydive(failed, dispatch) != "process-check-failed" || calls != 0 {
		t.Fatal("unexpected launch")
	}
	if d.requestSkydive(missing, dispatch) != "unknown" || d.requestSkydive(missing, dispatch) != "pending" || calls != 1 {
		t.Fatal("ambiguous dispatch replayed")
	}
	if d.requestSkydive(existing, dispatch) != "existing" || calls != 1 {
		t.Fatal("late child ignored")
	}
	d.skyOpening = time.Now().Add(-time.Minute)
	if d.requestSkydive(missing, func() string { calls++; return "requested" }) != "requested" || calls != 2 {
		t.Fatal("fresh request unavailable")
	}
}

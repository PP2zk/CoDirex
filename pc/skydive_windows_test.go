package main

import "testing"

func TestSkydiveRouteLifecycle(t *testing.T) {
	var watcher skyWatch
	active := skyRoute{27264, 16288, 7897}
	for i, tc := range []struct {
		enabled bool
		route   skyRoute
		want    bool
	}{
		{false, active, false},
		{true, skyRoute{}, false},
		{true, active, true},
		{true, active, false},
		{false, active, false},
		{true, active, true},
		{true, skyRoute{27264, 16288, 7898}, true},
		{true, skyRoute{27265, 16288, 7898}, true},
	} {
		if watcher.start(tc.route, tc.enabled) != tc.want {
			t.Fatal(i)
		}
	}
	if !watcher.start(active, true) {
		t.Fatal("expected a new attempt for the original Skydive process")
	}
	watcher.failed(5)
	if watcher.start(active, true) || watcher.start(skyRoute{}, true) || !watcher.start(active, true) {
		t.Fatal("route failure should retry only after a route change")
	}
	watcher.failed(1223)
	if watcher.start(skyRoute{}, true) || watcher.start(active, true) {
		t.Fatal("repeated elevation")
	}
	watcher.start(active, false)
	if !watcher.start(active, true) {
		t.Fatal("could not retry after toggling proxy")
	}
}

package main

import (
	"testing"
	"time"
)

func TestSkydiveRouteLifecycle(t *testing.T) {
	var watch skyWatch
	route := skyRoute{27264, 16288, 7897}
	now := time.Now()
	check := func(sec int, r skyRoute, enabled, live bool, want string) {
		t.Helper()
		if got := watch.action(r, enabled, live, now.Add(time.Duration(sec)*time.Second)); got != want {
			t.Fatalf("at %ds: %q want %q", sec, got, want)
		}
	}
	check(0, route, false, false, "")
	check(1, skyRoute{}, true, false, "")
	check(2, route, true, false, "-StartSkydive")
	check(4, route, true, true, "")
	check(6, route, true, false, "-RecoverSkydive")
	watch.failed(5)
	check(8, route, true, false, "")
	check(10, route, true, false, "-RecoverSkydive")
	check(12, route, true, true, "")
	check(42, route, true, true, "")
	check(44, route, true, false, "-RecoverSkydive")
	route.Port++
	check(45, route, true, false, "-StartSkydive")
	watch.failed(1223)
	check(46, skyRoute{}, true, false, "")
	route.Sky++
	check(100, route, true, false, "")
	check(101, route, false, false, "")
	check(102, route, true, false, "-StartSkydive")
}

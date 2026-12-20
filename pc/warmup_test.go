package main

import (
	"context"
	"encoding/json"

	"os"
	"testing"
	"time"
)

func TestWarmupSession(t *testing.T) {
	var w warmSession
	for i := range 2 {
		w.start()
		if w.file == nil {
			t.Fatal("missing record file")
		}
		defer w.close()
		path := w.file.Name()
		if w.skip(queueThread, false) {
			t.Fatal("reused previous run")
		}
		w.record("loading:" + queueThread)
		if w.skip(queueThread, false) {
			t.Fatal("a pending navigation is not loaded")
		}
		w.record(queueThread)
		w.record(queueThread)
		stat, err := w.file.Stat()
		if !w.skip(queueThread, false) || w.skip(fixtureThread, false) || err != nil || stat.Size() != int64(len(queueThread)+1) {
			t.Fatal(i, stat, err)
		}
		w.close()
		if _, err = os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("session file survived", err)
		}
	}
}

func TestWarmupOnEntry(t *testing.T) {
	f := &notificationFixture{}
	f.b = newBroker(f)
	ln := newQuestionPipe(t)
	s := &service{rpc: f.b, questionPipe: ln.Addr().String()}
	discovery := &discoveryFixture{tray: true, ignoreLink: true}
	d := &desktopPipe{writer: discovery, closed: make(chan struct{})}
	discovery.d = d
	d.warm.start()
	defer d.warm.close()
	opened := make(chan string, 8)
	handled := make(chan string, 8)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var q editInput
			if json.NewDecoder(conn).Decode(&q) == nil && q.Warmup {
				d.warmOnce(ctx, conn, q.ID, q.Unloaded, func(id string) error { opened <- id; return nil })
				handled <- q.ID
			}
			conn.Close()
		}
	}()
	list := openFeed(t, s, "")
	readFeed(t, list)
	list.CloseNow()
	enter := func(want bool) {
		c := openFeed(t, s, fixtureThread)
		readFeed(t, c)
		defer c.CloseNow()
		select {
		case id := <-handled:
			if id != fixtureThread {
				t.Fatal(id)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no warmup")
		}
		select {
		case got := <-opened:
			if !want || got != fixtureThread {
				t.Fatal("unexpected navigation", got)
			}
		default:
			if want {
				t.Fatal("missing navigation")
			}
		}
		f.b.broadcast(fixtureThread, "item/started")
		readFeed(t, c)
		select {
		case <-handled:
			t.Fatal("snapshot triggered navigation")
		case <-time.After(70 * time.Millisecond):
		}
	}
	enter(true)
	enter(false)
	d.warm.Lock()
	d.warm.pending[fixtureThread] = time.Now().Add(-time.Second)
	d.warm.Unlock()
	enter(true)
	d.warm.record(fixtureThread)
	enter(false)

	event := func(method, thread, result string) {
		t.Helper()
		req, _ := json.Marshal(object{"method": method, "id": "desktop:1", "params": object{"threadId": thread}})
		if err := f.b.forwardDesktop(req); err != nil {
			t.Fatal(err)
		}
		f.b.residency.reply([]byte(`{"id":"desktop:1",` + result + `}`))
	}
	const released = `"result":{"status":"unsubscribed"}`
	const resumed = `"result":{"thread":{"id":"` + fixtureThread + `"}}`
	event("thread/unsubscribe", fixtureThread, `"error":{"code":-1}`)
	event("thread/unsubscribe", queueThread, released)
	enter(false)
	event("thread/unsubscribe", fixtureThread, released)
	event("thread/resume", fixtureThread, resumed)
	enter(false)
	event("thread/unsubscribe", fixtureThread, released)
	event("thread/resume", fixtureThread, `"error":{"code":-1}`)
	enter(true)
	enter(false)
	event("thread/resume", fixtureThread, resumed)
	d.warm.record(fixtureThread)
	enter(false)
	event("thread/unsubscribe", fixtureThread, released)
	enter(true)
}

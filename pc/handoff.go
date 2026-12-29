package main

import (
	"context"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type resumeInfo struct{ Thread thread }

func (l *lightRuntime) resume(ctx context.Context, b *broker, id, path string) bool {
	var r resumeInfo
	err := b.call(ctx, "thread/resume", object{"threadId": id, "excludeTurns": true, "config": object{"thread_unload_delay_secs": 0}}, &r)
	return err == nil && r.Thread.ID == id && strings.EqualFold(cleanRoot(r.Thread.Path), path)
}

// A dispatched revert can have committed even on a broken pipe. Never retry it.
func (l *lightRuntime) worker(ctx context.Context, plan []byte, id, leaf string, params object) (result json.RawMessage, sent bool) {
	f, err := os.CreateTemp("", "codirex-history-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(plan)
	if f.Close() != nil || err != nil || len(f.Name()) >= 250 {
		return
	}
	gateName := "Local\\CoDirex-" + fmt.Sprint(os.Getpid(), "-", time.Now().UnixNano())
	name, _ := windows.UTF16PtrFromString(gateName)
	gate, err := windows.CreateEvent(nil, 1, 0, name)
	if err != nil {
		return
	}
	defer windows.CloseHandle(gate)
	c := l.command()
	signalHandle := cacheSignal(c)
	if signalHandle == 0 {
		return
	}
	defer windows.CloseHandle(signalHandle)
	c.Env = append(c.Env, "CODIREX_CACHE_PLAN="+f.Name(), "CODIREX_CACHE_EVENT="+gateName)
	_, in, out, err := startRuntime(c)
	if err != nil {
		return
	}
	child := newBroker(in)
	done := make(chan error, 1)
	go func() {
		err := lines(out, func(line []byte) error { child.consume(line); return nil })
		if e := c.Wait(); e != nil {
			err = e
		}
		done <- err
	}()
	defer func() {
		windows.ResetEvent(gate)
		in.Close()
		select {
		case err := <-done:
			if err != nil {
				result = nil
			}
		case <-time.After(5 * time.Second):
			result = nil
		}
	}()
	var init struct{ CodexHome string }
	if child.call(ctx, "initialize", object{"clientInfo": object{"name": "codirex_history", "version": "1.0"}, "capabilities": object{"experimentalApi": true}}, &init) != nil ||
		!strings.EqualFold(cleanRoot(init.CodexHome), l.home) || child.send([]byte("{\"method\":\"initialized\",\"params\":{}}\n")) != nil {
		return
	}
	if !cacheAttached(signalHandle) || l.leaf(id) != leaf || windows.SetEvent(gate) != nil || !l.resume(ctx, child, id, leaf) || l.leaf(id) != leaf || ctx.Err() != nil {
		return
	}
	sent = true
	if child.call(ctx, "thread/revert", params, &result) != nil {
		result = nil
	}
	return
}

func (b *broker) handoff(line []byte, rpc json.RawMessage, id string) {
	l := b.light
	ctx, cancel := context.WithTimeout(l.ctx, 18*time.Second)
	defer cancel()
	start := time.Now()
	reason := "parameters"
	defer func() { (&historyTrace{reason: reason}).record("handoff", start, reason == "") }()
	native := func() {
		l.editing.Delete(id)
		if l.ctx.Err() == nil {
			_ = b.send(line)
		}
	}
	fail := func() {
		l.editing.Delete(id)
		_ = b.toDesktop(object{"id": rpc, "error": object{"code": -32603, "message": "Could not verify the edit. Reopen the chat and check its history before retrying."}})
	}
	var req struct{ Params object }
	if json.Unmarshal(line, &req) != nil || len(req.Params) != 2 {
		native()
		return
	}
	if reason = l.ineligibleReason(id); reason != "" {
		native()
		return
	}
	leaf := l.leaf(id)
	plan := makeInventory(l.home, leaf, id)
	if len(plan) == 0 {
		reason = "inventory"
		native()
		return
	}
	var current resumeInfo
	if b.call(ctx, "thread/read", object{"threadId": id, "includeTurns": false}, &current) != nil || current.Thread.ID != id ||
		current.Thread.Status.Type != "idle" || cleanRoot(current.Thread.Path) != leaf {
		reason = "state"
		native()
		return
	}
	// A goal may schedule new work on resume. Keep it on its owning server.
	hasGoal := false
	if !readProjection(filepath.Join(l.home, "goals_1.sqlite"), "SELECT 1 FROM thread_goals WHERE thread_id='"+id+"'", func([]string) bool { hasGoal = true; return true }) || hasGoal {
		reason = "goal"
		native()
		return
	}
	closed := make(chan struct{}, 1)
	l.closed.Store(id, closed)
	defer l.closed.CompareAndDelete(id, closed)
	var res struct{ Status string }
	reason = "release"
	if b.call(ctx, "thread/unsubscribe", object{"threadId": id}, &res) != nil {
		fail()
		return
	}
	if res.Status != "unsubscribed" {
		native()
		return
	}
	select {
	case <-closed:
	case <-time.After(900 * time.Millisecond):
		if l.resume(ctx, b, id, leaf) {
			native()
		} else {
			fail()
		}
		return
	case <-ctx.Done():
		fail()
		return
	}
	l.closed.CompareAndDelete(id, closed)
	reason = "worker"
	raw, sent := l.worker(ctx, plan, id, leaf, req.Params)
	after := l.leaf(id)
	if !sent {
		if after == leaf && l.resume(ctx, b, id, leaf) {
			native()
		} else {
			fail()
		}
		return
	}
	var revised resumeInfo
	if json.Unmarshal(raw, &revised) != nil || revised.Thread.ID != id || after == "" || after == leaf || cleanRoot(revised.Thread.Path) != after {
		reason = "uncertain"
		// Recover the subscription only. Never repeat a dispatched revert.
		if after != "" && ctx.Err() == nil {
			l.resume(ctx, b, id, after)
		}
		fail()
		return
	}
	changed := object{"method": "thread/reverted", "params": object{"threadId": id}}
	data, _ := json.Marshal(changed)
	b.observe(data)
	_ = b.toDesktop(changed)
	reason = "resume"
	if !l.resume(ctx, b, id, after) {
		fail()
		return
	}
	reply, _ := json.Marshal(object{"id": rpc, "result": raw})
	b.consume(reply)
	reason = ""
	// The desktop may issue turn/start immediately upon seeing the reply.
	l.editing.Delete(id)
	_ = b.writeDesktop(append(reply, '\n'))
}

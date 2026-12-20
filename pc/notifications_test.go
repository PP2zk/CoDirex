package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const fixtureThread = "11111111-1111-4111-8111-111111111111"

type notificationFixture struct {
	b             *broker
	unread        atomic.Bool
	completed     atomic.Int64
	calls         atomic.Int32
	outsideRecent bool
	active        bool
}

func (f *notificationFixture) Write(line []byte) (int, error) {
	var q struct {
		ID, Method string
		Params     struct {
			IncludedThreadIDs            []string
			CurrentAccountOnly, Archived *bool
			UseStateDbOnly               bool
			Limit                        int
			ModelProviders               []string
		}
	}
	if err := json.Unmarshal(line, &q); err != nil {
		return 0, err
	}
	f.calls.Add(1)
	result := object{}
	switch q.Method {
	case "account/rateLimits/read":
		result["accountId"] = "private"
		result["rateLimits"] = object{"primary": object{"windowDurationMins": 60, "usedPercent": 99}}
		windows := object{"primary": object{"windowDurationMins": 10080, "usedPercent": f.calls.Load(), "resetsAt": 1234567890}}
		if f.calls.Load() > 1 {
			windows["secondary"] = object{"windowDurationMins": 300, "usedPercent": 0}
		}
		result["rateLimitsByLimitId"] = object{"codex": windows}
	case "thread/read":
		result["thread"] = object{"id": fixtureThread, "cwd": "private", "status": object{"type": "idle"}}
	case "thread/list":
		if f.outsideRecent {
			p := q.Params
			if p.CurrentAccountOnly != nil || p.Archived == nil || *p.Archived || !p.UseStateDbOnly || p.Limit != 1 || p.ModelProviders == nil || len(p.IncludedThreadIDs) != 1 || p.IncludedThreadIDs[0] != fixtureThread {
				result["data"] = []object{}
				break
			}
		}
		mode := "idle"
		if f.active {
			mode = "active"
		}
		result["data"] = []object{{"id": fixtureThread, "name": "Socket test", "status": object{"type": mode}, "cwd": "private"}}
		if f.unread.Load() {
			result["readStates"] = object{fixtureThread: object{"firstUnread": object{"type": "turn"}}}
		}
	case "thread/turns/list":
		result["data"] = []turn{{ID: "done", Status: "completed", CompletedAt: f.completed.Load()}}
	}
	response, _ := json.Marshal(object{"id": q.ID, "result": result})
	f.b.consume(response)
	return len(line), nil
}

func (f *notificationFixture) complete() {
	f.completed.Store(time.Now().Unix())
	f.unread.Store(true)
	f.b.observe([]byte(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `"}}`))
}

func TestPushUnpair(t *testing.T) {
	f := &notificationFixture{}
	f.b = newBroker(f)
	i, err := createIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"phone", "other"} {
		h := sha256.Sum256([]byte(token))
		i.Devices = append(i.Devices, device{Digest: h[:]})
	}
	path := t.TempDir() + "/pair.bin"
	if err := saveIdentity(path, i); err != nil {
		t.Fatal(err)
	}
	p := &pairing{identity: i, file: path}
	ts := httptest.NewTLSServer(api{&service{rpc: f.b}, p})
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	open := func(route, token string) *websocket.Conn {
		t.Helper()
		c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(ts.URL, "https")+route,
			&websocket.DialOptions{HTTPClient: ts.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		if route == "/live" {
			if err := wsjson.Write(ctx, c, object{}); err != nil {
				t.Fatal(err)
			}
		}
		readFeed(t, c)
		return c
	}
	live := open("/live", "phone")
	usage := open("/usage", "phone")
	alert := open("/notifications", "phone")
	other := open("/live", "other")
	fast, end := context.WithTimeout(ctx, time.Second)
	defer end()
	if _, err := manageDevices(path, i.Devices[0].id()); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*websocket.Conn{live, alert, usage} {
		_, _, err := c.Read(fast)
		var closeErr websocket.CloseError
		if !errors.As(err, &closeErr) || closeErr.Code != 4001 || closeErr.Reason != "unpaired" {
			t.Fatal(err)
		}
	}
	f.b.broadcast(fixtureThread, "turn/completed")
	readFeed(t, other)
}

func TestNotificationSocket(t *testing.T) {
	f := &notificationFixture{}
	f.b = newBroker(f)
	hash := sha256.Sum256([]byte("phone"))
	p := &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}
	ts := httptest.NewTLSServer(api{&service{rpc: f.b}, p})
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dial := func(token, origin string) (*websocket.Conn, error) {
		headers := http.Header{"Authorization": {"Bearer " + token}}
		if origin != "" {
			headers.Set("Origin", origin)
		}
		c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(ts.URL, "https")+"/notifications",
			&websocket.DialOptions{HTTPClient: ts.Client(), HTTPHeader: headers})
		return c, err
	}
	for _, bad := range [][2]string{{"wrong", ""}, {"phone", "https://untrusted.invalid"}} {
		if c, err := dial(bad[0], bad[1]); err == nil {
			c.CloseNow()
			t.Fatal("accepted invalid subscription")
		}
	}
	connect := func() *websocket.Conn {
		c, err := dial("phone", "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	read := func(c *websocket.Conn, want string) {
		var page struct {
			ServerTime int64
			Data       []struct{ ID, Completion, Cwd string }
		}
		if err := wsjson.Read(ctx, c, &page); err != nil {
			t.Fatal(err)
		}
		if page.ServerTime == 0 || len(page.Data) != 1 || page.Data[0].ID != fixtureThread || page.Data[0].Completion != want || page.Data[0].Cwd != "" {
			t.Fatalf("unexpected snapshot %+v", page)
		}
	}
	c := connect()
	for range 3 {
		read(c, "")
	}
	count := f.calls.Load()
	time.Sleep(1700 * time.Millisecond)
	if f.calls.Load() != count {
		t.Fatal("idle connection still polling")
	}
	f.complete()
	read(c, "done")
	read(c, "done")
	c.CloseNow()
	c = connect()
	read(c, "done")
	f.unread.Store(false)
	f.b.signalWatchers()
	read(c, "")
	p.Lock()
	p.Devices = nil
	p.Unlock()
	f.b.signalWatchers()
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("revoked connection remained open")
	}
}

func TestPendingFeed(t *testing.T) {
	f := &notificationFixture{active: true}
	f.b = newBroker(f)
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: f.b}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	ts := httptest.NewTLSServer(a)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	headers := http.Header{"Authorization": {"Bearer phone"}}
	headers.Set("X-CoDirex-Notify-Since", "0")
	headers.Set("X-CoDirex-Turn-Events", "1")
	c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(ts.URL, "https")+"/notifications", &websocket.DialOptions{HTTPClient: ts.Client(), HTTPHeader: headers})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	read := func(want int) {
		t.Helper()
		var msg struct {
			Data []struct{ ActiveFlags, InputKeys []string }
		}
		if err := wsjson.Read(ctx, c, &msg); err != nil {
			t.Fatal(err)
		}
		if len(msg.Data) != 1 || len(msg.Data[0].InputKeys) != want || len(msg.Data[0].ActiveFlags) != want {
			t.Fatalf("got %+v", msg)
		}
	}
	for range 3 {
		read(0)
	}
	feed := &liveFeed{state: make(chan struct{}, 1)}
	f.b.feeds.Store(feed, true)
	defer f.b.feeds.Delete(feed)
	event := func(method string, params object, want int) {
		t.Helper()
		params["threadId"] = fixtureThread
		params["turnId"] = "turn"
		raw, _ := json.Marshal(object{"method": method, "params": params, "id": 73})
		f.b.observe(raw)
		select {
		case <-feed.state:
		default:
			t.Fatal("list not woken", method)
		}
		page, err := a.list(ctx, request{})
		if err != nil {
			t.Fatal(err)
		}
		row := page["data"].([]object)[0]
		keys, _ := row["inputKeys"].([]string)
		if len(keys) != want || strings.Contains(fmt.Sprint(row), "sensitive") {
			t.Fatal(row)
		}
		read(want)
	}
	event("item/completed", object{"item": object{"id": "call_1", "type": "agentMessage", "delivery": "async", "questions": []object{{"title": "sensitive"}}}}, 1)
	event(commandApproval, object{"itemId": "cmd", "command": "sensitive"}, 2)
	event("serverRequest/resolved", object{"requestId": 73}, 1)
	event("turn/completed", object{"turn": object{"id": "turn"}}, 0)
}

func TestNotificationDirectQueue(t *testing.T) {
	f := &notificationFixture{outsideRecent: true}
	f.b = newBroker(f)
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: f.b}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	ts := httptest.NewTLSServer(a)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	headers := http.Header{"Authorization": {"Bearer phone"}}
	headers.Set("X-CoDirex-Notify-Since", "0")
	headers.Set("X-CoDirex-Turn-Events", "1")
	c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(ts.URL, "https")+"/notifications", &websocket.DialOptions{HTTPClient: ts.Client(), HTTPHeader: headers})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	var baseline struct{ NotifySince int64 }
	if err := wsjson.Read(ctx, c, &baseline); err != nil || baseline.NotifySince == 0 {
		t.Fatal(err, baseline)
	}
	send := func(id, turn, status string, at int64) {
		raw, _ := json.Marshal(object{"method": "turn/completed", "params": object{"threadId": id, "turn": object{"id": turn, "status": status, "completedAt": at}}})
		f.b.observe(raw)
	}
	send("archived-thread", "other", "completed", baseline.NotifySince)
	send(fixtureThread, "failed", "failed", baseline.NotifySince)
	send(fixtureThread, "old", "completed", baseline.NotifySince-1)
	send(fixtureThread, "first", "completed", baseline.NotifySince)
	f.b.observe([]byte(`{"method":"turn/started","params":{"threadId":"` + fixtureThread + `"}}`))
	send(fixtureThread, "second", "completed", baseline.NotifySince)
	for _, want := range []string{"first", "second"} {
		for {
			var frame struct{ TurnCompleted map[string]any }
			if err := wsjson.Read(ctx, c, &frame); err != nil {
				t.Fatal(err)
			}
			if frame.TurnCompleted == nil {
				continue
			}
			if frame.TurnCompleted["completion"] != want || frame.TurnCompleted["id"] != fixtureThread || len(frame.TurnCompleted) != 4 {
				t.Fatal(want, frame)
			}
			break
		}
	}
}

func TestNotificationSocketPhoneReadScope(t *testing.T) {
	f := &notificationFixture{}
	f.b = newBroker(f)
	f.completed.Store(time.Now().Unix() - 120)
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: f.b}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	ts := httptest.NewTLSServer(a)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	connect := func(cutoff int64) *websocket.Conn {
		headers := http.Header{"Authorization": {"Bearer phone"}}
		headers.Set("X-CoDirex-Notify-Since", strconv.FormatInt(cutoff, 10))
		c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(ts.URL, "https")+"/notifications",
			&websocket.DialOptions{HTTPClient: ts.Client(), HTTPHeader: headers})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	read := func(c *websocket.Conn, want string) int64 {
		var frame struct {
			NotifySince int64
			Data        []struct{ Completion string }
		}
		if err := wsjson.Read(ctx, c, &frame); err != nil || frame.NotifySince <= 0 || len(frame.Data) != 1 || frame.Data[0].Completion != want {
			t.Fatal("phone snapshot", frame, err)
		}
		return frame.NotifySince
	}
	c := connect(0)
	cutoff := read(c, "")
	read(c, "")
	read(c, "")
	f.complete()
	// Reproduce the desktop marking a turn read before the first 250 ms check.
	f.unread.Store(false)
	f.b.observe([]byte(`{"method":"thread/readState/changed","params":{"threadId":"` + fixtureThread + `"}}`))
	if read(c, "done") != cutoff || read(c, "done") != cutoff {
		t.Fatal("moved cutoff")
	}
	page, err := a.list(ctx, request{})
	if err != nil || page["data"].([]object)[0]["completion"] != nil {
		t.Fatal("legacy list ignored desktop read")
	}
	for _, body := range []string{`{}`, `{"search":"socket","cursor":"older"}`} {
		r := httptest.NewRequest("POST", "/threads", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer phone")
		r.Header.Set("X-CoDirex-Phone-Reads", "1")
		status, page := a.route(r)
		if status != 200 || len(page["data"].([]object)) != 1 || page["data"].([]object)[0]["completion"] != "done" {
			t.Fatal("desktop read suppressed phone dot", status, page)
		}
	}
	c.CloseNow()
	if read(connect(cutoff), "done") != cutoff {
		t.Fatal("lost offline completion")
	}
}

func TestUsageSubscription(t *testing.T) {
	f := &notificationFixture{}
	f.b = newBroker(f)
	hash := sha256.Sum256([]byte("phone"))
	p := &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}
	ts := httptest.NewTLSServer(api{&service{rpc: f.b}, p})
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(ts.URL, "https")+"/usage", &websocket.DialOptions{HTTPClient: ts.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer phone"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for i := 1; i <= 2; i++ {
		var page object
		if err := wsjson.Read(ctx, conn, &page); err != nil {
			t.Fatal(err)
		}
		w := page["windows"].(map[string]any)
		if page["accountId"] != nil || w["weekly"].(map[string]any)["usedPercent"] != float64(i) || (w["fiveHour"] != nil) != (i == 2) {
			t.Fatal(page)
		}
		if i == 1 {
			f.b.observe([]byte(`{"method":"account/rateLimits/updated","params":{"rateLimits":{}}}`))
		}
	}
}

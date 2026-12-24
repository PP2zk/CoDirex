package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"golang.org/x/sys/windows"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Async questions can coexist with a running agent. Both feeds need
// request identities, never the prompt text, command or approval token.
func (b *broker) attachAttention(row object, t thread) {
	flags := slices.Clone(t.Status.ActiveFlags)
	var keys []string
	add := func(flag, turn, id string) {
		if !slices.Contains(flags, flag) {
			flags = append(flags, flag)
		}
		keys = append(keys, fmt.Sprintf("%x", sha256.Sum256([]byte(flag+"\x00"+turn+"\x00"+id))))
	}
	b.questions.Lock()
	for _, p := range b.questions.forms[t.ID] {
		if p.claimed == "" {
			add("waitingOnUserInput", p.Turn, p.ID)
		}
	}
	b.questions.Unlock()
	b.approvals.Lock()
	for _, a := range b.approvals.requests {
		if a.thread == t.ID {
			add("waitingOnApproval", a.turn, a.ID)
		}
	}
	b.approvals.Unlock()
	if len(keys) > 0 {
		slices.Sort(keys)
		row["inputKeys"] = keys
		row["activeFlags"] = flags
	}
}

type completionEvent struct {
	thread, turn string
	at           int64
}

// Never wait on a phone or a nested RPC in the desktop stdout reader.
// One pending wakeup suffices because each push reconciles current receipts.
func (b *broker) signalWatchers() {
	b.watchers.Range(func(key, _ any) bool {
		select {
		case key.(chan struct{}) <- struct{}{}:
		default:
		}
		return true
	})
}

// The event is a wakeup only. Confirm against pair.bin even if the signal
// arrives before subscription or the last snapshot races with Unpair.
func (a api) watchUnpair(c *websocket.Conn, token string) func() {
	if a.file == "" {
		return func() {}
	}
	check := func() bool {
		if a.access(token) != http.StatusUnauthorized {
			return false
		}
		c.Close(4001, "unpaired")
		return true
	}
	hash := sha256.Sum256([]byte(token))
	id := device{Digest: hash[:]}.id()
	event, err := windows.CreateEvent(nil, 1, 0, unpairEvent(id))
	if err != nil && err != windows.ERROR_ALREADY_EXISTS {
		return func() { check() }
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(event)
		return func() { check() }
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if check() {
			return
		}
		windows.WaitForMultipleObjects([]windows.Handle{event, stop}, false, windows.INFINITE)
		check()
	}()
	return func() {
		windows.SetEvent(stop)
		<-done
		windows.CloseHandle(stop)
		windows.CloseHandle(event)
	}
}

func (a api) socket(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.Method != "GET" || r.Header.Get("Origin") != "" || r.URL.RawQuery != "" || !ok || token == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if status := a.access(token); status != http.StatusOK {
		if status == http.StatusUnauthorized {
			w.Header().Set("X-CoDirex-Pairing", "unpaired")
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	b, ok := a.rpc.(*broker)
	if !ok {
		http.Error(w, "Unavailable", http.StatusServiceUnavailable)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	defer a.watchUnpair(conn, token)()
	if r.URL.Path == "/usage" {
		a.usageSocket(r.Context(), conn, b, token)
		return
	}
	if r.URL.Path == "/live" {
		a.liveSocket(r.Context(), conn, b, token, r.Header.Get(phoneReadsHeader) == "1")
		return
	}
	// A separate baseline prevents old desktop-read turns from surfacing on upgrade.
	var since int64
	if raw := r.Header.Get("X-CoDirex-Notify-Since"); raw != "" {
		since, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || since < 0 {
			return
		}
		if since == 0 || since > time.Now().Unix() {
			since = time.Now().Unix()
		}
	}
	ctx := conn.CloseRead(r.Context())
	wake := make(chan struct{}, 1)
	var events chan completionEvent
	if since > 0 && r.Header.Get("X-CoDirex-Turn-Events") == "1" {
		events = make(chan completionEvent, 64)
	}
	b.watchers.Store(wake, events)
	defer b.watchers.Delete(wake)
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()
	// Initial snapshot establishes a baseline or reconciles a reconnect.
	// Recheck after receipt propagation and immediate queued follow-ups.
	timer := time.NewTimer(0)
	defer timer.Stop()
	checks := 3
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if !a.heartbeat(ctx, conn, token) {
				return
			}
		case event := <-events:
			if !a.pushTurn(ctx, conn, token, since, event) {
				return
			}
		case <-wake:
			if checks == 0 {
				timer.Reset(250 * time.Millisecond)
			}
			checks = 3
		case <-timer.C:
			if !a.allowed(token) {
				return
			}
			if !a.pushCompletions(ctx, conn, token, since) {
				return
			}
			checks--
			if checks > 0 {
				timer.Reset(1500 * time.Millisecond)
			}
		}
	}
}

// A queued follow-up may already own the thread. Confirm local list visibility
// and title without substituting a different turn from the current snapshot.
func (a api) pushTurn(parent context.Context, conn *websocket.Conn, token string, since int64, event completionEvent) bool {
	if event.at > 0 && event.at < since {
		return true
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var page threadPage
	params := recentThreadParams(1)
	params["includedThreadIds"] = []string{event.thread}
	err := a.call(ctx, "thread/list", params, &page)
	if err != nil || ctx.Err() != nil || !a.allowed(token) {
		return false
	}
	for _, t := range page.Data {
		if t.ID != event.thread {
			continue
		}
		if a.silentTurn(t, event.turn) {
			return true
		}
		row := object{"id": t.ID, "title": t.displayTitle(), "completion": event.turn, "completedAt": event.at}
		return wsjson.Write(ctx, conn, object{"turnCompleted": row, "serverTime": time.Now().Unix(), "notifySince": since}) == nil
	}
	return true
}

func (a api) pushCompletions(parent context.Context, conn *websocket.Conn, token string, since int64) bool {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	page, err := a.listSince(ctx, request{}, since)
	if err != nil || ctx.Err() != nil || !a.allowed(token) {
		return false
	}
	rows := page["data"].([]object)
	for i, row := range rows {
		rows[i] = object{"id": row["id"], "title": row["title"]}
		rows[i]["status"] = row["status"]
		for _, key := range []string{"activeFlags", "inputKeys", "silentTurn"} {
			if v, ok := row[key]; ok {
				rows[i][key] = v
			}
		}
		if id, ok := row["completion"]; ok {
			rows[i]["completion"] = id
			rows[i]["completedAt"] = row["completedAt"]
		}
	}
	return wsjson.Write(ctx, conn, object{"data": rows, "serverTime": page["serverTime"], "notifySince": since}) == nil
}

func (a api) heartbeat(ctx context.Context, conn *websocket.Conn, token string) bool {
	if !a.allowed(token) {
		return false
	}
	ping, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Ping(ping) == nil
}

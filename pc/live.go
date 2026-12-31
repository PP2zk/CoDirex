package main

import (
	"context"
	"os"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Poll only file metadata while waiting for the first persisted item.
// A change schedules a normal authorized snapshot, never a direct UI update.
type emptyHeadWatch struct {
	path   string
	before os.FileInfo
}

func (w *emptyHeadWatch) unchanged() bool {
	after, err := os.Stat(w.path)
	return err == nil && os.SameFile(w.before, after) && w.before.Size() == after.Size() && w.before.ModTime().Equal(after.ModTime())
}

// A slow reader needs only the latest snapshot and latest cumulative text.
// Never enqueue unbounded token streams on the desktop stdout reader.
type liveFeed struct {
	id                  string
	state, text, settle chan struct{}
	archived            chan struct{}
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (b *broker) broadcast(id, method string) {
	// A paged list retains older rows across ordinary snapshots. Invalidate
	// those pages only for mutations that can remove rows from the query.
	switch method {
	case "thread/name/updated", "thread/archived", "thread/unarchived":
		b.sessionRevision.Store(uint64(time.Now().UnixNano()))
	}
	var text, chatOnly, settle bool
	switch method {
	case "item/agentMessage/delta":
		text, chatOnly = true, true
	case commandApproval, permissionsApproval, fileApproval, "item/tool/requestUserInput", "serverRequest/resolved", "questions/changed", "thread/status/changed", "thread/closed", "thread/archived", "thread/reverted":
		b.signalWatchers()
	case "thread/settings/updated", "thread/compacted", "item/started", "item/completed", "thread/queue/changed", "thread/prediction/updated", "turn/plan/updated", "turn/diff/updated":
		chatOnly = true
	case "user/sent", "turn/completed", "thread/readState/changed", "phone/action", "thread/started", "thread/rollback", "thread/rolledBack":
		settle = true
	case "project/changed", "thread/project/updated", "turn/started", "thread/name/updated", "thread/unarchived", "thread/metadata/updated":
	default:
		return
	}
	b.feeds.Range(func(key, _ any) bool {
		f := key.(*liveFeed)
		if method == "thread/archived" && f.id != "" && f.id == id && f.archived != nil {
			signal(f.archived)
			return true
		}
		if method == "project/changed" || f.id == id || (f.id == "" && !chatOnly) {
			if text {
				signal(f.text)
			} else {
				signal(f.state)
			}
			if settle {
				signal(f.settle)
			}
		}
		return true
	})
}

func (a api) liveSocket(parent context.Context, c *websocket.Conn, b *broker, token string, phoneReads bool) {
	var q struct {
		ID, Search            string
		Preview, WatchArchive bool
	}
	init, cancel := context.WithTimeout(parent, 5*time.Second)
	err := wsjson.Read(init, c, &q)
	cancel()
	if err != nil || (q.ID != "" && (!uuid.MatchString(q.ID) || q.Search != "")) {
		return
	}
	ctx := c.CloseRead(parent)
	f := &liveFeed{id: q.ID, state: make(chan struct{}, 1), text: make(chan struct{}, 1), settle: make(chan struct{}, 1)}
	if q.WatchArchive && q.ID != "" {
		f.archived = make(chan struct{}, 1)
	}
	b.feeds.Store(f, true)
	defer b.feeds.Delete(f)
	beat := time.NewTicker(30 * time.Second)
	defer beat.Stop()
	// Register before reading. Events during the RPC remain queued.
	snapshot := time.After(0)
	warmOnEntry := q.ID != "" && a.questionPipe != ""
	var flush, settled <-chan time.Time
	var hint atomic.Pointer[activityHint]
	var stopLabels context.CancelFunc
	defer func() {
		if stopLabels != nil {
			stopLabels()
		}
	}()
	var head string
	var emptyCheck <-chan time.Time
	emptyAttempts := 0
	var waiting *emptyHeadWatch
	scheduleCheck := func() {
		if waiting != nil && emptyCheck == nil && emptyAttempts < 14 {
			emptyCheck = time.After(750 * time.Millisecond)
			emptyAttempts++
		}
	}
	var sent partial
	for {
		var frame object
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			if !a.heartbeat(ctx, c, token) {
				return
			}
		case <-f.archived:
			frame = object{"id": q.ID, "archived": true, "messages": []object{}}
		case <-f.state:
			if snapshot == nil {
				snapshot = time.After(180 * time.Millisecond)
			}
		case <-f.settle:
			// Desktop read receipts and queued follow-ups can lag completion.
			settled = time.After(1500 * time.Millisecond)
		case <-f.text:
			if flush == nil {
				flush = time.After(80 * time.Millisecond)
			}
		case <-flush:
			flush = nil
			if v, ok := b.streams.Load(q.ID); ok {
				p := v.(partial)
				if head != p.turn || head == "" {
					if snapshot == nil {
						snapshot = time.After(0)
					}
				} else if p != sent && p.text != "" && !pendingBrowserMarker(p.text) {
					sent = p
					frame = object{"partial": p.message(), "turn": head}
				}
			}
		case <-emptyCheck:
			emptyCheck = nil
			if waiting != nil && waiting.unchanged() {
				scheduleCheck()
				continue
			}
			if snapshot == nil {
				snapshot = time.After(0)
			}
		case <-settled:
			settled = nil
			if snapshot == nil {
				snapshot = time.After(0)
			}
		case <-snapshot:
			snapshot = nil
			if !a.allowed(token) {
				return
			}
			read, done := context.WithTimeout(ctx, 30*time.Second)
			var page object
			if q.ID == "" {
				page, err = a.list(read, request{Search: q.Search, phoneReads: phoneReads})
			} else {
				var preview func(object)
				if q.Preview {
					q.Preview = false
					preview = func(frame object) {
						if !a.allowed(token) {
							done()
							return
						}
						send, stop := context.WithTimeout(read, 5*time.Second)
						defer stop()
						if wsjson.Write(send, c, frame) != nil {
							done()
						}
					}
				}
				var fresh *activityHint
				page, err = a.chatSnapshot(read, request{ID: q.ID}, true, preview, &fresh)
				hint.Store(fresh)
			}
			done()
			if err != nil {
				frame = object{"error": err.Error()}
			} else {
				sent = partial{}
				next, _ := page["headId"].(string)
				// Item events still take the normal fast path. Backstop a missed
				// first event without polling an idle connection indefinitely.
				waiting, _ = page["verifiedEmptyHead"].(*emptyHeadWatch)
				delete(page, "verifiedEmptyHead")
				if head != next || waiting == nil {
					emptyAttempts = 0
					emptyCheck = nil
				}
				scheduleCheck()
				if head != next && a.questionPipe != "" {
					if stopLabels != nil {
						stopLabels()
					}
					if uuid.MatchString(next) {
						var watch context.Context
						watch, stopLabels = context.WithCancel(ctx)
						go a.activities.watch(watch, a.questionPipe, q.ID, next, f.state, &hint)
					}
				}
				head = next
				frame = page
			}
		}
		if frame != nil {
			if !a.allowed(token) {
				return
			}
			send, done := context.WithTimeout(ctx, 10*time.Second)
			err = wsjson.Write(send, c, frame)
			done()
			if err != nil || frame["error"] != nil {
				return
			}
			if warmOnEntry && frame["id"] == q.ID && frame["slice"] == true {
				warmOnEntry = false
				go b.requestWarmup(ctx, a.questionPipe, q.ID)
			}
		}
	}
}

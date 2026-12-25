// Run from pc with go run ../android/checks/send.go. Pass the printed value
// to StateCheck with -e disposable yes -e send VALUE on an empty emulator.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func main() {
	var sends, reads [4]atomic.Int32
	var echo [2]atomic.Pointer[map[string]any]
	ready := make(chan struct{})
	delayed := make(chan struct{})
	done := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			http.Error(w, "fixture only", 403)
			return
		}
		var q struct{ ID, Action, RequestID, Text string }
		if r.URL.Path == "/action" {
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Action != "send" || q.RequestID == "" {
				panic("invalid send")
			}
			i := 0
			if q.Text == "send delayed" {
				i = 1
			} else if q.Text == "send rejected" {
				i = 2
			} else if q.Text == "send uncertain" {
				i = 3
			}
			if sends[i].Add(1) != 1 {
				panic("duplicate send")
			}
			if i >= 2 {
				w.WriteHeader(409)
				if i == 2 {
					fmt.Fprint(w, `{"error":"Rejected"}`)
				} else {
					fmt.Fprint(w, `{"error":"Desktop did not respond. Check the chat before retrying."}`)
				}
				return
			}
			echo[i].Store(&map[string]any{"id": "item", "sourceTurn": "new", "role": "user", "clientId": q.RequestID, "text": q.Text})
			if i == 0 {
				close(ready)
				time.Sleep(500 * time.Millisecond)
			}
			fmt.Fprint(w, `{"ok":true}`)
			if i == 1 {
				w.(http.Flusher).Flush()
				close(delayed)
			}
			return
		}
		if r.URL.Path != "/live" {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		if wsjson.Read(ctx, c, &q) != nil {
			return
		}
		if q.ID == "" {
			wsjson.Write(ctx, c, map[string]any{"data": []any{}})
			<-c.CloseRead(ctx).Done()
			return
		}
		i, label := 0, "early"
		if q.ID[0] == '2' {
			i, label = 1, "delayed"
		} else if q.ID[0] == '3' {
			i, label = 2, "rejected"
		} else if q.ID[0] == '4' {
			i, label = 3, "uncertain"
		}
		n := reads[i].Add(1)
		fmt.Println(label, "subscription", n)
		if n > int32(i+1) {
			panic("unexpected refresh")
		}
		var history []any
		for j := 0; j < 24; j++ {
			key := fmt.Sprint("older ", j)
			history = append(history, map[string]any{"id": key, "sourceTurn": key, "role": "user", "text": key})
		}
		page := map[string]any{"id": q.ID, "title": label, "status": "idle", "headId": "old", "messages": history, "suggestion": "Old suggestion"}
		ctx = c.CloseRead(ctx)
		if i >= 2 {
			wsjson.Write(ctx, c, page)
			<-ctx.Done()
			return
		}
		if n == 1 {
			wsjson.Write(ctx, c, page)
			if i == 1 {
				select {
				case <-delayed:
				case <-ctx.Done():
					return
				}
				time.Sleep(400 * time.Millisecond)
				page["title"] = "stale snapshot"
				page["suggestion"] = "Late suggestion"
				wsjson.Write(ctx, c, page)
				<-ctx.Done()
				return
			}
			select {
			case <-ready:
			case <-ctx.Done():
				return
			}
		}
		page["status"] = "active"
		page["turnId"] = "new"
		page["headId"] = "new"
		page["suggestion"] = "Next suggestion"
		page["messages"] = append(history, echo[i].Load())
		if wsjson.Write(ctx, c, page) != nil {
			return
		}
		time.Sleep(1200 * time.Millisecond)
		page["status"] = "idle"
		delete(page, "turnId")
		wsjson.Write(ctx, c, page)
		<-ctx.Done()
		if i == 1 {
			close(done)
		}
	}))
	defer server.Close()
	fmt.Println(strings.Split(server.Listener.Addr().String(), ":")[1] + ":" + base64.StdEncoding.EncodeToString(server.Certificate().Raw))
	select {
	case <-done:
	case <-time.After(90 * time.Second):
		panic("send test timeout")
	}
	fmt.Println("sends", sends[0].Load(), sends[1].Load(), "subscriptions", reads[0].Load(), reads[1].Load())
}

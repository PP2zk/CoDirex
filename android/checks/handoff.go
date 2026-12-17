// Run with go run ../android/checks/handoff.go from pc. Android emulator only.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"
)

func main() {
	var usages, resets atomic.Int32
	var lists, chats, notifications atomic.Int32
	done := make(chan struct{}, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			http.Error(w, "fixture only", 403)
			return
		}
		if r.URL.Path == "/usage/reset" {
			var req struct {
				Confirmed         bool
				Credit, RequestID string
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || !req.Confirmed || req.Credit != "fixture" || len(req.RequestID) != 36 || resets.Add(1) != 1 {
				panic("unexpected reset")
			}
			fmt.Println("mock reset")
			fmt.Fprint(w, `{"outcome":"reset"}`)
			return
		}
		if r.Method == http.MethodPost {
			var q struct{ Action, ID, Text, Profile, ProjectID string }
			if json.NewDecoder(r.Body).Decode(&q) == nil && q.ID == "" {
				if r.URL.Path == "/models" && q.Action == "new" {
					fmt.Fprint(w, `{"desktopSettings":{"model":"fixture"},"models":[{"model":"fixture","name":"Fixture"}]}`)
					return
				}
				if r.URL.Path == "/session" && q.Action == "projects" {
					fmt.Fprint(w, `{"projects":[{"name":"Other workspace","id":"other"}]}`)
					return
				}
				if r.URL.Path == "/permissions" && q.Action == "new" {
					mode := "auto"
					if q.ProjectID == "other" {
						mode = "full"
					}
					fmt.Fprintf(w, `{"idle":true,"defaultMode":"%s","modes":[
						{"id":"default","label":"Default permissions","description":"Run in the workspace sandbox. Ask you for elevated access.","allowed":true},
						{"id":"auto","label":"Auto-review","description":"Automatically review elevated requests.","allowed":true},
						{"id":"read","label":"Read only","description":"Restrict writes.","allowed":true},
						{"id":"full","label":"Full access","description":"Unrestricted access.","allowed":true}]}`, mode)
					return
				}
				if r.URL.Path == "/session" && q.Action == "create" && q.Text == "First draft" && q.Profile == "read" && q.ProjectID == "" {
					http.Error(w, `{"error":"Fixture rejected creation."}`, 400)
					return
				}
			}
			if q.Action == "create" && q.ProjectID == "other" && q.Profile == "" {
				http.Error(w, `{"error":"Inherited."}`, 400)
				return
			}
			http.Error(w, "unexpected post", 400)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := context.Background()
		switch r.URL.Path {
		case "/live":
			var q struct{ ID, Search string }
			if wsjson.Read(ctx, c, &q) != nil {
				return
			}
			if q.ID == "" {
				n := lists.Add(1)
				fmt.Println("list", n)
				// Leave two successive connections open without sending an initial snapshot.
				if n > 2 {
					title := "Recovered list"
					if q.Search == "Fixture" {
						title = "Fixture result"
					}
					wsjson.Write(ctx, c, map[string]any{"data": []any{map[string]any{"id": "chat", "title": title, "status": "idle"}}})
				}
			} else {
				n := chats.Add(1)
				fmt.Println("chat", n)
				if n == 2 {
					// Stall the first manual reconnect until the next tap replaces it.
					<-c.CloseRead(ctx).Done()
					return
				}
				if n == 4 {
					defer func() { done <- struct{}{} }()
				}
				wsjson.Write(ctx, c, map[string]any{"id": q.ID, "title": fmt.Sprint("Session ", n), "status": "idle", "messages": []any{}, "slice": true})
				if n == 1 {
					time.Sleep(time.Second)
					return
				}
			}
		case "/usage":
			var expiry int64
			if usages.Add(1) > 1 {
				expiry = time.Now().Unix() + 3600
			}
			wsjson.Write(ctx, c, map[string]any{"bankedResets": 1 - resets.Load(), "resetCredit": "fixture", "resetExpiresAt": expiry, "serverTime": time.Now().Unix(), "windows": map[string]any{
				"weekly": map[string]any{"windowDurationMins": 10080, "resetsAt": time.Now().Unix() + 302400, "usedPercent": 64},
			}})
		case "/notifications":
			n := notifications.Add(1)
			fmt.Println("notifications", n)
			wsjson.Write(ctx, c, map[string]any{"notifySince": n, "serverTime": time.Now().Unix(), "data": []any{}})
		default:
			panic("Unexpected endpoint " + r.URL.Path)
		}
		<-c.CloseRead(ctx).Done()
	}))
	fmt.Println(server.URL, base64.StdEncoding.EncodeToString(server.Certificate().Raw))
	select {
	case <-done:
	case <-time.After(3 * time.Minute):
	}
	server.Close()
}

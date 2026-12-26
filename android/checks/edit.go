// Run with go run edit.go. Pass the first line to StateCheck with -e edit
// on a disposable emulator. No real desktop or session is involved.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

func main() {
	var seen sync.Map
	done := make(chan struct{})
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ ID, RequestID, Action string }
		if r.Header.Get("Authorization") != "Bearer fixture" || r.Method != "POST" || json.NewDecoder(r.Body).Decode(&q) != nil || q.ID != "chat" {
			http.Error(w, "invalid", 400)
			return
		}
		key := q.RequestID + r.URL.Path
		if _, dup := seen.LoadOrStore(key, true); dup {
			panic("duplicate " + key)
		}
		fmt.Println(key)
		if r.URL.Path == "/action" && q.Action == "edit" {
			if q.RequestID == "reject" {
				w.WriteHeader(409)
				fmt.Fprint(w, `{"editRejected":true}`)
				return
			}
			time.Sleep(12 * time.Second)
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":"unconfirmed"}`)
			return
		}
		if r.URL.Path != "/edit/status" {
			http.NotFound(w, r)
			return
		}
		if q.RequestID == "late" {
			time.Sleep(6 * time.Second)
			fmt.Fprint(w, `{"confirmed":true}`)
			return
		}
		if q.RequestID == "timeout" {
			select {
			case <-r.Context().Done():
			case <-time.After(15 * time.Second):
			}
			close(done)
		}
	}))
	defer s.Close()
	fmt.Println(strings.Split(s.Listener.Addr().String(), ":")[1] + ":" + base64.StdEncoding.EncodeToString(s.Certificate().Raw))
	select {
	case <-done:
	case <-time.After(70 * time.Second):
		panic("missing request")
	}
}

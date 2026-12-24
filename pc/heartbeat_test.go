package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHeartbeatDelivery(t *testing.T) {
	const start = "<heartbeat>\n<automation_id>job</automation_id>"
	const end = start + "<decision>DONT_NOTIFY</decision><message>status</message></heartbeat>"
	for _, tc := range []struct {
		name, output, answer string
		silent               bool
	}{
		{"quiet", start, end, true},
		{"mixed quiet", start, "**Body**\r\n\r\n  " + end, true},
		{"mixed notify", start, "Body\n\n" + strings.Replace(end, "DONT_NOTIFY", "NOTIFY", 1), false},
		{"fenced", start, "```xml\n" + end + "\n```", false},
		{"ordinary mixed", "", "Body\n\n" + end, false},
		{"wrong mixed", start, "Body\n\n" + strings.Replace(end, "job", "other", 1), false},
		{"ordinary", "", end, false},
		{"notify", start, strings.Replace(end, "DONT_NOTIFY", "NOTIFY", 1), false},
		{"wrong job", start, strings.Replace(end, "job", "other", 1), false},
		{"quoted", start, "Example: " + end, false},
		{"partial", start, strings.TrimSuffix(end, "</heartbeat>"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &notificationFixture{}
			f.b = newBroker(f)
			f.completed.Store(time.Now().Unix())
			s := &service{rpc: f.b}
			emit := func(i object) {
				line, _ := json.Marshal(object{"method": "item/completed", "params": object{"threadId": fixtureThread, "turnId": "done", "item": i}})
				f.b.observe(line)
			}
			if tc.output != "" {
				emit(object{"type": "functionCallOutput", "name": "automation_run", "namespace": "agent", "kind": "automation", "output": tc.output})
			}
			emit(object{"type": "agentMessage", "phase": "final_answer", "text": tc.answer})
			for _, since := range []int64{0, 1} {
				r, err := s.listSince(context.Background(), request{phoneReads: true}, since)
				if err != nil {
					t.Fatal(err)
				}
				row := r["data"].([]object)[0]
				if (row["silentTurn"] == "done") != tc.silent || (row["completion"] == "done") == tc.silent {
					t.Fatal(row)
				}
			}
			if s.silentTurn(thread{ID: fixtureThread}, "other") {
				t.Fatal("suppressed another turn")
			}
			if tc.silent {
				hash := sha256.Sum256([]byte("phone"))
				a := api{s, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
				if !a.pushTurn(context.Background(), nil, "phone", 0, completionEvent{thread: fixtureThread, turn: "done"}) {
					t.Fatal("disconnected on quiet turn")
				}
			}
		})
	}
	h, ok := parseHeartbeat("job", strings.Replace(end, "DONT_NOTIFY", "NOTIFY", 1))
	if !ok || h.Message != "status" || h.Silent {
		t.Fatal(h)
	}
	for _, decision := range []string{"NOTIFY", "DONT_NOTIFY"} {
		body := "**Result**\n\nMore details."
		h, ok := parseHeartbeat("job", body+"\n\n"+strings.Replace(end, "DONT_NOTIFY", decision, 1))
		if !ok || h.Body != body || h.Message != "status" || h.Silent != (decision == "DONT_NOTIFY") {
			t.Fatal(h)
		}
	}
}

package main

import (
	"io"
	"strings"
	"testing"
	"time"
)

func TestDesktopEditReceipt(t *testing.T) {
	const revert = `{"id":12,"method":"thread/revert","params":{"threadId":"chat","beforeTurnId":"old"}}`
	const start = `{"id":"s","method":"turn/start","params":{"threadId":"chat","turnTrigger":"edit_user_message","input":[{"type":"text","text":"test"}]}}`
	const sent = `{"id":"s","result":{"turn":{"id":"new","status":"inProgress"}}}`
	for _, tc := range []struct {
		name, rev, send, result string
		want                    bool
	}{
		{"matching", revert, start, sent, true},
		{"other target", strings.Replace(revert, "old", "other", 1), start, sent, false},
		{"other chat", revert, strings.Replace(start, "chat", "other", 1), sent, false},
		{"append", revert, strings.Replace(start, "edit_user_message", "normal", 1), sent, false},
		{"different text", revert, strings.Replace(start, "test", "other", 1), sent, false},
		{"wrong response", revert, start, strings.Replace(sent, `"s"`, `"x"`, 1), false},
		{"failed", revert, start, `{"id":"s","error":{"message":"failed"}}`, false},
		{"stale", revert, start, strings.Replace(sent, "new", "old", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &broker{dest: io.Discard, prefix: "internal-"}
			e := &editReceipt{trace: &editTrace{start: time.Now()}, thread: "chat", target: "old", head: "head", text: "test"}
			b.editReceipt.Store(e)
			if err := b.forwardDesktop([]byte(tc.rev)); err != nil {
				t.Fatal(err)
			}
			b.consume([]byte(`{"id":12,"result":{}}`))
			if err := b.forwardDesktop([]byte(tc.send)); err != nil {
				t.Fatal(err)
			}
			if e.confirmed.Load() || b.consume([]byte(tc.result)) || e.confirmed.Load() != tc.want {
				t.Fatal("incorrect or intercepted confirmation")
			}
			if tc.want {
				stages := strings.Fields(e.trace.stages.String())
				if len(stages) != 4 {
					t.Fatal(stages)
				}
				for i, want := range []string{"revert=", "revertReply=", "start=", "startReply="} {
					if !strings.HasPrefix(stages[i], want) {
						t.Fatal(stages)
					}
				}
			}
		})
	}
}

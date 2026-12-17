package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
)

type voiceFixture struct {
	d       *desktopPipe
	started chan int
}

func (f *voiceFixture) Close() error { return nil }
func (f *voiceFixture) Write(data []byte) (int, error) {
	var q struct {
		ID     int
		Method string
		Params struct{ Expression string }
	}
	if err := json.Unmarshal(data[:len(data)-1], &q); err != nil {
		return 0, err
	}
	result := object{}
	switch q.Method {
	case "Target.getTargets":
		result["targetInfos"] = []object{{"type": "page", "url": "app://-/index.html", "targetId": "a"}}
	case "Target.attachToTarget":
		result["sessionId"] = "attached"
	case "Runtime.evaluate":
		if !strings.Contains(q.Params.Expression, "UklGR") || !strings.Contains(q.Params.Expression, "transcribePhoneRecording") {
			return 0, fmt.Errorf("expected WAV")
		}
		f.started <- q.ID
		return len(data), nil
	}
	raw, _ := json.Marshal(result)
	f.d.deliver(browserReply{ID: q.ID, Result: raw})
	return len(data), nil
}
func TestDesktopDictation(t *testing.T) {
	pipe := fmt.Sprintf("\\\\.\\pipe\\CoDirex-speech-%d-%d", os.Getpid(), time.Now().UnixNano())
	ln, err := winio.ListenPipe(pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f := &voiceFixture{started: make(chan int, 1)}
	d := &desktopPipe{writer: f, closed: make(chan struct{})}
	f.d = d
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	s := &service{questionPipe: pipe}
	for _, tc := range []struct{ reply, want string }{
		{`{"result":{"value":{"text":"draft only"}}}`, "draft only"},
		{`{"result":{"value":{"failure":"network"}}}`, "Network error between your computer and ChatGPT."},
		{`{"result":{"value":{"failure":"empty"}}}`, "No speech recognized. Try recording again."},
		{`{"result":{"value":{"failure":"auth"}}}`, "Sign in to ChatGPT on your computer."},
		{`{"exceptionDetails":{"text":"private details"},"result":{}}`, "ChatGPT transcription failed unexpectedly."},
	} {
		go func() {
			if c, err := ln.Accept(); err == nil {
				d.handle(c)
			}
		}()

		done := make(chan string, 1)
		go func() {
			r, err := s.dictate(ctx, request{ID: fixtureThread, Text: "zh-CN", Files: []upload{{Name: "voice.pcm", Data: make([]byte, pcmMinute)}}}, true)
			if err != nil {
				done <- err.Error()
				return
			}
			done <- r["text"].(string)
		}()
		select {
		case id := <-f.started:
			var targets struct{ TargetInfos []object }
			if err := d.call(ctx, "", "Target.getTargets", object{}, &targets); err != nil || len(targets.TargetInfos) != 1 {
				t.Fatal("concurrent editor call", err)
			}
			d.deliver(browserReply{ID: id, Result: json.RawMessage(tc.reply)})
		case e := <-done:
			t.Fatal(e)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if got := <-done; got != tc.want {
			t.Fatal(got)
		}
	}
}

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
)

//go:embed desktop_dictation.js
var dictationJS string

var noDictation = errors.New("ChatGPT dictation unavailable. Open ChatGPT with CoDirex or choose Local in Settings.")

type voiceResult struct {
	Text      string
	Failure   string
	Available bool
}

func (r voiceResult) transcript() (string, error) {
	if !r.Available {
		return "", noDictation
	}
	switch r.Failure {
	case "":
		if text := strings.TrimSpace(r.Text); text != "" {
			return text, nil
		}
	case "short":
		return "", errors.New("ChatGPT needs a longer recording.")
	case "empty":
		return "", errors.New("No speech recognized. Try recording again.")
	case "timeout":
		return "", errors.New("ChatGPT transcription timed out.")
	case "auth":
		return "", errors.New("Sign in to ChatGPT on your computer.")
	case "denied":
		return "", errors.New("ChatGPT denied transcription access.")
	case "limit":
		return "", errors.New("ChatGPT rate limit reached. Try again later.")
	case "service":
		return "", errors.New("ChatGPT service error. Try again later.")
	case "network":
		return "", errors.New("Network error between your computer and ChatGPT.")
	}
	return "", errors.New("ChatGPT transcription failed unexpectedly.")
}

func chatGPTDictation(ctx context.Context, pipe, id string, wav []byte) (string, error) {
	if pipe == "" {
		return "", noDictation
	}
	conn, err := winio.DialPipeContext(ctx, pipe)
	if err != nil {
		return "", noDictation
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	if json.NewEncoder(conn).Encode(editInput{ID: id, Voice: wav}) != nil {
		return "", noDictation
	}
	var result voiceResult
	if json.NewDecoder(io.LimitReader(conn, 420<<10)).Decode(&result) != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("Computer transcription timed out.")
		}
		return "", noDictation
	}
	return result.transcript()
}

func (d *desktopPipe) transcribe(c net.Conn, wav []byte) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	c.SetDeadline(time.Now().Add(51 * time.Second))
	if len(wav) < 6444 || len(wav) > pcmMinute+44 || len(wav)%2 != 0 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return
	}
	go func() { var buf [1]byte; c.Read(buf[:]); cancel() }()
	var targets struct {
		TargetInfos []struct{ Type, URL, TargetID string }
	}
	if d.call(ctx, "", "Target.getTargets", object{}, &targets) != nil {
		return
	}
	audio, _ := json.Marshal(wav)
	for _, t := range targets.TargetInfos {
		if t.Type != "page" || !desktopPage(t.URL) {
			continue
		}
		var a struct{ SessionID string }
		if d.call(ctx, "", "Target.attachToTarget", object{"targetId": t.TargetID, "flatten": true}, &a) != nil || a.SessionID == "" {
			continue
		}
		var r struct {
			Result struct {
				Value   json.RawMessage
				Subtype string
			}
			ExceptionDetails json.RawMessage
		}
		err := d.call(ctx, a.SessionID, "Runtime.evaluate", object{"expression": "(" + dictationJS + ")(" + string(audio) + ")", "awaitPromise": true, "returnByValue": true, "silent": true}, &r)
		cleanup, end := context.WithTimeout(context.Background(), time.Second)
		d.call(cleanup, "", "Target.detachFromTarget", object{"sessionId": a.SessionID}, &object{})
		end()
		// Only an explicit unsupported result permits checking another window.
		if err == nil && len(r.ExceptionDetails) == 0 && r.Result.Subtype == "null" {
			continue
		}
		if err != nil {
			return
		}
		var result voiceResult
		if len(r.ExceptionDetails) != 0 || json.Unmarshal(r.Result.Value, &result) != nil || len(result.Text) > 64<<10 {
			result = voiceResult{Failure: "unexpected"}
		}
		result.Available = true
		json.NewEncoder(c).Encode(result)
		return
	}
}

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Microsoft/go-winio"
)

// Navigation is part of discovery, which is part of the entire edit.
const (
	editNavigationTimeout = 4 * time.Second
	editDiscoveryTimeout  = 7 * time.Second
	pipeTimeout           = 12 * time.Second
	editTimeout           = 20 * time.Second
	answerTimeout         = 8 * time.Second
	// Bound the already committed invocation independently of the shared pipe setup.
	editAckTimeout = editTimeout
)

var noEditor = errors.New("Desktop editor unavailable. Open this message in ChatGPT with CoDirex and try again.")
var editorLoading = errors.New("Desktop is still loading this chat. No edit was submitted. Try again when it opens.")
var uncertainEdit = errors.New("Desktop edit not confirmed. Check the chat before retrying.")

// Only fixed companion operations cross the desktop pipe.
// Never forward a phone-supplied browser method, script, URL or session.
type desktopQuestion struct {
	RequestID json.RawMessage
	ItemID    string
	Keys      []string
}
type editInput struct {
	IndexStatus                  string `json:",omitempty"`
	OpenSkydive                  bool   `json:",omitempty"`
	receipt                      *editReceipt
	Rediscover                   bool `json:",omitempty"`
	ID, TurnID, HeadID, Text     string
	Prediction, Activity, Warmup bool
	Unloaded                     bool          `json:",omitempty"`
	Composer                     *composerTask `json:",omitempty"`
	PredictionAttempt            bool          `json:",omitempty"`
	PredictionScope              bool          `json:",omitempty"`
	ActivityHint                 *activityHint `json:",omitempty"`
	Previous                     string        `json:",omitempty"`
	Voice                        []byte        `json:",omitempty"`
	Prompt                       *desktopQuestion
	Answers                      map[string]string
}

func desktopEditor(pipe string) func(context.Context, request, func() error) error {
	return func(ctx context.Context, q request, validate func() error) error {
		input := editInput{receipt: q.receipt, ID: q.ID, TurnID: q.TurnID, HeadID: q.HeadID, Text: q.Text}
		err := submitDesktop(ctx, pipe, input, validate)
		// Only a pre-invocation response permits a new discovery and full revalidation.
		if err != editorLoading || ctx.Err() != nil {
			return err
		}
		q.trace.mark("rediscover")
		input.Rediscover = true
		return submitDesktop(ctx, pipe, input, validate)
	}
}

func submitDesktop(ctx context.Context, pipe string, input editInput, validate func() error) error {
	if pipe == "" {
		return noEditor
	}
	c, err := winio.DialPipeContext(ctx, pipe)
	if err != nil {
		return noEditor
	}
	owned := true
	defer func() {
		if owned {
			c.Close()
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		c.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	enc, dec := json.NewEncoder(c), json.NewDecoder(c)
	if enc.Encode(input) != nil {
		return noEditor
	}
	var state string
	if dec.Decode(&state) != nil {
		return noEditor
	}
	if input.receipt != nil && state != "ready" {
		switch state {
		case "stale", "open", "ambiguous", "history", "missing":
			input.receipt.trace.mark("probe_" + state)
		default:
			input.receipt.trace.mark("probeUnavailable")
		}
	}
	switch state {
	case "ready":
	case "stale":
		return changed
	case "open":
		return errors.New("ChatGPT could not open the chat. Restore its window and try again.")
	case "ambiguous":
		return errors.New("Multiple desktop editors match this chat. Close duplicate views and retry.")
	case "history":
		return errors.New("Desktop history did not reach this message. Load it on the computer and retry.")
	default:
		return noEditor
	}
	if err := validate(); err != nil {
		return err
	}
	// Transfer ownership before writing. Cancellation can race a peer that
	// has already read the commit, even before Encode returns locally.
	if input.receipt != nil && !stop() {
		return ctx.Err()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if enc.Encode("commit") != nil {
		if input.receipt != nil {
			input.receipt.trace.mark("commitWrite")
		}
		return uncertainEdit
	}
	if e := input.receipt; e != nil {
		// No more writes. Only the owner of this exact commit may confirm it.
		if c.SetReadDeadline(time.Now().Add(editAckTimeout)) != nil {
			return uncertainEdit
		}
		owned = false
		finished := make(chan string, 1)
		go func() {
			defer c.Close()
			var ack string
			if dec.Decode(&ack) != nil {
				ack = "disconnected"
			}
			if ack == "sent" && e.plan == nil {
				e.confirm()
			}
			finished <- ack
		}()
		select {
		case <-ctx.Done():
			e.trace.mark("ackDeadline")
		case <-e.done:
		case ack := <-finished:
			// Never log arbitrary page results, exception messages or input.
			switch ack {
			case "loading", "missing", "unsupported", "ambiguous", "stale":
				e.trace.mark("before_" + ack)
				if ack == "loading" {
					return editorLoading
				}
				if ack == "stale" {
					return changed
				}
				if ack == "ambiguous" {
					return errors.New("Multiple desktop editors match this chat. Close duplicate views and retry.")
				}
				return noEditor
			case "invokeError", "disconnected", "sent", "evaluateError", "scriptError":
				e.trace.mark("ack_" + ack)
			default:
				e.trace.mark("ackUnknown")
			}
		}
		if e.confirmed.Load() {
			return nil
		}
		return uncertainEdit
	}
	if dec.Decode(&state) != nil || state != "sent" {
		return uncertainEdit
	}
	return nil
}

func desktopAlias() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "chatgpt-desktop.exe")
}

// Only the CoDirex-launched app inherits the two anonymous Chromium pipe ends.
func desktopCommand(restart desktopRestart, pipe string) *exec.Cmd {
	cmd := exec.Command(desktopAlias())
	// Restart metadata is consumed by the launcher. The bridge gets its own marker.
	cmd.Env = append(os.Environ(), "DIRECT_EDIT_PIPE="+pipe, "CODIREX_DESKTOP_BRIDGE=1")
	restart.configure(cmd)
	return cmd
}

func launchDesktop() error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	var nonce [32]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	pipe := "\\\\.\\pipe\\CoDirex-" + hex.EncodeToString(nonce[:])
	ln, err := winio.ListenPipe(pipe, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + u.Uid + ")"})
	if err != nil {
		return err
	}
	defer ln.Close()
	restart := newRestart()
	defer os.Remove(restart.marker)
	cmd := desktopCommand(restart, pipe)
	d, err := startPipedDesktop(cmd)
	if err != nil {
		return err
	}
	defer d.writer.Close()
	defer d.reader.Close()
	ctx, cancel := context.WithCancel(context.Background())
	d.warm.start()
	defer d.warm.close()
	defer cancel()
	go d.observeWindows(ctx)
	go d.watchSkydive(ctx)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			d.handle(c)
		}
	}()
	cmd.Wait()
	return restart.finish()
}

func startPipedDesktop(cmd *exec.Cmd) (result *desktopPipe, err error) {
	in, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	defer func() {
		if result == nil {
			w.Close()
		}
	}()

	r, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}

	defer out.Close()
	defer func() {
		if result == nil {
			r.Close()
		}
	}()
	h := []syscall.Handle{syscall.Handle(in.Fd()), syscall.Handle(out.Fd())}
	for _, v := range h {
		if err = syscall.SetHandleInformation(v, 1, 1); err != nil {
			return nil, err
		}
	}
	cmd.Args = append(cmd.Args, "--remote-debugging-pipe", fmt.Sprintf("--remote-debugging-io-pipes=%d,%d", h[0], h[1]))
	cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: h}

	if err = cmd.Start(); err != nil {
		return nil, err
	}

	d := &desktopPipe{writer: w, reader: r, closed: make(chan struct{})}
	go d.read(r)
	return d, nil
}

type desktopPipe struct {
	skyOpening time.Time
	health     rendererHealth
	warm       warmSession
	reader     io.ReadCloser
	writer     io.WriteCloser
	writeMu    sync.Mutex
	pending    sync.Map
	closed     chan struct{}
	seq        int
}
type browserReply struct {
	ID     int
	Result json.RawMessage
}

func (d *desktopPipe) read(r io.Reader) {
	defer close(d.closed)
	reader := bufio.NewReader(r)
	for {
		frame, err := reader.ReadBytes(0)
		if err != nil {
			return
		}
		var resp browserReply
		if json.Unmarshal(frame[:len(frame)-1], &resp) == nil && resp.ID != 0 {
			d.deliver(resp)
		}
	}
}

// An asynchronous dictation can finish while the editor is processing a different call.
func (d *desktopPipe) deliver(resp browserReply) {
	if waiter, ok := d.pending.Load(resp.ID); ok {
		select {
		case waiter.(chan browserReply) <- resp:
		default:
		}
	}
}
func (d *desktopPipe) call(ctx context.Context, session, method string, params object, result any) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	d.writeMu.Lock()
	d.seq++
	id := d.seq
	d.writeMu.Unlock()
	m := object{"id": id, "method": method, "params": params}
	if session != "" {
		m["sessionId"] = session
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	reply := make(chan browserReply, 1)
	d.pending.Store(id, reply)
	defer d.pending.Delete(id)
	d.writeMu.Lock()
	err = ctx.Err()
	if err == nil {
		_, err = d.writer.Write(append(data, 0))
	}
	d.writeMu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.closed:
		return noEditor
	case resp := <-reply:
		return json.Unmarshal(resp.Result, result)
	}
}

//go:embed desktop_edit.js
var desktopScript string

func (d *desktopPipe) evaluate(ctx context.Context, sid string, input editInput, commit, prepare bool) string {
	// Keep the replacement out of probes for unrelated windows.
	if !commit {
		input.Text = ""
		input.Answers = nil
	}
	data, err := json.Marshal(struct {
		editInput
		Commit, Prepare bool
	}{input, commit, prepare})
	if err != nil {
		return ""
	}
	var response struct {
		Result           struct{ Value string }
		ExceptionDetails json.RawMessage
	}
	err = d.call(ctx, sid, "Runtime.evaluate", object{"expression": "(" + desktopScript + ")(" + string(data) + ")", "awaitPromise": true, "returnByValue": true}, &response)
	if err != nil {
		if commit && input.Prompt == nil {
			return "evaluateError"
		}
		return ""
	}
	if commit && input.Prompt == nil && len(response.ExceptionDetails) > 0 {
		return "scriptError"
	}
	return response.Result.Value
}

func desktopPage(url string) bool { return strings.SplitN(url, "?", 2)[0] == "app://-/index.html" }

func (d *desktopPipe) handle(c net.Conn) {
	handedOff := false
	defer func() {
		if !handedOff {
			c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), pipeTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	dec := json.NewDecoder(io.LimitReader(c, 3<<20))
	enc := json.NewEncoder(c)
	var input editInput
	if dec.Decode(&input) != nil {
		return
	}
	if input.IndexStatus != "" {
		switch input.IndexStatus {
		case "ready", "cache_missing", "cache_unavailable", "cache_home", "manifest", "desktop_changed", "runtime_missing_or_changed", "helper_missing_or_changed", "launch_failed":
			d.health.observe("Long chat edit acceleration", "", input.IndexStatus)
		}
		return
	}
	if input.OpenSkydive {
		if input.ID == "" && input.Composer == nil && input.TurnID == "" {
			// Local desktop pipe only. Keep launch serialized with other edits.
			enc.Encode(d.openSkydive(ctx))
		}
		return
	}
	if input.ID == "" && input.Composer != nil && input.Composer.PermissionPreference {
		handedOff = true
		go d.runComposerTask(c, "", composerTask{PermissionPreference: true, Model: input.Composer.Model, RequiredModels: input.Composer.RequiredModels})
		return
	}
	if !uuid.MatchString(input.ID) {
		return
	}
	if input.Composer != nil && dec.InputOffset() <= 420<<10 {
		handedOff = true
		go d.runComposerTask(c, input.ID, *input.Composer)
		return
	}
	if input.Warmup {
		// This handler is serialized with desktop edits and question submissions.
		d.warmOnce(ctx, c, input.ID, input.Unloaded, openChat)
		return
	}
	if input.Voice != nil {
		handedOff = true
		go d.transcribe(c, input.Voice)
		return
	}
	if dec.InputOffset() > 420<<10 || input.TurnID == "" {
		return
	}
	if input.Activity {
		if !uuid.MatchString(input.TurnID) {
			return
		}
		// Waiting for a label must never block editing, dictation or approval.
		go d.waitActivity(c, input)
		handedOff = true
		return
	}
	if input.Prediction {
		d.readPrediction(ctx, input, enc)
		return
	}
	if q := input.Prompt; q != nil {
		if len(q.RequestID) == 0 || q.ItemID == "" || len(q.Keys) == 0 || len(input.Answers) != len(q.Keys) || input.Text != "" || input.HeadID != "" {
			return
		}
		for _, k := range q.Keys {
			if strings.TrimSpace(input.Answers[k]) == "" || len(input.Answers[k]) > 64<<10 {
				return
			}
		}
	} else if input.HeadID == "" || strings.TrimSpace(input.Text) == "" || len(input.Text) > 64<<10 {
		return
	}
	// A disconnected phone cannot authorize a delayed edit. Stop navigation
	// when the local pipe closes, including during desktop history loading.
	ack := make(chan bool, 1)
	go func() {
		var answer string
		if dec.Decode(&answer) != nil || answer != "commit" {
			cancel()
			return
		}
		ack <- true
	}()
	discovery := editDiscoveryTimeout
	if input.Prompt != nil {
		discovery = 5 * time.Second
	}
	sid, state := d.findEditor(ctx, input, openChat, discovery, 200*time.Millisecond)
	if sid != "" {
		defer func() {
			cleanup, end := context.WithTimeout(context.Background(), time.Second)
			defer end()
			d.call(cleanup, "", "Target.detachFromTarget", object{"sessionId": sid}, &object{})
		}()
	}
	if enc.Encode(state) != nil || state != "ready" {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-ack:
	}
	// Never navigate or retry once submission has started.
	if input.Prompt == nil && ctx.Err() == nil {
		// Keep the same invocation attached for a late response. Never dispatch
		// a new operation on the extended acknowledgement deadline.
		c.SetWriteDeadline(time.Now().Add(editAckTimeout))
		resultCtx, end := context.WithTimeout(context.Background(), editAckTimeout)
		defer end()
		enc.Encode(d.evaluate(resultCtx, sid, input, true, false))
		return
	}
	enc.Encode(d.evaluate(ctx, sid, input, true, false))
}

func openChat(id string) error {
	open := exec.Command(desktopAlias(), "codex://threads/"+id)
	if err := open.Start(); err != nil {
		return err
	}
	// The alias normally exits after handing the link to the running app.
	// Surface a rejected launch without waiting for the history timeout.
	done := make(chan error, 1)
	go func() { done <- open.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(500 * time.Millisecond):
		return nil
	}
}

func (d *desktopPipe) findEditor(parent context.Context, input editInput, open func(string) error, wait, interval time.Duration) (string, string) {
	ctx, cancel := context.WithTimeout(parent, wait)
	defer cancel()
	sessions := map[string]string{}
	defer func() {
		cleanup, end := context.WithTimeout(context.Background(), time.Second)
		defer end()
		for _, sid := range sessions {
			d.call(cleanup, "", "Target.detachFromTarget", object{"sessionId": sid}, &object{})
		}
	}()
	discovery := ctx
	opened := false
	matched := false
	lastReveal := ""
	var nextPage time.Time
	for ctx.Err() == nil {
		var targets struct {
			TargetInfos []struct{ Type, URL, TargetID string }
		}
		if d.call(ctx, "", "Target.getTargets", object{}, &targets) != nil {
			break
		}
		var candidate, action string
		visible, ambiguous := false, false
		for _, t := range targets.TargetInfos {
			if t.Type != "page" || !desktopPage(t.URL) {
				continue
			}
			sid := sessions[t.TargetID]
			if sid == "" {
				var attached struct{ SessionID string }
				if d.call(ctx, "", "Target.attachToTarget", object{"targetId": t.TargetID, "flatten": true}, &attached) != nil || attached.SessionID == "" {
					continue
				}
				sid = attached.SessionID
				sessions[t.TargetID] = sid
			}
			state := d.evaluate(ctx, sid, input, false, false)
			switch state {
			case "ready":
				delete(sessions, t.TargetID)
				return sid, "ready"
			case "":
				d.call(ctx, "", "Target.detachFromTarget", object{"sessionId": sid}, &object{})
				delete(sessions, t.TargetID)
			case "ambiguous":
				ambiguous = true
			case "stale", "loading", "older", "reveal":
				visible = true
				matched = true
				if state == "reveal" || (state == "older" && action != "reveal") || candidate == "" {
					candidate, action = sid, state
				}
			}
		}
		if ctx.Err() != nil {
			break
		}
		if ambiguous {
			return "", "ambiguous"
		}
		if visible {
			ctx = discovery
		}
		if !visible && input.Rediscover {
			return "", "missing"
		}
		if !visible && !opened {
			opened = true
			var stopNavigation context.CancelFunc
			navigation := editNavigationTimeout
			if input.Prompt != nil {
				navigation = 3 * time.Second
			}
			ctx, stopNavigation = context.WithTimeout(discovery, navigation)
			defer stopNavigation()
			if open(input.ID) != nil {
				return "", "open"
			}
		} else if action == "stale" {
			return "", "stale"
		} else if (action == "older" && time.Now().After(nextPage)) || (action == "reveal" && candidate != lastReveal) {
			nextPage = time.Now().Add(time.Second)
			if d.evaluate(ctx, candidate, input, false, true) == "revealed" {
				lastReveal = candidate
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
	}
	if matched {
		return "", "history"
	}
	return "", "open"
}

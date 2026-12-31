package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type object = map[string]any
type response struct {
	ID     string
	Method string
	Result json.RawMessage
	Error  *struct{ Message string }
}

// Keep the desktop's single initialized session. Only replies to IDs from
// our unpredictable namespace are consumed here. All events, including
// approvals and requests for user input, still go to the original desktop.
type broker struct {
	standalone      bool
	light           *lightRuntime
	paging          desktopHistory
	residency       desktopResidency
	desktopWrite    sync.Mutex
	previewCommand  func(context.Context) *exec.Cmd
	usageListeners  sync.Map
	accessProfiles  sync.Map
	approvals       approvalState
	tiers           sync.Map // Thread ID to configured tier. Per-turn speed overrides never enter this map.
	predictions     predictionCache
	suggestions     *suggestionStore
	diffs           diffCache
	projectionHome  string
	dest            io.Writer
	desktop         io.Writer
	questions       questionState
	write           sync.Mutex
	prefix          string
	index           atomic.Uint64
	sessionRevision atomic.Uint64
	projectRevision atomic.Uint64
	pending         sync.Map
	editReceipt     atomic.Pointer[editReceipt]
	tail            activeTail
	heartbeats      sync.Map // active or most recently completed automation per chat
	streams         sync.Map
	compactions     sync.Map // thread ID -> current compaction
	watchers        sync.Map
	feeds           sync.Map
	uploads         chan savedMessage
}

type compaction struct{ turn, item string }

func (b *broker) compacting(thread, turn string) bool {
	v, ok := b.compactions.Load(thread)
	return ok && v.(compaction).turn == turn
}

type partial struct{ turn, id, text string }

func (b *broker) observe(line []byte) (pendingApproval bool) {
	if !bytes.Contains(line, []byte(`"method"`)) {
		return
	}
	var e struct {
		Method string
		Params struct {
			ThreadID, TurnID, ItemID, Delta string
			Thread                          struct{ ID string }
			Turn                            struct {
				ID, Status  string
				CompletedAt int64
			}
			Status struct{ Type string }
			Item   struct{ ID, Type, ClientID string }
		}
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	if e.Method == "account/updated" {
		b.paging.invalidate("")
		b.tail.clear("")
		b.suggestions.reset("")
		b.predictions.observe(e.Method, "", nil)
	}
	if e.Method == "account/rateLimits/updated" || e.Method == "account/updated" {
		b.usageListeners.Range(func(k, _ any) bool { signal(k.(chan struct{})); return true })
		return
	}
	if e.Method == "project/changed" {
		b.projectRevision.Add(1)
		b.broadcast("", e.Method)
		return
	}
	if e.Method == "thread/project/updated" {
		b.projectRevision.Add(1)
	}
	p := e.Params
	if p.ThreadID == "" {
		p.ThreadID = p.Thread.ID
	}
	if p.ThreadID == "" {
		return
	}
	switch e.Method {
	case "thread/settings/updated":
		var change struct {
			Params struct {
				ThreadSettings struct {
					accessMetadata
					ServiceTier json.RawMessage
				}
			}
		}
		if json.Unmarshal(line, &change) == nil {
			b.rememberTier(p.ThreadID, change.Params.ThreadSettings.ServiceTier)
			b.rememberProfile(p.ThreadID, change.Params.ThreadSettings.accessMetadata)
		}
	case "thread/closed", "thread/archived":
		b.paging.invalidate(p.ThreadID)
		b.tiers.Delete(p.ThreadID)
	case "thread/rolledBack", "thread/reverted", "thread/rollback":
		b.paging.invalidate(p.ThreadID)
	case "thread/status/changed":
		if p.Status.Type == "notLoaded" {
			b.tiers.Delete(p.ThreadID)
		}
	}
	if e.Method == "thread/closed" || e.Method == "thread/archived" || (e.Method == "thread/status/changed" && p.Status.Type == "notLoaded") {
		b.accessProfiles.Delete(p.ThreadID)
	}
	switch e.Method {
	case "item/started", "item/completed":
		b.tail.observe(p.ThreadID, p.TurnID, e.Method == "item/completed", line)
	case "turn/started", "turn/completed", "thread/closed", "thread/archived", "thread/rolledBack", "thread/reverted", "thread/rollback":
		b.tail.clear(p.ThreadID)
	case "thread/status/changed":
		if p.Status.Type == "notLoaded" || p.Status.Type == "idle" || p.Status.Type == "systemError" {
			b.tail.clear(p.ThreadID)
		}
	}
	pendingApproval = b.approvals.observe(e.Method, p.ThreadID, p.TurnID, p.Turn.ID, p.Item.Type, p.Item.ID, line)
	if e.Method == "thread/archived" || (e.Method == "item/completed" && p.Item.Type == "userMessage") {
		b.suggestions.reset(p.ThreadID)
	}
	b.predictions.observe(e.Method, p.ThreadID, line)
	b.observeHeartbeat(e.Method, p.ThreadID, p.TurnID, p.Item.Type, line)
	if e.Method == "turn/diff/updated" && p.TurnID != "" {
		var update struct{ Params struct{ Diff *string } }
		if json.Unmarshal(line, &update) == nil && update.Params.Diff != nil {
			b.diffs.replace(p.ThreadID, p.TurnID, *update.Params.Diff)
		}
	}
	b.observeQuestions(e.Method, p.ThreadID, p.TurnID, p.Turn.ID, p.Item.Type, line)
	v, _ := b.streams.Load(p.ThreadID)
	prev, _ := v.(partial)
	// A persisted contextCompaction has no lifecycle status. Only a live
	// start event can activate the indicator, never an older history page.
	switch e.Method {
	case "item/started":
		if p.Item.Type == "contextCompaction" && p.TurnID != "" && p.Item.ID != "" {
			b.compactions.Store(p.ThreadID, compaction{p.TurnID, p.Item.ID})
		}
	case "item/completed":
		if p.Item.Type == "contextCompaction" {
			b.compactions.CompareAndDelete(p.ThreadID, compaction{p.TurnID, p.Item.ID})
		}
	case "thread/compacted":
		if b.compacting(p.ThreadID, p.TurnID) {
			b.compactions.Delete(p.ThreadID)
		}
	case "turn/completed":
		if p.Turn.ID == "" || b.compacting(p.ThreadID, p.Turn.ID) {
			b.compactions.Delete(p.ThreadID)
		}
	case "turn/started", "thread/closed", "thread/archived", "thread/reverted":
		b.compactions.Delete(p.ThreadID)
	case "thread/status/changed":
		if p.Status.Type == "idle" || p.Status.Type == "notLoaded" || p.Status.Type == "systemError" {
			b.compactions.Delete(p.ThreadID)
		}
	}
	switch e.Method {
	case "item/agentMessage/delta":
		if p.TurnID != prev.turn || p.ItemID != prev.id {
			prev = partial{p.TurnID, p.ItemID, ""}
		}
		if len(prev.text) < 48<<10 {
			prev.text = clip(prev.text+p.Delta, 48<<10)
			b.streams.Store(p.ThreadID, prev)
		}
	case "item/completed":
		if p.Item.Type == "userMessage" && uuid.MatchString(p.Item.ClientID) && uuid.MatchString(p.ThreadID) {
			// Never wait for a nested RPC on the desktop output reader.
			select {
			case b.uploads <- savedMessage{p.ThreadID, p.TurnID, p.Item.ID, p.Item.ClientID}:
			default:
			}
		}
		if p.Item.ID == prev.id {
			b.streams.Delete(p.ThreadID)
		}
	case "turn/completed":
		b.streams.Delete(p.ThreadID)
		if p.Turn.Status == "completed" && p.Turn.ID != "" {
			b.watchers.Range(func(_, value any) bool {
				select {
				case value.(chan completionEvent) <- completionEvent{p.ThreadID, p.Turn.ID, p.Turn.CompletedAt}:
				default: // A slow subscriber can still reconcile via snapshot.
				}
				return true
			})
		}
		b.signalWatchers()
	case "turn/started", "thread/readState/changed":
		b.signalWatchers()
	}
	// A desktop steer can add a Sent bubble without starting a new turn.
	if e.Method == "item/completed" && p.Item.Type == "userMessage" {
		b.broadcast(p.ThreadID, "user/sent")
	} else {
		b.broadcast(p.ThreadID, e.Method)
	}
	return pendingApproval
}

func (b *broker) live(id, turn string) object {
	if v, ok := b.streams.Load(id); ok {
		p := v.(partial)
		if p.turn == turn && p.text != "" {
			return p.message()
		}
	}
	return nil
}

func (p partial) message() object {
	return object{"id": p.id, "sourceTurn": p.turn, "role": "assistant", "text": p.text, "streaming": true, "clipped": len(p.text) > 48<<10}
}

func newBroker(dest io.Writer) *broker {
	var seed [16]byte
	rand.Read(seed[:])
	return &broker{uploads: make(chan savedMessage, 64), dest: dest, prefix: "direct-" + hex.EncodeToString(seed[:]) + "-"}
}
func (b *broker) send(line []byte) error {
	b.write.Lock()
	defer b.write.Unlock()
	_, err := b.dest.Write(line)
	return err
}
func (b *broker) call(ctx context.Context, method string, params object, out any) error {
	id := fmt.Sprintf("%s%d", b.prefix, b.index.Add(1))
	return b.callWithID(ctx, id, method, params, out)
}
func (b *broker) callWithID(ctx context.Context, id, method string, params object, out any) error {
	line, err := json.Marshal(object{"id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	ch := make(chan response, 1)
	b.pending.Store(id, ch)
	defer b.pending.Delete(id)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := b.send(append(line, '\n')); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return errors.New("Desktop did not respond. Check the chat before retrying.")
	case r := <-ch:
		if r.Error != nil {
			return fmt.Errorf("%s: %s", method, clip(r.Error.Message, 300))
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(r.Result, out)
	}
}
func (b *broker) consume(line []byte) bool {
	// Start/resume/fork replies carry the configured service tier that thread/read omits.
	if bytes.Contains(line, []byte(`"serviceTier"`)) && bytes.Contains(line, []byte(`"thread"`)) {
		var reply struct {
			Result struct {
				accessMetadata
				Thread      struct{ ID string }
				ServiceTier json.RawMessage
			}
		}
		if json.Unmarshal(line, &reply) == nil && reply.Result.Thread.ID != "" {
			b.rememberProfile(reply.Result.Thread.ID, reply.Result.accessMetadata)
			if b.rememberTier(reply.Result.Thread.ID, reply.Result.ServiceTier) {
				b.broadcast(reply.Result.Thread.ID, "thread/settings/updated")
			}
		}
	}
	b.suggestions.reply(line)
	b.predictions.sampleReply(b, line)
	if receipt := b.editReceipt.Load(); receipt != nil && !bytes.Contains(line, []byte(`"method"`)) {
		receipt.reply(line)
	}
	if !bytes.Contains(line, []byte(`"method"`)) && bytes.Contains(line, []byte(`"error"`)) {
		b.questionError(line)
	}
	if !bytes.Contains(line, []byte(b.prefix)) {
		// Only a fully decoded approval can wait for the paired phone.
		// Desktop keeps its own approval UI and reply arbitration.
		return b.observe(line) && b.standalone
	}
	var r response
	if json.Unmarshal(line, &r) != nil || r.Method != "" || !strings.HasPrefix(r.ID, b.prefix) {
		return false
	}
	if ch, ok := b.pending.LoadAndDelete(r.ID); ok {
		ch.(chan response) <- r
	}
	// Also drop late replies after a phone disconnected.
	return true
}

func lines(src io.Reader, fn func([]byte) error) error {
	in := bufio.NewReaderSize(src, 64<<10)
	for {
		line, err := in.ReadBytes('\n')
		if len(line) > 0 {
			if e := fn(line); e != nil {
				return e
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// Desktop may omit the initialized notification. Match the reply to the
// client's actual initialize request, keeping numeric and string IDs distinct.
type handshake struct {
	mu   sync.Mutex
	id   json.RawMessage
	done bool
}

func (h *handshake) request(line []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done || h.id != nil {
		return
	}
	var m struct {
		ID     json.RawMessage
		Method string
	}
	if json.Unmarshal(line, &m) == nil && m.Method == "initialize" && len(m.ID) > 0 && !bytes.Equal(m.ID, []byte("null")) {
		h.id = m.ID
	}
}

func (h *handshake) reply(line []byte) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done || h.id == nil {
		return false, nil
	}
	var m struct {
		ID, Result, Error json.RawMessage
		Method            string
	}
	if json.Unmarshal(line, &m) != nil || m.Method != "" || !bytes.Equal(h.id, m.ID) {
		return false, nil
	}
	if len(m.Error) > 0 && !bytes.Equal(m.Error, []byte("null")) {
		h.done = true
		return false, errors.New("Codex rejected desktop initialization. Check the desktop startup error.")
	}
	if len(m.Result) == 0 || m.Result[0] != '{' {
		return false, nil
	}
	h.done = true
	return true, nil
}

func takeDesktopMarker() bool {
	marked := os.Getenv("CODIREX_DESKTOP_BRIDGE") == "1" && os.Getenv("DIRECT_EDIT_PIPE") != ""
	os.Unsetenv("CODIREX_DESKTOP_BRIDGE")
	return marked
}

func run(real string, args []string, addr string) error {
	standalone := len(args) == 1 && args[0] == "--codirex-home"
	var source io.Reader = os.Stdin
	var destination io.Writer = os.Stdout
	var originalData string
	if standalone {
		home, state := os.Getenv("CODEX_HOME"), os.Getenv("DIRECT_HOME_STATE")
		if home == "" || state == "" || addr == "" || home != os.Getenv("CODEX_SQLITE_HOME") {
			return errors.New("Invalid standalone configuration")
		}
		originalData = os.Getenv("LOCALAPPDATA")
		os.Unsetenv("DIRECT_HOME_STATE")
		if err := os.Setenv("LOCALAPPDATA", state); err != nil {
			return err
		}
		args = homeArgs()
		source = io.MultiReader(strings.NewReader(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"codirex_home","version":"1"},"capabilities":{"experimentalApi":true}}}`+"\n"), os.Stdin)
		destination = io.Discard
	}
	command := func(program string) *exec.Cmd {
		cmd := exec.Command(program, args...)
		if standalone {
			cmd.Env = append(os.Environ(), "LOCALAPPDATA="+originalData)
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Stderr = os.Stderr
		return cmd
	}
	// Do not recursively select CoDirex for a nested CLI.
	os.Unsetenv("CODEX_CLI_PATH")
	os.Unsetenv("DIRECT_REAL_CLI")
	os.Unsetenv("DIRECT_BIND")
	os.Unsetenv("DIRECT_STATUS")
	os.Unsetenv("CODEX_ELECTRON_DEV_RELAUNCH_MARKER_PATH")
	isDesktopLaunch := takeDesktopMarker()
	os.Unsetenv("CODIREX_SOURCE_VERSION")
	os.Unsetenv("CODIREX_ADDRESS")
	os.Unsetenv("CODIREX_PORT")
	editPipe := os.Getenv("DIRECT_EDIT_PIPE")
	os.Unsetenv("DIRECT_EDIT_PIPE")
	historyLogging = true
	disableHistory := os.Getenv("CODIREX_DESKTOP_HISTORY") == "off"
	os.Unsetenv("CODIREX_DESKTOP_HISTORY")
	if !slices.Contains(args, "app-server") || slices.Contains(args, "--listen") || addr == "" {
		cmd := command(real)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		return cmd.Run()
	}
	// Only retry a failed OS launch. Once a child starts, never replay input.
	disabled := os.Getenv("CODIREX_NATIVE_INDEX") == "off"
	activation := time.Now()
	var timing activationTiming
	selected, reason := runtimeForServer(real)
	switch {
	case disabled:
		reason = "disabled"
	case !isDesktopLaunch:
		reason = "outside_desktop"
	case indexedRuntime == "" && len(cacheLibrary) == 0:
		reason = "cache_missing"
	}
	var light *lightRuntime
	launch := command(selected)
	var signalHandle windows.Handle
	if isDesktopLaunch && !disabled && indexedRuntime == "" && len(cacheLibrary) > 0 {
		light = lightServer(real, args, &timing)
		if light != nil {
			launch = light.command()
			signalHandle = cacheSignal(launch)
			if signalHandle != 0 {
				defer windows.CloseHandle(signalHandle)
			}
		} else {
			reason = "cache_missing"
		}
	}
	cmd, stdin, stdout, err := startRuntimeTimed(launch, &timing.start)
	if err != nil && (selected != real || light != nil) {
		light = nil
		reason = "launch_failed"
		cmd, stdin, stdout, err = startRuntimeTimed(command(real), &timing.fallback)
	}
	if err != nil {
		(&historyTrace{reason: "launch_failed", activation: &timing}).record("activation", activation, false)
		return err
	}
	initStart := time.Now()
	b := newBroker(stdin)
	b.standalone = standalone
	b.desktop = destination
	b.suggestions = newSuggestionStore(editPipe)
	b.previewCommand = func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, real, args...)
		if standalone {
			cmd.Env = append(os.Environ(), "LOCALAPPDATA="+originalData)
		}
		return cmd
	}
	var init handshake
	ctx, cancel := context.WithCancel(context.Background())
	if light != nil {
		light.ctx = ctx
		b.light = light
	}
	defer cancel()
	go func() {
		defer stdin.Close()
		defer cancel()
		err := lines(source, func(line []byte) error {
			init.request(line)
			return b.forwardDesktop(line)
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	err = lines(stdout, func(line []byte) error {
		if light != nil && bytes.Contains(line, []byte("thread/closed")) {
			var e struct {
				Method string
				Params struct{ ThreadID string }
			}
			if json.Unmarshal(line, &e) == nil && e.Method == "thread/closed" {
				if ch, ok := light.closed.Load(e.Params.ThreadID); ok {
					select {
					case ch.(chan struct{}) <- struct{}{}:
					default:
					}
					return nil
				}
			}
		}
		if b.consume(line) {
			return nil
		}
		b.residency.reply(line)
		b.paging.reply(line)
		if ready, failure := init.reply(line); failure != nil {
			timing.initialize = time.Since(initStart)
			(&historyTrace{reason: "initialize_failed", activation: &timing}).record("activation", activation, false)
			if standalone {
				return failure
			}
			report("CoDirex unavailable: " + failure.Error())
		} else if ready {
			timing.initialize = time.Since(initStart)
			b.projectionHome = localProjectionHome(line)
			if standalone {
				if b.projectionHome == "" || !strings.EqualFold(cleanRoot(b.projectionHome), cleanRoot(os.Getenv("CODEX_HOME"))) {
					return errors.New("CLI returned a different Codex home")
				}
				if err := b.send([]byte(`{"method":"initialized","params":{}}` + "\n")); err != nil {
					return err
				}
			}
			if light != nil {
				if !cacheAttached(signalHandle) {
					reason = "cache_unavailable"
				} else if strings.EqualFold(light.home, cleanRoot(b.projectionHome)) {
					close(light.ready)
				} else {
					reason = "cache_home"
				}
			}
			(&historyTrace{reason: reason, activation: &timing}).record("activation", activation, reason == "")
			if isDesktopLaunch && !disabled && (indexedRuntime != "" || len(cacheLibrary) > 0) && editPipe != "" {
				go sendIndexStatus(editPipe, reason)
			}
			if !disableHistory && b.projectionHome != "" {
				b.paging.enable(b.projectionHome)
			}
			go b.watchUploads(ctx)
			go func() {
				if err := serve(ctx, addr, b, editPipe); err != nil {
					report("CoDirex unavailable: " + err.Error())
				}
			}()
		}
		if standalone {
			return b.noDesktop(line)
		}
		return b.writeDesktop(line)
	})
	cancel()
	if err != nil {
		stdin.Close()
		stdout.Close()
	}
	wait := cmd.Wait()
	if err != nil {
		return err
	}
	return wait
}

// Unhandled desktop requests must not stall the CLI or gain implicit approval.
func (b *broker) noDesktop(line []byte) error {
	if !bytes.Contains(line, []byte(`"id"`)) {
		return nil
	}
	var request struct {
		ID     json.RawMessage
		Method string
	}
	if json.Unmarshal(line, &request) != nil || request.Method == "" || len(request.ID) == 0 {
		return nil
	}
	reply, err := json.Marshal(object{"id": request.ID, "error": object{"code": -32601, "message": "No desktop client"}})
	if err != nil {
		return err
	}
	return b.send(append(reply, '\n'))
}

var statusFile string

func report(s string) {
	if statusFile != "" {
		_ = os.WriteFile(statusFile, []byte(s+"\n"), 0600)
	}
	fmt.Fprintln(os.Stderr, "CoDirex:", s)
}
func homeArgs() []string {
	return []string{"app-server"}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--tavern" {
		if err := launchTavern(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--codirex-desktop" {
		statusFile = os.Getenv("DIRECT_STATUS")
		if err := launchDesktop(); err != nil {
			if err == errRelaunched {
				os.Exit(23)
			}
			report("Desktop launcher: " + err.Error())
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && (os.Args[1] == "--codirex-devices" || os.Args[1] == "--codirex-unpair") {
		if err := deviceCommand(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	real := os.Getenv("DIRECT_REAL_CLI")
	statusFile = os.Getenv("DIRECT_STATUS")
	if real == "" {
		fmt.Fprintln(os.Stderr, "Run CoDirexLauncher.exe to connect CoDirex to your desktop.")
		return
	}
	if err := run(real, os.Args[1:], os.Getenv("DIRECT_BIND")); err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			os.Exit(e.ExitCode())
		}
		report(err.Error())
		time.Sleep(50 * time.Millisecond)
		os.Exit(1)
	}
}

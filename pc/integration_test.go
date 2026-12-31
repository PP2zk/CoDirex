package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Opt-in test, using a real desktop CLI with an empty home, no account,
// a loopback-only Responses fixture and no command or file tool calls.
func TestDesktop(t *testing.T)                 { runDesktop(t, false, false) }
func TestDesktopAutoCompactSteer(t *testing.T) { runDesktop(t, true, false) }

func TestHomeCLI(t *testing.T) { runDesktop(t, false, true) }

func runDesktop(t *testing.T, autoProbe, standalone bool) {
	cli := os.Getenv("DIRECT_TEST_CLI")
	if cli == "" {
		t.Skip("Set DIRECT_TEST_CLI to the desktop codex.exe")
	}
	home := t.TempDir()
	gotUpload := make(chan bool, 1)
	gotReplacement := make(chan bool, 1)
	hit := make(chan bool, 1)
	compacting := make(chan struct{})
	release := make(chan struct{})

	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if autoProbe {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_test\",\"status\":\"in_progress\"}}\n\n")
			// Force a continuation above the token threshold without running any tools.
			if bytes.Contains(body, []byte("Desktop fixture")) && !bytes.Contains(body, []byte("probe_id")) && !bytes.Contains(body, []byte("During compact")) {
				fmt.Fprint(w, "data: "+`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","name":"unknown_probe","call_id":"probe_id","arguments":"{}"}}`+"\n\n")
				fmt.Fprint(w, "data: "+`{"type":"response.completed","response":{"id":"resp_test","status":"completed","output":[],"usage":{"input_tokens":210000,"output_tokens":5,"total_tokens":210005}}}`+"\n\n")
				return
			}
			select {
			case hit <- true:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
			case <-time.After(8 * time.Second):
				return
			}
			fmt.Fprint(w, "data: "+`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Compact summary"}]}}`+"\n\n")
			fmt.Fprint(w, "data: "+`{"type":"response.completed","response":{"id":"resp_test","status":"completed","output":[],"usage":{"input_tokens":100,"output_tokens":5,"total_tokens":105}}}`+"\n\n")
			return
		}
		select {
		case <-compacting:
			select {
			case <-release:
			case <-r.Context().Done():
				return
			case <-time.After(6 * time.Second):
			}
		default:
		}
		if bytes.Contains(body, []byte("Question fixture")) && !bytes.Contains(body, []byte("call_question")) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_q\",\"status\":\"in_progress\"}}\n\n")
			event, _ := json.Marshal(object{"type": "response.output_item.done", "output_index": 0, "item": object{"type": "function_call", "name": "request_user_input", "call_id": "call_question", "arguments": "{\"questions\":[{\"header\":\"Test\",\"id\":\"which\",\"question\":\"Which?\",\"options\":[{\"label\":\"A\",\"description\":\"First\"},{\"label\":\"B\",\"description\":\"Second\"}]}]}"}})
			fmt.Fprintf(w, "data: %s\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_q\",\"status\":\"completed\",\"output\":[]}}\n\n", event)
			return
		}
		if bytes.Contains(body, []byte("Edited samples")) {
			select {
			case gotReplacement <- !bytes.Contains(body, []byte("## note.txt: ")) && bytes.Contains(body, []byte("## new image.png: ")) && bytes.Count(body, []byte("data:image/")) >= 2:
			default:
			}
		}
		if bytes.Contains(body, []byte("Check these samples")) {
			gotUpload <- bytes.Contains(body, []byte("## note.txt: ")) && bytes.Contains(body, []byte("data:image/"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: "+`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`+"\n\n")
		fmt.Fprint(w, "data: "+`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`+"\n\n")
		fmt.Fprint(w, "data: "+`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"Live text from test"} `+"\n\n")
		w.(http.Flusher).Flush()
		if bytes.Contains(body, []byte("Revised from phone")) || bytes.Contains(body, []byte("call_question")) {
			fmt.Fprint(w, "data: "+`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Live text from test"}]}}`+"\n\n")
			fmt.Fprint(w, "data: "+`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`+"\n\n")
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(35 * time.Second):
		}
	}))
	defer model.Close()
	config := fmt.Sprintf(`model = "gpt-5.4"
model_provider = "fixture"
[features]
default_mode_request_user_input=true
[model_providers.fixture]
name = "Local test"
base_url = %q
wire_api = "responses"
`, model.URL)
	if standalone {
		config = "sandbox_mode=\"read-only\"\napproval_policy=\"on-request\"\n" + config
	}
	if autoProbe {
		config = "model_auto_compact_token_limit = 100000\n" + config
	}
	config += fmt.Sprintf("\n[projects.%q]\ntrust_level = \"trusted\"\n", home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	target := cli
	wrapper := os.Getenv("DIRECT_TEST_EXE")
	cache := t.TempDir()
	status := filepath.Join(cache, "startup.txt")
	var token string
	var cert []byte
	if wrapper != "" {
		target = wrapper
		i, err := createIdentity()
		if err != nil {
			t.Fatal(err)
		}
		cert = i.Cert
		var key [32]byte
		rand.Read(key[:])
		token = base64.RawURLEncoding.EncodeToString(key[:])
		h := sha256.Sum256([]byte(token))
		i.TokenHash = h[:]
		if err := saveIdentity(filepath.Join(cache, "CoDirex", "pair.bin"), i); err != nil {
			t.Fatal(err)
		}
	}
	questionListener := newQuestionPipe(t)
	desktopPipeName := questionListener.Addr().String()
	start := func(notify bool) (*broker, chan string, func()) {
		args := []string{"app-server"}
		if standalone {
			args = homeArgs()
		}
		cmd := exec.CommandContext(ctx, target, args...)
		cmd.Dir = home
		for _, v := range os.Environ() {
			key := strings.ToUpper(strings.SplitN(v, "=", 2)[0])
			if strings.HasPrefix(key, "CODEX_") || strings.HasPrefix(key, "OPENAI_") || strings.HasSuffix(key, "PROXY") {
				continue
			}
			cmd.Env = append(cmd.Env, v)
		}
		cmd.Env = append(cmd.Env, "CODEX_HOME="+home, "NO_PROXY=*", "RUST_LOG=error")
		if wrapper != "" {
			cmd.Env = append(cmd.Env, "DIRECT_EDIT_PIPE="+desktopPipeName, "DIRECT_REAL_CLI="+cli, "DIRECT_BIND=127.0.0.1:0,127.0.0.2:0", "DIRECT_STATUS="+status, "LOCALAPPDATA="+cache)
		}
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stop := func() {
			in.Close()
			if err := cmd.Wait(); err != nil {
				t.Log(err)
			}
		}
		b := newBroker(in)
		b.standalone = standalone
		b.previewCommand = func(ctx context.Context) *exec.Cmd {
			child := exec.CommandContext(ctx, cli, args...)
			child.Env = cmd.Env
			child.Dir = home
			return child
		}
		events := make(chan string, 128)
		go lines(out, func(line []byte) error {
			if !b.consume(line) {
				var n struct{ Method string }
				json.Unmarshal(line, &n)
				select {
				case events <- n.Method:
				default:
				}
			}
			return nil
		})
		if err := b.call(ctx, "initialize", object{"clientInfo": object{"name": "direct_test", "version": "0.1"}, "capabilities": object{"experimentalApi": true}}, nil); err != nil {
			t.Fatal(err)
		}
		// Desktop 26.1212 goes directly from the initialize response to RPCs.
		if notify {
			b.send([]byte(`{"method":"initialized"}` + "\n"))
		}
		return b, events, stop
	}
	b, events, stop := start(false)
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	if standalone {
		testHomeEdit(t, ctx, home, b, events, func() (*broker, chan string) { stop(); b, events, stop = start(true); return b, events })
		return
	}
	var created struct{ Project struct{ ID string } }
	const projectName = "Project with a different name"
	if err := b.call(ctx, "project/create", object{"name": projectName, "roots": []object{{"path": home}}, "idempotencyKey": "test-project"}, &created); err != nil {
		t.Fatal(err)
	}
	var result struct{ Thread thread }
	if err := b.call(ctx, "thread/start", object{"projectId": created.Project.ID, "cwd": home, "approvalPolicy": "never", "sandbox": "read-only"}, &result); err != nil {
		t.Fatal(err)
	}
	id := result.Thread.ID
	s := &service{rpc: b}
	const sendID = "77777777-7777-4777-8777-000000000000"
	if autoProbe {
		if _, err := s.action(ctx, request{ID: id, Action: "send", RequestID: sendID, Text: "Desktop fixture"}); err != nil {
			t.Fatal(err)
		}
	} else if err := b.call(ctx, "turn/start", object{"threadId": id, "input": []object{{"type": "text", "text": "Desktop fixture"}}}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor := func(event string) {
		t.Helper()
		timeout := time.After(12 * time.Second)
		for {
			select {
			case e := <-events:
				if e == event {
					return
				}
				if e == "error" {
					t.Log("Desktop error event")
				}
			case <-timeout:
				t.Fatal("No desktop event", event)
			}
		}
	}
	if autoProbe {
		select {
		case <-hit:
		case <-time.After(6 * time.Second):
			t.Fatal("no second request")
		}

		page, err := s.chat(ctx, request{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if page["compacting"] != true {
			t.Fatal("no auto-compaction")
		}
		turn := page["turnId"].(string)
		ids := []string{"77777777-7777-4777-8777-000000000001", "77777777-7777-4777-8777-000000000002"}
		for _, rid := range ids {
			ack, err := s.action(ctx, request{ID: id, TurnID: turn, Action: "steer", RequestID: rid, Text: "During compact"})
			if err != nil || ack["steerId"] != rid || !b.compacting(id, turn) {
				t.Fatal("expected ack during automatic compaction", ack, err)
			}
		}
		close(release)
		waitFor("turn/completed")
		msg, err := s.chat(ctx, request{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		var received []string
		foundSend := false
		for _, row := range msg["messages"].([]object) {
			if row["role"] == "user" && row["text"] == "Desktop fixture" && row["clientId"] == sendID {
				foundSend = true
			}
			if row["sourceTurn"] == turn && row["role"] == "user" && row["text"] == "During compact" {
				received = append(received, fmt.Sprint(row["clientId"]))
			}
		}
		if !foundSend {
			t.Fatal("missing send client ID")
		}
		if strings.Join(received, ",") != strings.Join(ids, ",") {
			t.Fatal("incorrect steer echoes", received)
		}
		return
	}
	waitFor("item/agentMessage/delta")
	if wrapper != "" {
		checkWrapper(t, status, cert, token, id)
	}
	q := request{ID: id}
	chat, err := s.chat(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Live snapshot: %v", chat)
	if !strings.Contains(fmt.Sprint(chat["messages"]), "Live text from test") {
		t.Fatal("Missing live text")
	}
	if chat["turnId"] == "" || chat["status"] != "active" {
		t.Fatal("No active turn")
	}
	page, err := s.list(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Visible test chats", len(page["data"].([]object)))
	if len(page["data"].([]object)) != 1 {
		t.Error("Missing desktop chat")
	} else if chat["projectName"] != projectName || page["data"].([]object)[0]["projectName"] != projectName {
		t.Errorf("Project in header/list: %v / %v", chat["projectName"], page["data"].([]object)[0]["projectName"])
	}
	for _, term := range []string{"desktop fixture", "DESKTOP FIXTURE", "SkToP FiX"} {
		found, err := s.list(ctx, request{Search: term})
		if err != nil || len(found["data"].([]object)) != 1 || found["data"].([]object)[0]["id"] != id {
			t.Fatalf("case-insensitive search %q: %v %v", term, found, err)
		}
	}
	if os.Getenv("DIRECT_JAVA_TEST") == "1" {
		javaSmoke(t, s)
	}
	q.TurnID = chat["turnId"].(string)
	// This offline provider lacks the async tool. Replay its item event, then
	// exercise real steering and history on the matching desktop CLI.
	async, _ := json.Marshal(object{"method": "item/completed", "params": object{
		"threadId": id, "turnId": q.TurnID, "item": object{"type": "agentMessage", "id": "call_async", "delivery": "async",
			"questions": []object{{"title": "Which?", "options": []string{"A", "B"}}}}}})
	b.consume(async)
	asyncRequest := request{ID: id, TurnID: q.TurnID, ItemID: "async:call_async",
		RequestID: "11111111-1111-4111-8111-111111111198",
		Answers:   map[string]string{"[\"request_user_input_async\",\"call_async\",0]": "Async fixture answer"}}
	if _, err := s.answer(ctx, asyncRequest); err != nil {
		t.Fatal(err)
	}
	afterAnswer, err := s.chatPage(ctx, request{ID: id}, true)
	if err != nil || afterAnswer["headId"] != q.TurnID || len(afterAnswer["questions"].([]prompt)) > 0 {
		t.Fatal("async answer changed the active turn", err, afterAnswer)
	}
	t.Log("Verified async question replay and steering in the original CLI turn")
	if _, err := s.action(ctx, request{ID: id, TurnID: "previous", Action: "stop", RequestID: "11111111-1111-4111-8111-111111111111"}); err != changed {
		t.Fatal("Stale stop did not fail safely", err)
	}
	t.Setenv("LOCALAPPDATA", cache)
	for n, kind := range []string{"steer", "queue", "queue", "queue", "stop"} {
		q.Action = kind
		q.Files = nil
		if n == 0 || n == 1 {
			q.Files = []upload{{Name: "example.txt", Data: []byte("sample")}}
		}
		q.RequestID = fmt.Sprintf("11111111-1111-4111-8111-%012d", n)
		q.Text = "Phone " + kind
		if kind == "queue" {
			q.Text = fmt.Sprintf("Queued %d", n)
			if n == 2 {
				var picture bytes.Buffer
				if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 540, 1200))); err != nil {
					t.Fatal(err)
				}
				var frame bytes.Buffer
				if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 640, 360)), nil); err != nil {
					t.Fatal(err)
				}
				q.Files = []upload{{Name: "example.png", Image: true, Data: picture.Bytes()}, {Name: "clip.mp4", Data: []byte("video fixture"), Frame: frame.Bytes()}}
			}
		}
		if _, err := s.action(ctx, q); err != nil {
			t.Fatal(kind, err)
		}
		t.Log(kind, "accepted")
		if kind == "queue" {
			if _, err := s.action(ctx, q); err == nil {
				t.Fatal("Duplicate delivery")
			}
			snapshot, err := s.chat(ctx, request{ID: id})
			if err != nil || snapshot["queued"] != n {
				t.Fatal(snapshot, err)
			}
			queue := snapshot["queue"].([]object)
			for i, msg := range queue {
				want := fmt.Sprintf("Queued %d", i+1)
				if i == 0 {
					want = "example.txt\n" + want
				}
				if i == 1 {
					if fmt.Sprint(msg["videos"]) != "[1]" || msg["caption"] != want || fmt.Sprint(msg["photos"]) != "[0]" {
						t.Fatal("missing queue photo metadata", msg)
					}
					want = "example.png · clip.mp4\n" + want
				}
				if msg["text"] != want || msg["id"] == "" {
					t.Fatal("Unexpected queue order or content", snapshot["queue"])
				}
			}
			if n == 3 {
				photo := request{ID: id, Queued: true, ItemID: queue[1]["id"].(string)}
				video := photo
				video.Video = true
				if _, err := s.thumbnail(ctx, video); err != unavailable {
					t.Fatal("wrong frame index")
				}
				video.ImageIndex = 1
				for _, large := range []bool{false, true} {
					video.Large = large
					frame, err := s.thumbnail(ctx, video)
					if err != nil {
						t.Fatal("queue video", err)
					}
					cfg, err := jpeg.DecodeConfig(bytes.NewReader(frame["jpeg"].([]byte)))
					if err != nil || cfg.Width != map[bool]int{false: 480, true: 640}[large] || cfg.Width*9 != cfg.Height*16 {
						t.Fatal(cfg, err)
					}
				}
				invalid := photo
				invalid.ImageIndex = 1
				if _, err := s.thumbnail(ctx, invalid); err != unavailable {
					t.Fatal("nonexistent queue image")
				}
				invalid = photo
				invalid.TurnID = q.TurnID
				if _, err := s.thumbnail(ctx, invalid); err != unavailable {
					t.Fatal("ambiguous queue and turn reference")
				}
				for _, edge := range []int{480, 1200} {
					photo.Large = edge > 480
					preview, err := s.thumbnail(ctx, photo)
					if err != nil {
						t.Fatal("queue preview", err)
					}
					cfg, _, err := image.DecodeConfig(bytes.NewReader(preview["jpeg"].([]byte)))
					if err != nil || cfg.Height != edge || cfg.Width != edge*540/1200 {
						t.Fatal("preview aspect", cfg, err)
					}
				}
				edit := request{ID: id, Action: "edit", ItemID: photo.ItemID, Revision: queue[1]["revision"].(string),
					RequestID: "71111111-1111-4111-8111-111111111111", Text: "Queued 2", RemoveAttachments: []int{0},
					Files: []upload{{Name: "new file.txt", Data: []byte("replacement")}}}
				if _, err := s.queueAction(ctx, edit); err != nil {
					t.Fatal("edit queued attachments", err)
				}
				updated, err := s.queuedMessages(ctx, id)
				if err != nil || len(updated) != 3 || updated[1]["id"] != photo.ItemID || updated[0]["id"] != queue[0]["id"] ||
					updated[2]["id"] != queue[2]["id"] || updated[1]["text"] != "clip.mp4 · new file.txt\nQueued 2" ||
					updated[1]["photos"] != nil || fmt.Sprint(updated[1]["videos"]) != "[0]" {
					t.Fatal("queue attachment edit", updated, err)
				}
				video.ImageIndex = 0
				if _, err := s.thumbnail(ctx, video); err != nil {
					t.Fatal("moved video preview", err)
				}
				if _, err := s.thumbnail(ctx, photo); err != unavailable {
					t.Fatal("removed queue image remained", err)
				}
				live := openFeed(t, s, id)
				if readFeed(t, live)["queued"] != float64(3) {
					t.Fatal("initial live queue")
				}
				// A desktop edit must be reflected in the next phone snapshot.
				params := object{"threadId": id, "queuedSubmissionId": queue[1]["id"]}
				if err := s.call(ctx, "thread/queue/delete", params, nil); err != nil {
					t.Fatal(err)
				}
				if readFeed(t, live)["queued"] != float64(2) {
					t.Fatal("queue deletion not pushed")
				}
				live.CloseNow()
				if _, err := s.thumbnail(ctx, photo); err != unavailable {
					t.Fatal("deleted queue photo accessible", err)
				}
				if _, err := s.thumbnail(ctx, video); err != unavailable {
					t.Fatal("deleted queue video accessible")
				}
				after, err := s.chat(ctx, request{ID: id})
				if err != nil || after["queued"] != 2 || after["queue"].([]object)[1]["text"] != "Queued 3" {
					t.Fatal("Stale queue after deletion", after, err)
				}
				for _, pending := range after["queue"].([]object) {
					params["queuedSubmissionId"] = pending["id"]
					if err := s.call(ctx, "thread/queue/delete", params, nil); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	waitFor("turn/completed")
	stop()
	stop = nil
	if wrapper != "" {
		if err := os.Remove(status); err != nil {
			t.Fatal(err)
		}
	}
	b, events, stop = start(true)
	s = &service{rpc: b}
	// This isolated CLI fixture has no renderer. Model the two native owner
	// requests here only. The production adapter must never issue them itself.
	s.editor = func(ctx context.Context, q request, check func() error) error {
		if err := check(); err != nil {
			return err
		}
		// Feed real CLI responses through the broker, then lose the renderer ACK.
		native := func(method string, params object) error {
			id := b.prefix + method
			ch := make(chan response, 1)
			b.pending.Store(id, ch)
			defer b.pending.Delete(id)
			line, err := json.Marshal(object{"id": id, "method": method, "params": params})
			if err != nil {
				return err
			}
			if err := b.forwardDesktop(append(line, '\n')); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case r := <-ch:
				if r.Error != nil {
					return fmt.Errorf("%s: %s", method, r.Error.Message)
				}
				return nil
			}
		}
		var nativeInput any = []object{{"type": "text", "text": q.Text, "text_elements": []any{}}}
		if q.receipt.plan != nil {
			e, _, err := s.original(ctx, q, thread{})
			if err != nil {
				return err
			}
			_, raw, ok := (queuedInput{Input: e.Item.Content}).queueText(&q.Text)
			if !ok {
				return changed
			}
			nativeInput = raw
		}
		if err := native("thread/revert", object{"threadId": q.ID, "beforeTurnId": q.TurnID}); err != nil {
			return err
		}
		if err := native("turn/start", object{"threadId": q.ID, "turnTrigger": "edit_user_message", "clientUserMessageId": "12345678-1234-4567-8901-123456789012", "input": nativeInput}); err != nil {
			return err
		}
		return uncertainEdit
	}
	saved, err := s.chat(ctx, request{ID: id})
	if err != nil || saved["status"] != "notLoaded" {
		t.Fatal("Expected a cold chat", saved, err)
	}
	if !s.safeToExpire(ctx, id) {
		t.Fatal("Cold idle chat could not expire files")
	}
	longPrompt := "Resume from phone\n" + strings.Repeat("line of text\n", 4100) + "End of prompt"
	q = request{ID: id, Action: "send", RequestID: "22222222-2222-4222-8222-222222222222", Text: longPrompt}
	if _, err := s.action(ctx, q); err != nil {
		t.Fatal("resume", err)
	}
	waitFor("item/agentMessage/delta")
	if wrapper != "" {
		checkWrapper(t, status, cert, token, id)
	}
	t.Log("Resumed the same thread")
	interrupt := func() string {
		live, err := s.latest(ctx, id)
		if err != nil || live.Status != "inProgress" {
			t.Fatal(live, err)
		}
		if err = s.call(ctx, "turn/interrupt", object{"threadId": id, "turnId": live.ID}, nil); err != nil {
			t.Fatal(err)
		}
		waitFor("turn/completed")
		snap, err := s.chat(ctx, request{ID: id})
		if err != nil || snap["resumeId"] != live.ID {
			t.Fatal("Missing resume", snap, err)
		}
		return live.ID
	}
	interrupted := interrupt()
	q = request{ID: id, Action: "resume", TurnID: interrupted, RequestID: "33333333-3333-4333-8333-333333333333"}
	if _, err = s.action(ctx, q); err != nil {
		t.Fatal(err)
	}
	waitFor("item/agentMessage/delta")
	head := interrupt()
	resumedPage, err := s.chatPage(ctx, request{ID: id}, true)
	if err != nil || resumedPage["sliceStatus"] != "interrupted" {
		t.Fatal("missing resumed status", err)
	}
	for _, msg := range resumedPage["messages"].([]object) {
		if msg["role"] == "user" {
			t.Fatal("resume inserted an opening prompt")
		}
	}
	older, err := s.chatPage(ctx, request{ID: id, Cursor: *resumedPage["nextCursor"].(*string)}, true)
	if err != nil || older["sliceId"] != interrupted || older["sliceStatus"] != "interrupted" {
		t.Fatal("missing earlier interruption", err)
	}
	if head == interrupted {
		t.Fatal("Resume did not start new work")
	}
	q.RequestID = "44444444-4444-4444-8444-444444444444"
	if _, err = s.action(ctx, q); err != changed {
		t.Fatal("Stale Resume", err)
	}
	snap, err := s.chat(ctx, request{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range snap["messages"].([]object) {
		if m["sourceTurn"] == head && m["role"] == "user" {
			t.Fatal("Resume inserted a user message", m["text"])
		}
	}
	var edit request
	for _, m := range snap["messages"].([]object) {
		if m["sourceTurn"] == interrupted && m["role"] == "user" && m["clipped"] == true {
			edit = request{ID: id, TurnID: interrupted, HeadID: head, ItemID: m["id"].(string), Action: "edit", Text: "Revised from phone", RequestID: "55555555-5555-4555-8555-555555555555"}
		}
	}
	original, err := s.message(ctx, edit)
	if err != nil || original["text"] != longPrompt {
		t.Fatal("Could not recover entire clipped prompt", err)
	}
	edit.OriginalHash = "stale"
	if _, err = s.action(ctx, edit); err != changed {
		t.Fatal("Stale source", err)
	}
	edit.OriginalHash = original["originalHash"].(string)
	edit.HeadID = interrupted
	if _, err = s.action(ctx, edit); err != changed {
		t.Fatal("Stale edit", err)
	}
	edit.HeadID = head
	if _, err = s.action(ctx, edit); err != nil {
		t.Fatal("Edit", err)
	}
	if _, err = s.action(ctx, edit); err == nil {
		t.Fatal("Repeated edit")
	}
	waitFor("turn/completed")
	snap, err = s.chat(ctx, request{ID: id})
	if err != nil || !strings.Contains(fmt.Sprint(snap), "Revised from phone") || strings.Contains(fmt.Sprint(snap), "Resume from phone") || !strings.Contains(fmt.Sprint(snap), "Desktop fixture") {
		t.Fatal("Edit history", snap, err)
	}
	var sent, completed int64
	for _, m := range snap["messages"].([]object) {
		if m["text"] == "Revised from phone" {
			sent = m["timeMs"].(int64)
		}
		if m["text"] == "Live text from test" {
			completed = m["timeMs"].(int64)
		}
	}
	if sent <= 0 || completed < sent || snap["resumeId"] != nil {
		t.Fatal("Completion timestamps", snap)
	}
	t.Log("Verified send and completion timestamps", sent, completed)
	page, err = s.list(ctx, request{})
	if err != nil || page["data"].([]object)[0]["completion"] != snap["headId"] || snap["revision"] == nil {
		t.Fatal("No receipt", page, snap, err)
	}
	// Exercise the same HTTP receipt and JSON fields as Android.
	tokenHash := sha256.Sum256([]byte("test-receipt"))
	handler := api{s, &pairing{identity: identity{Devices: []device{{Digest: tokenHash[:]}}}}}
	mark := func(turn string, revision any) int {
		body, err := json.Marshal(object{"id": id, "turnId": turn, "revision": revision})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/read", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-receipt")
		code, _ := handler.route(req)
		return code
	}
	if mark(interrupted, snap["revision"]) != 409 || mark(snap["headId"].(string), snap["revision"]) != 200 {
		t.Fatal("Bad read acknowledgement")
	}
	page, err = s.list(ctx, request{})
	if err != nil || page["data"].([]object)[0]["completion"] != nil {
		t.Fatal("Read state remained", page, err)
	}
	// The desktop receipt has cleared the shared dot. The phone still needs this turn.
	local, err := s.listSince(ctx, request{}, completed/1000-1)
	if err != nil || local["data"].([]object)[0]["completion"] != snap["headId"] {
		t.Fatal("desktop read suppressed phone notification", local, err)
	}
	// Android opens the editor from /chat and hashes the unmodified source locally.
	var resend object
	for _, m := range snap["messages"].([]object) {
		if m["text"] == "Revised from phone" && m["editable"] == true {
			resend = object{"id": id, "turnId": m["sourceTurn"], "itemId": m["id"], "headId": snap["headId"], "action": "edit", "text": m["text"], "originalHash": fmt.Sprintf("%x", sha256.Sum256([]byte(m["text"].(string)))), "requestId": "66666666-6666-4666-8666-666666666666"}
		}
	}
	if resend == nil {
		t.Fatal("Missing editable prompt")
	}
	submitEdit := func(payload object, want int) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/action", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer test-receipt")
		code, result := handler.route(req)
		if code != want {
			t.Fatalf("Edit: got %d, want %d: %v", code, want, result)
		}
	}
	// Exercise the real CLI event, after the initial reconciliation has ended.
	wsServer := httptest.NewTLSServer(handler)
	defer wsServer.Close()
	stream, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(wsServer.URL, "https")+"/notifications",
		&websocket.DialOptions{HTTPClient: wsServer.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer test-receipt"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.CloseNow()
	readCompletion := func() string {
		var page struct {
			Data []struct{ ID, Completion string }
		}
		c, stop := context.WithTimeout(ctx, 6*time.Second)
		defer stop()
		if err := wsjson.Read(c, stream, &page); err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Data {
			if row.ID == id {
				return row.Completion
			}
		}
		t.Fatal("missing chat")
		return ""
	}
	for range 3 {
		if readCompletion() != "" {
			t.Fatal("notified after read")
		}
	}
	resend["text"] = "   "
	submitEdit(resend, 409)
	resend["text"] = "Revised from phone"
	submitEdit(resend, 200)
	waitFor("turn/completed")
	submitEdit(resend, 409)
	refreshed, err := s.chat(ctx, request{ID: id})
	if err != nil || refreshed["headId"] == snap["headId"] {
		t.Fatal("Unchanged prompt did not start a new turn", err)
	}
	for matches := 0; matches < 2; {
		if readCompletion() == refreshed["headId"] {
			matches++
		} else {
			matches = 0
		}
	}
	stream.CloseNow()
	copies := 0
	for _, m := range refreshed["messages"].([]object) {
		if m["text"] == "Revised from phone" {
			copies++
			if m["sourceTurn"] != refreshed["headId"] {
				t.Fatal("Original turn survived replacement")
			}
		}
	}
	if copies != 1 {
		t.Fatal("Unexpected prompt count", copies)
	}
	t.Log("Resent unchanged prompt via /action and verified replacement")
	t.Setenv("LOCALAPPDATA", cache)
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	up := request{ID: id, Action: "send", Text: "Check these samples", RequestID: "77777777-7777-4777-8777-777777777777", Files: []upload{{Name: "note.txt", Data: []byte("test file")}, {Name: "sample.png", Image: true, Data: img.Bytes()}}}
	if _, err = s.action(ctx, up); err != nil {
		t.Fatal(err)
	}
	waitFor("turn/completed")
	select {
	case ok := <-gotUpload:
		if !ok {
			t.Fatal("Model did not receive both inputs")
		}
	case <-time.After(time.Second):
		t.Fatal("No attachment request")
	}
	files, _ := filepath.Glob(filepath.Join(cache, "CoDirex", "attachments", id, "*", "1-note.txt"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	last, _ := s.latest(ctx, id)
	var check struct{ Data []entry }
	if err := s.call(ctx, "thread/items/list", object{"threadId": id, "turnId": last.ID, "deferImages": false}, &check); err != nil {
		t.Fatal(err)
	}
	verified := false
	for _, v := range check.Data {
		if v.Item.ClientID == up.RequestID {
			var parts []struct{ Type, Text, Path string }
			if json.Unmarshal(v.Item.Content, &parts) != nil || len(parts) != 2 || parts[1].Type != "localImage" || !strings.Contains(parts[0].Text, "## note.txt: "+files[0]) || !strings.Contains(parts[0].Text, "## My request:\n"+up.Text) {
				t.Fatal("Invalid saved attachments")
			}
			if _, err := os.Stat(parts[1].Path); err != nil {
				t.Fatal("Lost local image", err)
			}
			preview, err := s.thumbnail(ctx, request{ID: id, TurnID: last.ID, ItemID: v.Item.ID})
			if err != nil || len(preview["jpeg"].([]byte)) == 0 {
				t.Fatal("missing photo thumbnail", err)
			}
			slice, err := s.chatPage(ctx, request{ID: id}, true)
			if err != nil {
				t.Fatal(err)
			}
			visible := false
			for _, m := range slice["messages"].([]object) {
				if m["id"] == v.Item.ID && fmt.Sprint(m["photos"]) == "[1]" {
					visible = true
				}
			}
			if !visible {
				t.Fatal("wrong photo slot")
			}
			verified = true
		}
	}
	if !verified {
		t.Fatal("Missing saved input")
	}
	matched := false
	for len(b.uploads) > 0 {
		m := <-b.uploads
		if m.client == up.RequestID {
			matched = m.turn == last.ID && m.thread == id
			var read struct{ Data []entry }
			if err := b.call(ctx, "thread/items/read", object{"threadId": id, "turnId": m.turn, "itemIds": []string{m.item}, "deferImages": false}, &read); err != nil || len(read.Data) != 1 || read.Data[0].Item.ClientID != m.client {
				t.Fatal("Saved message lookup failed", err)
			}
			b.checkSaved(ctx, m)
		}
	}
	if !matched {
		t.Fatal("No matching item completion")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(files[0]), "2-sample.png")); err != nil {
		t.Fatal(err)
	}

	content, err := os.ReadFile(files[0])
	if err != nil || string(content) != "test file" {
		t.Fatal("Document mismatch")
	}
	latest, err := s.latest(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if mark(latest.ID, snap["revision"]) != 409 {
		t.Fatal("Stale receipt accepted")
	}
	slice, err := s.chatPage(ctx, request{ID: id}, true)
	if err != nil {
		t.Fatal(err)
	}
	var editFiles object
	for _, m := range slice["messages"].([]object) {
		if m["text"] == up.Text && m["fileRevision"] != nil {
			editFiles = object{"id": id, "action": "edit", "headId": last.ID, "turnId": last.ID, "itemId": m["id"], "requestId": "77777777-7777-4777-8777-777777777778", "text": "Edited samples", "originalHash": fmt.Sprintf("%x", sha256.Sum256([]byte(up.Text))), "revision": "stale", "removeAttachments": []int{0}, "files": []upload{{Name: "new image.png", Image: true, Data: img.Bytes()}}}
			submitEdit(editFiles, 409)
			editFiles["revision"] = m["fileRevision"]
		}
	}
	if editFiles == nil {
		t.Fatal("missing attachment editor")
	}
	submitEdit(editFiles, 200)
	waitFor("turn/completed")
	select {
	case ok := <-gotReplacement:
		if !ok {
			t.Fatal("wrong model attachment context")
		}
	case <-time.After(time.Second):
		t.Fatal("missing replacement")
	}
	slice, err = s.chatPage(ctx, request{ID: id}, true)
	if err != nil {
		t.Fatal(err)
	}
	foundEdit := false
	for _, m := range slice["messages"].([]object) {
		if m["text"] != "Edited samples" {
			continue
		}
		if fmt.Sprint(m["attachments"]) != "[sample.png new image.png]" {
			t.Fatal(m["attachments"])
		}
		for n := 0; n < 2; n++ {
			if _, err := s.thumbnail(ctx, request{ID: id, TurnID: m["sourceTurn"].(string), ItemID: m["id"].(string), ImageIndex: n}); err != nil {
				t.Fatal("revised preview", n, err)
			}
		}
		foundEdit = true
	}
	if !foundEdit {
		t.Fatal("edited row missing")
	}
	t.Log("Verified sent attachment replacement, model input and both previews")
	// Check the desktop cursor when the page size switches from five to ten.
	for n := 1; n <= 16; n++ {
		q := request{ID: id, Action: "send", RequestID: fmt.Sprintf("88888888-8888-4888-8888-%012d", n), Text: fmt.Sprintf("History %02d", n)}
		if _, err := s.action(ctx, q); err != nil {
			t.Fatal(err)
		}
		waitFor("turn/completed")
		// The fixture receives the preceding upload in the conversation context.
		select {
		case <-gotUpload:
		default:
		}
	}
	// Walk the same 5 + 10 turns one at a time against real desktop cursors.
	var boundary string
	for n := 16; n >= 2; n-- {
		page, err := s.chatPage(ctx, request{ID: id, Cursor: boundary}, true)
		if err != nil {
			t.Fatal(err)
		}
		next := page["nextCursor"].(*string)
		if next == nil || *next == boundary || page["sliceId"] == "" {
			t.Fatal("invalid slice cursor")
		}
		boundary = *next
		prompts := 0
		for _, m := range page["messages"].([]object) {
			if m["role"] == "user" {
				prompts++
				if m["text"] != fmt.Sprintf("History %02d", n) {
					t.Fatalf("wrong slice %d", n)
				}
			}
		}
		if prompts != 1 {
			t.Fatalf("slice %d returned %d prompts", n, prompts)
		}
	}
	cursor := ""
	for _, bounds := range [][2]int{{12, 16}, {2, 11}, {1, 1}} {
		result, err := s.chat(ctx, request{ID: id, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		want := bounds[0]
		for _, m := range result["messages"].([]object) {
			if m["role"] == "user" && strings.HasPrefix(m["text"].(string), "History ") {
				if m["text"] != fmt.Sprintf("History %02d", want) {
					t.Fatalf("Expected %d, got %v", want, m)
				}
				want++
			}
		}
		if want != bounds[1]+1 {
			t.Fatalf("Bad history page %v, next expected %d", bounds, want)
		}
		next := result["nextCursor"].(*string)
		if bounds[0] > 1 {
			if next == nil || *next == "" {
				t.Fatal("Missing history cursor")
			}
			cursor = *next
		} else if next != nil && *next != "" {
			t.Fatal("Extra history page")
		}
	}
	// Hold the local model request open while the desktop compresses history.
	close(compacting)
	if err := b.call(ctx, "thread/compact/start", object{"threadId": id}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor("item/started")
	feed := openFeed(t, s, id)
	page = readFeed(t, feed)
	if page["compacting"] != true || page["turnId"] == "" {
		t.Fatalf("compaction not visible: status=%v turn=%v compacting=%v", page["status"], page["turnId"], page["compacting"])
	}
	close(release)
	waitFor("turn/completed")
	if b.compacting(id, page["turnId"].(string)) {
		t.Fatal("stale compaction")
	}
	for {
		next := readFeed(t, feed)
		if next["error"] != nil {
			t.Fatal(next)
		}
		if next["slice"] == true && next["compacting"] == nil {
			break
		}
	}
	t.Log("Verified compaction over a new WebSocket during a live CLI turn and its subsequent removal")
	checkSessionActions(t, ctx, s, created.Project.ID, waitFor)
	if wrapper == "" {
		return
	}
	if err := b.call(ctx, "thread/start", object{"cwd": home, "approvalPolicy": "never", "sandbox": "read-only"}, &result); err != nil {
		t.Fatal(err)
	}
	threadID := result.Thread.ID
	if err := b.call(ctx, "turn/start", object{"threadId": threadID, "input": []object{{"type": "text", "text": "Question fixture"}}}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor("item/tool/requestUserInput")
	addresses, client := testListeners(t, status, cert)
	post := func(path string, body object, want int) object {
		t.Helper()
		payload, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", "https://"+addresses[0]+path, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var page object
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil || resp.StatusCode != want {
			t.Fatal(path, err, resp.StatusCode, page)
		}
		return page
	}
	page = post("/chat/slice", object{"id": threadID}, 200)
	forms, ok := page["questions"].([]any)
	if !ok || len(forms) != 1 {
		t.Fatal("question missing", page)
	}
	form := forms[0].(object)
	payload := object{"id": threadID, "itemId": form["id"], "turnId": form["turnId"], "requestId": "11111111-1111-4111-8111-111111111199", "answers": object{"which": "B"}}
	// Substitute only the native UI. The paired executable must wait for
	// the matching response on desktop stdin before it returns success.
	complete := simulateQuestionPanel(questionListener, func(input editInput) error {
		if input.ID != threadID || input.TurnID != form["turnId"] || input.Prompt.ItemID == "" || input.Answers["which"] != "B" {
			return fmt.Errorf("wrong native request")
		}
		line, err := json.Marshal(object{"id": input.Prompt.RequestID, "result": object{"answers": object{"which": object{"answers": []string{"B"}}}}})
		if err != nil {
			return err
		}
		return b.send(append(line, '\n'))
	})
	post("/answer", payload, 200)
	if err := <-complete; err != nil {
		t.Fatal(err)
	}
	waitFor("turn/completed")
	post("/answer", payload, 409)
	page = post("/chat/slice", object{"id": threadID}, 200)
	if page["questions"] != nil || page["sliceStatus"] != "completed" {
		t.Fatal("question not resolved", page)
	}
	t.Log("Verified a synchronous question through the paired HTTPS endpoint and duplicate rejection")
}

func javaSmoke(t *testing.T, s *service) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pair.bin")
	i, err := updateDevices(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	var code = make(chan string, 2)
	p := &pairing{identity: i, approve: func(_ context.Context, c, ip string) bool { code <- c; return true }, file: path}
	ts := httptest.NewUnstartedServer(api{s, p})
	ts.TLS, err = i.tlsConfig()
	if err != nil {
		t.Fatal(err)
	}
	ts.StartTLS()
	defer ts.Close()
	cmd := exec.Command("powershell.exe", "-NoProfile", "-File", "../android/checks/Smoke.ps1", "-Address", ts.Listener.Addr().String())
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 2 || !strings.Contains(string(out), "Pairing code "+<-code) || !strings.Contains(string(out), "Replacement code "+<-code) {
		t.Fatal("Phone code mismatch")
	}
	if rows, err := manageDevices(path, ""); err != nil || len(rows) != 1 {
		t.Fatal("Expected one device after re-pairing", err)
	}
}
func TestPairCode(t *testing.T) {
	if pairCode([]byte("cert"), "token", "308") != "002231" {
		t.Fatal("PIN formatting or binding changed")
	}
}

func testListeners(t *testing.T, status string, cert []byte) ([]string, *http.Client) {
	t.Helper()
	var addresses []string
	for n := 0; n < 60; n++ {
		line, _ := os.ReadFile(status)
		if endpoint, ok := strings.CutPrefix(strings.TrimSpace(string(line)), "Ready at "); ok {
			addresses = strings.Split(endpoint, ",")
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(addresses) != 2 || !strings.HasPrefix(addresses[0], "127.0.0.1:") || !strings.HasPrefix(addresses[1], "127.0.0.2:") {
		t.Fatal("The PC service did not start")
	}
	// The fixture checks the full DER pin instead of relying on an IP SAN.
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, VerifyPeerCertificate: func(chain [][]byte, _ [][]*x509.Certificate) error {
			if len(chain) == 0 || !bytes.Equal(chain[0], cert) {
				return fmt.Errorf("wrong PC certificate")
			}
			return nil
		},
	}}}
	t.Cleanup(client.CloseIdleConnections)
	return addresses, client
}
func checkWrapper(t *testing.T, status string, cert []byte, token, id string) {
	t.Helper()
	addresses, client := testListeners(t, status, cert)
	for _, host := range addresses {
		addr := "https://" + host
		for _, auth := range []string{"", token} {
			payload, _ := json.Marshal(object{"id": id})
			req, _ := http.NewRequest("POST", addr+"/chat", bytes.NewReader(payload))
			if auth != "" {
				req.Header.Set("Authorization", "Bearer "+auth)
			}
			r, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(r.Body)
			r.Body.Close()
			if auth == "" && r.StatusCode != 401 {
				t.Fatal("Anonymous read accepted")
			}
			if auth != "" && (r.StatusCode != 200 || !bytes.Contains(data, []byte("Live text from test"))) {
				t.Fatal("Executable live chat failed", string(data))
			}
		}
	}
	t.Log("Both listeners rejected anonymous reading and served pinned live text")
}

func testHomeEdit(t *testing.T, ctx context.Context, home string, b *broker, events chan string, restart func() (*broker, chan string)) {
	s := &service{rpc: b, workspaceBase: home, editor: b.editHome}
	menu, err := s.permissions(ctx, request{Action: "new"})
	if err != nil || menu["defaultMode"] != "read" || !strings.Contains(fmt.Sprint(menu["modes"]), restrictedRead.Label) {
		t.Fatal("preview", menu, err)
	}
	var reply struct {
		Thread thread
		accessMetadata
	}
	if err = b.call(ctx, "thread/start", object{"cwd": home}, &reply); err != nil {
		t.Fatal(err)
	}
	id := reply.Thread.ID
	if b.permissionMode(id) != "read" {
		t.Fatal("actual", reply.access())
	}
	wait := func() {
		timer := time.After(10 * time.Second)
		for {
			select {
			case e := <-events:
				if e == "turn/completed" {
					return
				}
			case <-timer:
				t.Fatal("no completion")
			}
		}
	}
	const old = "Revised from phone original"
	if _, err = s.action(ctx, request{Action: "send", ID: id, Text: old, RequestID: "11111111-1111-4111-8111-111111111111"}); err != nil {
		t.Fatal(err)
	}
	wait()
	b, events = restart()
	s = &service{rpc: b, editor: b.editHome}
	snap, err := s.chat(ctx, request{ID: id})
	if err != nil || snap["canEdit"] != true {
		t.Fatal("cold chat", snap, err)
	}
	q := request{ID: id, HeadID: snap["headId"].(string), Action: "edit", RequestID: "22222222-2222-4222-8222-222222222222", Text: "Revised from phone replacement"}
	for _, m := range snap["messages"].([]object) {
		if m["text"] == old {
			q.TurnID = m["sourceTurn"].(string)
			q.ItemID = m["id"].(string)
		}
	}
	orig, err := s.message(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	q.OriginalHash = "invalid"
	if _, err = s.action(ctx, q); err != changed {
		t.Fatal("stale", err)
	}
	// The stale attempt resumed the chat. Make the successful edit cold too.
	b, events = restart()
	s = &service{rpc: b, editor: b.editHome}
	q.OriginalHash = orig["originalHash"].(string)
	if _, err = s.action(ctx, q); err != nil {
		t.Fatal("edit", err)
	}
	wait()
	if _, err = s.action(ctx, q); err == nil {
		t.Fatal("duplicate")
	}
	snap, err = s.chat(ctx, request{ID: id})
	if err != nil || strings.Contains(fmt.Sprint(snap["messages"]), old) || !strings.Contains(fmt.Sprint(snap), q.Text) || b.permissionMode(id) != "read" {
		v, _ := b.accessProfiles.Load(id)
		t.Fatal("history", v, err)
	}
}

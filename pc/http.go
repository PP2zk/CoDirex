package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"strings"
	"time"
)

const phoneReadsHeader = "X-CoDirex-Phone-Reads"

type api struct {
	*service
	*pairing
}

func fail(status int, msg string) (int, object) { return status, object{"error": msg} }
func decode(r *http.Request, dest any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(dest) == nil && d.Decode(new(any)) == io.EOF
}
func (a api) route(r *http.Request) (int, object) {
	if r.Method != "POST" || r.Header.Get("Origin") != "" || r.URL.RawQuery != "" {
		return fail(405, "CoDirex accepts app requests only.")
	}
	if r.URL.Path == "/pair" {
		var body pairRequest
		if !decode(r, &body) {
			return fail(400, "Invalid pairing request.")
		}
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		body.model = phoneModel(r.Header.Get("X-CoDirex-Model"))
		body.phoneTag = phoneHint(r.Header.Get("X-CoDirex-Phone"))
		return a.pair(body, ip)
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return fail(401, "Missing pairing token.")
	}
	var tag, model, code string
	if r.URL.Path == "/threads" || r.URL.Path == "/chat/slice" {
		model = phoneModel(r.Header.Get("X-CoDirex-Model"))
		code = phoneModel(r.Header.Get("X-CoDirex-Model-Code"))
		tag = phoneHint(r.Header.Get("X-CoDirex-Phone"))
	}
	switch a.accessWithPhone(token, tag, model, code) {
	case 503:
		return fail(503, "Pairing data unavailable. Try again.")
	case 401:
		return 401, object{"error": "Pair with this computer again.", "unpaired": true}
	}
	if r.URL.Path == "/upload" {
		return a.transfers.receive(r, token)
	}
	if r.URL.Path == "/usage/reset" {
		var q struct {
			Credit, RequestID string
			Confirmed         bool
		}
		if !decode(r, &q) || !q.Confirmed || len(q.Credit) != 64 || !uuid.MatchString(q.RequestID) {
			return fail(400, "Confirm a specific reset first.")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		return a.consumeReset(ctx, q.Credit, q.RequestID)
	}
	var q request
	if !decode(r, &q) {
		return fail(400, "Invalid request.")
	}
	if len(q.Files) > 0 && (r.URL.Path == "/action" || r.URL.Path == "/session" || r.URL.Path == "/queue") {
		if err := a.transfers.claim(token, &q); err != nil {
			return fail(409, err.Error())
		}
		defer func() {
			for _, f := range q.Files {
				if f.stage != nil {
					os.Remove(f.stage.path)
				}
			}
		}()
	}
	wait := 12 * time.Second
	if r.URL.Path == "/dictate" || r.URL.Path == "/dictate/chatgpt" {
		wait = 55 * time.Second
	}
	if r.URL.Path == "/edit/status" {
		wait = editTimeout
	}
	if r.URL.Path == "/chat/slice" || r.URL.Path == "/thumbnail" {
		wait = 30 * time.Second
		if q.Cursor != "" {
			wait = 60 * time.Second
		}
	}
	if r.URL.Path == "/action" || (r.URL.Path == "/session" && q.Action == "create") {
		wait = 26 * time.Second
		if q.Action == "edit" {
			wait = editTimeout
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	var result object
	var err error
	switch r.URL.Path {
	case "/threads":
		q.phoneReads = r.Header.Get(phoneReadsHeader) == "1"
		result, err = a.list(ctx, q)
	case "/document":
		result, err = a.fileDocument(ctx, q)
	case "/thumbnail":
		result, err = a.thumbnail(ctx, q)
	case "/chat/slice":
		result, err = a.chatPage(ctx, q, true)
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			return fail(504, "Loading this turn took too long.")
		}
	case "/chat":
		result, err = a.chat(ctx, q)
	case "/read":
		if !uuid.MatchString(q.ID) || q.Revision == "" || q.TurnID == "" {
			return fail(400, "Invalid read receipt.")
		}
		last, e := a.latest(ctx, q.ID)
		if e != nil || last.Status != "completed" || last.ID != q.TurnID {
			return fail(409, "Conversation changed.")
		}
		err = a.call(ctx, "thread/readState/update", object{"threadId": q.ID, "expectedRevision": q.Revision, "operation": object{"type": "read"}}, nil)
		result = object{"ok": err == nil}
		if b, ok := a.rpc.(*broker); ok && err == nil {
			b.signalWatchers()
			b.broadcast(q.ID, "thread/readState/changed")
		}
	case "/answer":
		result, err = a.answer(ctx, q)
	case "/edit/status":
		result = a.editStatus(ctx, q)
	case "/message":
		result, err = a.message(ctx, q)
	case "/queue":
		result, err = a.queueAction(ctx, q)
	case "/session":
		result, err = a.session(ctx, q)
	case "/dictate", "/dictate/chatgpt":
		result, err = a.dictate(ctx, q, r.URL.Path == "/dictate/chatgpt")
	case "/permissions":
		result, err = a.permissions(ctx, q)
	case "/approval":
		result, err = a.approval(ctx, q)
	case "/models/apply":
		result, err = a.applySelection(ctx, q)
	case "/models":
		result, err = a.models(ctx, q)
	case "/diff":
		result, err = a.turnDiff(ctx, q)
	case "/action":
		if q.Action == "edit" {
			q.trace = &editTrace{start: time.Now()}
		}
		result, err = a.action(ctx, q)
		if q.trace != nil {
			q.trace.save(err)
		}
		if b, ok := a.rpc.(*broker); ok && err == nil {
			b.broadcast(q.ID, "phone/action")
		}
	default:
		return fail(404, "Unknown request.")
	}
	if err != nil {
		if r.URL.Path == "/action" && q.Action == "edit" && !errors.Is(err, uncertainEdit) {
			return 409, object{"error": err.Error(), "editRejected": true}
		}
		return fail(409, err.Error())
	}
	return 200, result
}
func (a api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/file" {
		a.serveFile(w, r)
		return
	}
	if r.URL.Path == "/usage" || r.URL.Path == "/notifications" || r.URL.Path == "/live" {
		a.socket(w, r)
		return
	}
	limit := int64((64<<10)*6 + 4096)
	if r.URL.Path == "/upload" {
		limit = normalUpload
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(125 * time.Second))
	}
	if r.URL.Path == "/action" || r.URL.Path == "/session" || r.URL.Path == "/queue" {
		limit = (12 << 20) + (1 << 20) // Four optional 192 KiB JPEG frames, base64 encoded.
	}
	if r.URL.Path == "/dictate" || r.URL.Path == "/dictate/chatgpt" {
		limit = 3 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	status, result := a.route(r)
	if status == 401 && result["unpaired"] == true {
		w.Header().Set("X-CoDirex-Pairing", "unpaired")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

// Bind each selected address explicitly. All listeners share the phone
// identity, approval prompt and action deduplication state.
func listenSelected(addresses string) ([]net.Listener, error) {
	var listeners []net.Listener
	for _, addr := range strings.Split(addresses, ",") {
		host, _, err := net.SplitHostPort(addr)
		ip := net.ParseIP(host)
		if err != nil || ip.To4() == nil || ip.IsUnspecified() || ip.IsMulticast() || strings.Contains(host, ":") {
			closeSelected(listeners)
			return nil, errors.New("Choose explicit IPv4 addresses.")
		}
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			closeSelected(listeners)
			return nil, err
		}
		listeners = append(listeners, ln)
	}
	return listeners, nil
}

func closeSelected(listeners []net.Listener) {
	for _, ln := range listeners {
		ln.Close()
	}
}

func serve(ctx context.Context, addr string, b rpc, editPipe string) error {
	path, err := pairingPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(path)), "DirectCodex")); !os.IsNotExist(err) {
		return errors.New("Start through CoDirexLauncher.exe to upgrade the data folder.")
	}
	i, err := updateDevices(path, nil)
	if err != nil {
		return err
	}
	config, err := i.tlsConfig()
	if err != nil {
		return err
	}
	pair := &pairing{identity: i, approve: confirm, file: path}
	listeners, err := listenSelected(addr)
	if err != nil {
		return err
	}
	defer closeSelected(listeners)
	companion := &service{rpc: b, editor: desktopEditor(editPipe), questionPipe: editPipe}
	if local, ok := b.(*broker); ok {
		companion.projectionHome = local.projectionHome
		if local.standalone {
			companion.editor = local.editHome
		}
	}
	go companion.maintainFiles(ctx)
	go companion.history.sweep(ctx)
	srv := &http.Server{Handler: api{companion, pair}, TLSConfig: config,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 75 * time.Second, IdleTimeout: 40 * time.Second,
		MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
	defer srv.Close()
	done := make(chan error, len(listeners))
	var bound []string
	for _, ln := range listeners {
		bound = append(bound, ln.Addr().String())
		go func() { done <- srv.Serve(tls.NewListener(ln, config)) }()
	}
	report("Ready at " + strings.Join(bound, ","))
	select {
	case <-ctx.Done():
		return nil
	case err := <-done:
		if err != http.ErrServerClosed {
			return err
		}
		return nil
	}
}

package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	ossignal "os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

//go:embed tavern/*
var tavernAssets embed.FS

type tavernResult struct {
	ID     string
	Result object
}

type tavernBridge struct {
	replies     chan tavernResult
	pair        *pairing
	origin, key string
	mu          sync.Mutex
	page        *websocket.Conn
	serial      chan struct{}
}

func (b *tavernBridge) attach(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != b.origin || r.URL.Path != "/page" {
		http.NotFound(w, r)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{strings.TrimPrefix(b.origin, "http://")}})
	if err != nil {
		return
	}
	c.SetReadLimit(8 << 20)
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	var auth struct{ Key string }
	if wsjson.Read(ctx, c, &auth) != nil || auth.Key != b.key {
		c.CloseNow()
		return
	}
	b.mu.Lock()
	if b.page != nil {
		b.mu.Unlock()
		c.CloseNow()
		return
	}
	b.page = c
	replies := make(chan tavernResult, 1)
	b.replies = replies
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.page == c {
			b.page = nil
		}
		b.mu.Unlock()
		close(replies)
		c.CloseNow()
	}()
	for {
		var answer tavernResult
		if wsjson.Read(r.Context(), c, &answer) != nil {
			return
		}
		select {
		case replies <- answer:
		default:
			return
		}
	}
}
func (b *tavernBridge) dispatch(r *http.Request) (int, object) {
	if r.Method != "POST" || r.Header.Get("Origin") != "" || r.URL.RawQuery != "" {
		return fail(405, "App requests only.")
	}
	if r.URL.Path == "/pair" {
		status, data := (api{pairing: b.pair}).route(r)
		if status == 200 || status == 202 {
			data["tavern"] = true
		}
		return status, data
	}
	if r.URL.Path != "/tavern" {
		return fail(404, "Unknown endpoint.")
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return fail(401, "Pair first.")
	}
	switch b.pair.access(token) {
	case 401:
		return 401, object{"unpaired": true, "error": "Pair again."}
	case 200:
	default:
		return fail(503, "Pairing unavailable.")
	}
	var q struct {
		Action   string `json:"action"`
		Card     string `json:"card"`
		Chat     string `json:"chat"`
		Text     string `json:"text"`
		ID       string `json:"id"`
		Revision int64  `json:"revision"`
		Before   int    `json:"before"`
		Session  string `json:"session"`
	}
	if !decode(r, &q) || !uuid.MatchString(q.ID) || len(q.Text) > 65536 {
		return fail(400, "Invalid Tavern request.")
	}
	switch q.Action {
	case "cards", "history", "open", "new", "tail", "older", "send":
	default:
		return fail(400, "Unknown action.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	select {
	case b.serial <- struct{}{}:
		defer func() { <-b.serial }()
	case <-ctx.Done():
		return fail(503, "Tavern busy.")
	}
	b.mu.Lock()
	c, replies := b.page, b.replies
	b.mu.Unlock()
	if c == nil {
		return fail(503, "Open the local SillyTavern tab.")
	}
	id := rand.Text()
	var answer tavernResult
	if wsjson.Write(ctx, c, object{"id": id, "until": time.Now().Add(8 * time.Second).UnixMilli(), "q": q}) == nil {
		select {
		case answer = <-replies:
		case <-ctx.Done():
		}
	}
	if answer.ID != id {
		b.mu.Lock()
		if b.page == c {
			b.page = nil
		}
		b.mu.Unlock()
		c.CloseNow()
		return fail(503, "Tab unavailable. Check the conversation before retrying.")
	}
	if answer.Result == nil {
		return fail(409, "Check the active chat, generation and desktop draft.")
	}
	return 200, answer.Result
}
func (b *tavernBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 400<<10)
	status, data := b.dispatch(r)
	if status == 401 && data["unpaired"] == true {
		w.Header().Set("X-CoDirex-Pairing", "unpaired")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func launchTavern(args []string) error {
	if len(args) == 1 && args[0] == "--devices" || len(args) == 2 && args[0] == "--unpair" && len(args[1]) == 32 {
		file, err := pairingPath()
		if err != nil {
			return err
		}
		remove := ""
		if len(args) == 2 {
			remove = args[1]
		}
		rows, err := manageDevices(filepath.Join(filepath.Dir(file), "tavern", "pair.bin"), remove)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(rows)
	}
	if len(args) != 2 && len(args) != 4 {
		return errors.New("usage: CoDirex.exe --tavern <SillyTavern directory> <IPv4:port> [data directory config.yaml]")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	if _, err = os.Stat(filepath.Join(dir, "server.js")); err != nil {
		return err
	}
	ctx, stop := ossignal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	path, err := pairingPath()
	if err != nil {
		return err
	}
	path = filepath.Join(filepath.Dir(path), "tavern", "pair.bin")
	identity, err := updateDevices(path, nil)
	if err != nil {
		return err
	}
	config, err := identity.tlsConfig()
	if err != nil {
		return err
	}
	listeners, err := listenSelected(args[1])
	if err != nil {
		return err
	}
	defer closeSelected(listeners)
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer local.Close()
	bridge := &tavernBridge{pair: &pairing{identity: identity, approve: confirm, file: path}, origin: "http://127.0.0.1:8000", key: rand.Text(), serial: make(chan struct{}, 1)}
	host := &http.Server{Handler: bridge, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second}
	defer host.Close()
	browser := &http.Server{Handler: http.HandlerFunc(bridge.attach), ReadHeaderTimeout: 5 * time.Second}
	defer browser.Close()
	tmp, err := os.MkdirTemp("", "codirex-tavern-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	files, err := tavernAssets.ReadDir("tavern")
	if err != nil {
		return err
	}
	for _, f := range files {
		data, e := tavernAssets.ReadFile("tavern/" + f.Name())
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(tmp, f.Name()), data, 0600); e != nil {
			return e
		}
	}
	params := []string{"--require", filepath.Join(tmp, "overlay.cjs"), "server.js", "--listen", "false", "--port", "8000", "--browserLaunchEnabled", "false"}
	if len(args) == 4 {
		for i, name := range []string{"--dataRoot", "--configPath"} {
			v, e := filepath.Abs(args[i+2])
			if e != nil {
				return e
			}
			params = append(params, name, v)
		}
	}
	cmd := exec.CommandContext(ctx, "node", params...)
	cmd.Dir = dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "CODIREX_PAGE=ws://"+local.Addr().String()+"/page", "CODIREX_SECRET="+bridge.key)
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer pipe.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, len(listeners)+2)
	go func() { done <- browser.Serve(local) }()
	for _, ln := range listeners {
		go func() { done <- host.Serve(tls.NewListener(ln, config)) }()
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	fmt.Println("CoDirex Tavern:", args[1], " Open", bridge.origin, "in your browser when ready. Ctrl+C to stop.")
	select {
	case err = <-ended:
		return err
	case err = <-done:
	case <-ctx.Done():
	}
	stop()
	<-ended
	return err
}

package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMultiPhone(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	path, err := pairingPath()
	if err != nil {
		t.Fatal(err)
	}
	token := func(n byte) string { return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{n}, 32)) }
	first, second, third := token(1), token(2), token(3)
	old, err := createIdentity()
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte(first))
	old.TokenHash = h[:]
	if err := saveIdentity(path, old); err != nil {
		t.Fatal(err)
	}
	i, err := updateDevices(path, nil)
	if err != nil || !bytes.Equal(i.Cert, old.Cert) {
		t.Fatal("Changed desktop identity", err)
	}
	approval := make(chan bool, 1)
	p := &pairing{identity: i, file: path, approve: func(_ context.Context, code, ip string) bool { return <-approval }}
	server := api{&service{}, p}
	auth := func(key string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/unknown", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+key)
		got, _ := server.route(req)
		if got != want {
			t.Fatalf("auth status %d want %d", got, want)
		}
	}
	phone := ""
	model := ""
	pair := func(key string, want int) {
		t.Helper()
		body := pairRequest{Token: key}
		if !p.allowed(key) {
			body.Commitment = base64.RawURLEncoding.EncodeToString(pairHash(nil, key, ""))
			status, res := p.pair(pairRequest{Commitment: body.Commitment}, "192.0.2.1")
			if status != 202 {
				if status != want {
					t.Fatalf("commit got %d want %d", status, want)
				}
				return
			}
			body.Challenge = res["challenge"].(string)
		}
		data, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/pair", bytes.NewReader(data))
		req.Header.Set("X-CoDirex-Phone", phone)
		req.Header.Set("X-CoDirex-Model", model)
		got, _ := server.route(req)
		if got != want {
			t.Fatalf("pair status %d want %d", got, want)
		}
	}
	decide := func(yes bool) {
		t.Helper()
		approval <- yes
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			p.Lock()
			done := p.pending == ""
			p.Unlock()
			if done {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("Timed out waiting for approval")
	}
	pair(first, 200)
	pair(second, 202)
	auth(first, 404)
	auth(second, 401)
	pair(third, 409)
	decide(true)
	pair(second, 200)
	auth(first, 404)
	auth(second, 404)
	rows, err := manageDevices(path, "")
	if err != nil || len(rows) != 2 || rows[0].Label != "Existing phone" || !strings.Contains(rows[1].Label, "192.0.2.1") {
		t.Fatal(rows, err)
	}
	// An upgrade registers the legacy grant only on an authenticated request.
	tag := token(8)
	if p.accessWithPhone("invalid", phoneHint(tag), "bad", "") != 401 || phoneHint("bad") != "" {
		t.Fatal("invalid enrollment")
	}
	req := httptest.NewRequest("POST", "/threads", strings.NewReader("{"))
	req.Header.Set("Authorization", "Bearer "+second)
	req.Header.Set("X-CoDirex-Phone", tag)
	model = base64.RawURLEncoding.EncodeToString([]byte("测试 14 Pro"))
	req.Header.Set("X-CoDirex-Model", model)
	server.route(req)
	if p.accessWithPhone(first, phoneHint(tag), "", "") != 200 || p.accessWithPhone(second, phoneHint(token(7)), "changed", "") != 200 ||
		p.Devices[0].Model != "" || p.Devices[1].Model != "测试 14 Pro" || p.Devices[0].PhoneTag != "" || p.Devices[1].PhoneTag != phoneHint(tag) {
		t.Fatal("changed grant or missing tag")
	}
	// Reconnect on an already tagged phone. Reject unrelated codes and later fallback labels.
	postModel := func(label, code string) {
		r := httptest.NewRequest("POST", "/threads", strings.NewReader("{"))
		r.Header.Set("Authorization", "Bearer "+second)
		r.Header.Set("X-CoDirex-Model", base64.RawURLEncoding.EncodeToString([]byte(label)))
		r.Header.Set("X-CoDirex-Model-Code", base64.RawURLEncoding.EncodeToString([]byte(code)))
		server.route(r)
	}
	postModel("other", "unrelated")
	if p.Devices[1].Model != "测试 14 Pro" {
		t.Fatal("unrelated code overwrote model")
	}
	postModel("Example Phone", "测试 14 Pro")
	postModel("测试 14 Pro", "")
	if p.Devices[1].Model != "Example Phone" || p.Devices[1].id() != rows[1].ID {
		t.Fatal("model upgrade or downgrade")
	}
	model = base64.RawURLEncoding.EncodeToString([]byte("Example Phone"))
	phone = token(9)
	pair(third, 202)
	// Remove during approval, through the same Settings entry point when staged.
	if exe := os.Getenv("DIRECT_TEST_EXE"); exe != "" {
		t.Setenv("TEST_BRIDGE_FOLDER", filepath.Dir(exe))
		cmd := exec.Command("powershell.exe", "-NoProfile", "-Command", `$ErrorActionPreference='Stop'; . ./Network.ps1; $AppFolder=$env:TEST_BRIDGE_FOLDER; $rows=@(Get-CoDirexDevices); if($rows.Count -ne 2 -or $rows[0].Label -ne 'Existing phone' -or !$rows[1].Label.StartsWith('Example Phone · ')){throw 'list'}; $after=@(Get-CoDirexDevices $rows[0].ID); if($after.Count -ne 1 -or $after[0].ID -ne $rows[1].ID){throw 'unpair'}`)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	} else if _, err := manageDevices(path, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	auth(first, 401)
	auth(second, 404)
	decide(true)
	auth(first, 401)
	auth(second, 404)
	auth(third, 404)
	again, err := loadIdentity(path)
	if err != nil || !bytes.Equal(again.Cert, old.Cert) || len(again.Devices) != 2 {
		t.Fatal("restart", err)
	}
	if _, err := manageDevices(path, rows[0].ID); err == nil {
		t.Fatal("stale removal accepted")
	}
	rows, err = manageDevices(path, "")
	if err != nil || len(rows) != 2 || rows[0].Label == rows[1].Label {
		t.Fatal("two grants", err)
	}
	for _, row := range rows {
		if !strings.HasPrefix(row.Label, "Example Phone · "+row.ID[28:]+"\n192.0.2.1 · ") {
			t.Fatal(row.Label)
		}
	}
	if phoneModel("!") != "" || phoneModel(base64.RawURLEncoding.EncodeToString([]byte("A\u202eB"))) != "" {
		t.Fatal("invalid display label")
	}
	model = ""
	// A reinstall has no old key. Require approval before rotating exactly one token.
	phone = tag
	fourth := token(4)
	pair(fourth, 202)
	auth(second, 404)
	auth(fourth, 401)
	decide(true)
	auth(second, 401)
	auth(fourth, 404)
	auth(third, 404)
	again, err = loadIdentity(path)
	if err != nil || len(again.Devices) != 2 || again.Devices[0].Model != "Example Phone" || again.Devices[0].PhoneTag != phoneHint(tag) {
		t.Fatal("rotation", err)
	}
	pair(token(5), 202)
	decide(false)
	auth(fourth, 404)
	auth(token(5), 401)
	p.Lock()
	p.next = time.Time{}
	p.Unlock()
	for _, d := range again.Devices {
		if _, err := manageDevices(path, d.id()); err != nil {
			t.Fatal(err)
		}
	}
	auth(second, 401)
	auth(third, 401)
	pair(first, 202)
	decide(false)
	pair(first, 403)
	if current, err := loadIdentity(path); err != nil || len(current.Devices) != 0 || !bytes.Equal(current.Cert, old.Cert) {
		t.Fatal("empty list", err)
	}
}

func TestPINLifecycle(t *testing.T) {
	const ip = "192.0.2.3"
	path := filepath.Join(t.TempDir(), "pair.bin")
	id, err := updateDevices(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	start := pairRequest{Commitment: base64.RawURLEncoding.EncodeToString(pairHash(nil, token, ""))}
	const old = "previous login"
	digest := sha256.Sum256([]byte(old))
	id.Devices = []device{{Digest: digest[:], Address: "192.0.2.4"}}
	if err := saveIdentity(path, id); err != nil {
		t.Fatal(err)
	}
	previous := ""
	for _, expire := range []bool{false, true} {
		stopped := make(chan struct{})
		p := &pairing{file: path, identity: id, approve: func(ctx context.Context, code, address string) bool {
			defer close(stopped)
			if address != ip || len(code) != 6 {
				t.Error("bad prompt")
			}
			<-ctx.Done()
			return true // a late reply cannot authorize a cancelled or expired attempt
		}}
		send := func(req pairRequest, addr string, want int) object {
			t.Helper()
			status, out := p.pair(req, addr)
			if status != want {
				t.Fatalf("got %d, expected %d", status, want)
			}
			return out
		}
		send(pairRequest{Token: token}, ip, 400)
		challenge := send(start, ip, 202)["challenge"].(string)
		if challenge == previous || send(start, ip, 202)["challenge"] != challenge {
			t.Fatal("bad challenge lifetime")
		}
		req := pairRequest{Token: token, Commitment: start.Commitment, Challenge: previous}
		send(req, ip, 408)
		req.Challenge = challenge
		mac := hmac.New(sha256.New, digest[:])
		mac.Write([]byte("CoDirex replace v1:"))
		mac.Write(id.Cert)
		mac.Write([]byte(token + challenge))
		req.ReplacementProof = base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		replay := req
		replay.Challenge = previous
		if !req.replaces(id.Cert, digest[:]) || replay.replaces(id.Cert, digest[:]) || req.replaces(id.Cert, make([]byte, 32)) {
			t.Fatal("proof must match the previous login and fresh challenge")
		}
		previous = challenge
		send(req, "192.0.2.4", 409)
		bad := req
		bad.Token = base64.RawURLEncoding.EncodeToString(make([]byte, 32))
		send(bad, ip, 400)
		send(req, ip, 202)
		send(req, ip, 202)
		if expire {
			p.Lock()
			p.until = time.Now().Add(-time.Second)
			p.Unlock()
		} else {
			cancel := req
			cancel.Cancel = true
			send(cancel, ip, 200)
		}
		send(req, ip, 403)
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("prompt not cancelled")
		}
		if p.allowed(token) || !p.allowed(old) {
			t.Fatal("cancelled or expired replacement changed access")
		}
	}
}

func TestRevokedReconnect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pair.bin")
	id, err := updateDevices(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := api{&service{}, &pairing{identity: id, file: path}}
	for _, endpoint := range []string{"/threads", "/live", "/notifications"} {
		method := "GET"
		if endpoint == "/threads" {
			method = "POST"
		}
		for _, tc := range []struct {
			file, token string
			status      int
			state       string
		}{
			{path, "revoked", 401, "unpaired"},
			{path, "", 401, ""},
			{path + ".unavailable", "revoked", 503, ""},
		} {
			a.file = tc.file
			req := httptest.NewRequest(method, endpoint, strings.NewReader("{}"))
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, req)
			if w.Code != tc.status || w.Header().Get("X-CoDirex-Pairing") != tc.state {
				t.Fatal(endpoint, w.Code, w.Header())
			}
		}
	}
}

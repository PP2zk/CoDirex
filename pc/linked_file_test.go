package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	fileThread           = "01a27dcb-abf3-7cf3-9517-000000000000"
	mismatchedFileThread = "01a27dcb-abf3-7cf3-9517-111111111111"
	hiddenFileThread     = "01a27dcb-abf3-7cf3-9517-222222222222"
)

type fileFixture struct {
	rpc
	text, project string
}

func (f fileFixture) call(_ context.Context, method string, p object, out any) error {
	var data object
	switch method {
	case "thread/list":
		ids, _ := p["includedThreadIds"].([]string)
		if len(ids) != 1 || p["limit"] != 1 || p["archived"] != false || p["useStateDbOnly"] != true {
			return fmt.Errorf("unexpected local thread lookup: %v", p)
		}
		// This reply belongs to a previous sign-in. An account-only query misses it.
		data = object{"data": []thread{}}
		if ids[0] == fileThread && p["currentAccountOnly"] == nil {
			data["data"] = []thread{{ID: fileThread, ProjectID: "example"}}
		} else if ids[0] == mismatchedFileThread {
			data["data"] = []thread{{ID: fileThread}}
		}
	case "thread/items/read":
		data = object{"data": []entry{{TurnID: "turn", Item: item{ID: "reply", Type: "agentMessage", Text: f.text}}}}
	case "project/read":
		data = object{"project": object{"id": "example", "roots": []object{{"path": f.project}}}}
	default:
		return fmt.Errorf("unexpected call: %s", method)
	}
	raw, _ := json.Marshal(data)
	return json.Unmarshal(raw, out)
}

func TestLinkedFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	html := write("site/docs/report 文件.html", "<link rel='stylesheet' href='../assets/main.css'>")
	sheet := write("site/assets/main.css", "body{color:red}")
	private := write("site/docs/private.txt", "secret")
	outside := write("other/user.png", "outside")
	media := write("site/docs/recording.mp4", "0123456789")
	ref := "file:///" + strings.ReplaceAll(filepath.ToSlash(html), " ", "%20") + "#section"
	relative := "docs/report 文件.html"
	text := strings.Repeat("x", 50000) + " [output](" + ref + ") [project](<" + relative + ">)\nSee " + media + "."
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: fileFixture{text: text, project: filepath.Join(dir, "site")}}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	send := func(method, path, resource string, status int, headers ...string) *httptest.ResponseRecorder {
		t.Helper()
		q := url.Values{"thread": {fileThread}, "turn": {"turn"}, "item": {"reply"}, "path": {path}, "resource": {resource}}
		r := httptest.NewRequest(method, "/file?"+q.Encode(), nil)
		r.Header.Set("Authorization", "Bearer phone")
		for i := 0; i < len(headers); i += 2 {
			if q.Has(headers[i]) {
				q.Set(headers[i], headers[i+1])
				r.URL.RawQuery = q.Encode()
			} else {
				r.Header.Set(headers[i], headers[i+1])
			}
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s (%s) got %d want %d: %s", method, path, resource, w.Code, status, w.Body.String())
		}
		return w
	}
	send("GET", ref, "", 401, "Authorization", "Bearer unknown")
	send("GET", ref, "", 405, "Origin", "https://example.com")
	send("GET", ref, "", 403, "thread", mismatchedFileThread)
	send("GET", ref, "", 403, "thread", hiddenFileThread)
	send("GET", ref, "", 409, "item", "not-the-reply")
	send("GET", private, "", 403)
	send("GET", ref, private, 403)
	send("GET", ref, outside, 403)
	send("GET", media, sheet, 403)
	send("GET", ref, filepath.Join(dir, "site", "missing.png"), 404)
	if got := send("GET", ref, filepath.ToSlash(sheet), 200); got.Header().Get("Content-Type") != "text/css" || got.Body.String() != "body{color:red}" {
		t.Fatal(got)
	}
	for _, link := range []string{ref, relative} {
		got := send("HEAD", link, "", 200)
		path, _ := url.PathUnescape(got.Header().Get("X-CoDirex-Path"))
		if path != filepath.ToSlash(html) || got.Header().Get("Content-Type") != "text/html" || got.Body.Len() != 0 {
			t.Fatal(got)
		}
	}
	h := send("HEAD", media, "", 200).Header()
	if h.Get("Content-Type") != "video/mp4" || h.Get("Content-Length") != "10" || h.Get("Accept-Ranges") != "bytes" || h.Get("ETag") == "" {
		t.Fatal(h)
	}
	got := send("GET", media, "", 206, "Range", "bytes=3-", "If-Match", h.Get("ETag"))
	if got.Body.String() != "3456789" || got.Header().Get("Content-Range") != "bytes 3-9/10" {
		t.Fatal(got)
	}
	send("GET", media, "", 412, "If-Match", "\"stale\"")
	send("GET", media, "", 416, "Range", "bytes=100-")
}

func TestLinkedRefs(t *testing.T) {
	for _, ref := range []string{"C:\\My Docs\\report.md:12:3", "/C:/My Docs/report.md#L123", "file:///C:/My%20Docs/report.md"} {
		if got := fileRef(ref); got != "C:\\My Docs\\report.md" {
			t.Errorf("bad path %q", got)
		}
	}
	for _, path := range []string{"\\\\host\\f.png", "\\\\?\\C:\\file", "C:\\NUL.txt", "C:\\a.txt:stream", "C:\\..\\outside", "C:foo"} {
		if f, _, err := openLocal(path); err == nil {
			f.Close()
			t.Errorf("unexpected access to %q", path)
		}
	}
	if replyMentions("C:/a.png.bak", "C:/a.png", true) || replyMentions("index.md", "index.md", false) || !replyMentions("“C:\\_a.png”", "C:\\_a.png", true) {
		t.Fatal("invalid path match")
	}
}

// Run only on a disposable emulator with the debug and androidTest APKs installed.
func TestAndroidFileReader(t *testing.T) {
	serial := os.Getenv("DIRECT_FILE_EMULATOR")
	if !strings.HasPrefix(serial, "emulator-") {
		t.Skip("set DIRECT_FILE_EMULATOR")
	}
	dir := t.TempDir()
	for ext, args := range map[string][]string{
		"wav": {"-f", "lavfi", "-i", "sine=frequency=440:duration=2"},
		"mp4": {"-f", "lavfi", "-i", "testsrc=size=640x360:rate=24:duration=12", "-f", "lavfi", "-i", "sine=frequency=440:duration=12", "-af", "volume=0.2,tremolo=f=1:d=0.9", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart"},
	} {
		if out, err := exec.Command("ffmpeg", append(append([]string{"-loglevel", "error"}, args...), filepath.Join(dir, "clip."+ext))...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "page.html"), []byte(`<meta name="viewport" content="width=device-width"><video controls playsinline width="100%" src="clip.mp4"></video><audio controls src="clip.wav"></audio>`), 0600); err != nil {
		t.Fatal(err)
	}
	large, err := os.Create(filepath.Join(dir, "large.dat"))
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int64{0, 128*1024 - 1, 12 * 1024 * 1024} {
		if _, err = large.WriteAt([]byte{17, 42}, offset); err != nil {
			t.Fatal(err)
		}
	}
	if err = large.Close(); err != nil {
		t.Fatal(err)
	}
	file := "report 文件.html"
	if err := os.WriteFile(filepath.Join(dir, file), []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: fileFixture{text: "[Report](<" + file + ">) [Video](clip.mp4) [Audio](clip.wav) [HTML](page.html) [Large](large.dat)", project: dir}}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	var native, far atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Query().Get("path") == "large.dat" && r.Header.Get("Range") == "bytes=12582912-" {
			far.Add(1)
		}
		if r.Method == "GET" && (strings.HasSuffix(r.URL.Query().Get("resource"), ".mp4") || r.URL.Query().Get("path") == "clip.mp4") {
			if r.URL.Query().Get("path") == "clip.mp4" {
				native.Add(1)
			}
			t.Log("media", r.URL.Query().Get("path"), r.Header.Get("Range"))
			time.Sleep(100 * time.Millisecond)
		}
		a.ServeHTTP(w, r)
	}))
	defer func() {
		if far.Load() != 1 {
			t.Error("Expected on-demand range at 12 MiB")
		}
		t.Log("Native video GETs", native.Load())
		if native.Load() != 1 {
			t.Errorf("Expected a single stream for a small interleaved video")
		}
	}()
	defer server.Close()
	port := "tcp:" + strings.Split(server.Listener.Addr().String(), ":")[1]
	adb := func(args ...string) string {
		t.Helper()
		b, err := exec.Command("adb", append([]string{"-s", serial}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(err, string(b))
		}
		return string(b)
	}
	adb("reverse", port, port)
	defer adb("reverse", "--remove", port)
	log := adb("shell", "am", "instrument", "-w", "-e", "disposable", "yes", "-e", "preview", "yes", "-e", "fixture", server.Listener.Addr().String(), "io.github.pp2zk.codirex.test/dev.direct.codex.StateCheck")
	if !strings.Contains(log, "INSTRUMENTATION_CODE: -1") {
		t.Fatal(log)
	}
}

// Opt-in, read-only comparison through the paired handler and a local CLI.
// The fixture selects an existing absolute link. Never send a turn.
type measuredReads struct {
	*broker
	native int
}

func (m *measuredReads) call(ctx context.Context, method string, params object, out any) error {
	if method == "thread/items/read" {
		m.native++
	}
	return m.broker.call(ctx, method, params, out)
}

func TestIndexedFileReplay(t *testing.T) {
	raw := os.Getenv("CODIREX_FILE_REPLAY")
	if raw == "" {
		t.Skip("no recorded link selected")
	}
	var f struct{ CLI, Home, Thread, Turn, Item, Ref string }
	if json.Unmarshal([]byte(raw), &f) != nil || !localDrive(fileRef(f.Ref)) {
		t.Fatal("invalid fixture")
	}
	want, err := os.ReadFile(fileRef(f.Ref))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.CLI, "app-server")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	b := newBroker(in)
	go lines(out, func(line []byte) error { b.consume(line); return nil })
	if err = b.call(ctx, "initialize", object{"clientInfo": object{"name": "direct_test", "version": "0.1"}, "capabilities": object{"experimentalApi": true}}, nil); err != nil {
		t.Fatal(err)
	}
	m := &measuredReads{broker: b}
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: m}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	q := url.Values{"thread": {f.Thread}, "turn": {f.Turn}, "item": {f.Item}, "path": {f.Ref}}
	var tag string
	for _, home := range []string{"", f.Home} {
		a.projectionHome = home
		for _, method := range []string{"HEAD", "GET"} {
			req := httptest.NewRequest(method, "/file?"+q.Encode(), nil).WithContext(ctx)
			req.Header.Set("Authorization", "Bearer phone")
			if method == "GET" {
				req.Header.Set("If-Match", tag)
			}
			w := httptest.NewRecorder()
			m.native = 0
			start := time.Now()
			a.ServeHTTP(w, req)
			t.Logf("indexed=%t %s status=%d elapsed=%s native=%d bytes=%d", home != "", method, w.Code, time.Since(start), m.native, w.Body.Len())
			if w.Code != 200 || (home == "" && m.native != 1) || (home != "" && m.native != 0) || w.Header().Get("Content-Length") != fmt.Sprint(len(want)) || w.Header().Get("ETag") == "" || (tag != "" && tag != w.Header().Get("ETag")) {
				t.Fatal("unexpected response or route")
			}
			tag = w.Header().Get("ETag")
			if method == "GET" && w.Body.String() != string(want) || method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal("body mismatch")
			}
		}
	}
}

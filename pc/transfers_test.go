package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTransferOwnership(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var store transferStore
	data := bytes.Repeat([]byte{45}, chunkSize+9)
	send := func(start, end int) int {
		r := httptest.NewRequest("POST", "/upload", bytes.NewReader(data[start:end]))
		r.Header.Set("X-Upload-ID", queueThread)
		r.Header.Set("X-Upload-Size", fmt.Sprint(len(data)))
		r.Header.Set("X-Upload-Offset", fmt.Sprint(start))
		r.Header.Set("X-Upload-Mode", "chunks")
		status, _ := store.receive(r, "owner")
		return status
	}
	q := request{Files: []upload{{UploadID: queueThread, Checksum: fmt.Sprintf("%x", sha256.Sum256(data))}}}
	if send(chunkSize, len(data)) == 200 || send(0, chunkSize) != 200 || store.claim("owner", &q) == nil || send(0, chunkSize) == 200 || send(chunkSize, len(data)) != 200 || store.claim("other", &q) == nil {
		t.Fatal("chunk ordering or ownership")
	}
	valid := q.Files[0].Checksum
	q.Files[0].Checksum = "bad"
	if store.claim("owner", &q) == nil {
		t.Fatal("checksum")
	}
	q.Files[0].Checksum = valid
	if store.claim("owner", &q) != nil || store.claim("owner", &q) == nil {
		t.Fatal("one-time consumption")
	}
}

func TestPhoneUpload(t *testing.T) {
	adb := os.Getenv("CODIREX_UPLOAD_ADB")
	if adb == "" {
		t.Skip("requires disposable Android emulator")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	token := sha256.Sum256([]byte("upload-test"))
	f := &queueFixture{}
	for _, mb := range []int{10, 33} {
		f.entries = append(f.entries, queuedInput{ID: fmt.Sprint("item", mb), ClientUserMessageID: queueThread, Input: json.RawMessage("[{\"type\":\"text\",\"text\":\"sample\"}]")})
	}
	a := api{&service{rpc: f}, &pairing{identity: identity{Devices: []device{{Digest: token[:]}}}}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fixture" {
			rows, err := a.queuedMessages(r.Context(), queueThread)
			if err != nil {
				http.Error(w, "fixture", 500)
				return
			}
			json.NewEncoder(w).Encode(object{"queue": rows})
			return
		}
		a.ServeHTTP(w, r)
	}))
	defer server.Close()
	arg := strings.TrimPrefix(server.URL, "https://127.0.0.1:") + ":" + base64.RawURLEncoding.EncodeToString(server.Certificate().Raw) + ":" + f.entries[0].revision() + ":" + f.entries[1].revision()
	out, err := exec.Command(adb, "-s", os.Getenv("CODIREX_UPLOAD_SERIAL"), "shell", "am", "instrument", "-w", "-e", "disposable", "yes", "-e", "uploads", arg, "io.github.pp2zk.codirex.test/dev.direct.codex.StateCheck").CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("transfers passed")) {
		t.Fatal(string(out), err)
	}
	for i, mb := range []int{10, 33} {
		var parts []inputPart
		if json.Unmarshal(f.entries[i].Input, &parts) != nil || len(parts) != 2-i {
			t.Fatal("missing files")
		}
		files, _ := messageFiles(parts)
		if len(files) != 4-i || files[2-i].photo || (i == 0 && !files[1].photo) {
			t.Fatal("order")
		}
		original, err := os.ReadFile(files[2-i].path)
		if err != nil || filepath.Ext(files[2-i].path) != ".heic" || fmt.Sprintf("%x", sha256.Sum256(original)) != "6e7ccce425ee7f6f839bccf490b606b4af92b51229af1f3e7fa9824e7e29527e" {
			t.Fatal("HEIC bytes or extension changed", err)
		}
		serviceUnderTest := &service{rpc: f}
		messages, err := serviceUnderTest.queuedMessages(t.Context(), queueThread)
		if err != nil || len(messages) != 2 || fmt.Sprint(messages[i]["photos"]) != []string{"[1 2]", "[1]"}[i] || messages[i]["videos"] != nil {
			t.Fatal("photo mapping", err)
		}
		if _, err = serviceUnderTest.thumbnail(t.Context(), request{ID: queueThread, ItemID: f.entries[i].ID, Queued: true, ImageIndex: 1 - i}); err != nil {
			t.Fatal("HEIC preview", err)
		}
		doc, err := serviceUnderTest.fileDocument(t.Context(), request{Queued: true, ID: queueThread, ItemID: f.entries[i].ID, Revision: f.entries[i].revision(), ImageIndex: 3 - i})
		if err != nil || (i == 0 && len(doc["jpeg"].([]byte)) == 0) || (i == 1 && doc["text"] != "# Markdown") {
			t.Fatal("document", err)
		}
		if mb == 10 {
			png, err := os.ReadFile(files[1].path)
			if err != nil || len(png) <= 8<<20 || !bytes.HasPrefix(png, []byte{137, 80, 78, 71}) {
				t.Fatal("large original PNG lost", err)
			}
			s := &service{rpc: f}
			if _, err = s.thumbnail(t.Context(), request{ID: queueThread, ItemID: f.entries[i].ID, Queued: true}); err != nil {
				t.Fatal("large image preview", err)
			}
		}
		data, err := os.ReadFile(files[0].path)
		if err != nil || len(data) != mb<<20 || filepath.Ext(files[0].path) != ".bin" {
			t.Fatal("size", err)
		}
		for j, b := range data {
			if b != byte(j/65536) {
				t.Fatal("corrupt transfer", j)
			}
		}
	}
}

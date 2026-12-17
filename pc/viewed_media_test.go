package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestViewedMedia(t *testing.T) {
	var img bytes.Buffer
	if err := jpeg.Encode(&img, image.NewRGBA(image.Rect(0, 0, 30, 25)), nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sample.jpg")
	if err := os.WriteFile(path, img.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString(img.Bytes())
	for _, v := range []item{
		{Type: "imageView", Path: path},
		{Type: "functionCallOutput", Output: json.RawMessage(`[{"type":"input_image","image_url":"data:image/jpeg;base64,` + b64 + `"}]`)},
		{Type: "dynamicToolCall", ContentItems: json.RawMessage(`[{"type":"inputImage","imageUrl":"data:image/jpeg;base64,` + b64 + `"}]`)},
		{Type: "mcpToolCall", Result: json.RawMessage(`{"content":[{"type":"image","mimeType":"image/jpeg","data":"` + b64 + `"}]}`)},
	} {
		v.ID = "photo"
		m := v.message()
		if m["role"] != "media" || len(m["attachments"].([]string)) != 1 {
			t.Fatal(m)
		}
		s := service{rpc: savedVideo{data: entry{Item: v, TurnID: "turn"}}}
		q := request{ID: fixtureThread, TurnID: "turn", ItemID: v.ID}
		for _, large := range []bool{false, true} {
			q.Large = large
			if data, err := s.thumbnail(context.Background(), q); err != nil || data["jpeg"] == nil {
				t.Fatal(v.Type, err)
			}
		}
		q.TurnID = "another"
		if _, err := s.thumbnail(context.Background(), q); err == nil {
			t.Fatal("wrong turn")
		}
	}
	if len((item{Type: "agentMessage", Text: path}).viewedMedia()) != 0 {
		t.Fatal("prose is not a media source")
	}
	if v := (item{Type: "imageView", Path: "clip.mp4"}).viewedMedia(); len(v) != 1 || !v[0].video {
		t.Fatal(v)
	}
}

func TestViewedPrivateVideo(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	q := request{ID: fixtureThread, RequestID: "22222222-2222-4222-8222-222222222222", TurnID: "turn", ItemID: "saved", Video: true,
		Files: []upload{{Name: "clip.mp4", Data: []byte("video"), Frame: frame.Bytes()}}}
	if _, err := attachmentInput(q, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(framePath(q.ID, q.RequestID, 0)), "1-clip.mp4")
	s := service{rpc: savedVideo{data: entry{TurnID: q.TurnID, Item: item{Type: "imageView", ID: q.ItemID, Path: path}}}}
	if _, err := s.thumbnail(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	q.ID = "33333333-3333-4333-8333-333333333333"
	if _, err := s.thumbnail(context.Background(), q); err == nil {
		t.Fatal("other thread accepted")
	}
}

func TestDictationPayload(t *testing.T) {
	q := request{ID: fixtureThread, Text: "en-US", Files: []upload{{Name: "voice.pcm", Data: make([]byte, pcmMinute)}}}
	q.Files[0].Data[0] = 42
	wav, err := dictateWAV(q)
	if err != nil || !bytes.Equal(wav[44:], q.Files[0].Data) || string(wav[36:40]) != "data" {
		t.Fatal(err)
	}
	q.Files[0].Data = append(q.Files[0].Data, 0, 0)
	if _, err = dictateWAV(q); err == nil {
		t.Fatal("overlong")
	}
}

func TestLocalWindowsDictation(t *testing.T) {
	if os.Getenv("CODIREX_TEST_SPEECH") == "" {
		t.Skip("opt-in Windows local voice test")
	}
	t.Setenv("CODIREX_WHISPER_EXE", "")
	if os.Getenv("CODIREX_TEST_SPEECH") != "configured" {
		t.Setenv("CODIREX_WHISPER_MODEL", "")
		t.Setenv("CODIREX_WHISPER_PYTHON", "")
	}
	pcm, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Speech
$s=[System.Speech.Synthesis.SpeechSynthesizer]::new()
$s.SelectVoice("Microsoft David Desktop")
$m=[IO.MemoryStream]::new()
$fmt=[System.Speech.AudioFormat.SpeechAudioFormatInfo]::new(16000,16,1)
$s.SetOutputToAudioStream($m,$fmt)
$s.Speak("Hello. This is a test of the speech recognition system.")
$s.Dispose()
[Console]::OpenStandardOutput().Write($m.ToArray(),0,$m.Length)
`).Output()
	if err != nil {
		t.Fatal(err)
	}
	q := request{ID: fixtureThread, Text: "en-US", Files: []upload{{Name: "voice.pcm", Data: pcm}}}
	digest := sha256.Sum256([]byte("test"))
	a := api{&service{}, &pairing{identity: identity{Devices: []device{{Digest: digest[:]}}}}}
	payload, _ := json.Marshal(q)
	req := httptest.NewRequest("POST", "/dictate", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer test")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	t.Logf("%d bytes -> %d %s", len(pcm), w.Code, w.Body.String())
	if w.Code != 200 || !strings.Contains(strings.ToLower(w.Body.String()), "speech") {
		t.Fatal("unexpected transcript")
	}
}

package main

import (
	"bytes"
	"context"
	"fmt"
	"github.com/klauspost/compress/zstd"
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryCommandScope(t *testing.T) {
	for _, c := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"-c", "features.code_mode_host=true", "app-server", "--analytics-default-enabled", "-c", "features.prefer_mxc=false"}, true},
		{[]string{"app-server"}, true}, {[]string{"exec", "app-server"}, false}, {[]string{"app-server", "--listen=stdio://"}, false}, {nil, false},
	} {
		if stdioServer(c.args) != c.ok {
			t.Fatal(c.args)
		}
	}
}

func TestWorkerInventory(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"sessions", "archived_sessions"} {
		if err := os.Mkdir(filepath.Join(root, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	id := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	parent, first, leaf := "", "", ""
	for i := 0; i < 8; i++ {
		key := fmt.Sprintf("aaaa1111-aaaa-aaaa-aaaa-%012d", i)
		name := "rollout-x-" + key + ".jsonl"
		data := []byte(fmt.Sprintf(`{"type":"session_meta","payload":{"id":"%s","history_base":{"thread_id":"%s"}}}`+"\n", id, parent))
		leaf = filepath.Join(root, "sessions", name)
		if i == 0 {
			enc, err := zstd.NewWriter(nil)
			if err != nil {
				t.Fatal(err)
			}
			data = enc.EncodeAll(data, nil)
			enc.Close()
			leaf = filepath.Join(root, "archived_sessions", name+".zst")
			first = leaf
		}
		if err := os.WriteFile(leaf, data, 0600); err != nil {
			t.Fatal(err)
		}
		parent = key
	}
	extra := filepath.Join(root, "sessions", "other.jsonl")
	if err := os.WriteFile(extra, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := makeInventory(root, leaf, id); string(got) != "sessions\\other.jsonl\n" {
		t.Fatalf("incorrect exclusions %q", got)
	}
	if makeInventory(root, leaf, parent) != nil {
		t.Fatal("foreign leaf")
	}
	dup := filepath.Join(root, "sessions", filepath.Base(first))
	if err := os.WriteFile(dup, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if makeInventory(root, leaf, id) != nil {
		t.Fatal("ambiguous ancestor")
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	if makeInventory(root, leaf, id) != nil {
		t.Fatal("invalid compressed ancestor")
	}
}

func TestHandoffNativeFallback(t *testing.T) {
	var out bytes.Buffer
	b := newBroker(&out)
	b.light = &lightRuntime{ctx: context.Background(), ready: make(chan struct{})}
	id := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	line := []byte(`{"id":7,"method":"thread/revert","params":{"threadId":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","beforeTurnId":"target"}}` + "\n")
	b.light.editing.Store(id, true)
	b.handoff(line, []byte("7"), id)
	if _, busy := b.light.editing.Load(id); busy || !bytes.Equal(line, out.Bytes()) {
		t.Fatal("unavailable helper must release and forward exactly once")
	}
}

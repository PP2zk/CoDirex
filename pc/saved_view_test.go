package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type savedViewRPC struct {
	savedVideo
	session string
}

func (v savedViewRPC) call(ctx context.Context, method string, params object, out any) error {
	if method == "thread/read" {
		raw, _ := json.Marshal(object{"thread": thread{ID: params["threadId"].(string), Path: v.session}})
		return json.Unmarshal(raw, out)
	}
	return v.savedVideo.call(ctx, method, params, out)
}

func TestSavedViewOrder(t *testing.T) {
	const input = `{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","call_id":"a"}}
{"type":"event_msg","payload":{"type":"item_completed","thread_id":"chat","turn_id":"turn","item":{"type":"ImageView","id":"first","path":"file:///C:/1.png"}}}
{"type":"event_msg","payload":{"type":"item_completed","thread_id":"chat","turn_id":"turn","item":{"type":"ImageView","id":"second","path":"file:///C:/2%20x.png"}}}
{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"a","output":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"},{"type":"input_image","image_url":"data:image/png;base64,BBBB"}]}}`
	q := request{ID: "chat", TurnID: "turn", ItemID: "second"}
	for _, row := range []struct{ raw, want string }{
		{input, "BBBB"},
		{strings.Replace(input, "turn\"", "other\"", 1), ""},
		{strings.Replace(input, "2%20x", "wrong", 1), ""},
		{strings.Replace(input, "call_id\":\"a", "call_id\":\"b", 1), ""},
		{strings.Replace(input, "input_image", "input_text", 1), ""},
	} {
		if got := matchSavedView(context.Background(), strings.NewReader(row.raw), q, `C:\2 x.png`); got.data != row.want {
			t.Fatalf("got %q want %q", got.data, row.want)
		}
	}
}

// Optional read-only replay of captured imageView metadata, no live desktop changes.
func TestSavedViewReplay(t *testing.T) {
	var fixture struct {
		Home, Session, ID, Turn string
		Initialize              json.RawMessage
		Items                   []item
	}
	if os.Getenv("CODIREX_VIEW_FIXTURE") == "" {
		t.Skip("no replay fixture")
	}
	if err := json.Unmarshal([]byte(os.Getenv("CODIREX_VIEW_FIXTURE")), &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Initialize) > 0 {
		got := localProjectionHome(fixture.Initialize)
		if got == "" || got != fixture.Home {
			t.Fatalf("unexpected home from initialize: %q", got)
		}
		fixture.Home = got
	}
	if len(fixture.Items) == 0 {
		t.Fatal("no image records")
	}
	for _, v := range fixture.Items {
		s := service{projectionHome: fixture.Home, rpc: savedViewRPC{savedVideo{data: entry{TurnID: fixture.Turn, Item: v}}, fixture.Session}}
		if _, err := os.Stat(v.Path); !os.IsNotExist(err) {
			t.Fatal("expected missing original")
		}
		for _, large := range []bool{false, true} {
			data, err := s.thumbnail(context.Background(), request{ID: fixture.ID, ItemID: v.ID, TurnID: fixture.Turn, Large: large})
			if err != nil {
				t.Fatal(err)
			}
			jpg := data["jpeg"].([]byte)
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
			if err != nil {
				t.Fatal(err)
			}
			t.Log(filepath.Base(v.Path), large, cfg.Width, cfg.Height)
		}
	}
}

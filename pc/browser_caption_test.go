package main

import (
	"context"
	"encoding/json"
	"testing"
)

const sampleMarker = `::browser-complete{title="Checked Chrome connection availability"}`

type browserFixture struct {
	titleFixture
	stream string
	done   bool
}

func (f *browserFixture) live(string, string) object {
	if f.stream == "" {
		return nil
	}
	return partial{"current", "note", f.stream}.message()
}
func (f *browserFixture) call(ctx context.Context, method string, p object, out any) error {
	if method == "thread/turns/list" && f.done {
		return json.Unmarshal([]byte(`{"data":[{"id":"current","status":"completed"}]}`), out)
	}
	if method != "thread/items/list" {
		return f.titleFixture.call(ctx, method, p, out)
	}
	return json.Unmarshal([]byte(`{"data":[
 {"turnId":"current","item":{"type":"commandExecution","id":"after","command":"next"}},
 {"turnId":"current","item":{"type":"agentMessage","phase":"commentary","id":"note","text":"::browser-complete{title=\"Checked Chrome connection availability\"}"}},
 {"turnId":"current","item":{"type":"dynamicToolCall","namespace":"mcp__cua_repl","tool":"js","id":"browser","status":"completed"}},
 {"turnId":"current","item":{"type":"dynamicToolCall","namespace":"functions","tool":"exec","id":"other","status":"completed"}}
 ]}`), out)
}
func TestBrowserPage(t *testing.T) {
	f := &browserFixture{}
	s := service{rpc: f}
	s.activities.update(activityKey{queueThread, "current"}, map[string]activityLabel{"browser": {"local:b", "Checking", "Checked", true}})
	for _, stream := range []string{"::b", sampleMarker, "", ""} {
		f.stream = stream
		page, err := s.chatPage(t.Context(), request{ID: queueThread}, true)
		if err != nil {
			t.Fatal(err)
		}
		rows := page["messages"].([]object)
		if len(rows) != 3 || rows[0]["activityGroup"] != nil || rows[2]["activityGroup"] != nil {
			t.Fatal(rows)
		}
		if stream == "" {
			if rows[1]["activityPast"] != "Checked Chrome connection availability" || rows[1]["activitySummary"] != nil || rows[1]["browserComplete"] != true {
				t.Fatal(rows)
			}
			f.done = true
		}
	}
}

func TestBrowserMarkerBoundaries(t *testing.T) {
	for i := 1; i <= len(sampleMarker); i++ {
		if !pendingBrowserMarker(sampleMarker[:i]) {
			t.Fatal(i)
		}
	}
	for _, text := range []string{"normal", "example " + sampleMarker, "~~~\n" + sampleMarker + "\n~~~", sampleMarker + " more", `::browser-complete{title="  "}`, `::unknown{title="x"}`} {
		if browserHeadline(text) != "" {
			t.Fatal(text)
		}
	}
	for _, phase := range []string{"", "final_answer"} {
		if (item{Type: "agentMessage", Phase: phase, Text: sampleMarker}).message()["text"] != sampleMarker {
			t.Fatal(phase)
		}
	}
	if browserHeadline(`::browser-complete{title="  Checked \"tab\"  "}`) != `Checked "tab"` {
		t.Fatal("escaped title")
	}
	tool := item{Type: "mcpToolCall", Server: "cua_repl", Tool: "js", ID: "a"}.message()
	tool["sourceTurn"] = "before"
	note := item{Type: "agentMessage", Phase: "commentary", ID: "n", Text: sampleMarker}.message()
	note["sourceTurn"] = "now"
	if rows := browserCaptions([]object{tool, note}); len(rows) != 2 || rows[1]["text"] != "Checked Chrome connection availability" {
		t.Fatal(rows)
	}
	tool["sourceTurn"] = "now"
	if rows := browserCaptions([]object{tool, tool, note}); len(rows) != 2 || rows[0]["activityGroup"] != "browser:n" || rows[1]["activityGroup"] != "browser:n" || tool["activityGroup"] != nil {
		t.Fatal(rows)
	}
}

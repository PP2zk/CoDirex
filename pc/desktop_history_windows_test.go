package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func checkDesktopPages(t *testing.T, home string, th thread, tr turn) {
	t.Helper()
	var dest, app bytes.Buffer
	b := newBroker(&dest)
	b.desktop = &app
	b.paging.enable(home)
	// Drive desktop requests through the actual forwarding path. A fast response
	// must bypass the server, and fallback must preserve the original line.
	send := func(method string, id any, params object, fast bool) object {
		t.Helper()
		dest.Reset()
		app.Reset()
		params["threadId"] = th.ID
		line, _ := json.Marshal(object{"method": method, "params": params, "id": id})
		line = append(line, '\n')
		if err := b.forwardDesktop(line); err != nil {
			t.Fatal(err)
		}
		if !fast {
			if !bytes.Equal(dest.Bytes(), line) || app.Len() != 0 {
				t.Fatal("expected native path", method, params)
			}
			return nil
		}
		var reply struct {
			ID     string
			Result object
		}
		if dest.Len() != 0 || json.Unmarshal(app.Bytes(), &reply) != nil || reply.ID != id || reply.Result == nil {
			t.Fatal("missing fast response", params)
		}
		return reply.Result
	}
	receive := func(id int, result object) {
		line, _ := json.Marshal(object{"id": id, "result": result})
		b.paging.reply(line)
	}
	items := func(params object, fast bool) object {
		params["turnId"] = tr.ID
		params["limit"] = 1
		if params["sortDirection"] == nil {
			params["sortDirection"] = "desc"
		}
		return send("thread/items/list", "page", params, fast)
	}
	items(object{}, false)
	send("thread/read", 1, object{}, false)
	receive(1, object{"thread": th})
	items(object{}, false)
	send("thread/turns/list", 2, object{}, false)
	receive(2, object{"data": []turn{tr}})
	first := items(object{}, true)
	cursor := first["nextCursor"]
	if cursor != `{"requestedThreadId":"`+th.ID+`","rolloutOrdinal":25,"includeAnchor":false,"scope":{"kind":"itemsByCreatedAtOrdinal"}}` {
		t.Fatal(first)
	}
	last := items(object{"cursor": cursor}, true)
	if last["nextCursor"] != nil || last["backwardsCursor"] != items(object{"sortDirection": "asc"}, true)["backwardsCursor"] {
		t.Fatal(last)
	}
	row := last["data"].([]any)[0].(map[string]any)
	item := row["item"].(map[string]any)
	if item["id"] != "ask" || item["content"] == nil || item["startedAtMs"] != float64(1) || row["completedAtMs"] != float64(2) {
		t.Fatal(row)
	}
	for _, params := range []object{{"cursor": last["backwardsCursor"]}, {"cursor": object{"type": "item"}}, {"sortDirection": "bad"}, {"deferImages": true}, {"other": true}} {
		items(params, false)
	}
	// Desktop scans older turn pages while still hydrating the newest five.
	send("thread/turns/list", 6, object{"cursor": "older"}, false)
	items(object{}, true)
	receive(6, object{"data": []turn{}})
	items(object{}, true)
	send("thread/turns/list", 7, object{"cursor": "next"}, false)
	receive(7, nil)
	items(object{}, true)
	send("thread/turns/list", 8, object{"cursor": "older"}, false)
	send("thread/turns/list", 9, object{"cursor": nil}, false)
	items(object{}, false)
	receive(9, object{"data": []turn{tr}})
	receive(8, object{"data": []turn{}})
	items(object{}, true)
	send("thread/read", 3, object{}, false)
	send("thread/read", 4, object{}, false)
	receive(4, nil)
	receive(3, object{"thread": th})
	items(object{}, false)
	send("thread/read", 5, object{}, false)
	receive(5, object{"thread": th})
	items(object{}, true)
	b.observe([]byte(`{"method":"thread/rolledBack","params":{"threadId":"` + th.ID + `"}}`))
	items(object{}, false)
	send("thread/resume", 10, object{}, false)
	receive(10, object{"thread": th})
	items(object{}, false)
	send("thread/turns/list", 11, object{}, false)
	receive(11, object{"data": []turn{tr}})
	items(object{}, true)
}
func TestDesktopOutputDeferral(t *testing.T) {
	for _, status := range []string{"completed", "failed"} {
		p := desktopItemPage{Limit: 1}
		p.DeferOutput.CommandExecution = true
		raw := `{"type":"commandExecution","status":"` + status + `","aggregatedOutput":"output","exitCode":0}`
		var e entry
		if json.Unmarshal([]byte(raw), &e.Item) != nil || !p.appendItem(e, raw, "1") {
			t.Fatal(status)
		}
		row := p.data[0]
		out := string(row["item"].(map[string]json.RawMessage)["aggregatedOutput"])
		if status == "completed" && (out != "null" || row["outputDeferred"] != true) || status == "failed" && (out != `"output"` || row["outputDeferred"] != nil) {
			t.Fatal(row)
		}
	}
}

func TestSubAgentActivityPage(t *testing.T) {
	for _, kind := range []string{"started", "interacted", "interrupted", "completed", "unknown"} {
		raw := `{"type":"subAgentActivity","model":null,"reasoningEffort":null,"id":"event","kind":"` + kind + `","agentThreadId":"child","agentPath":"/root/child"}`
		if validSubAgentActivity(raw) != (kind != "unknown") {
			t.Fatal(kind)
		}
		if kind == "unknown" {
			continue
		}
		p := desktopItemPage{Limit: 1}
		e := entry{TurnID: "turn", StartedAtMs: 1, CompletedAtMs: 2}
		if json.Unmarshal([]byte(raw), &e.Item) != nil || !p.appendItem(e, raw, "3") {
			t.Fatal(kind)
		}
		got := p.data[0]["item"].(map[string]json.RawMessage)
		var expected map[string]json.RawMessage
		json.Unmarshal([]byte(raw), &expected)
		for k, v := range expected {
			if !bytes.Equal(got[k], v) {
				t.Fatal(kind, k)
			}
		}
		if string(got["startedAtMs"]) != "1" || string(got["completedAtMs"]) != "2" {
			t.Fatal("timestamps")
		}
	}
	if validSubAgentActivity(`{"kind":"started","agentThreadId":"child"}`) {
		t.Fatal("missing path")
	}
}

// Expectations from thread/items/list with CLI 0.179.0-alpha.5.1.
func TestDesktopMCPDeferral(t *testing.T) {
	const plain = `{"content":[{"type":"text","text":"ok"}]}`
	for _, tc := range []struct {
		result, extra     string
		deferOutput, want bool
	}{
		{plain, "", true, true},
		{plain, "", false, false},
		{plain, `,"mcpAppResourceUri":"ui://demo"`, true, false},
		{plain, `,"error":{"message":"failed"}`, true, false},
		{`{"content":[{"type":"text","text":""}]}`, "", true, false},
		{`{"content":[{"type":"text","text":"ok"},{"type":"image","data":"AA=="}]}`, "", true, false},
		{`{"content":[{"type":"text","text":"ok","annotations":{}}]}`, "", true, false},
		{`{"content":[{"type":"text","text":"ok"}],"_meta":{}}`, "", true, false},
		{`{"content":[{"type":"text","text":"ok"}],"structuredContent":{}}`, "", true, false},
	} {
		raw := `{"type":"mcpToolCall","id":"call","tool":"test","server":"s","arguments":{},"status":"completed","result":` + tc.result + tc.extra + `}`
		var e entry
		p := desktopItemPage{Limit: 1}
		p.DeferOutput.McpToolCall = tc.deferOutput
		if json.Unmarshal([]byte(raw), &e.Item) != nil || !p.appendItem(e, raw, "1") {
			t.Fatal(tc)
		}
		row := p.data[0]
		if (row["outputDeferred"] == true) != tc.want {
			t.Fatal(tc)
		}
		var result, expected projectedJSON
		json.Unmarshal(row["item"].(projectedJSON)["result"], &result)
		json.Unmarshal([]byte(tc.result), &expected)
		if tc.want {
			expected["content"] = json.RawMessage("[]")
		}
		for k, v := range expected {
			if !bytes.Equal(result[k], v) {
				t.Fatal(tc, k)
			}
		}
	}
}

func TestDesktopGeneratedImage(t *testing.T) {
	for _, body := range []string{`,"fileId":"file","result":""`, `,"result":"AA=="`, ""} {
		raw := `{"type":"imageGeneration","id":"image","status":"completed"` + body + `}`
		var e entry
		p := desktopItemPage{Limit: 1}
		if json.Unmarshal([]byte(raw), &e.Item) != nil || p.appendItem(e, raw, "1") != (body != "") {
			t.Fatal(body)
		}
		if body == "" {
			continue
		}
		item := p.data[0]["item"].(projectedJSON)
		if string(item["failure"]) != "null" || (string(item["fileId"]) != `"file"` && string(item["result"]) != `"AA=="`) || (item["fileId"] != nil && item["result"] != nil) {
			t.Fatal(body)
		}
	}
}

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

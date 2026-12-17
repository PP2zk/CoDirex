package main

import (
	"encoding/json"
	"testing"
)

func TestWebSearchToolDetails(t *testing.T) {
	for _, tc := range []struct{ action, query, want string }{
		{`{"type":"search","queries":["one","two"],"query":"one"}`, "one", "one\ntwo"},
		{`{"type":"search","query":"term"}`, "", "term"},
		{`{"type":"open_page","url":"https://example.org"}`, "", "https://example.org"},
		{`{"type":"findInPage","pattern":"docs","url":"https://example.org"}`, "", "Find: docs\nhttps://example.org"},
		{"null", "fallback", "fallback"},
		{`{"type":"other"}`, "", "No search details available."},
	} {
		var it item
		if err := json.Unmarshal([]byte(`{"type":"webSearch","id":"a","query":"`+tc.query+`","action":`+tc.action+`}`), &it); err != nil {
			t.Fatal(err)
		}
		m := it.message()
		if m["role"] != "tool" || m["id"] != "a" || m["text"] != "Web search\n"+tc.want {
			t.Errorf("%s: got %v", tc.action, m)
		}
	}
}

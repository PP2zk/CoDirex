package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

type searchRPC struct {
	rpc
	calls int
}

func (f *searchRPC) call(_ context.Context, method string, p object, out any) error {
	if method != "thread/list" || p["currentAccountOnly"] != nil || p["archived"] != false || p["sourceKinds"] == nil || p["useStateDbOnly"] != true || p["searchTerm"] != nil {
		return fmt.Errorf("unexpected search request %v", p)
	}
	f.calls++
	var data []object
	var next string
	switch p["cursor"] {
	case nil:
		data = []object{{"id": "unrelated", "name": "Other", "preview": "CoDirex"}}
		next = "second"
	case "second":
		data = []object{{"id": "1", "name": "CoDirex 中文 A+B [demo]"}}
		next = "third"
	case "third":
		for i := 2; i <= 41; i++ {
			data = append(data, object{"id": fmt.Sprint(i), "name": "CODIREX"})
		}
		next = "last"
	case "last":
		data = []object{{"id": "42", "preview": "codirex preview"}}
	default:
		return fmt.Errorf("unknown cursor")
	}
	b, _ := json.Marshal(object{"data": data, "nextCursor": next, "readStates": object{"1": object{"revision": "seen"}}})
	return json.Unmarshal(b, out)
}

func TestSearchAcrossPages(t *testing.T) {
	f := &searchRPC{}
	s := service{rpc: f}
	ctx := context.Background()
	first, err := s.threadPage(ctx, request{Search: "  cOdIrEx "})
	if err != nil || len(first.Data) != 41 || first.Data[0].Name != "CoDirex 中文 A+B [demo]" || first.ReadStates["1"].Revision != "seen" || first.NextCursor == nil {
		t.Fatal(first, err)
	}
	last, err := s.threadPage(ctx, request{Search: "CODIREX", Cursor: *first.NextCursor})
	if err != nil || len(last.Data) != 1 || last.Data[0].ID != "42" || last.NextCursor != nil {
		t.Fatal(last, err)
	}
	for term, n := range map[string]int{"中文 a+b [DEMO]": 1, ".*": 0, "missing": 0} {
		result, err := s.threadPage(ctx, request{Search: term})
		if err != nil || len(result.Data) != n || result.NextCursor != nil {
			t.Fatal(term, result, err)
		}
	}
	f.calls = 0
	plain, err := s.threadPage(ctx, request{Search: "  "})
	if err != nil || len(plain.Data) != 1 || plain.Data[0].Name != "Other" || f.calls != 1 {
		t.Fatal(plain, err)
	}
}

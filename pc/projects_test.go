package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type projectFixture struct {
	rpc
	project string
	calls   int
	fail    bool
}

func (f *projectFixture) call(_ context.Context, method string, params object, out any) error {
	row := object{"id": "11111111-1111-1111-1111-111111111111", "projectId": f.project, "cwd": "generated", "status": object{"type": "idle"}}
	var result object
	switch method {
	case "thread/list":
		result = object{"data": []object{row, {"id": "other", "cwd": "generated"}}}
	case "thread/read":
		result = object{"thread": row}
	case "thread/turns/list", "thread/queue/list":
		result = object{"data": []object{}}
	case "project/list":
		f.calls++
		if f.fail {
			return errors.New("unavailable")
		}
		if params["cursor"] == nil {
			result = object{"data": []object{{"id": "p1", "name": "Wrong"}}, "nextCursor": "next"}
		} else {
			result = object{"data": []object{{"id": "p2", "name": "Named project"}}}
		}
	default:
		return errors.New(method)
	}
	b, _ := json.Marshal(result)
	return json.Unmarshal(b, out)
}

func TestProjectLabels(t *testing.T) {
	for _, tc := range []struct {
		id, want string
		fail     bool
		calls    int
	}{
		{"", "", false, 0}, {"p2", "Named project", false, 2}, {"missing", "", false, 2}, {"p2", "", true, 1},
	} {
		f := &projectFixture{project: tc.id, fail: tc.fail}
		s := &service{rpc: f}
		ctx := context.Background()
		list, err := s.list(ctx, request{})
		if err != nil {
			t.Fatal(err)
		}
		rows := list["data"].([]object)
		if rows[0]["projectName"] != tc.want || rows[1]["projectName"] != "" {
			t.Fatal(rows)
		}
		chat, err := s.chatPage(ctx, request{ID: rows[0]["id"].(string)}, true)
		if err != nil {
			t.Fatal(err)
		}
		name, _ := chat["projectName"].(string)
		for _, payload := range []object{rows[0], rows[1], chat} {
			if _, present := payload["cwd"]; present {
				t.Fatal("cwd in phone metadata", payload)
			}
		}
		if name != tc.want || f.calls != tc.calls {
			t.Fatal(chat, f.calls)
		}
	}
}

func TestProjectEvents(t *testing.T) {
	b := newBroker(nil)
	list := &liveFeed{state: make(chan struct{}, 1)}
	chat := &liveFeed{id: "one", state: make(chan struct{}, 1)}
	other := &liveFeed{id: "two", state: make(chan struct{}, 1)}
	for _, f := range []*liveFeed{list, chat, other} {
		b.feeds.Store(f, true)
	}
	b.observe([]byte(`{"method":"thread/project/updated","params":{"threadId":"one","projectId":null}}`))
	if len(list.state) != 1 || len(chat.state) != 1 || len(other.state) != 0 {
		t.Fatal("assignment")
	}
	<-list.state
	<-chat.state
	b.observe([]byte(`{"method":"project/changed","params":{"projectId":"p2"}}`))
	if len(list.state) != 1 || len(chat.state) != 1 || len(other.state) != 1 || b.projectRevision.Load() != 2 {
		t.Fatal("rename")
	}
}

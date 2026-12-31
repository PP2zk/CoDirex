package main

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
)

func (e *editReceipt) confirm() {
	if e.confirmed.CompareAndSwap(false, true) && e.done != nil {
		close(e.done)
	}
}

func (s *service) editStatus(ctx context.Context, q request) object {
	value, found := s.editResults.Load(q.RequestID)
	if !found {
		return object{"confirmed": false}
	}
	e := value.(*editReceipt)
	if e.thread != q.ID {
		return object{"confirmed": false}
	}
	select {
	case <-ctx.Done():
	case <-e.done:
	case <-e.expired:
	}
	return object{"confirmed": e.confirmed.Load()}
}

// Never send another revert or infer success from "active".
type editReceipt struct {
	homeInput                  json.RawMessage
	homeClient                 string
	trace                      *editTrace
	plan                       *filePlan
	original                   *editContent
	settings                   *turnSettings
	thread, target, head, text string
	mu                         sync.Mutex
	revertID, startID          string
	reverted, applied          bool
	confirmed                  atomic.Bool
	done, expired              chan struct{}
}

func (e *editReceipt) request(id, method, before, trigger string, input json.RawMessage) (*turnSettings, *filePlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch method {
	case "thread/revert":
		if e.applied {
			return nil, nil, nil
		}
		e.revertID, e.startID, e.reverted = "", "", false
		if before == e.target {
			e.trace.mark("revert")
			e.revertID = id
		}
	case "turn/start":
		if !e.reverted {
			return nil, nil, nil
		}
		e.reverted = false
		e.applied = true
		parts, ok := editParts(input)
		original := e.original
		if original == nil {
			original = &editContent{}
		}
		if trigger == "edit_user_message" && ok && parts.body == e.text && original.sameAttachments(parts) {
			e.trace.mark("start")
			e.startID = id
			return e.settings, e.plan, nil
		}
		if e.plan != nil && trigger == "edit_user_message" {
			return nil, nil, changed
		}
	}
	return nil, nil, nil
}

func (e *editReceipt) reply(line []byte) {
	var r struct {
		ID     json.RawMessage
		Method string
		Error  *struct{}
		Result *struct{ Turn struct{ ID, Status string } }
	}
	if json.Unmarshal(line, &r) != nil || len(r.ID) == 0 || r.Method != "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ok := r.Error == nil && r.Result != nil
	switch string(r.ID) {
	case e.revertID:
		e.revertID = ""
		e.trace.mark("revertReply")
		e.reverted = ok
	case e.startID:
		e.trace.mark("startReply")
		e.startID = ""
		if ok {
			t := r.Result.Turn
			if t.ID != "" && t.ID != e.head && t.ID != e.target && (t.Status == "inProgress" || t.Status == "completed") {
				e.confirm()
			}
		}
	}
}

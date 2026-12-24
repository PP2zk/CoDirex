package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var heartbeatStart = regexp.MustCompile(`^\s*<heartbeat>\s*<automation_id>([^<>]+)</automation_id>`)
var heartbeatEnd = regexp.MustCompile(`(?s)^\s*<heartbeat>\s*<automation_id>([^<>]+)</automation_id>\s*<decision>(DONT_NOTIFY|NOTIFY)</decision>\s*<message>(.*?)</message>\s*</heartbeat>\s*$`)

func automationID(i item) string {
	if i.Type != "functionCallOutput" || i.Name != "automation_run" || i.Kind != "automation" || i.Namespace != "agent" {
		return ""
	}
	var output string
	if json.Unmarshal(i.Output, &output) == nil {
		if m := heartbeatStart.FindStringSubmatch(output); m != nil {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

type heartbeat struct {
	Message string
	Silent  bool
}

func parseHeartbeat(id, text string) (heartbeat, bool) {
	if id != "" {
		if m := heartbeatEnd.FindStringSubmatch(text); m != nil && strings.TrimSpace(m[1]) == id {
			return heartbeat{strings.TrimSpace(m[3]), m[2] == "DONT_NOTIFY"}, true
		}
	}
	return heartbeat{}, false
}

type heartbeatState struct {
	turn, automation string
	silent           bool
}

// Observe live items without querying the history database on the broker's reader.
func (b *broker) observeHeartbeat(method, thread, turn, kind string, line []byte) {
	if method == "turn/started" {
		b.heartbeats.Delete(thread)
		return
	}
	if turn == "" || (method != "item/completed" && method != "item/started") {
		return
	}
	var e struct{ Params struct{ Item item } }
	if kind == "functionCallOutput" {
		if json.Unmarshal(line, &e) == nil {
			if id := automationID(e.Params.Item); id != "" {
				b.heartbeats.Store(thread, heartbeatState{turn, id, false})
			}
		}
		return
	}
	if kind != "agentMessage" || method != "item/completed" {
		return
	}
	v, ok := b.heartbeats.Load(thread)
	if !ok || v.(heartbeatState).turn != turn || json.Unmarshal(line, &e) != nil {
		return
	}
	state := v.(heartbeatState)
	i := e.Params.Item
	h, valid := parseHeartbeat(state.automation, i.Text)
	if i.Phase == "final_answer" {
		state.silent = valid && h.Silent
		b.heartbeats.CompareAndSwap(thread, v, state)
	}
}

// On reconnect read only the two indexed endpoints. Missing evidence never
// suppresses ordinary replies, including examples of the heartbeat format.
func (s *service) silentTurn(t thread, id string) bool {
	if b, ok := s.rpc.(*broker); ok {
		if v, ok := b.heartbeats.Load(t.ID); ok && v.(heartbeatState).turn == id && v.(heartbeatState).silent {
			return true
		}
	}
	if v, ok := s.decisions.Load(t.ID); ok && v.(heartbeatState).turn == id {
		return v.(heartbeatState).silent
	}
	if !uuid.MatchString(id) || s.projectionHome == "" {
		return false
	}
	home := strings.TrimPrefix(s.projectionHome, `\\?\`)
	_, leaf := historyLeaf(home, t)
	if leaf == "" {
		return false
	}
	sql := fmt.Sprintf(`SELECT CASE WHEN f.item_type='functionCallOutput' THEN f.item_json ELSE '' END,
 CASE WHEN f.item_type='functionCallOutput' THEN a.item_json ELSE '' END
 FROM thread_turns t
 JOIN thread_items f ON f.thread_id=t.thread_id AND f.turn_id=t.turn_id AND f.item_id=t.first_user_item_id
 JOIN thread_items a ON a.thread_id=t.thread_id AND a.turn_id=t.turn_id AND a.item_id=t.final_agent_item_id
 WHERE t.thread_id='%s' AND t.turn_id='%s' AND t.status='completed'`, leaf, id)
	state := heartbeatState{turn: id}
	found := false
	ok := readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool {
		found = true
		var start, end item
		if cols[0] != "" && json.Unmarshal([]byte(cols[0]), &start) == nil && json.Unmarshal([]byte(cols[1]), &end) == nil && end.Type == "agentMessage" && end.Phase == "final_answer" {
			h, valid := parseHeartbeat(automationID(start), end.Text)
			state.silent = valid && h.Silent
		}
		return true
	})
	if ok && found {
		s.decisions.Store(t.ID, state)
		return state.silent
	}
	return false
}

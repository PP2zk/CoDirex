package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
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
	Body, Message string
	Silent        bool
}

func parseHeartbeat(id, text string) (heartbeat, bool) {
	// Only an entire reply or a separate final block carries a decision.
	// Keep inline examples and fenced snippets in the original Markdown.
	at := strings.LastIndex(text, "<heartbeat>")
	if id == "" || at < 0 {
		return heartbeat{}, false
	}
	prefix := strings.TrimRight(text[:at], " \t")
	if prefix != "" && !strings.HasSuffix(prefix, "\n") {
		return heartbeat{}, false
	}
	m := heartbeatEnd.FindStringSubmatch(text[at:])
	if m == nil || strings.TrimSpace(m[1]) != id {
		return heartbeat{}, false
	}
	return heartbeat{Body: strings.TrimRight(prefix, "\r\n"), Message: strings.TrimSpace(m[3]), Silent: m[2] == "DONT_NOTIFY"}, true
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

// Check the native event at the indexed offset, not a heuristic based on
// missing user input. Only an uninterrupted chain of explicit resumes can
// inherit an automation opener. A resumed ordinary task has no automation ID.
func resumedTask(home, path, leaf, id string) (bool, string) {
	if !uuid.MatchString(leaf) || !uuid.MatchString(id) {
		return false, ""
	}
	f, _, err := openLocal(path)
	if err != nil {
		return false, ""
	}
	defer f.Close()
	current := id
	resumed := false
	for {
		sql := fmt.Sprintf(`SELECT t.rollout_byte_offset, p.turn_id, COALESCE(i.item_json,''), t.rollout_ordinal,
 EXISTS(SELECT 1 FROM thread_items u WHERE u.thread_id=p.thread_id AND u.turn_id=p.turn_id AND u.item_type='userMessage'),
 CASE WHEN p.rollout_end_byte_offset=t.rollout_byte_offset AND p.rollout_end_ordinal+1=t.rollout_ordinal
 AND i.item_type='userMessage' AND i.rollout_ordinal BETWEEN p.rollout_ordinal AND p.rollout_end_ordinal
 AND i.updated_at_ordinal<=p.rollout_end_ordinal
 AND NOT EXISTS(SELECT 1 FROM thread_items j WHERE j.thread_id=p.thread_id AND j.turn_id=p.turn_id AND j.rollout_ordinal<=i.rollout_ordinal AND j.item_id<>i.item_id)
 THEN i.item_id END
 FROM thread_turns t JOIN thread_turns p ON p.thread_id=t.thread_id AND p.rollout_ordinal=(
 SELECT max(q.rollout_ordinal) FROM thread_turns q WHERE q.thread_id=t.thread_id AND q.rollout_ordinal<t.rollout_ordinal)
 LEFT JOIN thread_items i ON i.thread_id=p.thread_id AND i.turn_id=p.turn_id AND i.item_id=p.first_user_item_id
 WHERE t.thread_id='%s' AND t.turn_id='%s' AND t.root_turn_id=t.turn_id AND t.first_user_item_id IS NULL
 AND p.status='interrupted' AND p.root_turn_id=p.turn_id AND p.rollout_end_ordinal<t.rollout_ordinal
 AND NOT EXISTS(SELECT 1 FROM thread_items u WHERE u.thread_id=t.thread_id AND u.turn_id=t.turn_id AND u.item_type='userMessage')`, leaf, current)
		var row []string
		if !readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool { row = cols; return true }) || len(row) != 6 || !uuid.MatchString(row[1]) {
			return resumed, ""
		}
		off, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil || off <= 0 {
			return resumed, ""
		}
		line, err := bufio.NewReader(io.NewSectionReader(f, off, 1<<20)).ReadBytes('\n')
		var ev struct {
			Ordinal int64
			Type    string
			Payload struct {
				Type        string
				ID          string `json:"turn_id"`
				Root        string `json:"root_turn_id"`
				Attribution struct {
					Root    string `json:"root_turn_id"`
					Trigger string `json:"turn_trigger"`
					ID      string `json:"turn_id"`
				} `json:"turn_attribution"`
			}
		}
		if err != nil || json.Unmarshal(line, &ev) != nil || ev.Type != "event_msg" || ev.Payload.Type != "task_started" || ev.Payload.ID != current || ev.Payload.Attribution.ID != current || ev.Payload.Attribution.Trigger != "resume_interrupted_task" {
			return resumed, ""
		}
		// An ordinary interrupted task can resume without a fresh user
		// message. Verify the contiguous boundary and never carry a user
		// opener into automation classification or copy it into this turn.
		if row[4] == "1" {
			ordinal, err := strconv.ParseInt(row[3], 10, 64)
			var start item
			var end [1]byte
			_, readErr := f.ReadAt(end[:], off-1)
			valid := current == id && row[5] != "" && err == nil && ordinal > 0 && ev.Ordinal == ordinal &&
				readErr == nil && end[0] == '\n' && ev.Payload.Root == current && ev.Payload.Attribution.Root == current &&
				json.Unmarshal([]byte(row[2]), &start) == nil && start.Type == "userMessage" && start.ID == row[5]
			return resumed || valid, ""
		}
		resumed = true
		if row[2] != "" {
			var start item
			if json.Unmarshal([]byte(row[2]), &start) != nil {
				return true, ""
			}
			return true, automationID(start)
		}
		current = row[1]
	}
}

// On reconnect read the indexed endpoints. Missing evidence never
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
	path, leaf := historyLeaf(home, t)
	if leaf == "" {
		return false
	}
	sql := fmt.Sprintf(`SELECT CASE WHEN f.item_type='functionCallOutput' THEN f.item_json ELSE '' END,
 CASE WHEN f.item_type='functionCallOutput' OR t.first_user_item_id IS NULL THEN a.item_json ELSE '' END
 FROM thread_turns t
 LEFT JOIN thread_items f ON f.thread_id=t.thread_id AND f.turn_id=t.turn_id AND f.item_id=t.first_user_item_id
 JOIN thread_items a ON a.thread_id=t.thread_id AND a.turn_id=t.turn_id AND a.item_id=t.final_agent_item_id
 WHERE t.thread_id='%s' AND t.turn_id='%s' AND t.status='completed' AND (t.first_user_item_id IS NULL OR f.item_id IS NOT NULL)`, leaf, id)
	state := heartbeatState{turn: id}
	found := false
	var end item
	ok := readProjection(filepath.Join(home, "thread_history_1.sqlite"), sql, func(cols []string) bool {
		found = true
		if cols[0] != "" {
			var start item
			if json.Unmarshal([]byte(cols[0]), &start) == nil {
				state.automation = automationID(start)
			}
		}
		if cols[1] != "" {
			json.Unmarshal([]byte(cols[1]), &end)
		}
		return true
	})
	if ok && found {
		if end.Type == "agentMessage" && end.Phase == "final_answer" && strings.Contains(end.Text, "<heartbeat>") {
			if state.automation == "" {
				_, state.automation = resumedTask(home, path, leaf, id)
			}
			h, valid := parseHeartbeat(state.automation, end.Text)
			if !valid {
				return false
			}
			state.silent = h.Silent
		}
		s.decisions.Store(t.ID, state)
		return state.silent
	}
	return false
}

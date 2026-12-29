package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

type option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}
type question struct {
	ID       string   `json:"id"`
	Header   string   `json:"header,omitempty"`
	Question string   `json:"question"`
	Options  []option `json:"options"`
	IsOther  bool     `json:"isOther"`
	IsSecret bool     `json:"isSecret"`
}
type asyncQuestion struct {
	Title   string
	Options []string
}
type questionReply struct {
	ID       string `json:"questionItemId"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

const startReply = "<send_user_message_question_reply>"
const endReply = "</send_user_message_question_reply>"

func parseReplies(text string) []questionReply {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, startReply) || !strings.HasSuffix(text, endReply) {
		return nil
	}
	body := []byte(strings.TrimSuffix(strings.TrimPrefix(text, startReply), endReply))
	var replies []questionReply
	if json.Unmarshal(body, &replies) != nil {
		var single questionReply
		if json.Unmarshal(body, &single) != nil {
			return nil
		}
		replies = []questionReply{single}
	}
	for _, r := range replies {
		if !strings.HasPrefix(r.ID, "[\"request_user_input_async\",") || r.Question == "" || r.Answer == "" {
			return nil
		}
	}
	return replies
}
func inputReplies(raw json.RawMessage) []questionReply {
	if !bytes.Contains(raw, []byte("send_user_message_question_reply")) {
		return nil
	}
	var parts []struct{ Type, Text string }
	if json.Unmarshal(raw, &parts) != nil || len(parts) != 1 || parts[0].Type != "text" {
		return nil
	}
	return parseReplies(parts[0].Text)
}

type prompt struct {
	ID           string     `json:"id"`
	Turn         string     `json:"turnId"`
	Questions    []question `json:"questions"`
	rpcID        json.RawMessage
	claimed      string
	itemID       string
	confirmation chan json.RawMessage
}
type questionState struct {
	sync.Mutex
	forms map[string][]*prompt
}

func (s *questionState) add(thread string, p *prompt) {
	if p.Turn == "" || len(p.Questions) == 0 {
		return
	}
	ids := map[string]bool{}
	for _, q := range p.Questions {
		if q.ID == "" || q.Question == "" || ids[q.ID] {
			return
		}
		ids[q.ID] = true
	}
	if s.forms == nil {
		s.forms = make(map[string][]*prompt)
	}
	for _, old := range s.forms[thread] {
		if old.ID == p.ID && old.Turn == p.Turn {
			return
		}
	}
	s.forms[thread] = append(s.forms[thread], p)
}
func (s *questionState) pending(thread, turn string) []prompt {
	s.Lock()
	defer s.Unlock()
	var out []prompt
	for _, p := range s.forms[thread] {
		if p.Turn == turn && p.claimed == "" {
			out = append(out, *p)
		}
	}
	return out
}
func asyncQuestionID(itemID string, index int) string {
	id, _ := json.Marshal([]any{"request_user_input_async", itemID, index})
	return string(id)
}

// Only suppress a generated prompt if every question is already in a later
// reply from this turn. Keep independent commentary and unanswered prompts.
func (i item) answeredBy(answers map[string]string) bool {
	if i.Type != "agentMessage" || i.ID == "" || len(i.Questions) == 0 {
		return false
	}
	var lines []string
	for n, q := range i.Questions {
		if q.Title == "" || answers[asyncQuestionID(i.ID, n)] != q.Title {
			return false
		}
		if n > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, q.Title)
		for _, label := range q.Options {
			lines = append(lines, "- "+label)
		}
	}
	return strings.TrimSpace(i.Text) == strings.TrimSpace(strings.Join(lines, "\n"))
}

func (s *questionState) observeItem(thread, turn string, i item) {
	if i.Type == "agentMessage" && len(i.Questions) > 0 && i.ID != "" {
		p := &prompt{ID: "async:" + i.ID, Turn: turn}
		for index, v := range i.Questions {
			q := question{ID: asyncQuestionID(i.ID, index), Question: v.Title, IsOther: true}
			for _, label := range v.Options {
				q.Options = append(q.Options, option{Label: label})
			}
			p.Questions = append(p.Questions, q)
		}
		s.Lock()
		defer s.Unlock()
		s.add(thread, p)
	} else if i.Type == "userMessage" {
		if replies := inputReplies(i.Content); len(replies) > 0 {
			s.Lock()
			defer s.Unlock()
			for _, p := range s.forms[thread] {
				if p.Turn == turn && matches(p, replies) {
					p.claimed = "answered"
				}
			}
		}
	}
}
func matches(p *prompt, replies []questionReply) bool {
	if p.rpcID != nil {
		return false
	}
	for _, r := range replies {
		for _, q := range p.Questions {
			if r.ID == q.ID {
				return true
			}
		}
	}
	return false
}
func (b *broker) observeQuestions(method, thread, turn, completed, itemType string, line []byte) {
	s := &b.questions
	switch method {
	case "item/completed":
		if itemType == "agentMessage" && bytes.Contains(line, []byte("\"questions\"")) ||
			itemType == "userMessage" && bytes.Contains(line, []byte("send_user_message_question_reply")) {
			var event struct{ Params struct{ Item item } }
			if json.Unmarshal(line, &event) == nil {
				s.observeItem(thread, turn, event.Params.Item)
				b.broadcast(thread, "questions/changed")
			}
		}
	case "item/tool/requestUserInput", "serverRequest/resolved":
		var event struct {
			ID     json.RawMessage
			Params struct {
				ItemID    string
				RequestID json.RawMessage
				Questions []question
			}
		}
		if json.Unmarshal(line, &event) != nil {
			return
		}
		s.Lock()
		defer s.Unlock()
		if method == "item/tool/requestUserInput" && len(event.ID) > 0 && string(event.ID) != "null" {
			s.add(thread, &prompt{ID: "rpc:" + string(event.ID), Turn: turn, Questions: event.Params.Questions, rpcID: event.ID, itemID: event.Params.ItemID})
		} else {
			for _, p := range s.forms[thread] {
				if p.rpcID != nil && string(p.rpcID) == string(event.Params.RequestID) {
					p.claimed = "resolved"
				}
			}
		}
	case "turn/completed", "turn/started", "thread/closed", "thread/archived", "thread/reverted":
		s.Lock()
		defer s.Unlock()
		if s.forms == nil {
			return
		}
		keep := slices.DeleteFunc(s.forms[thread], func(p *prompt) bool {
			if method == "turn/completed" {
				return p.Turn == completed
			}
			return method != "turn/started" || p.Turn != completed
		})
		if len(keep) == 0 {
			delete(s.forms, thread)
		} else {
			s.forms[thread] = keep
		}
	}
}

// Both clients claim the same request before writing to the app server.
// Never hold this lock while waiting for a pipe, a snapshot or a response.
func (b *broker) forwardDesktop(line []byte) error {
	var r struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ThreadID, ExpectedTurnID, BeforeTurnID, TurnTrigger, ClientUserMessageID string
			Input                                                                    json.RawMessage
		}
	}
	if json.Unmarshal(line, &r) != nil || len(r.ID) == 0 {
		return b.send(line)
	}
	if l := b.light; l != nil && r.Params.ThreadID != "" {
		id := r.Params.ThreadID
		if _, busy := l.editing.Load(id); busy && (r.Method == "thread/revert" || r.Method == "turn/start" || r.Method == "thread/resume" || r.Method == "thread/unsubscribe" || r.Method == "thread/rollback" || r.Method == "thread/archive") {
			return b.toDesktop(object{"id": r.ID, "error": object{"code": -32600, "message": "This conversation is being edited. Wait for the edit to finish."}})
		}
		if r.Method == "thread/resume" {
			line = l.resumeOptions(line, id)
		}
	}
	if r.Method == "thread/sample/cancel" && b.suggestions != nil {
		b.suggestions.cancel(line)
	}
	if r.Method == "thread/sample" && b.suggestions != nil {
		if result := b.suggestions.request(line); result != nil {
			return b.toDesktop(object{"id": r.ID, "result": result})
		}
	}
	b.residency.track(r.Method, r.ID, r.Params.ThreadID)
	if b.paging.enabled.Load() {
		if result := b.paging.request(r.Method, string(r.ID), r.Params.ThreadID, line); result != nil {
			return b.toDesktop(object{"id": r.ID, "result": result})
		}
	}
	if receipt := b.editReceipt.Load(); receipt != nil && r.Params.ThreadID == receipt.thread {
		selected, plan, err := receipt.request(string(r.ID), r.Method, r.Params.BeforeTurnID, r.Params.TurnTrigger, r.Params.Input)
		if err == nil && (selected != nil || plan != nil) {
			line, err = selected.nativeStart(line, plan, r.Params.Input, r.Params.ThreadID, r.Params.ClientUserMessageID)
		}
		if err != nil {
			return b.toDesktop(object{"id": r.ID, "error": object{"code": -32600, "message": "The edited attachments changed. Check this conversation."}})
		}
	}
	if r.Method == "thread/revert" && (b.light == nil || !uuid.MatchString(r.Params.BeforeTurnID) || !uuid.MatchString(r.Params.ThreadID)) {
		reason := "invalid_target"
		if b.light == nil {
			reason = "inactive"
		}
		(&historyTrace{reason: reason}).record("handoff", time.Now(), false)
	} else if l := b.light; r.Method == "thread/revert" {
		id := r.Params.ThreadID
		l.editing.Store(id, true)
		go b.handoff(line, r.ID, id)
		return nil
	}
	if r.Method != "" && r.Method != "turn/steer" {
		return b.send(line)
	}
	s := &b.questions
	if r.Method == "" {
		thread, answered := b.approvals.desktopAnswered(string(r.ID))
		if thread != "" {
			b.broadcast(thread, "serverRequest/resolved")
		}
		if answered {
			return nil
		}
		s.Lock()
		for id, forms := range s.forms {
			for _, p := range forms {
				if p.rpcID == nil || string(p.rpcID) != string(r.ID) {
					continue
				}
				confirm := p.confirmation
				taken := p.claimed != ""
				p.claimed = "resolved"
				s.Unlock()
				if taken {
					return nil
				}
				b.broadcast(id, "questions/changed")
				err := b.send(line)
				if confirm != nil && err == nil {
					confirm <- line
				}
				return err
			}
		}
		s.Unlock()
	} else if replies := inputReplies(r.Params.Input); len(replies) > 0 {
		id := r.Params.ThreadID
		s.Lock()
		var found []*prompt
		for _, p := range s.forms[id] {
			if p.Turn != r.Params.ExpectedTurnID || !matches(p, replies) {
				continue
			}
			if p.claimed != "" {
				s.Unlock()
				return b.toDesktop(object{"id": r.ID, "error": object{"code": -32600, "message": "This question was already answered."}})
			}
			found = append(found, p)
		}
		for _, p := range found {
			p.claimed = string(r.ID)
		}
		s.Unlock()
		b.broadcast(id, "questions/changed")
	}
	return b.send(line)
}
func (b *broker) toDesktop(v object) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.writeDesktop(append(data, '\n'))
}
func (b *broker) writeDesktop(line []byte) error {
	b.desktopWrite.Lock()
	defer b.desktopWrite.Unlock()
	_, err := b.desktop.Write(line)
	return err
}
func (b *broker) questionError(line []byte) {
	var r struct {
		ID    json.RawMessage
		Error *struct{}
	}
	if json.Unmarshal(line, &r) != nil || r.Error == nil || len(r.ID) == 0 {
		return
	}
	s := &b.questions
	s.Lock()
	defer s.Unlock()
	for id, forms := range s.forms {
		for _, p := range forms {
			if p.rpcID == nil && p.claimed == string(r.ID) {
				p.claimed = ""
				b.broadcast(id, "questions/changed")
			}
		}
	}
}

var expiredQuestion = errors.New("This question was answered or is no longer available.")

func (s *service) answer(ctx context.Context, q request) (object, error) {
	b, ok := s.rpc.(*broker)
	if !ok || !uuid.MatchString(q.RequestID) || q.TurnID == "" || q.ItemID == "" {
		return nil, expiredQuestion
	}
	t, err := s.read(ctx, q.ID)
	if err != nil {
		return nil, err
	}
	live, err := s.latest(ctx, q.ID)
	if err != nil {
		return nil, err
	}
	if t.Status.Type != "active" || live.ID != q.TurnID || live.Status != "inProgress" {
		return nil, expiredQuestion
	}
	var form *prompt
	b.questions.Lock()
	for _, p := range b.questions.forms[q.ID] {
		if p.Turn == q.TurnID && p.ID == q.ItemID && p.claimed == "" {
			form = p
			break
		}
	}
	b.questions.Unlock()
	if form == nil || len(q.Answers) != len(form.Questions) {
		return nil, expiredQuestion
	}
	var replies []questionReply
	for _, field := range form.Questions {
		a := q.Answers[field.ID]
		if strings.TrimSpace(a) == "" || len(a) > 64<<10 {
			return nil, errors.New("Answer each question with up to 64 KB.")
		}
		if len(field.Options) > 0 && !field.IsOther && !slices.ContainsFunc(field.Options, func(o option) bool { return o.Label == a }) {
			return nil, errors.New("Choose one of the available options.")
		}
		if form.rpcID == nil {
			replies = append(replies, questionReply{field.ID, field.Question, a})
		}
	}
	if form.rpcID == nil && t.CanAcceptDirectInput != nil && !*t.CanAcceptDirectInput {
		return nil, errors.New("This chat does not accept direct input.")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.questions.Lock()
	if form.claimed != "" || form.confirmation != nil || !slices.Contains(b.questions.forms[q.ID], form) {
		b.questions.Unlock()
		return nil, expiredQuestion
	}
	if form.rpcID != nil {
		// Reserve the phone operation only. The desktop remains the single
		// writer, even when the user clicks Submit on the PC during discovery.
		confirmation := make(chan json.RawMessage, 1)
		form.confirmation = confirmation
		b.questions.Unlock()
		defer func() {
			b.questions.Lock()
			form.confirmation = nil
			b.questions.Unlock()
		}()
		return b.answerThroughDesktop(ctx, s.questionPipe, q, form, confirmation)
	}
	rpc := fmt.Sprintf("%squestion-%d", b.prefix, b.index.Add(1))
	form.claimed = fmt.Sprintf("%q", rpc)
	b.questions.Unlock()
	defer b.broadcast(q.ID, "questions/changed")
	payload, _ := json.Marshal(replies)
	text := fmt.Sprintf("%s\n%s\n%s", startReply, payload, endReply)
	params := object{"threadId": q.ID, "expectedTurnId": q.TurnID, "clientUserMessageId": q.RequestID, "input": []object{{"type": "text", "text": text, "text_elements": []any{}}}}
	if err := b.callWithID(ctx, rpc, "turn/steer", params, nil); err != nil {
		return nil, err
	}
	return object{"ok": true}, nil
}

var answerUnconfirmed = errors.New("Desktop answer not confirmed. Check the question on your computer.")

func (b *broker) answerThroughDesktop(parent context.Context, pipe string, q request, form *prompt, confirmation <-chan json.RawMessage) (object, error) {
	ctx, cancel := context.WithTimeout(parent, answerTimeout)
	defer cancel()
	prompt := &desktopQuestion{RequestID: form.rpcID, ItemID: form.itemID}
	for _, field := range form.Questions {
		prompt.Keys = append(prompt.Keys, field.ID)
	}
	input := editInput{ID: q.ID, TurnID: q.TurnID, Prompt: prompt, Answers: q.Answers}
	validate := func() error {
		b.questions.Lock()
		defer b.questions.Unlock()
		if form.claimed != "" || !slices.Contains(b.questions.forms[q.ID], form) {
			return expiredQuestion
		}
		return nil
	}
	err := submitDesktop(ctx, pipe, input, validate)
	if err != nil && !errors.Is(err, uncertainEdit) {
		if validate() != nil {
			return nil, expiredQuestion
		}
		return nil, errors.New("Could not open this question in ChatGPT. Answer on the computer or reopen the chat and retry.")
	}
	// A successful JS callback alone does not prove the desktop sent anything.
	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()
	select {
	case data := <-confirmation:
		var reply struct {
			Result struct {
				Answers map[string]struct{ Answers []string }
			}
		}
		if json.Unmarshal(data, &reply) != nil || len(reply.Result.Answers) != len(q.Answers) {
			return nil, answerUnconfirmed
		}
		for id, want := range q.Answers {
			actual := reply.Result.Answers[id].Answers
			if len(actual) != 1 || actual[0] != strings.TrimSpace(want) {
				return nil, expiredQuestion
			}
		}
		return object{"ok": true}, nil
	case <-ctx.Done():
		return nil, answerUnconfirmed
	case <-timer.C:
		return nil, answerUnconfirmed
	}
}

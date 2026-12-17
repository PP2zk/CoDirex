package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
)

const chatID = "75f40000-1111-4000-8000-222222222222"

type questionWire struct {
	b       *broker
	desktop bytes.Buffer
	writes  []object
	reject  bool
}

func (w *questionWire) Write(line []byte) (int, error) {
	var r struct {
		ID     json.RawMessage
		Method string
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return 0, err
	}
	response := object{"id": r.ID}
	switch r.Method {
	case "thread/read":
		response["result"] = object{"thread": object{"id": chatID, "status": object{"type": "active"}}}
	case "thread/turns/list":
		response["result"] = object{"data": []object{{"id": "turn", "status": "inProgress"}}}
	case "thread/queue/list", "thread/items/list":
		response["result"] = object{"data": []object{}}
	default:
		var msg object
		json.Unmarshal(line, &msg)
		w.writes = append(w.writes, msg)
		if r.Method == "" {
			return len(line), nil
		}
		if w.reject {
			response["error"] = object{"message": "Rejected"}
		} else {
			response["result"] = object{}
		}
	}
	reply, _ := json.Marshal(response)
	w.b.consume(reply)
	return len(line), nil
}
func questionFixture() (*questionWire, *service, request) {
	w := new(questionWire)
	w.b = newBroker(w)
	w.b.desktop = &w.desktop
	return w, &service{rpc: w.b}, request{ID: chatID, TurnID: "turn", RequestID: "11111111-1111-4111-8111-111111111111"}
}
func (w *questionWire) event(method string, params object) {
	params["threadId"] = chatID
	params["turnId"] = "turn"
	data, _ := json.Marshal(object{"id": 42, "method": method, "params": params})
	w.b.consume(data)
}
func TestQuestionSync(t *testing.T) {
	w, s, q := questionFixture()
	ctx := context.Background()
	w.event("item/permissions/requestApproval", object{})
	if len(w.b.questions.pending(chatID, "turn")) != 0 {
		t.Fatal("approval exposed")
	}
	w.event("item/tool/requestUserInput", object{"itemId": "test", "questions": []object{{"id": "q", "question": "Choose", "options": []object{{"label": "A"}, {"label": "B"}}}}})
	page, err := s.chatPage(ctx, request{ID: chatID}, true)
	if err != nil || len(page["questions"].([]prompt)) != 1 {
		t.Fatal(page, err)
	}
	q.ItemID = "rpc:42"
	q.Answers = map[string]string{"q": "other"}
	if _, err = s.answer(ctx, q); err == nil || len(w.writes) > 0 {
		t.Fatal("invalid option")
	}
	q.Answers["q"] = "B"
	if _, err := s.answer(ctx, q); err == nil || len(w.writes) != 0 {
		t.Fatal("sent without a desktop adapter")
	}
	ln := newQuestionPipe(t)
	s.questionPipe = ln.Addr().String()
	done := simulateQuestionPanel(ln, func(input editInput) error {
		line, _ := json.Marshal(object{"id": input.Prompt.RequestID, "result": object{"answers": object{"q": object{"answers": []string{input.Answers["q"]}}}}})
		return w.b.forwardDesktop(line)
	})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { s.answer(ctx, q) })
	}
	wg.Wait()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	w.b.forwardDesktop([]byte("{\"id\":42,\"result\":{\"answers\":{}}}"))
	if len(w.writes) != 1 || w.writes[0]["id"] != float64(42) || w.desktop.Len() != 0 {
		t.Fatal(w.writes, w.desktop.String())
	}
	data, _ := json.Marshal(w.writes[0]["result"])
	if string(data) != `{"answers":{"q":{"answers":["B"]}}}` {
		t.Fatal(string(data))
	}
}
func TestQuestionExpired(t *testing.T) {
	for _, event := range []string{"serverRequest/resolved", "turn/completed", "desktop"} {
		w, s, q := questionFixture()
		w.event("item/tool/requestUserInput", object{"questions": []object{{"id": "q", "question": "What?"}}})
		q.ItemID = "rpc:42"
		q.Answers = map[string]string{"q": "Text"}
		if event == "desktop" {
			w.b.forwardDesktop([]byte("{\"id\":42,\"result\":{}}"))
		} else {
			w.event(event, object{"requestId": 42, "turn": object{"id": "turn"}})
		}
		n := len(w.writes)
		if _, err := s.answer(context.Background(), q); err == nil || len(w.writes) != n || len(w.b.questions.pending(chatID, "turn")) > 0 {
			t.Fatal(event)
		}
	}
}
func TestQuestionAsync(t *testing.T) {
	w, s, q := questionFixture()
	event := object{"item": object{"id": "call_1", "type": "agentMessage", "delivery": "async", "questions": []object{{"title": "Which?", "options": []string{"A", "B"}}, {"title": "Where?"}}}}
	w.event("item/completed", event)
	forms := w.b.questions.pending(chatID, "turn")
	if len(forms) != 1 || len(forms[0].Questions) != 2 {
		t.Fatal(forms)
	}
	q.ItemID = forms[0].ID
	q.Answers = map[string]string{}
	for i, question := range forms[0].Questions {
		id := fmt.Sprintf("[\"request_user_input_async\",\"call_1\",%d]", i)
		if id != question.ID {
			t.Fatal(question.ID)
		}
		q.Answers[id] = []string{"B", "custom\nvalue"}[i]
	}
	w.reject = true
	if _, err := s.answer(context.Background(), q); err == nil {
		t.Fatal("expected rejected steer")
	}
	w.reject = false
	if _, err := s.answer(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	msg := w.writes[1]
	params := msg["params"].(object)
	if msg["method"] != "turn/steer" || params["expectedTurnId"] != "turn" || params["threadId"] != chatID {
		t.Fatal(msg)
	}
	input, _ := json.Marshal(params["input"])
	answers := inputReplies(input)
	if len(answers) != 2 || answers[0].Answer != "B" || answers[1].Question != "Where?" || answers[1].Answer != "custom\nvalue" {
		t.Fatal(answers)
	}
	reply := item{Type: "userMessage", Content: input}
	bubble := reply.message()
	if bubble["text"] != "Which?\nB\n\nWhere?\ncustom\nvalue" || len(bubble["questionReplies"].([]questionReply)) != 2 ||
		(entry{Item: reply}).editable() || reply.display(5)["questionReplies"] != nil {
		t.Fatal(bubble)
	}
	source := item{Type: "agentMessage", ID: "call_1", Text: "Which?\n- A\n- B\n\nWhere?", Questions: []asyncQuestion{{Title: "Which?", Options: []string{"A", "B"}}, {Title: "Where?"}}}
	paired := map[string]string{answers[0].ID: answers[0].Question}
	if source.answeredBy(paired) {
		t.Fatal("hid unanswered question")
	}
	paired[answers[1].ID] = answers[1].Question
	if !source.answeredBy(paired) {
		t.Fatal("duplicate question list")
	}
	source.Text += "\nKeep this commentary."
	if source.answeredBy(paired) {
		t.Fatal("hid commentary")
	}
	w.event("item/completed", event)
	if _, err := s.answer(context.Background(), q); err == nil || len(w.b.questions.pending(chatID, "turn")) > 0 {
		t.Fatal("replay")
	}
	msg["id"] = "desktop"
	duplicate, _ := json.Marshal(msg)
	if err := w.b.forwardDesktop(duplicate); err != nil || len(w.writes) != 2 {
		t.Fatal(err, w.writes)
	}
	w2, s2, q2 := questionFixture()
	w2.event("item/completed", event)
	w2.b.forwardDesktop(duplicate)
	q2.ItemID = q.ItemID
	q2.Answers = q.Answers
	if _, err := s2.answer(context.Background(), q2); err == nil || len(w2.writes) != 1 {
		t.Fatal("desktop won")
	}
}

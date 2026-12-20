package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var queueChanged = errors.New("This queued message changed or already started. Check the queue again.")

func (e queuedInput) revision() string {
	raw, _ := json.Marshal(e)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Replace only the plain request segment. Preserve native file context,
// image/audio parts and the original client ID used by attachment cleanup.
func (e queuedInput) queueText(replacement *string) (string, json.RawMessage, bool) {
	var parts []json.RawMessage
	if json.Unmarshal(e.Input, &parts) != nil || len(parts) == 0 || len(inputReplies(e.Input)) != 0 {
		return "", nil, false
	}
	slot := -1
	var text, prefix, suffix string
	for n, part := range parts {
		var p struct {
			Type, Text string
			Elements   []json.RawMessage `json:"text_elements"`
		}
		if json.Unmarshal(part, &p) != nil {
			return "", nil, false
		}
		switch p.Type {
		case "text":
			if slot >= 0 || len(p.Elements) != 0 {
				return "", nil, false
			}
			slot = n
			text = p.Text
			if files, body := fileContext(text); len(files) > 0 {
				end := strings.Index(text, "\n"+requestHeading+"\n") + len(requestHeading) + 2
				prefix = text[:end]
				suffix = text[end+len(body):]
				text = body
			}
		case "image", "audio", "localAudio", "localImage":
		default:
			return "", nil, false
		}
	}
	if len(text) > 64<<10 {
		return "", nil, false
	}
	if replacement == nil {
		return text, nil, true
	}
	if len(*replacement) > 64<<10 || (strings.TrimSpace(*replacement) == "" && len(parts) == 1 && slot == 0 && prefix == "") {
		return text, nil, false
	}
	if slot < 0 {
		raw, _ := json.Marshal(object{"type": "text", "text": *replacement, "text_elements": []any{}})
		parts = append([]json.RawMessage{raw}, parts...)
	} else {
		var part map[string]json.RawMessage
		if json.Unmarshal(parts[slot], &part) != nil {
			return text, nil, false
		}
		part["text"], _ = json.Marshal(prefix + *replacement + suffix)
		parts[slot], _ = json.Marshal(part)
	}
	raw, _ := json.Marshal(parts)
	return text, raw, true
}

func (s *service) queueAction(ctx context.Context, q request) (object, error) {
	if !uuid.MatchString(q.ID) || q.ItemID == "" || q.Revision == "" {
		return nil, queueChanged
	}
	recovery := q.Action == "restore" || q.Action == "discard" || q.Action == "recovery"
	write := q.Action != "view" && q.Action != "recovery"
	if write {
		if !uuid.MatchString(q.RequestID) {
			return nil, queueChanged
		}
		s.actions.Lock()
		defer s.actions.Unlock()
		if s.editing == q.ID {
			return nil, changed
		}
		if b, ok := s.rpc.(*broker); ok {
			if e := b.editReceipt.Load(); e != nil && !e.confirmed.Load() && e.thread == q.ID {
				return nil, changed
			}
		}
		if s.seen == nil {
			s.seen = map[string]time.Time{}
		}
		for id, at := range s.seen {
			if time.Since(at) > 30*time.Minute {
				delete(s.seen, id)
			}
		}
		if _, found := s.seen[q.RequestID]; found {
			return nil, queueChanged
		}
		s.seen[q.RequestID] = time.Now()
		if b, ok := s.rpc.(*broker); ok {
			defer b.broadcast(q.ID, "phone/action")
		}
	}
	if q.Action == "steer" {
		t, err := s.read(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		if t.Status.Type != "active" || (t.CanAcceptDirectInput != nil && !*t.CanAcceptDirectInput) || q.TurnID == "" {
			return nil, changed
		}
		tr, err := s.latest(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		if tr.ID != q.TurnID || tr.Status != "inProgress" {
			return nil, changed
		}
	}
	var target queuedInput
	var path string
	if recovery {
		path = recoveryPath(q.ID, q.ItemID)
		e, ok := loadRecovery(path, q.ID, q.ItemID)
		if !ok {
			return nil, queueChanged
		}
		target = e
	}
	if !recovery || q.Action == "restore" {
		var duplicate bool
		err := s.visitQueue(ctx, q.ID, func(e queuedInput) bool {
			if recovery && (e.ID == q.ItemID || e.ClientUserMessageID == target.ClientUserMessageID) {
				duplicate = true
				return false
			}
			if e.ID == q.ItemID {
				target = e
				return false
			}
			return true
		})
		if err != nil {
			return nil, err
		}
		if duplicate {
			return nil, errors.New("This message is already queued. Discard the recovery copy.")
		}
	}
	if target.ID == "" || target.revision() != q.Revision {
		return nil, queueChanged
	}
	if !write {
		m := item{ID: target.ID, Type: "userMessage", Content: target.Input}.display(1 << 20)
		if m == nil || m["clipped"] == true {
			return nil, errors.New("Open this queued message on your computer.")
		}
		text, _, ok := target.queueText(nil)
		if ok && !recovery {
			m["draft"] = text
			if a := target.attachmentsForEdit(); a != nil {
				m["editFiles"] = true
				if len(a.names) > 0 {
					m["attachments"] = a.names
				}
			}
		}
		return m, nil
	}
	p := object{"threadId": q.ID, "queuedSubmissionId": target.ID}
	switch q.Action {
	case "edit":
		var input json.RawMessage
		if len(q.Files) > 0 || len(q.RemoveAttachments) > 0 {
			var err error
			input, err = s.editQueueFiles(ctx, q, target)
			if err != nil {
				return nil, err
			}
		} else {
			var ok bool
			_, input, ok = target.queueText(&q.Text)
			if !ok {
				return nil, errors.New("Enter a message up to 64 KB or edit it on your computer.")
			}
		}
		p["input"] = input
		var r struct{ QueuedSubmission queuedInput }
		if err := s.call(ctx, "thread/queue/update", p, &r); err != nil {
			return nil, err
		}
		if r.QueuedSubmission.ID != target.ID {
			return nil, queueChanged
		}
	case "cancel", "steer":
		if q.Action == "steer" {
			path = recoveryPath(q.ID, target.ID)
			if path == "" || target.ClientUserMessageID == "" {
				return nil, queueChanged
			}
			inFlight.Store(path, true)
			defer inFlight.Delete(path)
			if err := saveRecovery(path, q.ID, target); err != nil {
				return nil, errors.New("Cannot save recovery copy. Check the queue and previous recovery copies.")
			}
			// Disk sync can take long enough for an edit on the desktop.
			// Revalidate after the save, immediately before claiming this ID.
			current := false
			err := s.visitQueue(ctx, q.ID, func(e queuedInput) bool {
				if e.ID != target.ID {
					return true
				}
				current = e.revision() == q.Revision
				return false
			})
			if err != nil || !current {
				os.Remove(path)
				if err != nil {
					return nil, err
				}
				return nil, queueChanged
			}
		}
		var r struct{ Deleted bool }
		if err := s.call(ctx, "thread/queue/delete", p, &r); err != nil {
			if path != "" {
				return nil, errors.New("Removal not confirmed. Steer was not sent. Check the queue and recovery copy.")
			}
			return nil, err
		}
		if !r.Deleted {
			if path != "" {
				os.Remove(path)
			}
			return nil, queueChanged
		}
		if q.Action == "steer" {
			args := target.submitParams(q.ID)
			args["expectedTurnId"] = q.TurnID
			var reply struct{ TurnID string }
			if err := s.call(ctx, "turn/steer", args, &reply); err != nil || reply.TurnID != q.TurnID {
				return nil, errors.New("Steer not confirmed. Check this chat before restoring the recovery copy.")
			}
		}
	case "restore":
		var reply struct{ QueuedSubmission queuedInput }
		if err := s.call(ctx, "thread/queue/add", target.submitParams(q.ID), &reply); err != nil {
			return nil, err
		}
		if reply.QueuedSubmission.ID == "" {
			return nil, queueChanged
		}
	case "discard":
	default:
		return nil, queueChanged
	}
	if path != "" && os.Remove(path) != nil {
		return nil, errors.New("Check the chat. The recovery copy could not be removed.")
	}
	if q.Action == "steer" {
		return object{"ok": true, "steerId": target.ClientUserMessageID}, nil
	}
	return object{"ok": true}, nil
}

func (e queuedInput) submitParams(thread string) object {
	p := object{"threadId": thread, "input": e.Input, "clientUserMessageId": e.ClientUserMessageID}
	if e.ResponsesAPIClientMetadata != nil {
		p["responsesapiClientMetadata"] = e.ResponsesAPIClientMetadata
	}
	return p
}

// The native queue lacks atomic steer. Save an encrypted, non-executing
// copy before claiming the entry. Only a positive delete authorizes steer.
var inFlight sync.Map

type queueRecovery struct {
	Thread string
	Entry  queuedInput
}

func recoveryPath(thread, id string) string {
	root, err := os.UserCacheDir()
	if err != nil || !uuid.MatchString(thread) || !uuid.MatchString(id) {
		return ""
	}
	return filepath.Join(root, "CoDirex", "queue-recovery", thread, id+".bin")
}
func saveRecovery(path, thread string, e queuedInput) error {
	raw, err := json.Marshal(queueRecovery{thread, e})
	if err != nil {
		return err
	}
	encrypted, err := protect(raw, true)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(encrypted); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
func loadRecovery(path, thread, id string) (queuedInput, bool) {
	if _, busy := inFlight.Load(path); busy || path == "" {
		return queuedInput{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return queuedInput{}, false
	}
	raw, err := protect(data, false)
	var r queueRecovery
	ok := err == nil && json.Unmarshal(raw, &r) == nil && r.Thread == thread && r.Entry.ID == id
	return r.Entry, ok
}
func queueRecoveries(thread string) []object {
	var result []object
	if !uuid.MatchString(thread) {
		return nil
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	files, _ := os.ReadDir(filepath.Join(root, "CoDirex", "queue-recovery", thread))
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".bin")
		if !ok {
			continue
		}
		if e, ok := loadRecovery(recoveryPath(thread, id), thread, id); ok {
			result = append(result, object{"id": id, "revision": e.revision(), "recovery": true, "text": "Review unconfirmed steer"})
		}
	}
	return result
}

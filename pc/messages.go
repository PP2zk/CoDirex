package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"
)

type entry struct {
	TurnID                     string
	Item                       item
	StartedAtMs, CompletedAtMs int64
}

// Desktop edits the first text part in place, retaining the file header and
// media. Only expose messages with a single unambiguous request body.
type editContent struct {
	body, header string
	media        []string
}

func (c editContent) sameAttachments(other editContent) bool {
	return c.header == other.header && slices.Equal(c.media, other.media)
}

func editParts(raw json.RawMessage) (editContent, bool) {
	var parts []struct{ Type, Text, Path string }
	var content editContent
	if json.Unmarshal(raw, &parts) != nil || len(inputReplies(raw)) != 0 {
		return content, false
	}
	found := false
	for _, p := range parts {
		switch p.Type {
		case "text":
			if found {
				return content, false
			}
			found = true
			files, body := fileContext(p.Text)
			content.body = body
			if len(files) > 0 {
				prefix, _, _ := strings.Cut(p.Text, "\n"+requestHeading+"\n")
				content.header = strings.TrimRight(prefix, " \t\r\n")
				// The native callback replaces text after the last heading.
				if strings.Contains("\n"+body, "\n"+requestHeading) || strings.Contains("\n"+body, "\n## My request for Codex:") {
					return content, false
				}
			} else if strings.HasPrefix(strings.TrimPrefix(p.Text, "\n"), fileHeading+"\n") {
				return content, false
			}
		case "image", "localImage", "audio", "localAudio":
			content.media = append(content.media, p.Type+":"+p.Path)
		default:
			return content, false
		}
	}
	return content, found && content.body != ""
}

// Bind removal indices to the opening item shown on the phone. Ignore
// deferred media bytes, which are not sent to Android or used for replay.
func (e entry) offerFileEdit(m object) {
	c, ok := editParts(e.Item.Content)
	if !ok || c.body != m["text"] {
		return
	}
	target := queuedInput{Input: e.Item.Content}
	if _, _, ok := target.queueText(nil); !ok {
		return
	}
	a := target.attachmentsForEdit()
	names, _ := m["attachments"].([]string)
	if a == nil || !slices.Equal(a.names, names) {
		return
	}
	raw, _ := json.Marshal([]any{e.TurnID, e.Item.ID, c.header, c.media, names})
	m["fileRevision"] = fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (e entry) editable() bool {
	if e.Item.Type != "userMessage" {
		return false
	}
	_, ok := editParts(e.Item.Content)
	return ok
}

func (s *service) listedThread(ctx context.Context, id string) (thread, error) {
	var page threadPage
	params := recentThreadParams(1)
	params["includedThreadIds"] = []string{id}
	if err := s.call(ctx, "thread/list", params, &page); err != nil {
		return thread{}, err
	}
	if len(page.Data) != 1 || page.Data[0].ID != id {
		return thread{}, fs.ErrPermission
	}
	return page.Data[0], nil
}

// Fetch the persisted item, never use the clipped preview as an edit source.
func (s *service) original(ctx context.Context, q request, t thread) (entry, object, error) {
	if !uuid.MatchString(q.ID) || q.TurnID == "" || q.ItemID == "" {
		return entry{}, nil, changed
	}
	if s.projectionHome != "" && t.ID == q.ID && len(q.ItemID) <= 1024 {
		start := time.Now()
		trace := &historyTrace{}
		probe := context.WithValue(ctx, historyTraceKey{}, trace)
		read := func() []entry {
			return projectionRows(probe, s.projectionHome, t, turn{ID: q.TurnID}, projectionTarget{itemID: q.ItemID}, nil)
		}
		rows := read()
		if trace.reason == "index_lag" || trace.reason == "file_changed" {
			select {
			case <-ctx.Done():
				return entry{}, nil, ctx.Err()
			case <-time.After(35 * time.Millisecond):
				trace.retried, trace.reason = trace.reason, ""
				rows = read()
			}
		}
		hit := len(rows) == 1 && rows[0].Item.ID == q.ItemID && (rows[0].Item.Type == "agentMessage" || rows[0].Item.Type == "userMessage")
		trace.record("message", start, hit)
		if hit {
			return rows[0].originalMessage(q)
		}
	}
	var page struct{ Data []entry }
	err := s.call(ctx, "thread/items/read", object{"threadId": q.ID, "turnId": q.TurnID, "itemIds": []string{q.ItemID}, "deferImages": true}, &page)
	if err != nil {
		return entry{}, nil, err
	}
	if len(page.Data) != 1 {
		return entry{}, nil, changed
	}
	return page.Data[0].originalMessage(q)
}

func (e entry) originalMessage(q request) (entry, object, error) {
	m := e.Item.display(1 << 20)
	if e.TurnID != q.TurnID || e.Item.ID != q.ItemID || m == nil || (m["role"] != "user" && m["role"] != "assistant") {
		return entry{}, nil, changed
	}
	if m["clipped"] == true {
		return entry{}, nil, errors.New("Message exceeds 1 MiB. Open it on your computer.")
	}
	m["originalHash"] = fmt.Sprintf("%x", sha256.Sum256([]byte(m["text"].(string))))
	if q.Action == "edit" {
		e.offerFileEdit(m)
	}
	return e, m, nil
}

func (s *service) message(ctx context.Context, q request) (object, error) {
	if q.Action == "edit" && s.projectionHome != "" {
		t, err := s.read(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		if rows := projectedOpening(ctx, s.projectionHome, t, q.TurnID); len(rows) == 1 && rows[0].Item.ID == q.ItemID {
			_, m, err := rows[0].originalMessage(q)
			return m, err
		}
	}
	var t thread
	if q.Action == "copy" && s.projectionHome != "" && uuid.MatchString(q.ID) {
		// Archived or unlisted messages still use the native read.
		t, _ = s.listedThread(ctx, q.ID)
	}
	_, m, err := s.original(ctx, q, t)
	return m, err
}

// Reverting removes the target turn too. Never discard earlier input from
// the same turn, or guess a rollback count from a partial mobile page.
func (s *service) validateEdit(ctx context.Context, q request, t thread) error {
	if !uuid.MatchString(q.ID) || q.TurnID == "" || q.ItemID == "" || q.HeadID == "" {
		return changed
	}
	var first struct{ Data []entry }
	q.trace.mark("index")
	owner, _ := s.rpc.(*broker)
	home := owner != nil && owner.standalone
	// Only the CLI owner needs full media for the replacement input.
	if !home {
		first.Data = projectedOpening(ctx, s.projectionHome, t, q.TurnID)
	}
	if len(first.Data) == 0 {
		q.trace.mark("native")
		if err := s.call(ctx, "thread/items/list", object{"threadId": q.ID, "turnId": q.TurnID, "sortDirection": "asc", "limit": 1, "deferImages": !home}, &first); err != nil {
			return err
		}
	}
	if len(first.Data) != 1 || first.Data[0].Item.ID != q.ItemID || first.Data[0].TurnID != q.TurnID {
		return errors.New("Only the opening message of a turn can be edited.")
	}
	// The opening entry already includes the original unabridged text.
	e, m, err := first.Data[0].originalMessage(q)
	if err != nil {
		return err
	}
	content, ok := editParts(e.Item.Content)
	if e.Item.Type != "userMessage" || !ok || content.body != m["text"] || m["originalHash"] != q.OriginalHash {
		return changed
	}
	if len(q.RemoveAttachments) > 0 || len(q.Files) > 0 {
		if q.Revision == "" || m["fileRevision"] != q.Revision || q.receipt == nil {
			return changed
		}
		if q.receipt.plan == nil {
			plan, err := s.prepareFiles(ctx, q, queuedInput{Input: e.Item.Content, ClientUserMessageID: e.Item.ClientID})
			if err != nil {
				return err
			}
			q.receipt.plan = plan
		}
	}
	if r := q.receipt; r != nil {
		if home {
			if t.HistoryMode != "paginated" {
				return errors.New("CLI editing requires paginated history.")
			}
			target := queuedInput{Input: e.Item.Content, ClientUserMessageID: e.Item.ClientID}
			if r.plan == nil {
				_, raw, ok := target.queueText(&q.Text)
				if !ok {
					return errors.New("Cannot safely replace this message.")
				}
				r.homeInput = raw
				r.homeClient = target.ClientUserMessageID
			} else {
				r.homeInput, err = r.plan.apply(target.Input)
				if err != nil {
					return err
				}
			}
		}
		if r.original == nil {
			r.original = &content
		} else if !r.original.sameAttachments(content) {
			return changed
		}
	}
	// Check again after reading the opening so a concurrent turn cannot be discarded.
	q.trace.mark("head")
	current, err := s.latest(ctx, q.ID)
	if err != nil {
		return err
	}
	if current.ID != q.HeadID || current.Status == "inProgress" {
		return changed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func (t thread) acceptsEdit() bool {
	return (t.Status.Type == "idle" || t.Status.Type == "notLoaded") &&
		(t.CanAcceptDirectInput == nil || *t.CanAcceptDirectInput)
}

// A mounted transcript may still be showing cached rows during thread/resume.
// Wait only for this desktop thread, within the original action deadline.
func (s *service) readyForEdit(ctx context.Context, q request, b *broker) (thread, error) {
	if b == nil {
		return s.read(ctx, q.ID)
	}
	// Leave time on the desktop pipe for discovery and validation.
	wait, cancel := context.WithTimeout(ctx, pipeTimeout-editDiscoveryTimeout)
	defer cancel()
	waiting := false
	for {
		if !b.residency.resuming(q.ID) {
			t, err := s.read(ctx, q.ID)
			if err != nil {
				return t, err
			}
			if t.Status.Type != "notLoaded" && !b.residency.resuming(q.ID) {
				if waiting {
					q.trace.mark("resumeReady")
				}
				return t, nil
			}
		}
		if !waiting {
			q.trace.mark("waitResume")
			waiting = true
		}
		select {
		case <-wait.Done():
			q.trace.mark("resumeTimeout")
			return thread{}, editorLoading
		case <-time.After(75 * time.Millisecond):
		}
	}
}

func (s *service) replaceFrom(ctx context.Context, q request, initial thread) error {
	expires := time.Now().Add(editTimeout)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(expires) {
		expires = deadline
	}
	receipt := &editReceipt{trace: q.trace, settings: q.Settings, thread: q.ID, target: q.TurnID, head: q.HeadID, text: q.Text}
	receipt.done, receipt.expired = make(chan struct{}), make(chan struct{})
	q.receipt = receipt
	check := func(t thread) error {
		if !t.acceptsEdit() {
			return changed
		}
		return s.validateEdit(ctx, q, t)
	}
	if err := check(initial); err != nil {
		if ctx.Err() != nil {
			return errors.New("Timed out checking the original message. No edit was submitted.")
		}
		return err
	}
	if s.editor == nil {
		return noEditor
	}
	s.seen[q.RequestID] = time.Now()
	// Keep the desktop editor exclusive without blocking Stop or Send in
	// unrelated chats while a long transcript is loading.
	s.editing = q.ID
	s.actions.Unlock()
	defer func() { s.actions.Lock(); s.editing = "" }()
	b, _ := s.rpc.(*broker)
	q.trace.mark("find")
	err := s.editor(ctx, q, func() error {
		q.trace.mark("recheck")
		t, err := s.readyForEdit(ctx, q, b)
		if err != nil {
			return err
		}
		if q.Settings != nil && (t.ModelProvider != initial.ModelProvider || t.HistoryMode != initial.HistoryMode) {
			return changed
		}
		if err := check(t); err != nil {
			if ctx.Err() != nil {
				return errors.New("Final message check timed out. No edit was submitted.")
			}
			return err
		}
		if b != nil {
			if b.residency.resuming(q.ID) {
				q.trace.mark("resumeDuringCheck")
				return editorLoading
			}
			q.trace.mark("submit")
			b.editReceipt.Store(receipt)
			s.editResults.Store(q.RequestID, receipt)
		}
		return nil
	})
	if b != nil && b.editReceipt.Load() == receipt {
		if err == nil && receipt.plan != nil && !receipt.confirmed.Load() {
			err = uncertainEdit
		}
		if err == nil {
			receipt.confirm()
		}
		if !errors.Is(err, uncertainEdit) || receipt.confirmed.Load() {
			b.editReceipt.CompareAndSwap(receipt, nil)
		}
		requestID := q.RequestID
		// The phone and any status query share one deadline.
		time.AfterFunc(time.Until(expires), func() {
			s.editResults.Delete(requestID)
			close(receipt.expired)
		})
		if b.editReceipt.Load() == receipt {
			// A native revert already in flight cannot be cancelled. Preserve
			// the previous 32s safety bound for matching its replacement so
			// late starts do not silently lose attachments or model settings.
			// This guard never extends the HTTP wait or submits another edit.
			guard := expires
			if receipt.plan != nil || receipt.settings != nil {
				guard = guard.Add(32*time.Second - editTimeout)
			}
			time.AfterFunc(time.Until(guard), func() {
				b.editReceipt.CompareAndSwap(receipt, nil)
			})
		}
	}
	if errors.Is(err, uncertainEdit) && receipt.confirmed.Load() {
		return nil
	}
	return err
}

// In a standalone home this broker owns the CLI. Desktop sessions must keep
// using their renderer to coordinate the same two operations.
func (b *broker) editHome(ctx context.Context, q request, check func() error) error {
	if !b.standalone || q.receipt == nil {
		return noEditor
	}
	if err := check(); err != nil {
		return err
	}
	r := q.receipt
	if len(r.homeInput) == 0 {
		return changed
	}
	defer func() { r.homeInput = nil }()
	p := object{"threadId": q.ID, "turnTrigger": "edit_user_message", "clientUserMessageId": q.RequestID, "input": r.homeInput}
	q.Settings.apply(p)
	var reverted struct{ Thread thread }
	q.trace.mark("revert")
	if err := b.call(ctx, "thread/revert", object{"threadId": q.ID, "beforeTurnId": q.TurnID}, &reverted); err != nil {
		if ctx.Err() != nil {
			return uncertainEdit
		}
		return err
	}
	q.trace.mark("revertReply")
	if reverted.Thread.ID != q.ID {
		return uncertainEdit
	}
	// Revert can unload the old thread. Reacquire the new history and its actual access metadata before starting.
	if !reverted.Thread.acceptsEdit() {
		return uncertainEdit
	}
	var resumed struct{ Thread thread }
	if err := b.call(ctx, "thread/resume", object{"threadId": q.ID, "excludeTurns": true}, &resumed); err != nil || resumed.Thread.ID != q.ID || resumed.Thread.Status.Type != "idle" {
		return uncertainEdit
	}
	var started struct{ Turn turn }
	q.trace.mark("start")
	if err := b.call(ctx, "turn/start", p, &started); err != nil || started.Turn.ID == "" || started.Turn.ID == q.HeadID || started.Turn.ID == q.TurnID || (started.Turn.Status != "inProgress" && started.Turn.Status != "completed") {
		return uncertainEdit
	}
	q.trace.mark("startReply")
	if r.plan != nil {
		r.plan.bindPreviews(q.ID, q.RequestID)
	} else if r.original.header != "" {
		(&filePlan{client: r.homeClient, text: r.original.header + "\n" + requestHeading + "\n" + q.Text + "\n"}).bindPreviews(q.ID, q.RequestID)
	}
	r.confirm()
	return nil
}

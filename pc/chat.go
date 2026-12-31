package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type rpc interface {
	call(context.Context, string, object, any) error
	live(string, string) object
}
type service struct {
	transfers     transferStore
	workspaceBase string
	rpc
	questionPipe   string
	editor         func(context.Context, request, func() error) error
	history        turnCache
	decisions      sync.Map // latest verified completion decision per thread
	recentTimes    sync.Map // validated history leaf -> last available Sent/Completed time
	activities     activityCache
	projectionHome string
	projects       projectCache
	actions        sync.Mutex
	resetting      sync.Mutex
	editing        string
	editResults    sync.Map // request ID -> short-lived edit receipt
	seen           map[string]time.Time
}
type receipt struct {
	Revision    string
	FirstUnread *struct{ Type, TurnID string }
}

func (r receipt) unread() bool {
	return r.FirstUnread != nil && (r.FirstUnread.Type == "turn" || r.FirstUnread.Type == "threadStart")
}

type request struct {
	phoneReads                                          bool
	ProjectID                                           string
	Profile, PreviousProfile                            string
	Settings                                            *turnSettings
	SettingsProvider                                    string
	receipt                                             *editReceipt
	trace                                               *editTrace
	Queued, Large, Video                                bool
	ImageIndex                                          int
	Revision                                            string
	Answers                                             map[string]string
	Files                                               []upload
	RemoveAttachments                                   []int
	ID, Cursor, Search, Action, TurnID, Text, RequestID string
	ItemID, HeadID, OriginalHash                        string
}
type thread struct {
	activityMs                                         int64
	ConfigProfile                                      string `json:"-"`
	Cwd                                                string
	ReasoningEffort, ServiceTier                       string
	Path, HistoryMode, CLIVersion                      string
	ID, Name, Preview, Model, ModelProvider, ProjectID string
	Receipt                                            receipt
	UpdatedAt                                          int64
	Status                                             struct {
		Type        string
		ActiveFlags []string
	}
	CanAcceptDirectInput *bool
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
func (t thread) title() string {
	title := strings.TrimSpace(t.Name)
	if title == "" {
		title = strings.Join(strings.Fields(t.Preview), " ")
	}
	if title == "" {
		title = "Untitled chat"
	}
	return title
}
func (t thread) displayTitle() string {
	title := t.title()
	if len(title) > 240 {
		if suffix := branchSuffix.FindString(title); suffix != "" && len(suffix) < 240 {
			return clip(strings.TrimSuffix(title, suffix), 240-len(suffix)) + suffix
		}
	}
	return clip(title, 240)
}

func (t thread) view() object {
	status := t.Status.Type
	row := object{"id": t.ID, "title": t.displayTitle(), "updatedAt": t.UpdatedAt}
	if status == "active" {
		flags := t.Status.ActiveFlags
		row["activeFlags"] = flags
		if slices.Contains(flags, "waitingOnApproval") {
			status = "waitingOnApproval"
		} else if slices.Contains(flags, "waitingOnUserInput") {
			status = "waitingOnUserInput"
		}
	}
	row["status"] = status
	if t.CanAcceptDirectInput != nil {
		row["canAcceptDirectInput"] = *t.CanAcceptDirectInput
	}
	return row
}
func (s *service) list(ctx context.Context, q request) (object, error) {
	return s.listSince(ctx, q, 0)
}

type threadPage struct {
	Data       []thread
	ReadStates map[string]receipt
	NextCursor *string
}

// Match Desktop Recent across account switches.
func recentThreadParams(limit int) object {
	return object{
		"sortKey": "updated_at", "limit": limit, "useStateDbOnly": true,
		"archived": false, "modelProviders": []string{}, "sourceKinds": []string{},
	}
}

// Desktop searchTerm is case-sensitive. Filter local indexed titles
// before resolving projects and unread turns. Keep desktop cursors opaque.
func (s *service) threadPage(ctx context.Context, q request) (threadPage, error) {
	const size = 40
	p := recentThreadParams(size)
	if q.Cursor != "" {
		p["cursor"] = q.Cursor
	}
	var result threadPage
	term := strings.TrimSpace(q.Search)
	if term == "" {
		err := s.call(ctx, "thread/list", p, &result)
		return result, err
	}
	match, err := regexp.Compile("(?i)" + regexp.QuoteMeta(term))
	if err != nil {
		return result, errors.New("Invalid search text.")
	}
	result.ReadStates = make(map[string]receipt)
	seen := map[string]bool{q.Cursor: true}
	for {
		var page threadPage
		if err := s.call(ctx, "thread/list", p, &page); err != nil {
			return threadPage{}, err
		}
		for _, t := range page.Data {
			if match.MatchString(t.title()) {
				result.Data = append(result.Data, t)
				result.ReadStates[t.ID] = page.ReadStates[t.ID]
			}
		}
		next := page.NextCursor
		if next == nil || *next == "" {
			return result, nil
		}
		if seen[*next] {
			return threadPage{}, errors.New("Desktop repeated a search cursor.")
		}
		// Finish the source page so Show more never skips a match.
		if len(result.Data) >= size {
			result.NextCursor = next
			return result, nil
		}
		seen[*next] = true
		p["cursor"] = *next
	}
}

// Phones with local read tracking need the latest completion even after a
// desktop receipt. Only notification snapshots apply a reconnect cutoff.
func (s *service) listSince(ctx context.Context, q request, since int64) (object, error) {
	var revision uint64
	if b, ok := s.rpc.(*broker); ok {
		revision = b.sessionRevision.Load()
	}
	fetch := s.threadPage
	if since == 0 {
		fetch = s.recentPage
	}
	res, err := fetch(ctx, q)
	if err != nil {
		return nil, err
	}
	var names map[string]string
	if since == 0 && slices.ContainsFunc(res.Data, func(t thread) bool { return t.ProjectID != "" }) {
		names = s.projectNames(ctx)
	}
	rows := make([]object, 0, len(res.Data))
	for _, t := range res.Data {
		row := t.view()
		if since == 0 && s.projectionHome != "" {
			row["updatedAt"] = t.activityMs / 1000
			row["activityAtMs"] = t.activityMs
		}
		if b, ok := s.rpc.(*broker); ok && t.Status.Type == "active" {
			b.attachAttention(row, t)
		}
		row["projectName"] = names[t.ProjectID]
		state := res.ReadStates[t.ID]
		eligible := q.phoneReads || state.unread()
		if since > 0 {
			eligible = t.UpdatedAt == 0 || t.UpdatedAt >= since
		}
		if eligible && (t.Status.Type == "idle" || t.Status.Type == "notLoaded") {
			last, err := s.latest(ctx, t.ID)
			if err == nil && last.Status == "completed" && last.CompletedAt > since {
				if s.silentTurn(t, last.ID) {
					row["silentTurn"] = last.ID
					rows = append(rows, row)
					continue
				}
				row["completion"] = last.ID
				if !q.phoneReads && since == 0 && state.FirstUnread.Type == "threadStart" {
					row["unreadFromStart"] = true
					row["revision"] = state.Revision
				}
				row["completedAt"] = last.CompletedAt
			}
		}
		rows = append(rows, row)
	}
	return object{"data": rows, "sessionRevision": revision, "nextCursor": res.NextCursor, "serverTime": time.Now().Unix()}, nil
}

type item struct {
	ExitCode                                               *int
	Success                                                *bool
	Error                                                  json.RawMessage
	Path, Name, Kind                                       string
	ContentItems, Output, Result                           json.RawMessage
	Phase, Server, Namespace                               string
	Questions                                              []asyncQuestion
	ID, ClientID, Type, Text, Tool, Status, Command, Query string
	Content, Action                                        json.RawMessage
	Changes                                                []fileUpdate
}

// Android shows just the first line until the tool is expanded.
func (i item) webSearchText() string {
	var a struct {
		Type, Query, URL, Pattern string
		Queries                   []string
	}
	lines := []string{"Web search"}
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" {
			lines = append(lines, v)
		}
	}
	if json.Unmarshal(i.Action, &a) == nil {
		switch a.Type {
		case "search":
			for _, q := range a.Queries {
				add(q)
			}
			if len(lines) == 1 {
				add(a.Query)
			}
		case "open_page", "openPage":
			add(a.URL)
		case "find_in_page", "findInPage":
			if strings.TrimSpace(a.Pattern) != "" {
				add("Find: " + a.Pattern)
			}
			add(a.URL)
		}
	}
	if len(lines) == 1 {
		add(i.Query)
	}
	if len(lines) == 1 {
		add("No search details available.")
	}
	return strings.Join(lines, "\n")
}

func (i item) message() object { return i.display(48 << 10) }
func (i item) failedTool() bool {
	switch i.Type {
	case "commandExecution":
		return i.ExitCode != nil && *i.ExitCode != 0
	case "dynamicToolCall":
		return i.Success != nil && !*i.Success
	case "mcpToolCall":
		var result struct{ IsError bool }
		return (len(i.Error) != 0 && string(i.Error) != "null") ||
			(json.Unmarshal(i.Result, &result) == nil && result.IsError)
	}
	return false
}

func (i item) display(limit int) object {
	if media := i.viewedMedia(); len(media) > 0 {
		names := make([]string, len(media))
		var clips []int
		for n, m := range media {
			names[n] = m.name
			if m.video {
				clips = append(clips, n)
			}
		}
		return object{"id": i.ID, "role": "media", "attachments": names, "videos": clips}
	}
	role, text := "tool", ""
	var attachments []string
	var photos, videos []int
	var replies []questionReply
	switch i.Type {
	case "userMessage":
		role = "user"
		var parts []string
		var partsIn []inputPart
		if json.Unmarshal(i.Content, &partsIn) != nil {
			return object{"id": i.ID, "role": "system", "text": "Open this message on the computer."}
		}
		files, parts := messageFiles(partsIn)
		for n, file := range files {
			attachments = append(attachments, file.name)
			if file.photo {
				photos = append(photos, n)
			} else if file.desktopVideo() {
				videos = append(videos, n)
			}
		}
		text = strings.Join(parts, "\n")
		if replies = inputReplies(i.Content); len(replies) > 0 {
			var answers []string
			for _, r := range replies {
				answers = append(answers, r.Question+"\n"+r.Answer)
			}
			text = strings.Join(answers, "\n\n")
		}
	case "agentMessage", "plan":
		role = "assistant"
		text = i.Text
	case "commandExecution":
		text = clip(strings.Join(strings.Fields(i.Command), " "), 200)
	case "fileChange":
		if len(i.Changes) > 0 {
			text = fmt.Sprintf("Files (%d) · %s", len(i.Changes), i.Changes[0].Path)
		}
	case "mcpToolCall", "dynamicToolCall", "collabAgentToolCall":
		text = i.Tool
	case "webSearch":
		text = i.webSearchText()
	default:
		return nil
	}
	if text == "" && len(attachments) == 0 {
		return nil
	}
	m := object{"id": i.ID, "role": role, "text": clip(text, limit)}
	if i.Type == "agentMessage" && i.Phase == "commentary" && len(text) <= limit {
		if title := browserHeadline(text); title != "" {
			m["text"] = title
			m["browserComplete"] = true
		}
	}
	if (i.Type == "mcpToolCall" && (i.Server == "cua_repl" || i.Server == "mcp__cua_repl")) ||
		(i.Type == "dynamicToolCall" && (i.Namespace == "mcp__cua_repl" || i.Tool == "mcp__cua_repl__js")) {
		m["browserCall"] = true
	}
	if len(replies) > 0 && len(text) <= limit {
		m["questionReplies"] = replies
	}
	if role == "tool" {
		m["toolStatus"] = i.Status
		if i.failedTool() {
			m["toolFailed"] = true
		}
	}
	if len(attachments) > 0 {
		m["attachments"] = attachments
		if len(videos) > 0 {
			m["videos"] = videos
		}
		if len(photos) > 0 {
			m["photos"] = photos
		}
	}
	if len(text) > limit {
		m["clipped"] = true
	}
	return m
}

var uuid = regexp.MustCompile("^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$")

func (s *service) read(ctx context.Context, id string) (thread, error) {
	var r struct {
		Thread    thread
		ReadState receipt
	}
	if !uuid.MatchString(id) {
		return thread{}, errors.New("Invalid chat ID.")
	}
	err := s.call(ctx, "thread/read", object{"threadId": id}, &r)
	if err == nil && r.Thread.ID != id {
		err = errors.New("Desktop returned a different chat.")
	}
	r.Thread.Receipt = r.ReadState
	return r.Thread, err
}

type turn struct {
	RootTurnID  string
	CompletedAt int64
	ID, Status  string
	Error       *struct{ Message string }
}

func (s *service) latest(ctx context.Context, id string) (turn, error) {
	var r struct{ Data []turn }
	err := s.call(ctx, "thread/turns/list", object{"threadId": id, "limit": 1, "sortDirection": "desc", "itemsView": "notLoaded"}, &r)
	if err != nil || len(r.Data) == 0 {
		return turn{}, err
	}
	return r.Data[0], nil
}

type queuedInput struct {
	ResponsesAPIClientMetadata map[string]string
	ID, ClientUserMessageID    string
	Input                      json.RawMessage
}

func (s *service) visitQueue(ctx context.Context, id string, visit func(queuedInput) bool) error {
	p := object{"threadId": id, "limit": 100}

	seen := make(map[string]bool)
	for {
		var page struct {
			Data       []queuedInput
			NextCursor string
		}
		if err := s.call(ctx, "thread/queue/list", p, &page); err != nil {
			return err
		}
		for _, entry := range page.Data {
			if !visit(entry) {
				return nil
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		if seen[page.NextCursor] {
			return errors.New("Repeated queue cursor.")
		}
		seen[page.NextCursor] = true
		p["cursor"] = page.NextCursor
	}
}

// Keep desktop execution order. Only send the same display fields as history.
func (s *service) queuedMessages(ctx context.Context, id string) ([]object, error) {
	messages := []object{}
	err := s.visitQueue(ctx, id, func(entry queuedInput) bool {
		m := item{ID: entry.ID, Type: "userMessage", Content: entry.Input}.message()
		if m == nil {
			m = object{"id": entry.ID, "text": "Open this message on the computer."}
		}
		m["revision"] = entry.revision()
		if names, ok := m["attachments"].([]string); ok {
			addFilePreviews(m, id, entry.Input)
			m["caption"] = m["text"]
			m["text"] = strings.TrimSpace(strings.Join(names, " · ") + "\n" + m["text"].(string))
		}
		messages = append(messages, m)
		return true
	})
	return messages, err
}

// Item cursors stay local to a turn. Only turn cursors reach the phone.
func (s *service) appendTurn(ctx context.Context, id, turnID string, opening *string, observe ...func(item)) ([]object, error) {
	return s.readTurnItems(ctx, id, turnID, opening, nil, nil, observe...)
}

func (s *service) readTurnItems(ctx context.Context, id, turnID string, opening *string, indexed []entry, preview func([]object), observe ...func(item)) ([]object, error) {
	var msgs []object
	if turnID == "" {
		return nil, changed
	}
	p := object{"threadId": id, "turnId": turnID, "limit": 100, "sortDirection": "desc", "deferImages": true}
	if preview != nil {
		p["limit"] = 16
	}
	// Pages run newest first. Only the first raw item can be edited,
	// including when an earlier item is omitted from the mobile view.
	answered := map[string]string{}
	var candidate object
	seen := map[string]bool{}
	for {
		var page struct {
			Data       []entry
			NextCursor string
		}
		if indexed != nil {
			page.Data = indexed
		} else if err := s.call(ctx, "thread/items/list", p, &page); err != nil {
			return nil, err
		}
		for _, e := range page.Data {
			if e.TurnID != turnID {
				return nil, changed
			}
			for _, visit := range observe {
				visit(e.Item)
			}
			if opening != nil {
				*opening = e.Item.Type
			}
			if candidate != nil {
				delete(candidate, "editable")
				candidate = nil
			}
			if e.Item.answeredBy(answered) {
				continue
			}
			if m := e.Item.message(); m != nil {
				if replies, ok := m["questionReplies"].([]questionReply); ok {
					for _, r := range replies {
						answered[r.ID] = r.Question
					}
				}
				m["sourceTurn"] = e.TurnID
				if m["role"] == "user" {
					if e.Item.ClientID != "" {
						m["clientId"] = e.Item.ClientID
					}
					addFilePreviews(m, id, e.Item.Content)
					m["timeMs"] = e.StartedAtMs
					candidate = m
					m["editable"] = e.editable() && e.TurnID != ""
					if m["editable"] == true {
						e.offerFileEdit(m)
					}
				} else if e.Item.Type == "agentMessage" && (e.Item.Phase == "final_answer" || e.Item.Phase == "") {
					m["replyPhase"] = e.Item.Phase
					m["timeMs"] = e.CompletedAtMs
				}
				msgs = append(msgs, m)
			}
		}

		if page.NextCursor == "" {
			return msgs, nil
		}
		if preview != nil {
			if len(msgs) > 0 {
				preview(msgs)
			}
			preview = nil
			p["limit"] = 100
		}
		if seen[page.NextCursor] {
			return nil, errors.New("Repeated item cursor.")
		}
		seen[page.NextCursor] = true
		p["cursor"] = page.NextCursor
	}
}

func (s *service) chat(ctx context.Context, q request) (object, error) {
	return s.chatPage(ctx, q, false)
}

// A slice advances exactly one desktop cursor. Old clients keep their 5/10 pages.
func (s *service) chatPage(ctx context.Context, q request, single bool) (object, error) {
	return s.chatSnapshot(ctx, q, single, nil, nil)
}

func (s *service) chatSnapshot(ctx context.Context, q request, single bool, sendPreview func(object), hint **activityHint) (object, error) {
	t, err := s.read(ctx, q.ID)
	if err != nil {
		return nil, err
	}
	view := t.view()
	view["turnId"] = ""
	view["uploads"] = true
	view["videoFrames"] = true
	view["photoPreviews"] = true
	view["documentPreviews"] = true
	view["queued"] = 0
	p := object{"threadId": q.ID, "itemsView": "notLoaded", "sortDirection": "desc", "limit": 5}
	if q.Cursor != "" {
		p["limit"] = 10
		p["cursor"] = q.Cursor
	}
	if single {
		p["limit"] = 1
	}
	var turns struct {
		Data       []turn
		NextCursor *string
	}
	if err := s.call(ctx, "thread/turns/list", p, &turns); err != nil {
		return nil, err
	}
	view["turnPaging"] = true
	// Include the newest completed turn in each descending slice, even behind a running head.
	for _, tr := range turns.Data {
		if tr.Status == "completed" && tr.ID != "" && tr.CompletedAt > 0 {
			if s.silentTurn(t, tr.ID) {
				view["silentTurn"] = tr.ID
			} else {
				view["completion"], view["completedAt"] = tr.ID, tr.CompletedAt
			}
			break
		}
	}
	if single {
		view["slice"] = true
		if len(turns.Data) > 0 {
			view["sliceId"] = turns.Data[0].ID
			view["sliceStatus"] = turns.Data[0].Status
		}
	}
	var last turn
	if q.Cursor == "" {
		if len(turns.Data) > 0 {
			last = turns.Data[0]
		}
		view["headId"] = last.ID
		view["modelProvider"] = t.ModelProvider
		view["desktopSettings"] = s.desktopSettings(t)
		if b, ok := s.rpc.(*broker); ok {
			b.attachSuggestion(s.questionPipe, view, t, last)
			view["approvals"] = b.approvals.pending(q.ID, last.ID)
			if t.Status.Type != "notLoaded" {
				view["permissionMode"] = b.permissionMode(t.ID)
			}
		}
		view["canEdit"] = t.acceptsEdit() && last.ID != "" && last.Status != "inProgress"
		if t.ProjectID != "" {
			view["projectName"] = s.projectNames(ctx)[t.ProjectID]
		}

		if last.Status == "interrupted" && (t.Status.Type == "idle" || t.Status.Type == "notLoaded") {
			view["resumeId"] = last.ID
		}
		if t.Status.Type == "active" && last.Status == "inProgress" {
			view["turnId"] = last.ID
		}
		if t.Status.Type == "active" || t.Status.Type == "idle" {
			if queue, err := s.queuedMessages(ctx, q.ID); err == nil {
				view["queued"] = len(queue)
				view["queue"] = append(queue, queueRecoveries(q.ID)...)
			} else {
				view["queueUnavailable"] = true
			}
		}
	}
	msgs := []object{}
	for _, tr := range turns.Data {
		var preview func([]object)
		if single && sendPreview != nil && q.Cursor == "" && tr.Status == "inProgress" && view["turnId"] == tr.ID {
			preview = func(part []object) {
				frame := maps.Clone(view)
				rows := make([]object, len(part))
				for i, row := range part {
					m := maps.Clone(row)
					delete(m, "editable")
					rows[len(part)-1-i] = m
				}
				markFinal(rows, tr)
				if delta := s.live(q.ID, tr.ID); delta != nil {
					for _, m := range rows {
						if m["role"] == "assistant" && m["id"] == delta["id"] {
							m["streaming"] = true
						}
					}
				}
				s.activities.attach(q.ID, rows)
				frame["messages"] = browserCaptions(rows)
				frame["previewOnly"] = true
				frame["nextCursor"] = turns.NextCursor
				if b, ok := s.rpc.(*broker); ok {
					frame["questions"] = b.questions.pending(q.ID, tr.ID)
					frame["compacting"] = b.compacting(q.ID, tr.ID)
				}
				sendPreview(frame)
			}
		}
		part, e := s.turnMessages(ctx, t, tr, preview)
		if e != nil {
			return nil, e
		}
		if part.emptyHead != nil && single && hint != nil && view["turnId"] == tr.ID {
			view["verifiedEmptyHead"] = part.emptyHead
		}
		if part.silent && view["completion"] == tr.ID {
			delete(view, "completion")
			delete(view, "completedAt")
			view["silentTurn"] = tr.ID
		}
		if hint != nil && tr.ID == last.ID && view["turnId"] == last.ID && view["status"] == "active" && t.ModelProvider == "openai" && (t.CanAcceptDirectInput == nil || *t.CanAcceptDirectInput) {
			*hint = part.activity
		}
		if single && part.opening != "" {
			view["opensWithUser"] = part.opening == "userMessage"
		}
		if changes := s.summary(q.ID, tr.ID, part.changes); changes != nil {
			if tr.Status == "inProgress" && tr.ID == last.ID {
				view["changes"] = changes
			} else {
				// Keep the cached messages immutable when a later snapshot wins.
				part.messages = slices.Clone(part.messages)
				for i, m := range part.messages {
					if m["finalReply"] == true {
						part.messages[i] = maps.Clone(m)
						part.messages[i]["changes"] = changes
						break
					}
				}
			}
		}
		msgs = append(msgs, part.messages...)
	}
	slices.Reverse(msgs)
	if last.Status == "inProgress" {
		if b, ok := s.rpc.(*broker); ok && b.compacting(q.ID, last.ID) {
			view["compacting"] = true
		}
		if delta := s.live(q.ID, last.ID); delta != nil {
			idx := slices.IndexFunc(msgs, func(m object) bool { return m["id"] == delta["id"] && m["sourceTurn"] == last.ID })
			if idx < 0 {
				msgs = append(msgs, delta)
			} else if msgs[idx]["role"] == "assistant" {
				msgs[idx]["streaming"] = true
			}
		}
	}
	if last.Status == "failed" || last.Status == "interrupted" {
		text := "Turn " + last.Status + "."
		if last.Error != nil {
			text += " " + clip(last.Error.Message, 800)
		}
		msgs = append(msgs, object{"id": "status-" + last.ID, "role": "system", "text": text})
	}
	if last.Status == "completed" && t.Receipt.unread() &&
		slices.ContainsFunc(msgs, func(m object) bool { return m["sourceTurn"] == last.ID && m["role"] == "assistant" }) {
		view["revision"] = t.Receipt.Revision
	}
	if b, ok := s.rpc.(*broker); ok && q.Cursor == "" && last.Status == "inProgress" {
		view["questions"] = b.questions.pending(q.ID, last.ID)
	}
	if hint != nil && *hint != nil {
		approvals, _ := view["approvals"].([]approvalCard)
		questions, _ := view["questions"].([]prompt)
		if len(approvals) > 0 || len(questions) > 0 || view["compacting"] == true || (len(msgs) > 0 && msgs[len(msgs)-1]["streaming"] == true) {
			*hint = nil
		}
	}
	s.activities.attach(q.ID, msgs)
	view["messages"] = browserCaptions(msgs)
	view["nextCursor"] = turns.NextCursor
	return view, nil
}

var changed = errors.New("This turn changed on the computer. Refresh the chat and try again.")

func (s *service) action(ctx context.Context, q request) (object, error) {
	if !uuid.MatchString(q.RequestID) {
		return nil, errors.New("Missing request ID.")
	}
	if q.Action == "edit" && (q.ItemID == "" || q.OriginalHash == "" || q.HeadID == "") {
		return nil, changed
	}
	if q.Action == "edit" && strings.TrimSpace(q.Text) == "" {
		return nil, errors.New("Enter a message to edit this turn.")
	}
	if len(q.Files) > 0 && q.Action != "edit" && q.Action != "send" && q.Action != "steer" && q.Action != "queue" {
		return nil, errors.New("Attachments require a new message.")
	}
	if q.Action != "stop" && q.Action != "resume" && ((strings.TrimSpace(q.Text) == "" && len(q.Files) == 0) || len(q.Text) > 64<<10) {
		return nil, errors.New("Enter a message up to 64 KB.")
	}
	switch q.Action {
	case "send":
		if q.TurnID != "" {
			return nil, changed
		}
	case "stop", "queue", "steer", "resume", "edit":
		if q.TurnID == "" {
			return nil, changed
		}
	default:
		return nil, errors.New("Unsupported chat action.")
	}
	s.actions.Lock()
	defer s.actions.Unlock()
	if s.editing != "" && (q.Action == "edit" || s.editing == q.ID) {
		return nil, errors.New("A desktop edit is pending. Wait for it to finish.")
	}
	if b, ok := s.rpc.(*broker); ok {
		if e := b.editReceipt.Load(); e != nil && !e.confirmed.Load() && (q.Action == "edit" || q.ID == e.thread && q.Action != "stop") {
			return nil, errors.New("Checking the previous desktop edit. Wait for confirmation before retrying.")
		}
	}
	if s.seen == nil {
		s.seen = make(map[string]time.Time)
	}
	for key, at := range s.seen {
		if time.Since(at) > 30*time.Minute {
			delete(s.seen, key)
		}
	}
	if _, found := s.seen[q.RequestID]; found {
		return nil, errors.New("Already submitted. Check the chat before retrying.")
	}
	q.trace.mark("read")
	t, err := s.read(ctx, q.ID)
	if err != nil {
		return nil, err
	}
	if err := s.validateSettings(ctx, t, q); err != nil {
		return nil, err
	}
	// Never wake a saved thread just to view it. Resume only on explicit send.
	owner, _ := s.rpc.(*broker)
	if (q.Action == "send" || q.Action == "resume" || q.Action == "edit" && owner != nil && owner.standalone) && t.Status.Type == "notLoaded" {
		var result struct{ Thread thread }
		if err := s.call(ctx, "thread/resume", object{"threadId": q.ID, "excludeTurns": true}, &result); err != nil {
			return nil, err
		}
		if q.Settings != nil && result.Thread.ModelProvider != t.ModelProvider {
			return nil, changed
		}
		t = result.Thread
		if t.ID != q.ID {
			return nil, changed
		}
	}
	if q.Action == "edit" {
		if err := s.replaceFrom(ctx, q, t); err != nil {
			return nil, err
		}
		return object{"ok": true}, nil
	}
	p := object{"threadId": q.ID}
	if q.Action != "stop" {
		if t.CanAcceptDirectInput != nil && !*t.CanAcceptDirectInput {
			return nil, errors.New("This chat does not accept direct input.")
		}
		if q.Action == "resume" {
			// Desktop resumes an interrupted task without adding a synthetic user prompt.
			p["turnTrigger"] = "resume_interrupted_task"
			p["input"] = []object{}
		} else {
			p["clientUserMessageId"] = q.RequestID
			p["input"] = []object{{"type": "text", "text": q.Text, "text_elements": []any{}}}
		}
	}
	method := "turn/start"
	if q.Action == "send" || q.Action == "resume" {
		if t.Status.Type != "idle" {
			return nil, changed
		}
		if q.Action == "resume" {
			last, err := s.latest(ctx, q.ID)
			if err != nil {
				return nil, err
			}
			if last.ID != q.TurnID || last.Status != "interrupted" {
				return nil, changed
			}
		}
	} else {
		if t.Status.Type != "active" {
			return nil, changed
		}
		live, err := s.latest(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		if live.Status != "inProgress" || live.ID != q.TurnID {
			return nil, changed
		}
		switch q.Action {
		case "steer":
			method = "turn/steer"
			p["expectedTurnId"] = q.TurnID
		case "stop":
			method = "turn/interrupt"
			p["turnId"] = q.TurnID
		case "queue":
			method = "thread/queue/add"
		}
	}
	if err := validateUploads(q); err != nil {
		return nil, err
	}
	if err := s.applyMessageOptions(ctx, t, q, p); err != nil {
		return nil, err
	}
	s.seen[q.RequestID] = time.Now()
	if err := s.call(ctx, method, p, nil); err != nil {
		return nil, err
	}
	if q.Action == "steer" {
		return object{"ok": true, "steerId": q.RequestID}, nil
	}
	return object{"ok": true}, nil
}

// Call after validating uploads and resolving the definitive thread ID.
func (s *service) applyMessageOptions(ctx context.Context, t thread, q request, p object) error {
	q.Settings.apply(p)
	if q.Settings != nil {
		t.Model = q.Settings.Model
	}
	if len(q.Files) > 0 {
		var modalities []string
		for _, file := range q.Files {
			if desktopAudio.MatchString(file.Name) {
				modalities = s.modalities(ctx, t)
				break
			}
		}
		input, err := saveUploads(q, modalities)
		if err != nil {
			return err
		}
		p["input"] = input
	}
	return nil
}

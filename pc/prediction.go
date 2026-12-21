package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"github.com/Microsoft/go-winio"
	"strings"
	"sync"
	"time"
)

// The desktop filters thread/sample before binding it to the composer.
// Never use the raw model response as a suggestion.
type predictionCache struct {
	sync.Mutex
	entries map[string]*prediction
}
type prediction struct {
	id, turn, text, pipe string
	generation           uint64
	checked              time.Time
	native               bool
}

func (c *predictionCache) put(id string, p *prediction) {
	if c.entries == nil {
		c.entries = make(map[string]*prediction)
	}
	if c.entries[id] == nil && len(c.entries) >= 128 {
		var oldest string
		for k, v := range c.entries {
			if oldest == "" || v.checked.Before(c.entries[oldest].checked) {
				oldest = k
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[id] = p
}

func (c *predictionCache) observe(method, id string, line []byte) {
	switch method {
	case "account/updated":
		c.Lock()
		clear(c.entries)
		c.Unlock()
	case "thread/closed", "turn/started", "thread/reverted", "thread/archived", "thread/rollback", "thread/rolledBack":
		c.Lock()
		for key, p := range c.entries {
			if p.id == id {
				delete(c.entries, key)
			}
		}
		c.Unlock()
	case "thread/prediction/updated":
		var n struct {
			Params struct {
				SourceTurnID string
				Result       struct{ Type, Text string }
			}
		}
		if json.Unmarshal(line, &n) != nil || n.Params.SourceTurnID == "" {
			return
		}
		p := &prediction{id: id, turn: n.Params.SourceTurnID, checked: time.Now(), native: true}
		if n.Params.Result.Type == "completed" {
			p.text = predictionText(n.Params.Result.Text)
		}
		c.Lock()
		c.put(id+":"+p.turn, p)
		c.Unlock()
	}
}
func predictionText(text string) string {
	if len(text) > 65536 || strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

// The desktop can suggest a follow-up even after an interruption.
// Keep this independent of read receipts and completion notifications.
func (b *broker) attachSuggestion(pipe string, view object, t thread, head turn) {
	if t.Status.Type != "idle" && t.Status.Type != "notLoaded" {
		return
	}
	if head.Status != "completed" && head.Status != "interrupted" {
		return
	}
	b.predictions.attach(b, pipe, view, t.ID, head.ID)
}

func (c *predictionCache) attach(b *broker, pipe string, view object, id, turn string) {
	if turn == "" {
		return
	}
	c.Lock()
	defer c.Unlock()
	p := c.entries[id+":"+turn]
	if p == nil || p.turn != turn {
		p = &prediction{id: id, turn: turn, pipe: pipe}
		c.put(id+":"+p.turn, p)
	}
	if p.text != "" {
		view["suggestion"] = p.text
	}
	if !p.native && pipe != "" && time.Since(p.checked) > 5*time.Second {
		p.checked = time.Now()
		p.generation++
		go c.refresh(b, p, p.generation, 0)
	}
}

// A sample is only a wake-up signal. The renderer may suppress it entirely.
func (c *predictionCache) sampleReply(b *broker, line []byte) {
	if !bytes.Contains(line, []byte(`"thread/sample:`)) {
		return
	}
	var r struct {
		ID     string
		Result struct{ SourceTurnID string }
	}
	if json.Unmarshal(line, &r) != nil || !strings.HasPrefix(r.ID, "thread/sample:") || r.Result.SourceTurnID == "" {
		return
	}
	c.Lock()
	defer c.Unlock()
	for _, p := range c.entries {
		if p.turn == r.Result.SourceTurnID && !p.native && p.pipe != "" {
			p.checked = time.Now()
			p.generation++
			go c.refresh(b, p, p.generation, 450*time.Millisecond)
		}
	}
}
func (c *predictionCache) refresh(b *broker, p *prediction, generation uint64, delay time.Duration) {
	id, key := p.id, p.id+":"+p.turn
	time.Sleep(delay)
	c.Lock()
	valid := c.entries[key] == p && p.generation == generation
	c.Unlock()
	if !valid {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, p.pipe)
	if err != nil {
		return
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	if json.NewEncoder(conn).Encode(editInput{Prediction: true, ID: id, TurnID: p.turn}) != nil {
		return
	}
	// null means the renderer could not confirm a value. Only an explicit
	// empty string withdraws the last confirmed suggestion for this turn.
	var result *string
	if json.NewDecoder(conn).Decode(&result) != nil {
		return
	}
	if delay == 450*time.Millisecond && (result == nil || *result == "") {
		go c.refresh(b, p, generation, time.Second)
	}
	if result == nil {
		return
	}
	text := predictionText(*result)
	c.Lock()
	changed := c.entries[key] == p && p.generation == generation && p.text != text
	if changed {
		p.text = text
	}
	c.Unlock()
	if changed {
		b.broadcast(id, "thread/prediction/updated")
	}
}

//go:embed prediction.js
var predictionJS string

func (d *desktopPipe) readPrediction(parent context.Context, q editInput, enc *json.Encoder) {
	ctx, cancel := context.WithTimeout(parent, 900*time.Millisecond)
	defer cancel()
	d.readDesktopState(ctx, q, enc)
}

func (d *desktopPipe) readDesktopState(ctx context.Context, q editInput, enc *json.Encoder) {
	if !uuid.MatchString(q.TurnID) {
		return
	}

	targets, err := d.windows(ctx)
	if err != nil {
		return
	}
	args := []any{q.ID, q.TurnID}
	script := predictionJS
	feature := "Suggested replies"
	if q.PredictionScope {
		args = append(args, true, q.PredictionAttempt)
	}
	if q.Activity {
		script = activityJS
		feature = "Activity titles"
		args = append(args, q.Previous)
		if len(targets) > 1 && q.ActivityHint != nil {
			// Prefer the window already showing this turn. Otherwise choose
			// just one mounted renderer so only one request can be made.
			var selected string
			for _, target := range targets {
				route := d.mounted(ctx, target, nil)
				if route == q.ID || route == "loading:"+q.ID {
					selected = target
					break
				}
				if selected == "" && (route == "other" || uuid.MatchString(route)) {
					selected = target
				}
			}
			if selected != "" {
				targets = []string{selected}
			}
		}
		if len(targets) == 1 {
			args = append(args, "background", q.ActivityHint)
		}
	}
	data, _ := json.Marshal(args)
	var cached string
	var clearSuggestion bool
	var scope suggestionScope
	for _, target := range targets {
		if value := d.windowValue(ctx, target, script, data, feature); value != "" {
			if q.Activity {
				enc.Encode(value)
				return
			}
			// A foreground composer can explicitly suppress a retained suggestion.
			var result struct {
				Foreground, Clear bool
				suggestionScope
			}
			if json.Unmarshal([]byte(value), &result) != nil {
				continue
			}
			if q.PredictionScope {
				if result.Owner != "" && (scope.Owner == "" || result.Text != "") {
					scope = result.suggestionScope
				}
				continue
			}
			if result.Foreground {
				enc.Encode(predictionText(result.Text))
				return
			}
			clearSuggestion = clearSuggestion || result.Clear
			if result.Text == "" && result.Owner != "" && cached == "" {
				cached = readSavedSuggestion(suggestionDir(), q.ID, q.TurnID).Text
			}
			if result.Text != "" {
				cached = predictionText(result.Text)
			}
		}
	}
	if q.PredictionScope {
		enc.Encode(scope)
		return
	}
	if !q.Activity && cached == "" && !clearSuggestion {
		enc.Encode(nil)
		return
	}
	enc.Encode(cached)
}

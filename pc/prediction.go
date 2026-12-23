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
	case "turn/started", "thread/reverted", "thread/archived", "thread/rollback", "thread/rolledBack":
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
		if n.Params.Result.Type != "completed" || predictionText(n.Params.Result.Text) == "" {
			return
		}
		p.text = n.Params.Result.Text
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
	// A warmup or renderer remount can finish without another chat event.
	// Poll only the existing prediction, never start a model request.
	waits := [...]time.Duration{delay, 500 * time.Millisecond, time.Second,
		2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}
	if delay > 0 {
		waits[1] = time.Second
	}
	for attempt, wait := range waits {
		time.Sleep(wait)
		if attempt > 0 && !b.hasChatFeed(id) {
			return
		}
		c.Lock()
		valid := c.entries[key] == p && p.generation == generation
		c.Unlock()
		if !valid {
			return
		}
		result := readPhonePrediction(p)
		c.Lock()
		if c.entries[key] != p || p.generation != generation {
			c.Unlock()
			return
		}
		if result == nil || predictionText(*result) == "" {
			// Preserve a confirmed value across an inconclusive read.
			empty := p.text == ""
			c.Unlock()
			if !empty && (attempt > 0 || delay == 0) {
				return
			}
			continue
		}
		text := *result
		changed := p.text != text
		p.text = text
		p.checked = time.Now()
		c.Unlock()
		if changed {
			b.broadcast(id, "thread/prediction/updated")
		}
		return
	}
}

func (b *broker) hasChatFeed(id string) bool {
	found := false
	b.feeds.Range(func(key, _ any) bool {
		found = key.(*liveFeed).id == id
		return !found
	})
	return found
}

func readPhonePrediction(p *prediction) *string {
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, p.pipe)
	if err != nil {
		return nil
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	if json.NewEncoder(conn).Encode(editInput{Prediction: true, ID: p.id, TurnID: p.turn}) != nil {
		return nil
	}
	// null means the renderer could not confirm a value. Older
	// renderers can also return an empty string while the desktop is typing.
	var result *string
	if json.NewDecoder(conn).Decode(&result) != nil {
		return nil
	}
	return result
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
	var scope suggestionScope
	for _, target := range targets {
		if value := d.windowValue(ctx, target, script, data, feature); value != "" {
			if q.Activity {
				enc.Encode(value)
				return
			}
			// Prefer an exact foreground match when multiple windows are open.
			var result struct {
				Foreground bool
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
			if result.Foreground && predictionText(result.Text) != "" {
				enc.Encode(predictionText(result.Text))
				return
			}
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
	if !q.Activity && cached == "" {
		enc.Encode(nil)
		return
	}
	enc.Encode(cached)
}

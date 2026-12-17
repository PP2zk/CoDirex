package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type modelFixture struct {
	rpc
	started object
}

func (m *modelFixture) call(_ context.Context, method string, p object, out any) error {
	switch method {
	case "thread/read":
		return json.Unmarshal([]byte(fmt.Sprintf(`{"thread":{"id":"%s","status":{"type":"idle"},"modelProvider":"test","model":"B"}}`, p["threadId"])), out)
	case "thread/turns/list":
		return json.Unmarshal([]byte(`{"data":[{"id":"i","status":"interrupted"}]}`), out)
	case "modelProvider/list":
		return json.Unmarshal([]byte(`{"defaultProviderId":"test"}`), out)
	case "model/list":
		if p["includeHidden"] != true || p["limit"] != 100 {
			return fmt.Errorf("wrong query")
		}
		if p["modelProvider"] != "test" {
			return fmt.Errorf("wrong provider")
		}
		if p["cursor"] == nil {
			return json.Unmarshal([]byte(`{"data":[{"model":"hidden","hidden":true}],"nextCursor":"next"}`), out)
		}
		return json.Unmarshal([]byte(`{"data":[{"model":"C","supportedReasoningEfforts":[{"reasoningEffort":"high"}],"serviceTiers":[{"id":"fast","name":"Fast"}]}]}`), out)
	case "turn/start":
		m.started = p
		return nil
	}
	return fmt.Errorf("unexpected %s", method)
}

func TestModelChoices(t *testing.T) {
	ctx := context.Background()
	q := request{ID: "11111111-1111-4111-8111-111111111111", RequestID: "22222222-2222-4222-8222-222222222222", Action: "send", Text: "test"}
	m := &modelFixture{}
	s := &service{rpc: m}
	result, err := s.models(ctx, q)
	if err != nil || result["current"] != "B" || len(result["models"].([]modelOption)) != 1 {
		t.Fatal(result, err)
	}
	for _, v := range []turnSettings{{"hidden", "", "default"}, {"C", "low", "fast"}, {"C", "high", "invalid"}} {
		q.Settings = &v
		if _, err := s.action(ctx, q); err == nil || m.started != nil {
			t.Fatal("submitted unsupported settings", v)
		}
	}
	q.Settings = &turnSettings{"C", "high", "fast"}
	if _, err := s.action(ctx, q); err != nil || m.started["model"] != "C" || m.started["effort"] != "high" || m.started["serviceTierForTurn"] != "fast" {
		t.Fatal(m.started, err)
	}
	q.RequestID = "33333333-3333-4333-8333-333333333333"
	q.TurnID, q.Action, q.Settings.Speed = "i", "resume", "default"
	if _, err := s.action(ctx, q); err != nil || m.started["serviceTierForTurn"] != "default" {
		t.Fatal(m.started, err)
	}
	q.RequestID = "44444444-4444-4444-8444-444444444444"
	q.TurnID, q.Action, q.Settings = "", "send", nil
	if _, err := s.action(ctx, q); err != nil || m.started["model"] != nil || m.started["effort"] != nil || m.started["serviceTierForTurn"] != nil {
		t.Fatal(m.started, err)
	}
}

func TestModelEdit(t *testing.T) {
	for _, text := range []string{"original", "revised"} {
		for _, selected := range []*turnSettings{nil, {"C", "high", "fast"}} {
			var dest bytes.Buffer
			b := newBroker(&dest)
			e := &editReceipt{thread: "chat", target: "old", text: text, settings: selected}
			b.editReceipt.Store(e)
			forward := func(line string) string {
				dest.Reset()
				if err := b.forwardDesktop([]byte(line)); err != nil {
					t.Fatal(err)
				}
				return dest.String()
			}
			start := fmt.Sprintf(`{"id":9007199254740993,"method":"turn/start","params":{"threadId":"chat","turnTrigger":"edit_user_message","input":[{"type":"text","text":%q}],"model":"A","effort":"low","serviceTierForTurn":"default","collaborationMode":{"mode":"default","settings":{"model":"B","reasoning_effort":"medium","developer_instructions":"keep"}}}}`, text)
			forward(`{"id":12,"method":"thread/revert","params":{"threadId":"chat","beforeTurnId":"old"}}`)
			if forward(start) != start {
				t.Fatal("applied before revert success")
			}
			b.consume([]byte(`{"id":12,"result":{}}`))
			other := strings.Replace(start, "chat", "other", 1)
			if forward(other) != other {
				t.Fatal("changed another chat")
			}
			sent := forward(start)
			if selected == nil {
				if sent != start {
					t.Fatal("desktop defaults overwritten")
				}
			} else {
				var r struct {
					ID     json.RawMessage
					Params object
				}
				if err := json.Unmarshal([]byte(sent), &r); err != nil {
					t.Fatal(err)
				}
				p := r.Params
				effective := p["collaborationMode"].(object)["settings"].(object)
				if string(r.ID) != "9007199254740993" || p["model"] != "C" || p["effort"] != "high" || p["serviceTierForTurn"] != "fast" || effective["model"] != "C" || effective["reasoning_effort"] != "high" || effective["developer_instructions"] != "keep" {
					t.Fatal(sent)
				}
			}
			if forward(start) != start {
				t.Fatal("overrode later turns")
			}
		}
	}
}

func TestDesktopSettingsDisplay(t *testing.T) {
	b := &broker{prefix: "phone:"}
	s := service{rpc: b}
	th := thread{ID: "one", Model: "gpt-6.3-astra", ReasoningEffort: "high"}
	b.consume([]byte(`{"id":"resume","result":{"thread":{"id":"one"},"serviceTier":"fast"}}`))
	if got := s.desktopSettings(th); got != (turnSettings{th.Model, "high", "fast"}) {
		t.Fatal(got)
	}
	b.consume([]byte(`{"id":"other","result":{"thread":{"id":"two"},"serviceTier":"default"}}`))
	b.consume([]byte(`{"id":"read","result":{"thread":{"id":"one"}}}`))
	if s.desktopSettings(th).Speed != "fast" {
		t.Fatal("lost thread tier")
	}
	th.Status.Type = "notLoaded"
	if s.desktopSettings(th).Speed != "" {
		t.Fatal("stale tier")
	}
	th.Status.Type = "idle"
	b.observe([]byte(`{"method":"thread/settings/updated","params":{"threadId":"one","threadSettings":{"serviceTier":null}}}`))
	if s.desktopSettings(th).Speed != "" {
		t.Fatal("tier not cleared")
	}
}

type gatewayFixture struct {
	*modelFixture
	distinct bool
}

func (g gatewayFixture) call(ctx context.Context, method string, p object, out any) error {
	switch method {
	case "modelProvider/list":
		return json.Unmarshal([]byte(`{"defaultProviderId":"openai","data":[{"id":"deepseek","settings":{"type":"customGateway"}}]}`), out)
	case "model/list":
		if g.distinct && p["modelProvider"] == "deepseek" {
			return json.Unmarshal([]byte(`{"data":[{"model":"native","id":"alias","supportedReasoningEfforts":[{"reasoningEffort":"max"}],"inputModalities":["audio"]}]}`), out)
		}
		return json.Unmarshal([]byte(`{"data":[{"model":"global"}]}`), out)
	}
	return g.modelFixture.call(ctx, method, p, out)
}

func TestGatewayCatalog(t *testing.T) {
	ctx := context.Background()
	home := testProjectionHome(t)
	g := gatewayFixture{&modelFixture{}, false}
	s := service{rpc: g, projectionHome: home}
	th := thread{ModelProvider: "deepseek", Model: "global"}
	if opts, err := s.modelOptions(ctx, th); err != nil || len(opts) != 0 {
		t.Fatal(opts, err)
	}
	if err := os.WriteFile(filepath.Join(home, "deepseek-models.json"), []byte(`{"models":[{"slug":"deepseek-flash","visibility":"list","display_name":"DeepSeek-Flash","default_reasoning_level":"high","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"},{"effort":"max"}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	opts, err := s.modelOptions(ctx, th)
	if err != nil || len(opts) != 1 || opts[0].Default != "high" || !slices.Equal(opts[0].Efforts, []string{"low", "high", "max"}) {
		t.Fatal(opts, err)
	}
	q := request{Action: "send", SettingsProvider: "deepseek", Settings: &turnSettings{"deepseek-flash", "max", "default"}}
	for _, effort := range []string{"low", "high", "max", "light", "xhigh"} {
		q.Settings.Effort = effort
		err := s.validateSettings(ctx, th, q)
		if (err == nil) != (effort != "light" && effort != "xhigh") {
			t.Fatal(effort, err)
		}
		p := object{}
		q.Settings.apply(p)
		if p["effort"] != effort {
			t.Fatal(p)
		}
	}
	q.Settings.Effort = "high"
	q.SettingsProvider = "old"
	if s.validateSettings(ctx, th, q) == nil {
		t.Fatal("stale provider")
	}
	g.distinct = true
	s.rpc = g
	th.Model = "alias"
	opts, err = s.modelOptions(ctx, th)
	if err != nil || len(opts) != 1 || opts[0].Model != "native" || !slices.Contains(s.modalities(ctx, th), "audio") {
		t.Fatal(opts, err)
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
)

func (b *broker) rememberTier(id string, raw json.RawMessage) bool {
	var tier string
	if json.Unmarshal(raw, &tier) != nil {
		return false
	}
	before, ok := b.tiers.Swap(id, tier)
	return !ok || before != tier
}

func (s *service) desktopSettings(t thread) turnSettings {
	tier := t.ServiceTier
	if b, ok := s.rpc.(*broker); ok && tier == "" && t.Status.Type != "notLoaded" {
		if value, found := b.tiers.Load(t.ID); found {
			tier = value.(string)
		}
	}
	return turnSettings{Model: t.Model, Effort: t.ReasoningEffort, Speed: tier}
}

// Keep the phone contract independent of catalog descriptions and provider IDs.
type turnSettings struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Speed  string `json:"speed"`
}
type speedOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}
type modelOption struct {
	ID        string        `json:"id,omitempty"`
	IsDefault bool          `json:"isDefault,omitempty"`
	Model     string        `json:"model"`
	Name      string        `json:"name"`
	Default   string        `json:"defaultEffort"`
	Efforts   []string      `json:"efforts"`
	Speeds    []speedOption `json:"speeds"`
}

func (s *service) modelOptions(ctx context.Context, t thread) ([]modelOption, error) {
	data, err := s.catalog(ctx, t.ModelProvider)
	if err != nil {
		return nil, err
	}
	options := []modelOption{}
	for _, m := range data {
		if m.Hidden || m.Model == "" {
			continue
		}
		name := m.DisplayName
		if name == "" {
			name = m.Model
		}
		v := modelOption{ID: m.ID, IsDefault: m.IsDefault, Model: m.Model, Name: name, Default: m.DefaultReasoningEffort, Efforts: []string{}, Speeds: []speedOption{{ID: "default", Name: "Standard"}}}
		for _, eff := range m.SupportedReasoningEfforts {
			if eff.ReasoningEffort != "" {
				v.Efforts = append(v.Efforts, eff.ReasoningEffort)
			}
		}
		for _, tier := range m.ServiceTiers {
			if tier.ID != "" && tier.ID != "default" && tier.Name != "" {
				v.Speeds = append(v.Speeds, tier)
			}
		}
		options = append(options, v)
	}
	return options, nil
}

func (s *service) newChatDefaults(ctx context.Context, cwd string) (thread, error) {
	params := object{}
	if cwd != "" {
		params["cwd"] = cwd
	}
	var result struct {
		Config struct {
			Model    string
			Profile  string
			Provider string `json:"model_provider"`
			Effort   string `json:"model_reasoning_effort"`
			Speed    string `json:"service_tier"`
		}
	}
	if err := s.call(ctx, "config/read", params, &result); err != nil {
		return thread{}, err
	}
	c := result.Config
	if c.Provider == "" {
		var providers struct{ DefaultProviderID string }
		if err := s.call(ctx, "modelProvider/list", object{}, &providers); err != nil {
			return thread{}, err
		}
		c.Provider = providers.DefaultProviderID
	}
	return thread{ConfigProfile: c.Profile, ModelProvider: c.Provider, Model: c.Model, ReasoningEffort: c.Effort, ServiceTier: c.Speed}, nil
}

func (s *service) models(ctx context.Context, q request) (object, error) {
	var t thread
	var err error
	if q.Action == "new" {
		cwd, e := s.newChatCwd(ctx, q.ProjectID)
		if e != nil {
			return nil, e
		}
		t, err = s.newChatDefaults(ctx, cwd)
	} else {
		t, err = s.read(ctx, q.ID)
	}
	if err != nil {
		return nil, err
	}
	revision := selectionRevision(t)
	options, err := s.modelOptions(ctx, t)
	if err != nil {
		return nil, err
	}
	if q.Action == "new" {
		for _, m := range options {
			if (t.Model == "" && m.IsDefault) || t.Model == m.Model || (t.Model != "" && t.Model == m.ID) {
				t.Model = m.Model
				if t.ReasoningEffort == "" {
					t.ReasoningEffort = m.Default
				}
				break
			}
		}
	}
	return object{
		"documentPreviews": true, "photoPreviews": true, "modelProvider": t.ModelProvider,
		"applySelection": true, "newDraft": q.Action == "new", "selectionRevision": revision,
		"models": options, "current": t.Model, "desktopSettings": s.desktopSettings(t),
	}, nil
}

func (s *service) validateSettings(ctx context.Context, t thread, q request) error {
	if q.Settings == nil {
		return nil
	}
	if q.SettingsProvider != "" && q.SettingsProvider != t.ModelProvider {
		return errors.New("The provider changed. Choose the model again.")
	}
	if q.Action != "select" && q.Action != "create" && q.Action != "edit" && q.Action != "send" && q.Action != "resume" {
		return errors.New("Model settings apply only to new, resumed and edited turns.")
	}
	if q.Action == "edit" {
		if _, ok := s.rpc.(*broker); !ok || t.HistoryMode != "paginated" {
			return errors.New("Model overrides for edits need paginated desktop history. Choose Use desktop to edit this chat.")
		}
	}
	options, err := s.modelOptions(ctx, t)
	if err != nil {
		return err
	}
	v := q.Settings
	for _, m := range options {
		if v.Model != m.Model {
			continue
		}
		if !(v.Effort == "" && len(m.Efforts) == 0) && !slices.Contains(m.Efforts, v.Effort) {
			break
		}
		for _, tier := range m.Speeds {
			if tier.ID == v.Speed {
				return nil
			}
		}
	}
	return errors.New("This model, reasoning effort or speed is no longer available. Choose another setting.")
}

func (v *turnSettings) apply(p object) {
	if v == nil {
		return
	}
	p["model"] = v.Model
	if v.Effort != "" {
		p["effort"] = v.Effort
	} else {
		delete(p, "effort")
	}
	p["serviceTierForTurn"] = v.Speed
	// Collaboration mode settings take precedence. Preserve mode and instructions.
	if mode, ok := p["collaborationMode"].(object); ok {
		if settings, ok := mode["settings"].(object); ok {
			settings["model"] = v.Model
			if v.Effort != "" {
				settings["reasoning_effort"] = v.Effort
			} else {
				settings["reasoning_effort"] = nil
			}
		}
	}
}

// Rewrite only the exact native edit start matched by editReceipt after
// a successful revert. Preserve RPC ID precision and unrelated metadata.
func (v *turnSettings) nativeStart(line []byte, plan *filePlan, input json.RawMessage, thread, client string) ([]byte, error) {
	var msg object
	d := json.NewDecoder(bytes.NewReader(line))
	d.UseNumber()
	if d.Decode(&msg) != nil {
		return nil, changed
	}
	p, ok := msg["params"].(object)
	if !ok {
		return nil, changed
	}
	if plan != nil {
		revised, err := plan.apply(input)
		if err != nil {
			return nil, err
		}
		p["input"] = revised
		plan.bindPreviews(thread, client)
	}
	v.apply(p)
	out, err := json.Marshal(msg)
	if err != nil {
		return nil, changed
	}
	return append(out, '\n'), nil
}

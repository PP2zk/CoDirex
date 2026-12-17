package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"regexp"
)

type effortOption struct{ ReasoningEffort string }
type catalogModel struct {
	ID, Model, DisplayName, DefaultReasoningEffort string
	Hidden, IsDefault                              bool
	SupportedReasoningEfforts                      []effortOption
	ServiceTiers                                   []speedOption
	InputModalities                                []string
}

func (s *service) readCatalog(ctx context.Context, provider string) ([]catalogModel, error) {
	p := object{"includeHidden": true, "limit": 100, "cursor": nil}
	if provider != "" {
		p["modelProvider"] = provider
	}
	var models []catalogModel
	seen := map[string]bool{}
	for {
		var page struct {
			Data       []catalogModel
			NextCursor string
		}
		if err := s.call(ctx, "model/list", p, &page); err != nil {
			return nil, err
		}
		models = append(models, page.Data...)
		if page.NextCursor == "" {
			return models, nil
		}
		if seen[page.NextCursor] {
			return nil, errors.New("Repeated model catalog cursor.")
		}
		seen[page.NextCursor] = true
		p["cursor"] = page.NextCursor
	}
}

// Some app-server builds return the global catalog even for a different
// provider. Prefer a distinct native result, including its capability metadata.
func (s *service) catalog(ctx context.Context, provider string) ([]catalogModel, error) {
	models, err := s.readCatalog(ctx, provider)
	if err != nil || provider == "" {
		return models, err
	}
	var registry struct {
		DefaultProviderID string
		Data              []struct {
			ID       string
			Settings struct{ Type string }
		}
	}
	if s.call(ctx, "modelProvider/list", object{}, &registry) != nil || registry.DefaultProviderID == "" || registry.DefaultProviderID == provider {
		return models, nil
	}
	global, err := s.readCatalog(ctx, "")
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(models, global) {
		return models, nil
	}
	for _, entry := range registry.Data {
		if entry.ID == provider && entry.Settings.Type == "customGateway" {
			return s.gatewayCatalog(provider), nil
		}
	}
	return nil, nil
}

var providerFileID = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// Same per-provider file convention as codex-session-toolkit. Only read
// registered gateway catalogs under the local desktop's reported Codex home.
func (s *service) gatewayCatalog(provider string) []catalogModel {
	if s.projectionHome == "" || !providerFileID.MatchString(provider) {
		return nil
	}
	f, info, err := openLocal(filepath.Join(s.projectionHome, provider+"-models.json"))
	if err != nil {
		return nil
	}
	defer f.Close()
	const limit = 4 << 20
	if info.Size() > limit {
		return nil
	}
	var doc struct {
		Models []struct {
			Slug, Visibility string
			Name             string                    `json:"display_name"`
			Default          string                    `json:"default_reasoning_level"`
			Efforts          []struct{ Effort string } `json:"supported_reasoning_levels"`
			Inputs           []string                  `json:"input_modalities"`
		}
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	var models []catalogModel
	for _, v := range doc.Models {
		if v.Slug == "" {
			continue
		}
		m := catalogModel{Model: v.Slug, ID: v.Slug, DisplayName: v.Name, Hidden: v.Visibility != "list", DefaultReasoningEffort: v.Default, InputModalities: v.Inputs}
		for _, e := range v.Efforts {
			m.SupportedReasoningEfforts = append(m.SupportedReasoningEfforts, effortOption{e.Effort})
		}
		models = append(models, m)
	}
	return models
}

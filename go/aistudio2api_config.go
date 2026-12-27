package main

import (
	"bytes"
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	aiStudioProvider          = "aistudio2api"
	aiStudioDisplayName       = "Google AI Studio"
	aiStudioLoginResourceName = "aistudio-login"
)

// aiStudio2APIConfig holds the subset of Google AI Studio settings the combined
// plugin needs for model filtering and console presentation. The original YAML
// node is passed through to the embedded AI Studio runtime unchanged so every
// upstream option keeps working.
type aiStudio2APIConfig struct {
	ExcludeModels         []string
	EnableAssistantModels bool
	SearchModelAliases    bool
	HideModels            string
	DataDir               string
	AccountsDir           string
	rawYAML               []byte
}

func defaultAIStudio2APIConfig() aiStudio2APIConfig {
	return aiStudio2APIConfig{
		EnableAssistantModels: false,
		SearchModelAliases:    true,
	}
}

var aiStudioConfigMu sync.RWMutex
var currentAIStudioConfig = defaultAIStudio2APIConfig()

func getAIStudioConfig() aiStudio2APIConfig {
	aiStudioConfigMu.RLock()
	defer aiStudioConfigMu.RUnlock()
	cfg := currentAIStudioConfig
	cfg.ExcludeModels = append([]string(nil), cfg.ExcludeModels...)
	cfg.rawYAML = bytes.Clone(cfg.rawYAML)
	return cfg
}

func aiStudio2APIConfigFieldDefault() map[string]any {
	return map[string]any{
		"data_dir":                "~/.aistudio2api",
		"proxy":                   "",
		"warm_workers":            2,
		"max_active_workers":      5,
		"per_account_concurrency": 2,
		"enable_assistant_models": false,
		"max_regenerations":       3,
		"search_model_aliases":    true,
		"exclude_models":          []string{},
	}
}

func prepareAIStudio2APIConfig(raw []byte) (func(), error) {
	next := defaultAIStudio2APIConfig()
	if len(raw) > 0 {
		var root map[string]yaml.Node
		if err := yaml.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("invalid plugin configuration")
		}
		if node, ok := root[aiStudioProvider]; ok && node.Kind != 0 {
			var overlay struct {
				DataDir               string   `yaml:"data_dir"`
				AccountsDir           string   `yaml:"accounts_dir"`
				HideModels            string   `yaml:"hide_models"`
				EnableAssistantModels *bool    `yaml:"enable_assistant_models"`
				SearchModelAliases    *bool    `yaml:"search_model_aliases"`
				ExcludeModels         []string `yaml:"exclude_models"`
			}
			if err := node.Decode(&overlay); err != nil {
				return nil, fmt.Errorf("invalid aistudio2api plugin configuration")
			}
			next.DataDir = strings.TrimSpace(overlay.DataDir)
			next.AccountsDir = strings.TrimSpace(overlay.AccountsDir)
			next.HideModels = strings.TrimSpace(overlay.HideModels)
			if overlay.EnableAssistantModels != nil {
				next.EnableAssistantModels = *overlay.EnableAssistantModels
			}
			if overlay.SearchModelAliases != nil {
				next.SearchModelAliases = *overlay.SearchModelAliases
			}
			if overlay.ExcludeModels != nil {
				excluded, err := cleanAIStudioModelList(overlay.ExcludeModels)
				if err != nil {
					return nil, err
				}
				next.ExcludeModels = excluded
			}
			nodeBytes, err := yaml.Marshal(node)
			if err != nil {
				return nil, fmt.Errorf("invalid aistudio2api plugin configuration")
			}
			next.rawYAML = bytes.Clone(nodeBytes)
		}
	}
	if len(next.rawYAML) == 0 {
		next.rawYAML = []byte("{}")
	}
	return func() {
		aiStudioConfigMu.Lock()
		currentAIStudioConfig = next
		aiStudioConfigMu.Unlock()
	}, nil
}

func cleanAIStudioModelList(values []string) ([]string, error) {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			id := strings.ToLower(strings.TrimSpace(part))
			if id == "" {
				continue
			}
			if len(id) > 128 || !modelIDLike.MatchString(id) {
				return nil, fmt.Errorf("invalid aistudio2api plugin configuration: exclude_models entry %q is not a model id", part)
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out, nil
}

func aiStudioModelExcluded(model string) bool {
	want := aiStudioModelBaseID(model)
	if want == "" {
		return false
	}
	for _, id := range getAIStudioConfig().ExcludeModels {
		if id == want || id == strings.TrimSuffix(want, "-search") {
			return true
		}
	}
	return false
}

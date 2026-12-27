package main

import (
	"fmt"
	"net/url"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	senseNovaProvider       = "sensenova"
	senseNovaDisplayName    = "SenseNova"
	defaultSenseNovaBaseURL = "https://token.sensenova.cn/v1"
)

type senseNovaConfig struct {
	MaxConcurrency int      `yaml:"max_concurrency"`
	BaseURL        string   `yaml:"base_url"`
	ExcludeModels  []string `yaml:"exclude_models"`
}

func defaultSenseNovaConfig() senseNovaConfig {
	return senseNovaConfig{
		MaxConcurrency: 1,
		BaseURL:        defaultSenseNovaBaseURL,
	}
}

var senseNovaConfigMu sync.RWMutex
var currentSenseNovaConfig = defaultSenseNovaConfig()

func getSenseNovaConfig() senseNovaConfig {
	senseNovaConfigMu.RLock()
	defer senseNovaConfigMu.RUnlock()
	return currentSenseNovaConfig
}

func prepareSenseNovaConfig(raw []byte) (func(), error) {
	next := defaultSenseNovaConfig()
	if len(raw) > 0 {
		var root map[string]yaml.Node
		if err := yaml.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("invalid plugin configuration")
		}
		if node, ok := root["sensenova"]; ok && node.Kind != 0 {
			var overlay struct {
				MaxConcurrency *int     `yaml:"max_concurrency"`
				BaseURL        *string  `yaml:"base_url"`
				ExcludeModels  []string `yaml:"exclude_models"`
			}
			if err := node.Decode(&overlay); err != nil {
				return nil, fmt.Errorf("invalid sensenova plugin configuration")
			}
			if overlay.MaxConcurrency != nil {
				next.MaxConcurrency = *overlay.MaxConcurrency
			}
			if overlay.BaseURL != nil {
				next.BaseURL = *overlay.BaseURL
			}
			if overlay.ExcludeModels != nil {
				next.ExcludeModels = overlay.ExcludeModels
			}
		}
	}
	if next.MaxConcurrency < 1 || next.MaxConcurrency > 100 {
		return nil, fmt.Errorf("invalid sensenova plugin configuration: max_concurrency must be 1-100")
	}
	base, err := cleanSenseNovaBaseURL(next.BaseURL)
	if err != nil {
		return nil, err
	}
	next.BaseURL = base
	if next.ExcludeModels, err = cleanSenseNovaModelList(next.ExcludeModels); err != nil {
		return nil, err
	}
	return func() {
		senseNovaConfigMu.Lock()
		currentSenseNovaConfig = next
		senseNovaConfigMu.Unlock()
	}, nil
}

func cleanSenseNovaModelList(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			id := strings.ToLower(strings.TrimSpace(part))
			if id == "" {
				continue
			}
			if !modelIDLike.MatchString(id) {
				return nil, fmt.Errorf("invalid sensenova plugin configuration: exclude_models entry %q is not a model id", part)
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

func cleanSenseNovaBaseURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		value = defaultSenseNovaBaseURL
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("invalid sensenova plugin configuration: base_url must be an http(s) API base URL")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func senseNovaModelExcluded(model string) bool {
	want := strings.ToLower(strings.TrimSpace(model))
	if want == "" {
		return false
	}
	for _, id := range getSenseNovaConfig().ExcludeModels {
		if id == want {
			return true
		}
	}
	return false
}

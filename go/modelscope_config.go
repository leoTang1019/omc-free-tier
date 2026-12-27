package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	modelScopeProvider       = "modelscope"
	modelScopeDisplayName    = "ModelScope"
	defaultModelScopeBaseURL = "https://api-inference.modelscope.cn/v1"
)

type modelScopeConfig struct {
	MaxConcurrency int      `yaml:"max_concurrency"`
	BaseURL        string   `yaml:"base_url"`
	ExcludeModels  []string `yaml:"exclude_models"`
}

// modelScopeModelIDLike accepts ModelScope catalogue keys, which keep their
// vendor segment (for example Qwen/Qwen3.5-27B), as well as a bare model name.
var modelScopeModelIDLike = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,126}(?:/[A-Za-z0-9][A-Za-z0-9._-]{0,126})?$`)

func validModelScopeModelID(id string) bool {
	return len(id) > 0 && len(id) <= 128 && modelScopeModelIDLike.MatchString(id)
}

func defaultModelScopeConfig() modelScopeConfig {
	return modelScopeConfig{
		MaxConcurrency: 1,
		BaseURL:        defaultModelScopeBaseURL,
	}
}

var modelScopeConfigMu sync.RWMutex
var currentModelScopeConfig = defaultModelScopeConfig()

func getModelScopeConfig() modelScopeConfig {
	modelScopeConfigMu.RLock()
	defer modelScopeConfigMu.RUnlock()
	return currentModelScopeConfig
}

func prepareModelScopeConfig(raw []byte) (func(), error) {
	next := defaultModelScopeConfig()
	if len(raw) > 0 {
		var root map[string]yaml.Node
		if err := yaml.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("invalid plugin configuration")
		}
		if node, ok := root["modelscope"]; ok && node.Kind != 0 {
			var overlay struct {
				MaxConcurrency *int     `yaml:"max_concurrency"`
				BaseURL        *string  `yaml:"base_url"`
				ExcludeModels  []string `yaml:"exclude_models"`
			}
			if err := node.Decode(&overlay); err != nil {
				return nil, fmt.Errorf("invalid modelscope plugin configuration")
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
		return nil, fmt.Errorf("invalid modelscope plugin configuration: max_concurrency must be 1-100")
	}
	base, err := cleanModelScopeBaseURL(next.BaseURL)
	if err != nil {
		return nil, err
	}
	next.BaseURL = base
	if next.ExcludeModels, err = cleanModelScopeModelList(next.ExcludeModels); err != nil {
		return nil, err
	}
	return func() {
		modelScopeConfigMu.Lock()
		currentModelScopeConfig = next
		modelScopeConfigMu.Unlock()
	}, nil
}

func cleanModelScopeModelList(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			id := strings.ToLower(strings.TrimSpace(part))
			if id == "" {
				continue
			}
			if !validModelScopeModelID(id) {
				return nil, fmt.Errorf("invalid modelscope plugin configuration: exclude_models entry %q is not a model id", part)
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

func cleanModelScopeBaseURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		value = defaultModelScopeBaseURL
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("invalid modelscope plugin configuration: base_url must be an http(s) API base URL")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func modelScopeModelExcluded(model string) bool {
	want := strings.ToLower(strings.TrimSpace(model))
	if want == "" {
		return false
	}
	for _, id := range getModelScopeConfig().ExcludeModels {
		if id == want {
			return true
		}
	}
	return false
}

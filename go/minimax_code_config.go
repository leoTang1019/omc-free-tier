package main

import (
	"fmt"
	"net/url"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	miniMaxCodeProvider              = "minimax-code"
	miniMaxCodeGlobalEntry           = "minimax-code-global"
	miniMaxCodeDisplayName           = "MiniMax Code"
	miniMaxCodeGlobalDisplayName     = "MiniMax Code Global"
	miniMaxCodeDefaultRegion         = "cn"
	miniMaxCodeDefaultMaxConcurrency = 2
)

type miniMaxCodeConfig struct {
	MaxConcurrency int      `yaml:"max_concurrency"`
	Region         string   `yaml:"region"`
	BaseURL        string   `yaml:"base_url"`
	ExcludeModels  []string `yaml:"exclude_models"`
}

func defaultMiniMaxCodeConfig() miniMaxCodeConfig {
	return miniMaxCodeConfig{
		MaxConcurrency: miniMaxCodeDefaultMaxConcurrency,
		Region:         miniMaxCodeDefaultRegion,
	}
}

var miniMaxCodeConfigMu sync.RWMutex
var currentMiniMaxCodeConfig = defaultMiniMaxCodeConfig()

func getMiniMaxCodeConfig() miniMaxCodeConfig {
	miniMaxCodeConfigMu.RLock()
	defer miniMaxCodeConfigMu.RUnlock()
	return currentMiniMaxCodeConfig
}

func prepareMiniMaxCodeConfig(raw []byte) (func(), error) {
	next := defaultMiniMaxCodeConfig()
	if len(raw) > 0 {
		var root map[string]yaml.Node
		if err := yaml.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("invalid plugin configuration")
		}
		if node, ok := root["minimax_code"]; ok && node.Kind != 0 {
			var overlay struct {
				MaxConcurrency *int     `yaml:"max_concurrency"`
				Region         *string  `yaml:"region"`
				BaseURL        *string  `yaml:"base_url"`
				ExcludeModels  []string `yaml:"exclude_models"`
			}
			if err := node.Decode(&overlay); err != nil {
				return nil, fmt.Errorf("invalid minimax_code plugin configuration")
			}
			if overlay.MaxConcurrency != nil {
				next.MaxConcurrency = *overlay.MaxConcurrency
			}
			if overlay.Region != nil {
				next.Region = *overlay.Region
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
		return nil, fmt.Errorf("invalid minimax_code plugin configuration: max_concurrency must be 1-100")
	}
	region, ok := normalizeMiniMaxCodeRegion(next.Region)
	if !ok {
		return nil, fmt.Errorf("invalid minimax_code plugin configuration: region must be cn or global")
	}
	next.Region = region
	base, err := cleanMiniMaxCodeBaseURL(next.BaseURL)
	if err != nil {
		return nil, err
	}
	next.BaseURL = base
	if next.ExcludeModels, err = cleanMiniMaxCodeModelList(next.ExcludeModels); err != nil {
		return nil, err
	}
	return func() {
		miniMaxCodeConfigMu.Lock()
		currentMiniMaxCodeConfig = next
		miniMaxCodeConfigMu.Unlock()
	}, nil
}

func normalizeMiniMaxCodeRegion(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "cn", "china", "mainland":
		return "cn", true
	case "global", "en", "intl", "international", "io", "overseas":
		return "global", true
	}
	return "", false
}

type miniMaxCodeSite struct {
	Region       string
	QueryRegion  string
	Entry        string
	Name         string
	Lang         string
	AccountBase  string
	AgentBase    string
	PlatformBase string
}

var miniMaxCodeSites = map[string]miniMaxCodeSite{
	"cn": {
		Region:       "cn",
		QueryRegion:  "cn",
		Entry:        miniMaxCodeProvider,
		Name:         miniMaxCodeDisplayName,
		Lang:         "zh",
		AccountBase:  "https://account.minimax.cn",
		AgentBase:    "https://agent.minimax.cn",
		PlatformBase: "https://www.minimaxi.com",
	},
	"global": {
		Region:       "global",
		QueryRegion:  "en",
		Entry:        miniMaxCodeGlobalEntry,
		Name:         miniMaxCodeGlobalDisplayName,
		Lang:         "en",
		AccountBase:  "https://account.minimax.io",
		AgentBase:    "https://agent.minimax.io",
		PlatformBase: "https://platform.minimax.io",
	},
}

func miniMaxCodeSiteForRegion(raw string) miniMaxCodeSite {
	region, ok := normalizeMiniMaxCodeRegion(raw)
	if !ok {
		region = miniMaxCodeDefaultRegion
	}
	return miniMaxCodeSites[region]
}

func miniMaxCodeSiteForEntry(raw string) (miniMaxCodeSite, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case miniMaxCodeProvider, "mcode", "minimax":
		return miniMaxCodeSites["cn"], true
	case "minimax-code-global", "minimax-code-intl":
		return miniMaxCodeSites["global"], true
	}
	return miniMaxCodeSite{}, false
}

func cleanMiniMaxCodeModelList(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			id := strings.ToLower(strings.TrimSpace(part))
			if id == "" {
				continue
			}
			if !modelIDLike.MatchString(id) {
				return nil, fmt.Errorf("invalid minimax_code plugin configuration: exclude_models entry %q is not a model id", part)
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

func cleanMiniMaxCodeBaseURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("invalid minimax_code plugin configuration: base_url must be an http(s) URL without query, fragment or userinfo")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func miniMaxCodeModelExcluded(model string) bool {
	want := strings.ToLower(strings.TrimSpace(model))
	if want == "" {
		return false
	}
	for _, id := range getMiniMaxCodeConfig().ExcludeModels {
		if id == want {
			return true
		}
	}
	return false
}

func miniMaxCodeBaseOverride(c miniMaxCodeCredential) string {
	if value := strings.TrimSpace(c.BaseURL); value != "" {
		return value
	}
	return getMiniMaxCodeConfig().BaseURL
}

func miniMaxCodeGatewayRoot(site miniMaxCodeSite, override string) (string, error) {
	base := strings.TrimSpace(override)
	if base == "" {
		base = site.AgentBase
	}
	base = strings.TrimRight(base, "/")
	lower := strings.ToLower(base)
	for _, suffix := range []string{
		"/mavis/api/v1/llm/v1/messages",
		"/mavis/api/v1/llm/v1/models",
		"/mavis/api/v1/llm/v1",
		"/mavis/api/v1/llm",
		"/mavis/api/v1",
	} {
		if strings.HasSuffix(lower, suffix) {
			base = strings.TrimRight(base[:len(base)-len(suffix)], "/")
			break
		}
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("invalid MiniMax Code base URL")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func miniMaxCodeChatURL(site miniMaxCodeSite, override string) (string, error) {
	root, err := miniMaxCodeGatewayRoot(site, override)
	if err != nil {
		return "", err
	}
	return root + "/mavis/api/v1/llm/v1/messages", nil
}

func miniMaxCodeModelsURL(site miniMaxCodeSite, override string) (string, error) {
	root, err := miniMaxCodeGatewayRoot(site, override)
	if err != nil {
		return "", err
	}
	return root + "/mavis/api/v1/models?region=" + url.QueryEscape(site.QueryRegion) + "&buildEnv=prod", nil
}

func miniMaxCodeQuotaBase(site miniMaxCodeSite, override string) (string, error) {
	if strings.TrimSpace(override) == "" {
		return site.PlatformBase, nil
	}
	return miniMaxCodeGatewayRoot(site, override)
}

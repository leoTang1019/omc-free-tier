package opencodego

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	defaultBaseURL    = "https://opencode.ai/inference/go"
	defaultConsoleURL = "https://opencode.ai/console"
	defaultSessionID  = "cpa-main"
	defaultUserAgent  = "opencode/1.2.0"
)

type config struct {
	MaxConcurrency int      `yaml:"max_concurrency"`
	SessionID      string   `yaml:"session_id"`
	UserAgent      string   `yaml:"user_agent"`
	BaseURL        string   `yaml:"base_url"`
	ConsoleURL     string   `yaml:"console_url"`
	Plan           string   `yaml:"plan"`
	ExcludeModels  []string `yaml:"exclude_models"`
	models         *discoveryState
}

var configMu sync.RWMutex
var currentConfig = defaults()

func defaults() config {
	return config{
		MaxConcurrency: 2,
		SessionID:      defaultSessionID,
		UserAgent:      defaultUserAgent,
		BaseURL:        defaultBaseURL,
		ConsoleURL:     defaultConsoleURL,
		Plan:           "auto",
		models:         &discoveryState{},
	}
}

func getConfig() config {
	configMu.RLock()
	defer configMu.RUnlock()
	return currentConfig
}

func parseConfig(raw []byte) (config, error) {
	c := defaults()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &c); err != nil {
			return config{}, fmt.Errorf("invalid opencode-go plugin configuration")
		}
	}
	if c.MaxConcurrency < 1 || c.MaxConcurrency > 100 {
		return config{}, fmt.Errorf("invalid opencode-go plugin configuration: max_concurrency must be 1-100")
	}
	c.SessionID = strings.TrimSpace(c.SessionID)
	if !validHeaderValue(c.SessionID, 128) {
		return config{}, fmt.Errorf("invalid opencode-go plugin configuration: session_id must be a non-empty header value")
	}
	c.UserAgent = strings.TrimSpace(c.UserAgent)
	if !validHeaderValue(c.UserAgent, 256) {
		return config{}, fmt.Errorf("invalid opencode-go plugin configuration: user_agent must be a non-empty header value")
	}
	var err error
	if c.BaseURL, err = cleanURL(c.BaseURL, "base_url"); err != nil {
		return config{}, err
	}
	if c.ConsoleURL, err = cleanURL(c.ConsoleURL, "console_url"); err != nil {
		return config{}, err
	}
	rawPlan := strings.TrimSpace(c.Plan)
	if rawPlan == "" {
		rawPlan = "auto"
	}
	normalizedPlan := normalizePlanTier(rawPlan)
	if normalizedPlan == "" {
		return config{}, fmt.Errorf("invalid opencode-go plugin configuration: plan must be auto, go, go-plus or go-teams")
	}
	c.Plan = normalizedPlan
	if c.ExcludeModels, err = cleanModelList(c.ExcludeModels); err != nil {
		return config{}, err
	}
	return c, nil
}

func applyConfig(c config) {
	configMu.Lock()
	if c.BaseURL == currentConfig.BaseURL {
		c.models = currentConfig.models
	}
	currentConfig = c
	configMu.Unlock()
}

func cleanURL(raw, field string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("invalid opencode-go plugin configuration: %s must not be empty", field)
	}
	parsed := parseHTTPSURL(value)
	if parsed == nil || parsed.ForceQuery || parsed.RawQuery != "" || !cleanEndpointPath(parsed) {
		return "", fmt.Errorf("invalid opencode-go plugin configuration: %s must be an HTTPS base URL", field)
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func parseHTTPSURL(value string) *url.URL {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return nil
	}
	return parsed
}

func sameHTTPSOrigin(a, b *url.URL) bool {
	if a == nil || b == nil || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	port := func(u *url.URL) string {
		if u.Port() == "" {
			return "443"
		}
		return u.Port()
	}
	return port(a) == port(b)
}

func cleanEndpointPath(u *url.URL) bool {
	escaped := strings.ToLower(u.EscapedPath())
	if strings.ContainsAny(u.Path, "\\%") || strings.Contains(escaped, "%2f") {
		return false
	}
	value := strings.TrimSuffix(u.Path, "/")
	return value == "" || path.Clean(value) == value
}

func validHeaderValue(value string, maxLen int) bool {
	if value == "" || len(value) > maxLen {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

var modelIDLike = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func cleanModelList(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			id := strings.ToLower(strings.TrimSpace(part))
			if id == "" {
				continue
			}
			if !modelIDLike.MatchString(id) {
				return nil, fmt.Errorf("invalid opencode-go plugin configuration: exclude_models entry %q is not a model id", part)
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

func (c config) modelExcluded(model string) bool {
	want := strings.ToLower(strings.TrimSpace(model))
	if want == "" {
		return false
	}
	for _, id := range c.ExcludeModels {
		if id == want {
			return true
		}
	}
	return false
}

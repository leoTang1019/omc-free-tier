package main

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
	"github.com/leoTang1019/omc-free-tier/internal/opencodezen"
	"gopkg.in/yaml.v3"
)

// defaultAppVersion and defaultCLIVersion are the desktop build and the CLI it
// bundles that the plugin presents itself as. WorkBuddy refuses a chat whose
// User-Agent does not start "WorkBuddy/<version>" (error 10085), so both are
// configuration: a vendor build bump is a config change, not a new release.
const (
	defaultAppVersion   = "5.13.1"
	defaultCLIVersion   = "2.185.0"
	defaultAIAppVersion = "5.12.5"
	defaultAICLIVersion = "2.181.0"
	defaultOpenAISDKVer = "7.39.0"
	defaultElectronNode = "v22.21.1"
)

type config struct {
	// Site is the fallback build for a login request that names no entry.
	Site string `yaml:"site"`
	// MaxConcurrency bounds simultaneous requests per credential.
	MaxConcurrency int `yaml:"max_concurrency"`
	// IntMaxConcurrency bounds simultaneous requests for workbuddy-ai.
	IntMaxConcurrency int `yaml:"intl_max_concurrency"`
	// AppVersion is the WorkBuddy desktop version the client claims.
	AppVersion string `yaml:"app_version"`
	// CLIVersion is the CLI version the client claims.
	CLIVersion string `yaml:"cli_version"`
	// IntAppVersion and IntCLIVersion are the international build's defaults.
	IntAppVersion string `yaml:"intl_app_version"`
	IntCLIVersion string `yaml:"intl_cli_version"`
	// ExcludeModels are model ids this plugin never advertises. WorkBuddy's
	// product config lists models an account's plan does not include, and the
	// only way to learn that is to be refused; naming them here keeps them out
	// of the list from the first request, so CPA never routes one to this
	// credential.
	ExcludeModels []string `yaml:"exclude_models"`
	// SanitizeFingerprints rewrites known client-template fingerprints that
	// WorkBuddy's request inspector mistakes for an unapproved channel.
	SanitizeFingerprints bool `yaml:"sanitize_fingerprints"`
	// ToolMarkupRepair converts leaked native DSML tool syntax into tool_calls.
	ToolMarkupRepair bool `yaml:"tool_markup_repair"`
	// ModelQuotaSkipPercent parks a credential's model locally once its 24h
	// usage.quota window reaches this percentage (0 disables parking).
	ModelQuotaSkipPercent int `yaml:"model_quota_skip_percent"`
	// ProviderModelPrefix qualifies every advertised model id and display name
	// with its provider instance, so identical models from different providers
	// stay distinguishable in Codex and route to the chosen provider.
	ProviderModelPrefix bool `yaml:"provider_model_prefix"`
	// RiskControl contains optional client-side admission limits for WorkBuddy.
	RiskControl riskControlConfig `yaml:"risk_control"`
	// DisabledProviders names provider instances this plugin does not route:
	// workbuddy, workbuddy-ai, sensenova, modelscope, opencode-zen-free,
	// opencode-go, minimax-code or aistudio2api.
	DisabledProviders []string `yaml:"disabled_providers"`
	// DisabledModels names provider-scoped models this plugin never advertises
	// or executes. Each entry is "provider:model"; existing per-provider
	// exclude_models lists remain supported and are merged with this list.
	DisabledModels []string `yaml:"disabled_models"`
	// Automation configures the recurring free-service automation engine.
	Automation automationYAMLConfig `yaml:"automation"`
	// automationResolved is the validated engine configuration derived from
	// Automation during configure(). It is never read from YAML directly.
	automationResolved automation.Config `yaml:"-"`
}

type automationStringList []string

// riskControlConfig adds spacing and budget limits on the plugin side. CPA owns
// credential selection and cooldowns; these limits reduce how often a WorkBuddy
// account is exposed to admission failures in the first place.
type riskControlConfig struct {
	Enabled                bool `yaml:"enabled"`
	MaxGlobalConcurrency   int  `yaml:"max_global_concurrency"`
	MaxRPM                 int  `yaml:"max_rpm"`
	MaxTPM                 int  `yaml:"max_tpm"`
	JitterMilliseconds     int  `yaml:"jitter_milliseconds"`
	RestrictionHoldSeconds int  `yaml:"restriction_hold_seconds"`
}

func (s *automationStringList) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		*s = automationStringList{value.Value}
		return nil
	case yaml.SequenceNode:
		var values []string
		if err := value.Decode(&values); err != nil {
			return err
		}
		*s = automationStringList(values)
		return nil
	default:
		return fmt.Errorf("automation schedule time must be a string or a list of strings")
	}
}

type automationJobYAML struct {
	Enabled  *bool                `yaml:"enabled"`
	At       automationStringList `yaml:"at"`
	Interval string               `yaml:"interval"`
}

type automationProviderYAML struct {
	Enabled *bool                        `yaml:"enabled"`
	Jobs    map[string]automationJobYAML `yaml:"jobs"`
}

type automationYAMLConfig struct {
	Enabled               bool                              `yaml:"enabled"`
	Timezone              string                            `yaml:"timezone"`
	RunOnStart            *bool                             `yaml:"run_on_start"`
	AccountDelay          string                            `yaml:"account_delay"`
	StateDir              string                            `yaml:"state_dir"`
	StreakRedeemOnCheckin bool                              `yaml:"streak_redeem_on_checkin"`
	Providers             map[string]automationProviderYAML `yaml:"providers"`
}

var defaultAutomationJobs = map[string]automationJobYAML{
	"checkin": {Enabled: boolPtr(true), At: automationStringList{"08:40,20:40"}},
	"tasks":   {Enabled: boolPtr(true), At: automationStringList{"09:10"}},
	"growth":  {Enabled: boolPtr(true), At: automationStringList{"09:40"}},
}

func boolPtr(v bool) *bool { return &v }

func validAutomationClock(raw string) bool {
	for _, item := range strings.Split(raw, ",") {
		s := strings.TrimSpace(item)
		parts := strings.Split(s, ":")
		if len(parts) != 2 || len(parts[1]) != 2 {
			return false
		}
		h, errH := strconv.Atoi(parts[0])
		m, errM := strconv.Atoi(parts[1])
		if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
			return false
		}
	}
	return true
}

func resolveAutomationConfig(raw automationYAMLConfig) (automation.Config, error) {
	out := automation.Config{
		Enabled:    raw.Enabled,
		Timezone:   strings.TrimSpace(raw.Timezone),
		RunOnStart: raw.RunOnStart == nil || *raw.RunOnStart,
		StateDir:   strings.TrimSpace(raw.StateDir),
		Providers:  map[string]automation.ProviderConfig{},
	}
	if out.Timezone == "" {
		out.Timezone = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(out.Timezone); err != nil {
		return out, fmt.Errorf("invalid workbuddy plugin configuration: automation.timezone %q is invalid", raw.Timezone)
	}
	delayRaw := strings.TrimSpace(raw.AccountDelay)
	if delayRaw == "" {
		delayRaw = "2s"
	}
	delay, err := time.ParseDuration(delayRaw)
	if err != nil || delay < 0 || delay > time.Minute {
		return out, fmt.Errorf("invalid workbuddy plugin configuration: automation.account_delay must be a duration between 0s and 1m")
	}
	out.AccountDelay = delay

	convertJob := func(providerID, jobID string, src automationJobYAML, defaults *automationJobYAML) (automation.JobConfig, error) {
		var cfg automation.JobConfig
		enabled := true
		if src.Enabled != nil {
			enabled = *src.Enabled
		} else if defaults != nil && defaults.Enabled != nil {
			enabled = *defaults.Enabled
		}
		cfg.Enabled = boolPtr(enabled)
		values := append([]string(nil), src.At...)
		if len(values) == 0 && defaults != nil {
			values = append([]string(nil), defaults.At...)
		}
		if len(values) > 0 {
			for _, value := range values {
				if strings.TrimSpace(value) == "" || !validAutomationClock(value) {
					return cfg, fmt.Errorf("invalid workbuddy plugin configuration: automation.providers.%s.jobs.%s.at %q is invalid", providerID, jobID, value)
				}
			}
			cfg.At = values
		}
		intervalRaw := strings.TrimSpace(src.Interval)
		if intervalRaw == "" && defaults != nil {
			intervalRaw = strings.TrimSpace(defaults.Interval)
		}
		if intervalRaw != "" {
			interval, err := time.ParseDuration(intervalRaw)
			if err != nil || interval <= 0 {
				return cfg, fmt.Errorf("invalid workbuddy plugin configuration: automation.providers.%s.jobs.%s.interval %q is invalid", providerID, jobID, src.Interval)
			}
			cfg.Interval = interval
		}
		if len(cfg.At) == 0 && cfg.Interval == 0 {
			return cfg, fmt.Errorf("invalid workbuddy plugin configuration: automation.providers.%s.jobs.%s needs at or interval", providerID, jobID)
		}
		return cfg, nil
	}

	// Resolve the built-in WorkBuddy provider first so partial overrides keep
	// the shipped schedules for jobs that were not mentioned.
	wbRaw := raw.Providers["workbuddy"]
	wbCfg := automation.ProviderConfig{Enabled: boolPtr(true), Jobs: map[string]automation.JobConfig{}}
	if wbRaw.Enabled != nil {
		wbCfg.Enabled = boolPtr(*wbRaw.Enabled)
	}
	for jobID, defaultJob := range defaultAutomationJobs {
		src := wbRaw.Jobs[jobID]
		cfg, err := convertJob("workbuddy", jobID, src, &defaultJob)
		if err != nil {
			return out, err
		}
		wbCfg.Jobs[jobID] = cfg
	}
	for jobID := range wbRaw.Jobs {
		if _, builtin := defaultAutomationJobs[jobID]; builtin {
			continue
		}
		cfg, err := convertJob("workbuddy", jobID, wbRaw.Jobs[jobID], nil)
		if err != nil {
			return out, err
		}
		wbCfg.Jobs[jobID] = cfg
	}
	out.Providers["workbuddy"] = wbCfg

	for providerID, providerRaw := range raw.Providers {
		if providerID == "workbuddy" {
			continue
		}
		pcfg := automation.ProviderConfig{Enabled: boolPtr(true), Jobs: map[string]automation.JobConfig{}}
		if providerRaw.Enabled != nil {
			pcfg.Enabled = boolPtr(*providerRaw.Enabled)
		}
		for jobID, jobRaw := range providerRaw.Jobs {
			cfg, err := convertJob(providerID, jobID, jobRaw, nil)
			if err != nil {
				return out, err
			}
			pcfg.Jobs[jobID] = cfg
		}
		out.Providers[providerID] = pcfg
	}
	return out, nil
}

func automationConfigFieldDefault() map[string]any {
	return map[string]any{
		"enabled":                  false,
		"timezone":                 "Asia/Shanghai",
		"run_on_start":             true,
		"account_delay":            "2s",
		"streak_redeem_on_checkin": false,
		"state_dir":                "",
		"providers": map[string]any{
			"workbuddy": map[string]any{
				"enabled": true,
				"jobs": map[string]any{
					"checkin": map[string]any{"enabled": true, "at": "08:40,20:40"},
					"tasks":   map[string]any{"enabled": true, "at": "09:10"},
					"growth":  map[string]any{"enabled": true, "at": "09:40"},
				},
			},
		},
	}
}

var configMu sync.RWMutex
var configCommitMu sync.Mutex
var currentConfig = defaults()

func defaults() config {
	return config{
		Site:                 siteWorkBuddy,
		MaxConcurrency:       3,
		IntMaxConcurrency:    1,
		AppVersion:           defaultAppVersion,
		CLIVersion:           defaultCLIVersion,
		IntAppVersion:        defaultAIAppVersion,
		IntCLIVersion:        defaultAICLIVersion,
		ProviderModelPrefix:  true,
		SanitizeFingerprints: true,
		RiskControl: riskControlConfig{
			MaxGlobalConcurrency:   6,
			JitterMilliseconds:     1500,
			RestrictionHoldSeconds: 1800,
		},
	}
}

func getConfig() config { configMu.RLock(); defer configMu.RUnlock(); return currentConfig }

func configure(raw []byte) error {
	c := defaults()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &c); err != nil {
			return fmt.Errorf("invalid plugin configuration")
		}
	}
	c.Site = strings.ToLower(strings.TrimSpace(c.Site))
	if c.Site == "" {
		c.Site = siteWorkBuddy
	}
	if _, ok := siteFor(c.Site); !ok {
		return fmt.Errorf("invalid workbuddy plugin configuration: site must be workbuddy or workbuddy-ai")
	}
	if c.MaxConcurrency < 1 || c.MaxConcurrency > 100 {
		return fmt.Errorf("invalid workbuddy plugin configuration: max_concurrency must be 1-100")
	}
	if c.IntMaxConcurrency < 1 || c.IntMaxConcurrency > 100 {
		return fmt.Errorf("invalid workbuddy plugin configuration: intl_max_concurrency must be 1-100")
	}
	if c.RiskControl.MaxGlobalConcurrency < 1 || c.RiskControl.MaxGlobalConcurrency > 100 {
		return fmt.Errorf("invalid workbuddy plugin configuration: risk_control.max_global_concurrency must be 1-100")
	}
	if c.RiskControl.MaxRPM < 0 {
		return fmt.Errorf("invalid workbuddy plugin configuration: risk_control.max_rpm must be zero or positive")
	}
	if c.RiskControl.MaxTPM < 0 {
		return fmt.Errorf("invalid workbuddy plugin configuration: risk_control.max_tpm must be zero or positive")
	}
	if c.RiskControl.JitterMilliseconds < 0 || c.RiskControl.JitterMilliseconds > 60000 {
		return fmt.Errorf("invalid workbuddy plugin configuration: risk_control.jitter_milliseconds must be 0-60000")
	}
	if c.RiskControl.RestrictionHoldSeconds < 0 || c.RiskControl.RestrictionHoldSeconds > 86400 {
		return fmt.Errorf("invalid workbuddy plugin configuration: risk_control.restriction_hold_seconds must be 0-86400")
	}
	if c.ModelQuotaSkipPercent < 0 || c.ModelQuotaSkipPercent > 100 {
		return fmt.Errorf("invalid workbuddy plugin configuration: model_quota_skip_percent must be 0-100")
	}
	var err error
	if c.AppVersion, err = cleanVersion(c.AppVersion, "app_version"); err != nil {
		return err
	}
	if c.CLIVersion, err = cleanVersion(c.CLIVersion, "cli_version"); err != nil {
		return err
	}
	if c.IntAppVersion, err = cleanVersion(c.IntAppVersion, "intl_app_version"); err != nil {
		return err
	}
	if c.IntCLIVersion, err = cleanVersion(c.IntCLIVersion, "intl_cli_version"); err != nil {
		return err
	}
	excluded, err := cleanModelList(c.ExcludeModels)
	if err != nil {
		return err
	}
	c.ExcludeModels = excluded
	disabledProviders, err := cleanDisabledProviders(c.DisabledProviders)
	if err != nil {
		return err
	}
	c.DisabledProviders = disabledProviders
	disabledModels, err := cleanDisabledModels(c.DisabledModels)
	if err != nil {
		return err
	}
	c.DisabledModels = disabledModels
	resolvedAutomation, err := resolveAutomationConfig(c.Automation)
	if err != nil {
		return err
	}
	c.automationResolved = resolvedAutomation
	prepareProviders := [...]func([]byte) (func(), error){
		opencodezen.PrepareRootConfig,
		opencodego.PrepareRootConfig,
		prepareSenseNovaConfig,
		prepareModelScopeConfig,
		prepareMiniMaxCodeConfig,
		prepareAIStudio2APIConfig,
	}
	var applyProviders [len(prepareProviders)]func()
	for i, prepare := range prepareProviders {
		apply, err := prepare(raw)
		if err != nil {
			return err
		}
		applyProviders[i] = apply
	}

	configCommitMu.Lock()
	defer configCommitMu.Unlock()
	for _, apply := range applyProviders {
		apply()
	}
	configMu.Lock()
	currentConfig = c
	configMu.Unlock()
	applyAutomationConfig(resolvedAutomation)
	return nil
}

// cleanModelList normalizes the model ids a config names: trimmed, lowercased,
// deduplicated, and kept to ids a model can actually have. A value that cannot
// be a model id is a configuration error rather than a silently ignored line.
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
			if len(id) > 128 || !modelIDLike.MatchString(id) {
				return nil, fmt.Errorf("invalid workbuddy plugin configuration: exclude_models entry %q is not a model id", part)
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

// modelExcluded reports a model the configuration keeps out of the published
// list, whatever WorkBuddy's own config says about it.
func modelExcluded(model string) bool {
	want := strings.ToLower(strings.TrimSpace(model))
	if want == "" {
		return false
	}
	for _, id := range getConfig().ExcludeModels {
		if id == want {
			return true
		}
	}
	return false
}

// pluginProviderOrder is the stable order used by configuration validation and
// the management console. WorkBuddy's two builds are separate provider
// instances even though they share one CPA credential key.
var pluginProviderOrder = []string{siteWorkBuddy, siteWorkBuddyAI, senseNovaProvider, modelScopeProvider, opencodezen.Provider(), opencodego.Provider(), miniMaxCodeProvider, aiStudioProvider}

func normalizePluginProviderID(raw string) (string, bool) {
	id := strings.ToLower(strings.TrimSpace(raw))
	if id == "workbuddyai" {
		id = siteWorkBuddyAI
	}
	switch id {
	case "opencode-go-oauth", "opencode_go":
		id = opencodego.Provider()
	case "minimax", "mcode", miniMaxCodeGlobalEntry, "minimax-code-intl":
		id = miniMaxCodeProvider
	case "aistudio", "google-aistudio":
		id = aiStudioProvider
	}
	for _, allowed := range pluginProviderOrder {
		if id == allowed {
			return id, true
		}
	}
	return "", false
}

func cleanDisabledProviders(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			if strings.TrimSpace(part) == "" {
				continue
			}
			id, ok := normalizePluginProviderID(part)
			if !ok {
				return nil, fmt.Errorf("invalid plugin configuration: disabled_providers entry %q is not a supported provider", strings.TrimSpace(part))
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out, nil
}

func cleanDisabledModels(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			providerRaw, modelRaw, ok := strings.Cut(part, ":")
			if !ok {
				return nil, fmt.Errorf("invalid plugin configuration: disabled_models entry %q must use provider:model", part)
			}
			providerID, okProvider := normalizePluginProviderID(providerRaw)
			if !okProvider {
				return nil, fmt.Errorf("invalid plugin configuration: disabled_models entry %q names an unsupported provider", part)
			}
			modelID := strings.ToLower(strings.TrimSpace(modelRaw))
			if (providerID == modelScopeProvider && !validModelScopeModelID(modelID)) ||
				(providerID != modelScopeProvider && (modelID == "" || len(modelID) > 128 || !modelIDLike.MatchString(modelID))) {
				return nil, fmt.Errorf("invalid plugin configuration: disabled_models entry %q is not a model id", part)
			}
			entry := providerID + ":" + modelID
			if _, dup := seen[entry]; dup {
				continue
			}
			seen[entry] = struct{}{}
			out = append(out, entry)
		}
	}
	return out, nil
}

func providerDisabled(id string) bool {
	normalized, ok := normalizePluginProviderID(id)
	if !ok {
		return false
	}
	for _, disabled := range getConfig().DisabledProviders {
		if disabled == normalized {
			return true
		}
	}
	return false
}

func providerEnabled(id string) bool {
	return !providerDisabled(id)
}

func modelConfigDisabled(provider, model string) bool {
	providerID, ok := normalizePluginProviderID(provider)
	if !ok {
		return false
	}
	modelID := strings.ToLower(strings.TrimSpace(model))
	if modelID == "" {
		return false
	}
	want := providerID + ":" + modelID
	for _, disabled := range getConfig().DisabledModels {
		if disabled == want {
			return true
		}
	}
	return false
}

func modelDisabled(provider, model string) bool {
	return providerDisabled(provider) || modelConfigDisabled(provider, model)
}

// cleanVersion keeps a version string usable in a User-Agent: digits and dots,
// short, and never blank.
func cleanVersion(value, field string) (string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return "", fmt.Errorf("invalid workbuddy plugin configuration: %s must not be empty", field)
	}
	if len(v) > 32 {
		return "", fmt.Errorf("invalid workbuddy plugin configuration: %s must be at most 32 characters", field)
	}
	for _, r := range v {
		if (r < '0' || r > '9') && r != '.' && r != '-' && r != '+' && r != '_' {
			return "", fmt.Errorf("invalid workbuddy plugin configuration: %s must be a version string", field)
		}
	}
	return v, nil
}

// configuredSpec adopts the pinned client identity, so the build a config names
// is what every request claims.
func configuredSpec(id string) (siteSpec, bool) {
	s, ok := siteFor(id)
	if !ok {
		return s, false
	}
	cfg := getConfig()
	if s.AI {
		s.App = cfg.IntAppVersion
		s.CLI = cfg.IntCLIVersion
	} else {
		s.App = cfg.AppVersion
		s.CLI = cfg.CLIVersion
	}
	return s, true
}

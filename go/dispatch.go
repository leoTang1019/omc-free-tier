package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
	"github.com/leoTang1019/omc-free-tier/internal/opencodezen"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var pluginVersion = "0.19.0"

type rpcAuthStart struct {
	pluginapi.AuthLoginStartRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcAuthPoll struct {
	pluginapi.AuthLoginPollRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcAuthRefresh struct {
	pluginapi.AuthRefreshRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcModel struct {
	pluginapi.AuthModelRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcQuota struct {
	pluginapi.QuotaFetchRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcQuotaReset struct {
	pluginapi.QuotaResetRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcManagement struct {
	pluginapi.ManagementRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcExecution struct {
	pluginapi.ExecutorRequest
	CallbackID string `json:"host_callback_id"`
	StreamID   string `json:"stream_id"`
}
type rpcExecutorHTTPRequest struct {
	pluginapi.ExecutorHTTPRequest
	CallbackID string `json:"host_callback_id"`
}

func unmarshal(raw []byte, out any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if json.Unmarshal(raw, out) != nil {
		return pluginabi.NewError("invalid_request", "invalid plugin request", 400)
	}
	return nil
}

// authEntries publishes the OAuth/indexable login cards. SenseNova intentionally
// has no card here: its free service uses API keys, not a browser sign-in flow.
func authEntries() []pluginapi.AuthProviderEntry {
	return []pluginapi.AuthProviderEntry{
		{Identifier: siteWorkBuddy, Name: "WorkBuddy", Logo: resourceAssetURL(workbuddyMark)},
		{Identifier: siteWorkBuddyAI, Name: "WorkBuddy AI", Logo: resourceAssetURL(aiLogo)},
		{Identifier: opencodezen.Provider(), Name: "OpenCode Zen Free", Logo: resourceAssetURL(zenMark)},
		{Identifier: opencodego.Provider(), Name: "OpenCode Go", Logo: resourceAssetURL(openCodeGoMark)},
		{Identifier: miniMaxCodeProvider, Name: miniMaxCodeDisplayName, Logo: resourceAssetURL(minimaxMark)},
		{Identifier: miniMaxCodeGlobalEntry, Name: miniMaxCodeGlobalDisplayName, Logo: resourceAssetURL(minimaxMark)},
		{Identifier: aiStudioProvider, Name: aiStudioDisplayName, Logo: resourceAssetURL(aiStudioMark)},
	}
}

func openCodeZenConfigFieldDefault() map[string]any {
	return map[string]any{
		"max_concurrency":  2,
		"opencode_version": "2.2.5",
		"exclude_models":   []string{},
	}
}

func openCodeGoConfigFieldDefault() map[string]any {
	return map[string]any{
		"max_concurrency": 2,
		"session_id":      "cpa-main",
		"user_agent":      "opencode/1.2.0",
		"base_url":        "https://opencode.ai/inference/go",
		"console_url":     "https://opencode.ai/console",
		"plan":            "auto",
		"exclude_models":  []string{},
	}
}

func senseNovaConfigFieldDefault() map[string]any {
	return map[string]any{
		"max_concurrency": 1,
		"base_url":        defaultSenseNovaBaseURL,
		"exclude_models":  []string{},
	}
}

func modelScopeConfigFieldDefault() map[string]any {
	return map[string]any{
		"max_concurrency": 1,
		"base_url":        defaultModelScopeBaseURL,
		"exclude_models":  []string{},
	}
}

func miniMaxCodeConfigFieldDefault() map[string]any {
	return map[string]any{
		"max_concurrency": 2,
		"region":          "cn",
		"base_url":        "",
		"exclude_models":  []string{},
	}
}

func registration() any {
	return map[string]any{
		"schema_version": pluginabi.SchemaVersion,
		"metadata": pluginapi.Metadata{
			Name:             "OMC Free Tier",
			Version:          pluginVersion,
			Author:           "Nolan Teh",
			GitHubRepository: "https://github.com/leoTang1019/omc-free-tier",
			Logo:             resourceAssetURL(pluginLogo),
			ConfigFields: []pluginapi.ConfigField{
				{Name: "site", Type: pluginapi.ConfigFieldTypeEnum, Default: siteWorkBuddy, EnumValues: []string{siteWorkBuddy, siteWorkBuddyAI}, Description: "WorkBuddy fallback build for a login request that names no entry: workbuddy (default, China build) or workbuddy-ai (international build). The panel's WorkBuddy / WorkBuddy AI entries pick their own build and do not read this."},
				{Name: "max_concurrency", Type: pluginapi.ConfigFieldTypeInteger, Default: 3, Description: "Maximum simultaneous WorkBuddy requests per credential (default 3)."},
				{Name: "intl_max_concurrency", Type: pluginapi.ConfigFieldTypeInteger, Default: 1, Description: "Maximum simultaneous WorkBuddy AI requests per credential (default 1)."},
				{Name: "app_version", Type: pluginapi.ConfigFieldTypeString, Default: defaultAppVersion, Description: "WorkBuddy China desktop version the client claims in its User-Agent (default 5.13.1). WorkBuddy refuses a chat that does not name a WorkBuddy client."},
				{Name: "cli_version", Type: pluginapi.ConfigFieldTypeString, Default: defaultCLIVersion, Description: "WorkBuddy China CLI version the client claims in its User-Agent (default 2.185.0)."},
				{Name: "intl_app_version", Type: pluginapi.ConfigFieldTypeString, Default: defaultAIAppVersion, Description: "WorkBuddy AI desktop version the client claims in its User-Agent (default 5.12.5)."},
				{Name: "intl_cli_version", Type: pluginapi.ConfigFieldTypeString, Default: defaultAICLIVersion, Description: "WorkBuddy AI CLI version the client claims in its User-Agent (default 2.181.0)."},
				{Name: "risk_control", Type: pluginapi.ConfigFieldTypeObject, Default: map[string]any{"enabled": false, "max_global_concurrency": 6, "max_rpm": 0, "max_tpm": 0, "jitter_milliseconds": 1500, "restriction_hold_seconds": 1800}, Description: "WorkBuddy admission and risk-control settings: optional RPM/TPM guard (enabled, max_global_concurrency, max_rpm, max_tpm, jitter_milliseconds) and restriction_hold_seconds (default 1800 cap on cross-account 11140 wave holds; 0 disables site holds while still stopping rotation on the triggering request)."},
				{Name: "exclude_models", Type: pluginapi.ConfigFieldTypeArray, Default: []string{}, Description: "WorkBuddy model ids this plugin never advertises, even if the account's product config lists them."},
				{Name: "sanitize_fingerprints", Type: pluginapi.ConfigFieldTypeBoolean, Default: true, Description: "Rewrite known Claude Code/Codex template fingerprints before sending to WorkBuddy to avoid 11128 channel refusals."},
				{Name: "tool_markup_repair", Type: pluginapi.ConfigFieldTypeBoolean, Default: false, Description: "Opt-in: rewrite leaked DeepSeek DSML tool-call markup in plain content into structured tool_calls when the response has no structured tool calls (buffered non-streaming also requires finish_reason=stop). Off by default."},
				{Name: "model_quota_skip_percent", Type: pluginapi.ConfigFieldTypeInteger, Default: 0, Description: "Park a WorkBuddy (credential, model) locally once its usage.quota 24h window percent reaches this threshold, until reset_at (0 disables; 1-100 enables). Returns model-scoped 429 transient_rate_limit so CPA can pick another credential without account quota penalties."},
				{Name: "provider_model_prefix", Type: pluginapi.ConfigFieldTypeBoolean, Default: true, Description: "Prepend the provider instance to every advertised model id and display name (for example workbuddy-ai/glm-5.3 and WorkBuddy AI · GLM-5.3) so the same model stays distinguishable and selectable across providers in Codex. Set false to keep unprefixed ids and names."},
				{Name: "disabled_providers", Type: pluginapi.ConfigFieldTypeArray, Default: []string{}, Description: "Provider instances disabled at routing time: workbuddy, workbuddy-ai, sensenova, modelscope, opencode-zen-free, opencode-go, minimax-code, aistudio2api. Disabled providers publish no models and reject execution while their credentials and settings are kept."},
				{Name: "disabled_models", Type: pluginapi.ConfigFieldTypeArray, Default: []string{}, Description: "Provider-scoped model ids disabled at routing time, written as provider:model (for example sensenova:glm-5.3 or modelscope:qwen/qwen3.5-27b). Merged with each provider's exclude_models list."},
				{Name: "automation", Type: pluginapi.ConfigFieldTypeObject, Default: automationConfigFieldDefault(), Description: "WorkBuddy server-side free-service automation. When enabled, each credential runs scheduled check-in, task-center acceptance/claiming, and growth-center jobs without a desktop client. Schedules use automation.timezone (default Asia/Shanghai); state is stored under the CPA auth directory unless automation.state_dir is set."},
				{Name: "opencode_zen", Type: pluginapi.ConfigFieldTypeObject, Default: openCodeZenConfigFieldDefault(), Description: "OpenCode Zen free tier settings: max_concurrency (default 2), opencode_version (default 2.2.5), exclude_models."},
				{Name: "opencode_go", Type: pluginapi.ConfigFieldTypeObject, Default: openCodeGoConfigFieldDefault(), Description: "OpenCode Go subscription settings: max_concurrency (default 2), session_id, user_agent, base_url, console_url, plan (auto/go/go-plus/go-teams), exclude_models. Supports device-code OAuth and live allowance quota."},
				{Name: "sensenova", Type: pluginapi.ConfigFieldTypeObject, Default: senseNovaConfigFieldDefault(), Description: "SenseNova public-beta free API settings: max_concurrency (default 1), base_url (default https://token.sensenova.cn/v1), exclude_models. Accounts are API-key auth files with type sensenova."},
				{Name: "modelscope", Type: pluginapi.ConfigFieldTypeObject, Default: modelScopeConfigFieldDefault(), Description: "ModelScope API-Inference settings: max_concurrency (default 1), base_url (default https://api-inference.modelscope.cn/v1), exclude_models. Accounts are API-key auth files with type modelscope."},
				{Name: "minimax_code", Type: pluginapi.ConfigFieldTypeObject, Default: miniMaxCodeConfigFieldDefault(), Description: "MiniMax Code OAuth settings: max_concurrency (default 2), region for legacy logins (cn or global), optional base_url override, exclude_models. Use the MiniMax Code / MiniMax Code Global OAuth cards for device-code sign-in."},
				{Name: "aistudio2api", Type: pluginapi.ConfigFieldTypeObject, Default: aiStudio2APIConfigFieldDefault(), Description: "Google AI Studio settings: data_dir (default ~/.aistudio2api), proxy, warm_workers, max_active_workers, per_account_concurrency, enable_assistant_models (default false; high-risk -build models), max_regenerations, search_model_aliases, hide_models, exclude_models. Sign in with the Google AI Studio OAuth card or import an AI Studio credential JSON."},
			},
		},
		"capabilities": map[string]any{
			"auth_provider":           true,
			"model_provider":          true,
			"executor":                true,
			"executor_model_scope":    "oauth",
			"executor_input_formats":  []string{"openai"},
			"executor_output_formats": []string{"openai"},
			"quota_provider":          true,
			"management_api":          true,
		},
	}
}

// dispatchProviderKind maps an auth provider key and/or persisted credential to
// the package that owns it. WorkBuddy AI and MiniMax Code Global share their
// family's credential and execution path; SenseNova, OpenCode Zen and OpenCode
// Go remain separate provider keys.
func dispatchProviderKind(provider string, storage []byte) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	switch p {
	case siteWorkBuddy, siteWorkBuddyAI, "workbuddyai":
		return credentialProvider
	case opencodezen.Provider():
		return opencodezen.Provider()
	case opencodego.Provider(), "opencode-go-oauth", "opencode_go":
		return opencodego.Provider()
	case senseNovaProvider:
		return senseNovaProvider
	case modelScopeProvider:
		return modelScopeProvider
	case miniMaxCodeProvider, miniMaxCodeGlobalEntry, "minimax", "mcode", "minimax-code-intl":
		return miniMaxCodeProvider
	case aiStudioProvider, "aistudio", "google-aistudio":
		return aiStudioProvider
	}
	if len(storage) > 0 {
		var probe struct {
			Type         string `json:"type"`
			Site         string `json:"site"`
			OAuth        string `json:"oauth_provider"`
			Access       string `json:"access"`
			Refresh      string `json:"refresh"`
			APIKey       string `json:"api_key"`
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			Region       string `json:"region"`
			OrgID        string `json:"org_id"`
			ConsoleURL   string `json:"console_url"`
			Metadata     struct {
				Server string `json:"server"`
			} `json:"metadata"`
		}
		if json.Unmarshal(storage, &probe) == nil {
			switch strings.ToLower(strings.TrimSpace(probe.Type)) {
			case opencodezen.Provider():
				return opencodezen.Provider()
			case opencodego.Provider(), "opencode-go-oauth", "opencode_go":
				return opencodego.Provider()
			case senseNovaProvider:
				return senseNovaProvider
			case modelScopeProvider:
				return modelScopeProvider
			case miniMaxCodeProvider, miniMaxCodeGlobalEntry, "mcode":
				return miniMaxCodeProvider
			case aiStudioProvider, "aistudio", "google-aistudio":
				return aiStudioProvider
			case credentialProvider:
				if probe.Site != "" {
					return credentialProvider
				}
				if probe.Access == "public" {
					return opencodezen.Provider()
				}
			case pluginStoreID:
				if probe.OrgID != "" || strings.Contains(strings.ToLower(probe.ConsoleURL), "opencode.ai/console") || strings.Contains(strings.ToLower(probe.Metadata.Server), "opencode.ai") {
					return opencodego.Provider()
				}
				if probe.APIKey != "" || probe.AccessToken != "" {
					return senseNovaProvider
				}
			}
			if probe.Site == "" && probe.Access == "public" {
				return opencodezen.Provider()
			}
			if probe.Site == "" && (probe.OrgID != "" || strings.Contains(strings.ToLower(probe.ConsoleURL), "opencode.ai/console")) && (probe.Access != "" || probe.AccessToken != "" || probe.APIKey != "") {
				return opencodego.Provider()
			}
			if probe.Site == "" && strings.Contains(strings.ToLower(probe.Metadata.Server), "opencode.ai") && (probe.Access != "" || probe.AccessToken != "" || probe.APIKey != "") {
				return opencodego.Provider()
			}
			if probe.Site == "" && (strings.HasPrefix(strings.ToLower(strings.TrimSpace(probe.OAuth)), miniMaxCodeProvider) || probe.Region != "" && (probe.Refresh != "" || probe.RefreshToken != "")) {
				return miniMaxCodeProvider
			}
			if probe.Site == "" && (probe.APIKey != "" || probe.AccessToken != "") {
				return senseNovaProvider
			}
		}
	}
	if p == "" {
		return credentialProvider
	}
	return p
}

func dispatchParseKind(provider string, raw []byte) string {
	var probe struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &probe) == nil {
		switch strings.ToLower(strings.TrimSpace(probe.Type)) {
		case opencodezen.Provider():
			return opencodezen.Provider()
		case opencodego.Provider(), "opencode-go-oauth", "opencode_go":
			return opencodego.Provider()
		case senseNovaProvider:
			return senseNovaProvider
		case modelScopeProvider:
			return modelScopeProvider
		case miniMaxCodeProvider, miniMaxCodeGlobalEntry, "mcode":
			return miniMaxCodeProvider
		case aiStudioProvider, "aistudio", "google-aistudio":
			return aiStudioProvider
		case credentialProvider, siteWorkBuddyAI:
			return credentialProvider
		case pluginStoreID:
			var creds struct {
				APIKey      string `json:"api_key"`
				AccessToken string `json:"access_token"`
				Site        string `json:"site"`
				Access      string `json:"access"`
				OrgID       string `json:"org_id"`
				ConsoleURL  string `json:"console_url"`
			}
			if json.Unmarshal(raw, &creds) == nil {
				if creds.OrgID != "" || strings.Contains(strings.ToLower(creds.ConsoleURL), "opencode.ai/console") {
					return opencodego.Provider()
				}
				if creds.APIKey != "" || creds.AccessToken != "" {
					return senseNovaProvider
				}
				if creds.Access == "public" {
					return opencodezen.Provider()
				}
			}
		}
	}
	return dispatchProviderKind(provider, raw)
}

func handleMethod(method string, raw []byte) (any, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var r struct {
			ConfigYAML []byte `json:"config_yaml"`
		}
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if err := configure(r.ConfigYAML); err != nil {
			return nil, pluginabi.NewError("invalid_config", err.Error(), 400)
		}
		return registration(), nil
	case "plugin.quiesce":
		stopAutomationEngine()
		stopAIStudioBridge("plugin.quiesce")
		return map[string]any{}, nil
	case "plugin.shutdown":
		stopAutomationEngine()
		stopAIStudioBridge("plugin.shutdown")
		return map[string]any{}, nil
	case "auth.identifier":
		// entries is schema 10; identifiers alone keep older hosts working.
		return map[string]any{
			"identifier":           siteWorkBuddy,
			"identifiers":          []string{siteWorkBuddy, siteWorkBuddyAI, opencodezen.Provider(), opencodego.Provider(), miniMaxCodeProvider, miniMaxCodeGlobalEntry, aiStudioProvider},
			"credential_providers": []string{credentialProvider, senseNovaProvider, modelScopeProvider, opencodezen.Provider(), opencodego.Provider(), miniMaxCodeProvider, aiStudioProvider, "aistudio", "google-aistudio"},
			"entries":              authEntries(),
		}, nil
	case "executor.identifier", "quota.identifier":
		// The primary executor/quota identifier names SenseNova, which has no
		// OAuth login card; the host also creates adapters for every OAuth
		// identifier published above, so all providers share this handler.
		return map[string]string{"identifier": senseNovaProvider}, nil
	case "auth.parse":
		var r pluginapi.AuthParseRequest
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		setAuthDir(r.Host.AuthDir)
		switch dispatchParseKind(r.Provider, r.RawJSON) {
		case opencodezen.Provider():
			return opencodezen.ParseAuth(r), nil
		case opencodego.Provider():
			return opencodego.ParseAuth(r), nil
		case senseNovaProvider:
			return parseSenseNovaAuth(r), nil
		case modelScopeProvider:
			return parseModelScopeAuth(r), nil
		case miniMaxCodeProvider:
			return parseMiniMaxCodeAuth(r), nil
		case aiStudioProvider:
			v, err := parseAIStudioAuth(r)
			if err != nil {
				return nil, err
			}
			return v, nil
		default:
			if aiStudioLegacyAuthFileName(r.FileName) || aiStudioLegacyAuthFileName(r.Path) {
				v, err := parseAIStudioAuth(r)
				if err != nil {
					return nil, err
				}
				return v, nil
			}
			return parseAuth(r), nil
		}
	case "auth.login.start":
		var r rpcAuthStart
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		setAuthDir(r.Host.AuthDir)
		if dispatchProviderKind(r.Provider, nil) == opencodezen.Provider() {
			v, err := opencodezen.StartLogin(r.AuthLoginStartRequest)
			if err != nil {
				return nil, pluginabi.NewError("auth_error", err.Error(), http.StatusBadRequest)
			}
			return v, nil
		}
		if dispatchProviderKind(r.Provider, nil) == opencodego.Provider() {
			v, err := opencodego.StartLogin(r.AuthLoginStartRequest, openCodeGoOAuthSender{hostProxy: r.Host.ProxyURL})
			if err != nil {
				return nil, pluginabi.NewError("auth_error", err.Error(), http.StatusBadRequest)
			}
			return v, nil
		}
		if dispatchProviderKind(r.Provider, nil) == senseNovaProvider {
			return nil, pluginabi.NewError("auth_error", senseNovaAuthTokenError().Error(), http.StatusBadRequest)
		}
		if dispatchProviderKind(r.Provider, nil) == modelScopeProvider {
			return nil, pluginabi.NewError("auth_error", modelScopeAuthTokenError().Error(), http.StatusBadRequest)
		}
		if dispatchProviderKind(r.Provider, nil) == miniMaxCodeProvider {
			v, err := miniMaxCodeStartLogin(r.AuthLoginStartRequest, cpaSender{callbackID: r.CallbackID})
			if err != nil {
				return nil, pluginabi.NewError("auth_error", err.Error(), 502)
			}
			return v, nil
		}
		if dispatchProviderKind(r.Provider, nil) == aiStudioProvider {
			v, err := startAIStudioLogin(r.AuthLoginStartRequest)
			if err != nil {
				return nil, err
			}
			return v, nil
		}
		v, err := startLogin(r.AuthLoginStartRequest, cpaSender{callbackID: r.CallbackID})
		if err != nil {
			return nil, pluginabi.NewError("auth_error", err.Error(), 502)
		}
		return v, nil
	case "auth.login.poll":
		var r rpcAuthPoll
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		setAuthDir(r.Host.AuthDir)
		if dispatchProviderKind(r.Provider, nil) == opencodezen.Provider() || strings.HasPrefix(strings.TrimSpace(r.State), opencodezen.Provider()+".") {
			v, err := opencodezen.PollLogin(r.AuthLoginPollRequest)
			if err != nil {
				return nil, pluginabi.NewError("auth_error", err.Error(), http.StatusBadRequest)
			}
			return v, nil
		}
		if dispatchProviderKind(r.Provider, nil) == opencodego.Provider() || strings.HasPrefix(strings.TrimSpace(r.State), opencodego.Provider()+".") {
			v, err := opencodego.PollLogin(r.AuthLoginPollRequest, openCodeGoOAuthSender{hostProxy: r.Host.ProxyURL})
			if err != nil {
				return nil, pluginabi.NewError("auth_error", err.Error(), http.StatusBadRequest)
			}
			return v, nil
		}
		if dispatchProviderKind(r.Provider, nil) == miniMaxCodeProvider || strings.HasPrefix(strings.TrimSpace(r.State), miniMaxCodeStatePrefix) {
			v, err := miniMaxCodePollLogin(r.AuthLoginPollRequest, cpaSender{callbackID: r.CallbackID})
			if err != nil {
				return nil, pluginabi.NewError("auth_error", err.Error(), http.StatusBadRequest)
			}
			return v, nil
		}
		if dispatchProviderKind(r.Provider, nil) == aiStudioProvider || isPendingAIStudioLoginState(r.State) {
			v, err := pollAIStudioLogin(r.AuthLoginPollRequest)
			if err != nil {
				return nil, err
			}
			return v, nil
		}
		v, err := pollLogin(r.AuthLoginPollRequest, cpaSender{callbackID: r.CallbackID})
		if err != nil {
			return nil, pluginabi.NewError("auth_error", err.Error(), http.StatusBadRequest)
		}
		return v, nil
	case "auth.refresh":
		var r rpcAuthRefresh
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		setAuthDir(r.Host.AuthDir)
		switch dispatchProviderKind(r.AuthProvider, r.StorageJSON) {
		case opencodezen.Provider():
			v, err := opencodezen.RefreshAuth(r.AuthRefreshRequest)
			if err != nil {
				var detail *pluginabi.Error
				if errors.As(err, &detail) {
					return nil, detail
				}
				return nil, pluginabi.NewError("refresh_error", err.Error(), http.StatusServiceUnavailable)
			}
			return v, nil
		case opencodego.Provider():
			v, err := opencodego.RefreshAuth(r.AuthRefreshRequest, openCodeGoOAuthSender{
				hostProxy: r.Host.ProxyURL,
				storage:   r.StorageJSON,
				metadata:  r.Metadata,
			})
			if err != nil {
				var detail *pluginabi.Error
				if errors.As(err, &detail) {
					return nil, detail
				}
				return nil, pluginabi.NewError("refresh_error", err.Error(), http.StatusServiceUnavailable)
			}
			return v, nil
		case senseNovaProvider:
			v, err := refreshSenseNovaAuth(r.AuthRefreshRequest)
			if err != nil {
				var detail *pluginabi.Error
				if errors.As(err, &detail) {
					return nil, detail
				}
				return nil, pluginabi.NewError("refresh_error", err.Error(), http.StatusServiceUnavailable)
			}
			return v, nil
		case modelScopeProvider:
			v, err := refreshModelScopeAuth(r.AuthRefreshRequest)
			if err != nil {
				var detail *pluginabi.Error
				if errors.As(err, &detail) {
					return nil, detail
				}
				return nil, pluginabi.NewError("refresh_error", err.Error(), http.StatusServiceUnavailable)
			}
			return v, nil
		case miniMaxCodeProvider:
			v, err := refreshMiniMaxCodeAuth(r.AuthRefreshRequest, cpaSender{callbackID: r.CallbackID})
			if err != nil {
				var detail *pluginabi.Error
				if errors.As(err, &detail) {
					return nil, detail
				}
				return nil, pluginabi.NewError("refresh_error", err.Error(), http.StatusServiceUnavailable)
			}
			return v, nil
		case aiStudioProvider:
			v, err := refreshAIStudioAuth(r.AuthRefreshRequest)
			if err != nil {
				var detail *pluginabi.Error
				if errors.As(err, &detail) {
					return nil, detail
				}
				return nil, pluginabi.NewError("refresh_error", err.Error(), http.StatusServiceUnavailable)
			}
			return v, nil
		default:
			v, err := refreshCredential(r.AuthRefreshRequest, cpaSender{callbackID: r.CallbackID})
			if err != nil {
				var expired *expiredError
				if errors.As(err, &expired) {
					return nil, pluginabi.NewError("reauth_required", err.Error(), http.StatusUnauthorized)
				}
				return nil, pluginabi.NewError("refresh_error", err.Error(), http.StatusServiceUnavailable)
			}
			return v, nil
		}
	case "management.register":
		return map[string]any{
			"routes": []map[string]any{
				{"method": "GET", "path": "/plugins/" + pluginStoreID + "/automation", "description": "Automation scheduler status, schedules, and last run results."},
				{"method": "POST", "path": "/plugins/" + pluginStoreID + "/automation/run", "description": "Run a provider/job/account automation manually."},
				{"method": "POST", "path": "/plugins/" + pluginStoreID + "/sensenova/accounts", "description": "Save a SenseNova API key as a private auth file without echoing the key."},
				{"method": "POST", "path": "/plugins/" + pluginStoreID + "/modelscope/accounts", "description": "Save a ModelScope access token as a private auth file without echoing the token."},
				{"method": "POST", "path": "/plugins/" + pluginStoreID + "/opencode-go/accounts", "description": "Save an OpenCode Go API key as a private auth file without echoing the key."},
				{"method": "GET", "path": "/plugins/" + pluginStoreID + "/models", "description": "Known models and provider/model enablement state for the management console."},
				{"method": "POST", "path": "/plugins/" + pluginStoreID + "/models/test", "description": "Run one buffered chat completion against a single model, trying available credentials until one succeeds."},
				{"method": "POST", "path": "/plugins/" + pluginStoreID + "/models/busy", "description": "Read-only CN /v2/chat/busy model busy levels (observation only; never affects routing or cooldowns)."},
				{"method": "GET", "path": "/plugins/" + pluginStoreID + "/observability", "description": "Secret-free WorkBuddy request metrics, degradation window, catalogue changes, model windows and restriction holds."},
				{"method": "POST", "path": "/plugins/" + pluginStoreID + "/observability/release-restriction", "description": "Manually release plugin-local 11140 wave holds and local account restriction cooldowns."},
			},
			"resources": []map[string]any{
				{"path": "/" + pluginLogo, "menu": "", "description": "Plugin sticker mark: the plugin's face in a store."},
				{"path": "/" + workbuddyMark, "menu": "", "description": "WorkBuddy mark for the China build's sign-in entry."},
				{"path": "/" + aiLogo, "menu": "", "description": "CodeBuddy mark for the WorkBuddy AI sign-in entry."},
				{"path": "/" + zenMark, "menu": "", "description": "OpenCode Zen mark for the keyless sign-in entry."},
				{"path": "/" + openCodeGoMark, "menu": "", "description": "OpenCode Go mark for its OAuth and API-key credential entries."},
				{"path": "/" + senseNovaMark, "menu": "", "description": "SenseNova provider mark."},
				{"path": "/" + modelScopeMark, "menu": "", "description": "ModelScope provider mark."},
				{"path": "/" + minimaxMark, "menu": "", "description": "MiniMax Code mark for the OAuth sign-in entries."},
				{"path": "/" + aiStudioMark, "menu": "", "description": "Google AI Studio mark for its OAuth sign-in entry."},
				{"path": "/omc.json", "menu": "", "description": "Public, optional OMC plugin declaration."},
				{"path": "/" + aiStudioLoginResourceName, "menu": "", "description": "Static instructions page for Google AI Studio sign-in."},
				{"path": "/automation", "menu": "OMC Free Tier 控制台", "description": "多厂商账号、模型、供应商与 WorkBuddy 自动化管理页。"},
				{"path": "/automation.css", "menu": "", "description": "Management console stylesheet."},
				{"path": "/automation.js", "menu": "", "description": "Management console script."},
			},
		}, nil
	case "management.handle":
		var r rpcManagement
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if isAutomationManagementPath(r.Path) {
			return handleAutomationManagement(r.ManagementRequest)
		}
		if strings.TrimRight(strings.TrimSpace(r.Path), "/") == consoleBusyPath {
			return handleModelBusyManagement(r.ManagementRequest, r.CallbackID)
		}
		if isObservabilityManagementPath(r.Path) {
			return handleObservabilityManagement(r.ManagementRequest)
		}
		if isConsoleManagementPath(r.Path) {
			return handleConsoleManagement(r.ManagementRequest)
		}
		if isConsoleSelfTestPath(r.Path) {
			return handleConsoleSelfTest(r.ManagementRequest, r.CallbackID)
		}
		if isSenseNovaManagementPath(r.Path) {
			return handleSenseNovaAccountManagement(r.ManagementRequest)
		}
		if isModelScopeManagementPath(r.Path) {
			return handleModelScopeAccountManagement(r.ManagementRequest)
		}
		if isOpenCodeGoManagementPath(r.Path) {
			return handleOpenCodeGoAccountManagement(r.ManagementRequest)
		}
		return handleManagementResource(r.ManagementRequest)
	case "model.static":
		return combinedStaticModels(), nil
	case "model.for_auth":
		var r rpcModel
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		setAuthDir(r.Host.AuthDir)
		sender := cpaSender{callbackID: r.CallbackID}
		var (
			v   pluginapi.ModelResponse
			err error
		)
		switch dispatchProviderKind(r.AuthProvider, r.StorageJSON) {
		case opencodezen.Provider():
			v, err = openCodeZenModelsForAuth(r.AuthModelRequest, sender)
		case opencodego.Provider():
			v, err = openCodeGoModelsForAuth(r.AuthModelRequest, sender)
		case senseNovaProvider:
			v, err = senseNovaModelsForAuth(r.AuthModelRequest, sender)
		case modelScopeProvider:
			v, err = modelScopeModelsForAuth(r.AuthModelRequest, sender)
		case miniMaxCodeProvider:
			v, err = miniMaxCodeModelsForAuth(r.AuthModelRequest, sender)
		case aiStudioProvider:
			v, err = aiStudioModelsForAuth(r.AuthModelRequest, sender)
		default:
			v, err = modelsForAuth(r.AuthModelRequest, sender)
		}
		if err != nil {
			var detail *pluginabi.Error
			if errors.As(err, &detail) {
				return nil, detail
			}
			return nil, pluginabi.NewError("model_error", err.Error(), http.StatusBadGateway)
		}
		return v, nil
	case "quota.describe":
		return quotaDescription(), nil
	case "quota.fetch":
		var r rpcQuota
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		setAuthDir(r.Host.AuthDir)
		switch dispatchProviderKind(r.Provider, r.StorageJSON) {
		case opencodezen.Provider():
			return opencodezen.FetchQuota(r.QuotaFetchRequest)
		case opencodego.Provider():
			return opencodego.FetchQuota(r.QuotaFetchRequest, cpaSender{callbackID: r.CallbackID})
		case senseNovaProvider:
			return senseNovaQuotaFetch(r.QuotaFetchRequest)
		case modelScopeProvider:
			return modelScopeQuotaFetch(r.QuotaFetchRequest)
		case miniMaxCodeProvider:
			return miniMaxCodeQuotaFetch(r.QuotaFetchRequest, cpaSender{callbackID: r.CallbackID})
		case aiStudioProvider:
			return fetchAIStudioQuota(r.QuotaFetchRequest)
		default:
			return quotaFetch(r.QuotaFetchRequest, cpaSender{callbackID: r.CallbackID})
		}
	case "quota.reset":
		var r rpcQuotaReset
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		switch dispatchProviderKind(r.Provider, r.StorageJSON) {
		case opencodezen.Provider():
			return opencodezen.ResetQuota()
		case opencodego.Provider():
			return opencodego.ResetQuota()
		case senseNovaProvider:
			return pluginapi.QuotaResetResponse{}, pluginabi.NewError("not_supported", "SenseNova has no quota reset endpoint; manage points in the SenseNova console", http.StatusNotImplemented)
		case modelScopeProvider:
			return pluginapi.QuotaResetResponse{}, pluginabi.NewError("not_supported", "ModelScope has no quota reset endpoint; manage Magicube points in the ModelScope console", http.StatusNotImplemented)
		case miniMaxCodeProvider:
			return pluginapi.QuotaResetResponse{}, pluginabi.NewError("not_supported", "MiniMax Code has no quota reset endpoint; manage the M Plan in the MiniMax console", http.StatusNotImplemented)
		case aiStudioProvider:
			return resetAIStudioQuota(r.QuotaResetRequest)
		default:
			return quotaReset(), nil
		}
	case "executor.execute":
		var r rpcExecution
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		sender := cpaSender{callbackID: r.CallbackID}
		switch dispatchProviderKind(r.AuthProvider, r.StorageJSON) {
		case opencodezen.Provider():
			if err := openCodeZenDisabledModelError(r.Model); err != nil {
				return nil, err
			}
			return opencodezen.Execute(r.ExecutorRequest, sender)
		case opencodego.Provider():
			if err := openCodeGoDisabledModelError(r.Model); err != nil {
				return nil, err
			}
			return opencodego.Execute(r.ExecutorRequest, sender)
		case senseNovaProvider:
			return executeSenseNova(r.ExecutorRequest, sender)
		case modelScopeProvider:
			return executeModelScope(r.ExecutorRequest, sender)
		case miniMaxCodeProvider:
			return executeMiniMaxCode(r.ExecutorRequest, sender)
		case aiStudioProvider:
			return executeAIStudio(r.ExecutorRequest, r.CallbackID)
		default:
			return execute(r.ExecutorRequest, sender)
		}
	case "executor.execute_stream":
		var r rpcExecution
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		sender := cpaSender{callbackID: r.CallbackID}
		switch dispatchProviderKind(r.AuthProvider, r.StorageJSON) {
		case opencodezen.Provider():
			if err := openCodeZenDisabledModelError(r.Model); err != nil {
				return nil, err
			}
			return opencodezen.ExecuteStream(r.ExecutorRequest, r.CallbackID, r.StreamID, sender)
		case opencodego.Provider():
			if err := openCodeGoDisabledModelError(r.Model); err != nil {
				return nil, err
			}
			return opencodego.ExecuteStream(r.ExecutorRequest, r.CallbackID, r.StreamID, sender)
		case senseNovaProvider:
			return executeSenseNovaStream(r.ExecutorRequest, r.CallbackID, r.StreamID, sender)
		case modelScopeProvider:
			return executeModelScopeStream(r.ExecutorRequest, r.CallbackID, r.StreamID, sender)
		case miniMaxCodeProvider:
			return executeMiniMaxCodeStream(r.ExecutorRequest, r.CallbackID, r.StreamID, sender)
		case aiStudioProvider:
			return executeAIStudioStream(r.ExecutorRequest, r.CallbackID, r.StreamID)
		default:
			return executeStream(r.ExecutorRequest, r.CallbackID, r.StreamID, sender)
		}
	case "executor.count_tokens":
		var r rpcExecution
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		switch dispatchProviderKind(r.AuthProvider, r.StorageJSON) {
		case opencodezen.Provider():
			return opencodezen.CountTokens()
		case opencodego.Provider():
			return opencodego.CountTokens()
		case senseNovaProvider:
			return countSenseNovaTokens()
		case modelScopeProvider:
			return countModelScopeTokens()
		case miniMaxCodeProvider:
			return countMiniMaxCodeTokens()
		case aiStudioProvider:
			return countAIStudioTokens(r.ExecutorRequest, r.CallbackID)
		default:
			return countTokens()
		}
	case "executor.http_request":
		var r rpcExecutorHTTPRequest
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if dispatchProviderKind(r.AuthProvider, r.StorageJSON) == opencodego.Provider() {
			if providerDisabled(opencodego.Provider()) {
				return nil, pluginabi.NewError("not_supported", "OpenCode Go is disabled in plugin configuration", http.StatusNotImplemented)
			}
			return opencodego.HTTPRequest(r.ExecutorHTTPRequest, cpaSender{callbackID: r.CallbackID})
		}
		return nil, pluginabi.NewError("not_supported", "unsupported executor HTTP request", http.StatusNotImplemented)
	default:
		return nil, pluginabi.NewError("unknown_method", "unknown plugin method", http.StatusNotImplemented)
	}
}

func combinedStaticModels() pluginapi.ModelResponse {
	return pluginapi.ModelResponse{
		Registrations: []pluginapi.ProviderModels{
			{Provider: credentialProvider, Models: staticModels().Models},
			{Provider: opencodezen.Provider(), Models: openCodeZenStaticModels().Models},
			{Provider: opencodego.Provider(), Models: openCodeGoStaticModels().Models},
			{Provider: senseNovaProvider, Models: senseNovaStaticModels().Models},
			{Provider: modelScopeProvider, Models: modelScopeStaticModels().Models},
			{Provider: miniMaxCodeProvider, Models: miniMaxCodeStaticModels().Models},
			{Provider: aiStudioProvider, Models: aiStudioStaticModels().Models},
		},
	}
}

func filterOpenCodeZenModelResponse(v pluginapi.ModelResponse) pluginapi.ModelResponse {
	kept := make([]pluginapi.ModelInfo, 0, len(v.Models))
	for _, model := range v.Models {
		if modelDisabled(opencodezen.Provider(), trimModelPrefix(model.ID)) {
			continue
		}
		kept = append(kept, model)
	}
	v.Models = kept
	return v
}

func openCodeZenModelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	if providerDisabled(opencodezen.Provider()) {
		return pluginapi.ModelResponse{Provider: opencodezen.Provider(), Models: []pluginapi.ModelInfo{}}, nil
	}
	v, err := opencodezen.ModelsForAuth(req, sender)
	if err != nil {
		return v, err
	}
	return qualifyModelResponse(opencodezen.Provider(), filterOpenCodeZenModelResponse(v)), nil
}

func openCodeZenStaticModels() pluginapi.ModelResponse {
	if providerDisabled(opencodezen.Provider()) {
		return pluginapi.ModelResponse{Provider: opencodezen.Provider(), Models: []pluginapi.ModelInfo{}}
	}
	return qualifyModelResponse(opencodezen.Provider(), filterOpenCodeZenModelResponse(opencodezen.StaticModels()))
}

func openCodeZenDisabledModelError(model string) error {
	modelID := trimModelPrefix(strings.TrimSpace(model))
	if providerDisabled(opencodezen.Provider()) || modelDisabled(opencodezen.Provider(), modelID) {
		return pluginabi.NewError("unknown_model", fmt.Sprintf("OpenCode Zen model %q is disabled in plugin configuration", modelID), http.StatusBadRequest)
	}
	return nil
}

func filterOpenCodeGoModelResponse(v pluginapi.ModelResponse) pluginapi.ModelResponse {
	kept := make([]pluginapi.ModelInfo, 0, len(v.Models))
	for _, model := range v.Models {
		if modelDisabled(opencodego.Provider(), trimModelPrefix(model.ID)) {
			continue
		}
		kept = append(kept, model)
	}
	v.Models = kept
	return v
}

func openCodeGoModelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	if providerDisabled(opencodego.Provider()) {
		return pluginapi.ModelResponse{Provider: opencodego.Provider(), Models: []pluginapi.ModelInfo{}}, nil
	}
	v, err := opencodego.ModelsForAuth(req, sender)
	if err != nil {
		return v, err
	}
	return qualifyModelResponse(opencodego.Provider(), filterOpenCodeGoModelResponse(v)), nil
}

func openCodeGoStaticModels() pluginapi.ModelResponse {
	if providerDisabled(opencodego.Provider()) {
		return pluginapi.ModelResponse{Provider: opencodego.Provider(), Models: []pluginapi.ModelInfo{}}
	}
	return qualifyModelResponse(opencodego.Provider(), filterOpenCodeGoModelResponse(opencodego.StaticModels()))
}

func openCodeGoDisabledModelError(model string) error {
	modelID := trimModelPrefix(strings.TrimSpace(model))
	if providerDisabled(opencodego.Provider()) || modelDisabled(opencodego.Provider(), modelID) {
		return pluginabi.NewError("unknown_model", fmt.Sprintf("OpenCode Go model %q is disabled in plugin configuration", modelID), http.StatusBadRequest)
	}
	return nil
}

// setAuthDir records where CPA keeps auth material, for the state key and the
// pending sign-in flows. An empty value never overwrites a known directory.
var authDirState struct {
	sync.RWMutex
	dir string
}

func setAuthDir(dir string) {
	if dir == "" {
		return
	}
	authDirState.Lock()
	changed := authDirState.dir != dir
	authDirState.dir = dir
	authDirState.Unlock()
	if changed {
		automationOnAuthDir(dir)
	}
}

func knownAuthDir() string {
	authDirState.RLock()
	defer authDirState.RUnlock()
	return authDirState.dir
}

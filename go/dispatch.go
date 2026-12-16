package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/leoTang1019/omc-free-tier/internal/opencodezen"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var pluginVersion = "0.5.0"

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
	}
}

func openCodeZenConfigFieldDefault() map[string]any {
	return map[string]any{
		"max_concurrency":  2,
		"opencode_version": "2.2.5",
		"exclude_models":   []string{},
	}
}

func senseNovaConfigFieldDefault() map[string]any {
	return map[string]any{
		"max_concurrency": 1,
		"base_url":        defaultSenseNovaBaseURL,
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
				{Name: "app_version", Type: pluginapi.ConfigFieldTypeString, Default: defaultAppVersion, Description: "WorkBuddy desktop version the client claims in its User-Agent (default 5.9.3). WorkBuddy refuses a chat that does not name a WorkBuddy client."},
				{Name: "cli_version", Type: pluginapi.ConfigFieldTypeString, Default: defaultCLIVersion, Description: "WorkBuddy CLI version the client claims in its User-Agent (default 2.165.0)."},
				{Name: "exclude_models", Type: pluginapi.ConfigFieldTypeArray, Default: []string{}, Description: "WorkBuddy model ids this plugin never advertises, even if the account's product config lists them."},
				{Name: "disabled_providers", Type: pluginapi.ConfigFieldTypeArray, Default: []string{}, Description: "Provider instances disabled at routing time: workbuddy, workbuddy-ai, sensenova, opencode-zen-free. Disabled providers publish no models and reject execution while their credentials and settings are kept."},
				{Name: "disabled_models", Type: pluginapi.ConfigFieldTypeArray, Default: []string{}, Description: "Provider-scoped model ids disabled at routing time, written as provider:model (for example sensenova:glm-5.3). Merged with each provider's exclude_models list."},
				{Name: "automation", Type: pluginapi.ConfigFieldTypeObject, Default: automationConfigFieldDefault(), Description: "WorkBuddy server-side free-service automation. When enabled, each credential runs scheduled check-in, task-center acceptance/claiming, and growth-center jobs without a desktop client. Schedules use automation.timezone (default Asia/Shanghai); state is stored under the CPA auth directory unless automation.state_dir is set."},
				{Name: "opencode_zen", Type: pluginapi.ConfigFieldTypeObject, Default: openCodeZenConfigFieldDefault(), Description: "OpenCode Zen free tier settings: max_concurrency (default 2), opencode_version (default 2.2.5), exclude_models."},
				{Name: "sensenova", Type: pluginapi.ConfigFieldTypeObject, Default: senseNovaConfigFieldDefault(), Description: "SenseNova public-beta free API settings: max_concurrency (default 1), base_url (default https://token.sensenova.cn/v1), exclude_models. Accounts are API-key auth files with type sensenova."},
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
// the package that owns it. WorkBuddy AI shares the WorkBuddy credential and
// execution path; SenseNova and OpenCode Zen remain separate provider keys.
func dispatchProviderKind(provider string, storage []byte) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	switch p {
	case siteWorkBuddy, siteWorkBuddyAI, "workbuddyai":
		return credentialProvider
	case opencodezen.Provider():
		return opencodezen.Provider()
	case senseNovaProvider:
		return senseNovaProvider
	}
	if len(storage) > 0 {
		var probe struct {
			Type        string `json:"type"`
			Site        string `json:"site"`
			Access      string `json:"access"`
			APIKey      string `json:"api_key"`
			AccessToken string `json:"access_token"`
		}
		if json.Unmarshal(storage, &probe) == nil {
			switch strings.ToLower(strings.TrimSpace(probe.Type)) {
			case opencodezen.Provider():
				return opencodezen.Provider()
			case senseNovaProvider:
				return senseNovaProvider
			case credentialProvider:
				if probe.Site != "" {
					return credentialProvider
				}
				if probe.Access == "public" {
					return opencodezen.Provider()
				}
			case pluginStoreID:
				if probe.APIKey != "" || probe.AccessToken != "" {
					return senseNovaProvider
				}
			}
			if probe.Site == "" && probe.Access == "public" {
				return opencodezen.Provider()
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
		case senseNovaProvider:
			return senseNovaProvider
		case credentialProvider, siteWorkBuddyAI:
			return credentialProvider
		case pluginStoreID:
			var creds struct {
				APIKey      string `json:"api_key"`
				AccessToken string `json:"access_token"`
				Site        string `json:"site"`
				Access      string `json:"access"`
			}
			if json.Unmarshal(raw, &creds) == nil {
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
	case "plugin.quiesce", "plugin.shutdown":
		stopAutomationEngine()
		return map[string]any{}, nil
	case "auth.identifier":
		// entries is schema 10; identifiers alone keep older hosts working.
		return map[string]any{
			"identifier":           siteWorkBuddy,
			"identifiers":          []string{siteWorkBuddy, siteWorkBuddyAI, opencodezen.Provider()},
			"credential_providers": []string{credentialProvider, senseNovaProvider, opencodezen.Provider()},
			"entries":              authEntries(),
		}, nil
	case "executor.identifier", "quota.identifier":
		// The plugin owns three credential providers: WorkBuddy, OpenCode Zen and
		// SenseNova. The primary executor/quota identifier names SenseNova, which
		// has no OAuth login card; the host also creates adapters for every OAuth
		// identifier published above, so all providers share this plugin handler.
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
		case senseNovaProvider:
			return parseSenseNovaAuth(r), nil
		default:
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
		if dispatchProviderKind(r.Provider, nil) == senseNovaProvider {
			return nil, pluginabi.NewError("auth_error", senseNovaAuthTokenError().Error(), http.StatusBadRequest)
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
				{"method": "GET", "path": "/plugins/" + pluginStoreID + "/models", "description": "Known models and provider/model enablement state for the management console."},
			},
			"resources": []map[string]any{
				{"path": "/" + pluginLogo, "menu": "", "description": "Plugin sticker mark: the plugin's face in a store."},
				{"path": "/" + workbuddyMark, "menu": "", "description": "WorkBuddy mark for the China build's sign-in entry."},
				{"path": "/" + aiLogo, "menu": "", "description": "CodeBuddy mark for the WorkBuddy AI sign-in entry."},
				{"path": "/" + zenMark, "menu": "", "description": "OpenCode Zen mark for the keyless sign-in entry."},
				{"path": "/" + senseNovaMark, "menu": "", "description": "SenseNova provider mark."},
				{"path": "/omc.json", "menu": "", "description": "Public, optional OMC plugin declaration."},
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
		if isConsoleManagementPath(r.Path) {
			return handleConsoleManagement(r.ManagementRequest)
		}
		if isSenseNovaManagementPath(r.Path) {
			return handleSenseNovaAccountManagement(r.ManagementRequest)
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
		case senseNovaProvider:
			v, err = senseNovaModelsForAuth(r.AuthModelRequest, sender)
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
		case senseNovaProvider:
			return senseNovaQuotaFetch(r.QuotaFetchRequest)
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
		case senseNovaProvider:
			return pluginapi.QuotaResetResponse{}, pluginabi.NewError("not_supported", "SenseNova has no quota reset endpoint; manage points in the SenseNova console", http.StatusNotImplemented)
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
		case senseNovaProvider:
			return executeSenseNova(r.ExecutorRequest, sender)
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
		case senseNovaProvider:
			return executeSenseNovaStream(r.ExecutorRequest, r.CallbackID, r.StreamID, sender)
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
		case senseNovaProvider:
			return countSenseNovaTokens()
		default:
			return countTokens()
		}
	case "executor.http_request":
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
			{Provider: senseNovaProvider, Models: senseNovaStaticModels().Models},
		},
	}
}

func filterOpenCodeZenModelResponse(v pluginapi.ModelResponse) pluginapi.ModelResponse {
	kept := make([]pluginapi.ModelInfo, 0, len(v.Models))
	for _, model := range v.Models {
		if modelDisabled(opencodezen.Provider(), model.ID) {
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
	return filterOpenCodeZenModelResponse(v), nil
}

func openCodeZenStaticModels() pluginapi.ModelResponse {
	if providerDisabled(opencodezen.Provider()) {
		return pluginapi.ModelResponse{Provider: opencodezen.Provider(), Models: []pluginapi.ModelInfo{}}
	}
	return filterOpenCodeZenModelResponse(opencodezen.StaticModels())
}

func openCodeZenDisabledModelError(model string) error {
	modelID := trimModelPrefix(strings.TrimSpace(model))
	if providerDisabled(opencodezen.Provider()) || modelDisabled(opencodezen.Provider(), modelID) {
		return pluginabi.NewError("unknown_model", fmt.Sprintf("OpenCode Zen model %q is disabled in plugin configuration", modelID), http.StatusBadRequest)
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

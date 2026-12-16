package opencodezen

import (
	"errors"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

// HostBridge connects this provider package to the shared plugin host. The
// parent package installs the real C ABI bridge and auth directory lookup.
type HostBridge struct {
	RPC     func(method string, payload any, result any) error
	AuthDir func() string
	StoreID string
}

var host = HostBridge{
	RPC: func(string, any, any) error {
		return errors.New("OpenCode Zen host bridge unavailable")
	},
	AuthDir: func() string { return "" },
	StoreID: "omc-free-tier",
}

// Init installs the host bridge callbacks from the combined plugin.
func Init(bridge HostBridge) {
	if bridge.RPC != nil {
		host.RPC = bridge.RPC
	}
	if bridge.AuthDir != nil {
		host.AuthDir = bridge.AuthDir
	}
	if bridge.StoreID != "" {
		host.StoreID = bridge.StoreID
	}
}

func hostRPC(method string, payload any, result any) error {
	return host.RPC(method, payload, result)
}

func knownAuthDir() string {
	return host.AuthDir()
}

// Sender is the outbound HTTP seam used by credentials, model discovery and
// execution. The parent plugin's host-backed sender satisfies it.
type Sender = httpSender

// StartLogin mints the keyless OpenCode Zen sign-in flow.
func StartLogin(req pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	return startLogin(req)
}

// PollLogin completes a keyless sign-in with the shared public credential.
func PollLogin(req pluginapi.AuthLoginPollRequest) (pluginapi.AuthLoginPollResponse, error) {
	return pollLogin(req)
}

// RefreshAuth keeps the non-expiring public credential valid.
func RefreshAuth(req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	return refreshCredential(req)
}

// ParseAuth recognizes an imported OpenCode Zen Free credential file.
func ParseAuth(req pluginapi.AuthParseRequest) pluginapi.AuthParseResponse {
	return parseAuth(req)
}

// ModelsForAuth lists the currently free OpenCode Zen chat models.
func ModelsForAuth(req pluginapi.AuthModelRequest, sender Sender) (pluginapi.ModelResponse, error) {
	return modelsForAuth(req, sender)
}

// StaticModels returns the shipped bootstrap catalogue used before live discovery.
func StaticModels() pluginapi.ModelResponse {
	return staticModels()
}

// CatalogModels returns every known model, including configured exclusions,
// for management surfaces. It performs no network I/O.
func CatalogModels() []pluginapi.ModelInfo {
	return catalogModels()
}

// ExcludedModels returns the configured per-provider exclusion list.
func ExcludedModels() []string {
	return configuredExcludeModels()
}

// ModelExcluded reports whether model is in the configured exclusion list.
func ModelExcluded(model string) bool {
	return modelExcluded(model)
}

// Execute performs one buffered OpenCode Zen chat completion.
func Execute(req pluginapi.ExecutorRequest, sender Sender) (pluginapi.ExecutorResponse, error) {
	return execute(req, sender)
}

// ExecuteStream opens an upstream OpenCode Zen stream and pumps frames to the host.
func ExecuteStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender Sender) (map[string]any, error) {
	return executeStream(req, callbackID, streamID, sender)
}

// CountTokens reports that Zen exposes no verified token-count endpoint.
func CountTokens() (pluginapi.ExecutorResponse, error) {
	return countTokens()
}

// DescribeQuota describes the OpenCode Zen Free plan.
func DescribeQuota() pluginapi.QuotaDescribeResponse {
	return quotaDescription()
}

// FetchQuota reports the public free plan without inventing remaining balances.
func FetchQuota(req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	return quotaFetch(req)
}

// ResetQuota reports that Zen's free allowance has no reset API.
func ResetQuota() (pluginapi.QuotaResetResponse, error) {
	return quotaReset()
}

// ConfigureRoot applies the opencode_zen subsection of the combined plugin YAML.
func ConfigureRoot(raw []byte) error {
	if len(raw) == 0 {
		return configure(nil)
	}
	var root map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return errors.New("invalid plugin configuration")
	}
	node, ok := root["opencode_zen"]
	if !ok || node.Kind == 0 {
		return configure(nil)
	}
	sub, err := yaml.Marshal(&node)
	if err != nil {
		return errors.New("invalid opencode-zen-free plugin configuration")
	}
	return configure(sub)
}

// Provider returns the credential provider key this package owns.
func Provider() string {
	return credentialProvider
}

// LoginEntry reports whether provider names this package's login entry.
func LoginEntry(provider string) bool {
	return loginEntry(provider) == nil
}

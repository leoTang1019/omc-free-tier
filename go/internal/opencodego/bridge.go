package opencodego

import (
	"errors"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

type HostBridge struct {
	RPC     func(method string, payload any, result any) error
	AuthDir func() string
	StoreID string
}

var host = HostBridge{
	RPC: func(string, any, any) error {
		return errors.New("OpenCode Go host bridge unavailable")
	},
	AuthDir: func() string { return "" },
	StoreID: "omc-free-tier",
}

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

type Sender = httpSender

func StartLogin(req pluginapi.AuthLoginStartRequest, sender Sender) (pluginapi.AuthLoginStartResponse, error) {
	return startLogin(req, sender)
}

func PollLogin(req pluginapi.AuthLoginPollRequest, sender Sender) (pluginapi.AuthLoginPollResponse, error) {
	return pollLogin(req, sender)
}

func RefreshAuth(req pluginapi.AuthRefreshRequest, sender Sender) (pluginapi.AuthRefreshResponse, error) {
	return refreshCredential(req, sender)
}

func ParseAuth(req pluginapi.AuthParseRequest) pluginapi.AuthParseResponse {
	return parseAuth(req)
}

func ModelsForAuth(req pluginapi.AuthModelRequest, sender Sender) (pluginapi.ModelResponse, error) {
	return modelsForAuth(req, sender)
}

func StaticModels() pluginapi.ModelResponse {
	return staticModels()
}

func CatalogModels() []pluginapi.ModelInfo {
	return catalogModels()
}

func ExcludedModels() []string {
	return append([]string(nil), getConfig().ExcludeModels...)
}

func ModelExcluded(model string) bool {
	return getConfig().modelExcluded(model)
}

func Execute(req pluginapi.ExecutorRequest, sender Sender) (pluginapi.ExecutorResponse, error) {
	return execute(req, sender)
}

func ExecuteStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender Sender) (map[string]any, error) {
	return executeStream(req, callbackID, streamID, sender)
}

func CountTokens() (pluginapi.ExecutorResponse, error) {
	return countTokens()
}

func HTTPRequest(req pluginapi.ExecutorHTTPRequest, sender Sender) (pluginapi.ExecutorHTTPResponse, error) {
	return httpRequest(req, sender)
}

func DescribeQuota() pluginapi.QuotaDescribeResponse {
	return quotaDescription()
}

func FetchQuota(req pluginapi.QuotaFetchRequest, sender Sender) (pluginapi.QuotaFetchResponse, error) {
	return quotaFetch(req, sender)
}

func ResetQuota() (pluginapi.QuotaResetResponse, error) {
	return quotaReset()
}

// PrepareRootConfig validates the OpenCode Go settings and returns their commit.
func PrepareRootConfig(raw []byte) (func(), error) {
	var root map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, errors.New("invalid plugin configuration")
	}
	var sub []byte
	if node := root["opencode_go"]; node.Kind != 0 {
		var err error
		if sub, err = yaml.Marshal(&node); err != nil {
			return nil, errors.New("invalid opencode-go plugin configuration")
		}
	}
	next, err := parseConfig(sub)
	if err != nil {
		return nil, err
	}
	return func() { applyConfig(next) }, nil
}

func Provider() string {
	return credentialProvider
}

func LoginEntry(provider string) bool {
	if strings.TrimSpace(provider) == "" {
		return true
	}
	return normalizeProvider(provider) != ""
}

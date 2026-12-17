package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Mag1cFall/AIStudio2API/pluginbridge"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const aiStudioLoginInstructions = "Google AI Studio sign-in runs in an isolated Chrome/Edge/Brave window opened by the plugin on the machine running CPA. Complete sign-in there and return to the host; this page can be closed. If no local browser is available, import an AI Studio credential JSON in the host credential manager.\n"

func aiStudioLegacyAuthFileName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return false
	}
	if idx := strings.LastIndexAny(name, "/\\"); idx >= 0 {
		name = name[idx+1:]
	}
	return strings.HasPrefix(name, "aistudio2api-") || strings.HasPrefix(name, "aistudio-")
}

func aiStudioHostCall(method string, payload []byte) ([]byte, error) {
	return hostRPCEnvelope(method, payload)
}

type aiStudioBridgeState struct {
	mu         sync.Mutex
	bridge     aiStudioBridge
	applied    []byte
	configured bool
}

type aiStudioBridge interface {
	Handle(method string, raw []byte) (json.RawMessage, error)
}

var newAIStudioBridge = func() aiStudioBridge {
	return pluginbridge.New(aiStudioHostCall)
}

var aiStudioState aiStudioBridgeState

var aiStudioLoginStates struct {
	sync.Mutex
	pending map[string]time.Time
}

func rememberAIStudioLoginState(state string, expires time.Time) {
	state = strings.TrimSpace(state)
	if state == "" {
		return
	}
	if expires.IsZero() {
		expires = time.Now().Add(10 * time.Minute)
	}
	aiStudioLoginStates.Lock()
	if aiStudioLoginStates.pending == nil {
		aiStudioLoginStates.pending = map[string]time.Time{}
	}
	now := time.Now()
	for key, deadline := range aiStudioLoginStates.pending {
		if !deadline.After(now) {
			delete(aiStudioLoginStates.pending, key)
		}
	}
	aiStudioLoginStates.pending[state] = expires
	aiStudioLoginStates.Unlock()
}

func isPendingAIStudioLoginState(state string) bool {
	state = strings.TrimSpace(state)
	if state == "" {
		return false
	}
	aiStudioLoginStates.Lock()
	defer aiStudioLoginStates.Unlock()
	deadline, ok := aiStudioLoginStates.pending[state]
	if !ok {
		return false
	}
	if !deadline.After(time.Now()) {
		delete(aiStudioLoginStates.pending, state)
		return false
	}
	return true
}

func clearAIStudioLoginState(state string) {
	state = strings.TrimSpace(state)
	if state == "" {
		return
	}
	aiStudioLoginStates.Lock()
	delete(aiStudioLoginStates.pending, state)
	aiStudioLoginStates.Unlock()
}

func resetAIStudioLoginStates() {
	aiStudioLoginStates.Lock()
	aiStudioLoginStates.pending = nil
	aiStudioLoginStates.Unlock()
}

func aiStudioRuntime() (aiStudioBridge, error) {
	aiStudioState.mu.Lock()
	defer aiStudioState.mu.Unlock()
	cfg := getAIStudioConfig()
	if aiStudioState.bridge != nil && aiStudioState.configured && bytes.Equal(aiStudioState.applied, cfg.rawYAML) {
		return aiStudioState.bridge, nil
	}
	created := false
	if aiStudioState.bridge == nil {
		aiStudioState.bridge = newAIStudioBridge()
		created = true
	}
	raw, err := json.Marshal(map[string]any{"config_yaml": cfg.rawYAML})
	if err != nil {
		if created {
			aiStudioState.bridge = nil
		}
		return nil, err
	}
	if _, err := aiStudioState.bridge.Handle("plugin.reconfigure", raw); err != nil {
		if created {
			aiStudioState.bridge = nil
		}
		return nil, err
	}
	aiStudioState.applied = bytes.Clone(cfg.rawYAML)
	aiStudioState.configured = true
	return aiStudioState.bridge, nil
}

func stopAIStudioBridge(method string) {
	aiStudioState.mu.Lock()
	defer aiStudioState.mu.Unlock()
	if aiStudioState.bridge == nil {
		return
	}
	_, _ = aiStudioState.bridge.Handle(method, nil)
	if method == "plugin.shutdown" {
		aiStudioState.bridge = nil
		aiStudioState.applied = nil
		aiStudioState.configured = false
		return
	}
	aiStudioState.configured = false
}

func aiStudioHandle(method string, req any, out any) error {
	bridge, err := aiStudioRuntime()
	if err != nil {
		return err
	}
	var raw []byte
	if req == nil {
		raw = []byte("{}")
	} else {
		raw, err = json.Marshal(req)
		if err != nil {
			return &pluginbridge.RPCError{
				Code:       "invalid_request",
				Message:    "could not encode AI Studio request",
				HTTPStatus: http.StatusBadRequest,
			}
		}
	}
	result, err := bridge.Handle(method, raw)
	if err != nil {
		return err
	}
	if out == nil || len(result) == 0 {
		return nil
	}
	if err := json.Unmarshal(result, out); err != nil {
		return &pluginbridge.RPCError{
			Code:       "plugin_error",
			Message:    "could not decode AI Studio result",
			HTTPStatus: http.StatusBadGateway,
		}
	}
	return nil
}

func aiStudioError(err error, defaultCode string, defaultStatus int) error {
	if err == nil {
		return nil
	}
	var detail *pluginabi.Error
	if errors.As(err, &detail) && detail != nil {
		return detail
	}
	var rpcErr *pluginbridge.RPCError
	if errors.As(err, &rpcErr) && rpcErr != nil {
		code := strings.TrimSpace(rpcErr.Code)
		if code == "" || code == "plugin_error" {
			code = defaultCode
		}
		status := rpcErr.HTTPStatus
		if status == 0 {
			status = defaultStatus
		}
		message := sanitizeAIStudioMessage(rpcErr.Message)
		if message == "" {
			message = "Google AI Studio operation failed"
		}
		out := pluginabi.NewError(code, message, status)
		out.Retryable = rpcErr.Retryable
		out.RetryAfterSeconds = rpcErr.RetryAfterSeconds
		return out
	}
	return pluginabi.NewError(defaultCode, sanitizeAIStudioMessage(err.Error()), defaultStatus)
}

func sanitizeAIStudioMessage(message string) string {
	message = strings.Join(strings.Fields(strings.TrimSpace(message)), " ")
	if message == "" {
		return ""
	}
	for _, path := range aiStudioSensitivePaths() {
		if path != "" {
			message = strings.ReplaceAll(message, path, "[path]")
		}
	}
	runes := []rune(message)
	if len(runes) > 500 {
		message = string(runes[:500]) + "…"
	}
	return message
}

func aiStudioSensitivePaths() []string {
	cfg := getAIStudioConfig()
	home, _ := os.UserHomeDir()
	raw := []string{cfg.DataDir, cfg.AccountsDir}
	if home != "" {
		raw = append(raw, filepath.Join(home, ".aistudio2api"), filepath.Join(home, ".aistudio2api", "accounts"))
	}
	if dir := knownAuthDir(); dir != "" {
		raw = append(raw, dir)
	}
	seen := make(map[string]struct{})
	out := make([]string, 0, len(raw))
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		path = filepath.Clean(path)
		if path == "." || path == string(filepath.Separator) {
			return
		}
		if _, ok := seen[path]; ok {
			return
		}
		seen[path] = struct{}{}
		out = append(out, path)
	}
	for _, path := range raw {
		add(path)
		if strings.HasPrefix(path, "~/") && home != "" {
			add(filepath.Join(home, path[2:]))
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func parseAIStudioAuth(req pluginapi.AuthParseRequest) (pluginapi.AuthParseResponse, error) {
	var out pluginapi.AuthParseResponse
	if err := aiStudioHandle("auth.parse", req, &out); err != nil {
		return out, aiStudioError(err, "invalid_auth", http.StatusBadRequest)
	}
	return out, nil
}

func startAIStudioLogin(req pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	var out pluginapi.AuthLoginStartResponse
	if err := aiStudioHandle("auth.login.start", req, &out); err != nil {
		return out, aiStudioError(err, "auth_error", http.StatusBadRequest)
	}
	out.URL = aiStudioLoginResourceURL(req.BaseURL)
	rememberAIStudioLoginState(out.State, out.ExpiresAt)
	return out, nil
}

func pollAIStudioLogin(req pluginapi.AuthLoginPollRequest) (pluginapi.AuthLoginPollResponse, error) {
	var out pluginapi.AuthLoginPollResponse
	if err := aiStudioHandle("auth.login.poll", req, &out); err != nil {
		return out, aiStudioError(err, "auth_error", http.StatusBadRequest)
	}
	if out.Status != pluginapi.AuthLoginStatusPending {
		clearAIStudioLoginState(req.State)
	}
	return out, nil
}

func refreshAIStudioAuth(req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	var out pluginapi.AuthRefreshResponse
	if err := aiStudioHandle("auth.refresh", req, &out); err != nil {
		return out, aiStudioError(err, "refresh_error", http.StatusServiceUnavailable)
	}
	return out, nil
}

func aiStudioLoginResourceURL(base string) string {
	path := resourcePrefix + "/" + aiStudioLoginResourceName
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != "" {
		return parsed.Scheme + "://" + parsed.Host + path
	}
	return "http://127.0.0.1:8317" + path
}

func aiStudioModelBaseID(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	if id == "" {
		return ""
	}
	id = trimModelPrefix(id)
	id = strings.TrimPrefix(id, "models/")
	return strings.TrimSpace(id)
}

// aiStudioUpstreamModel removes an outer CPA auth prefix and this plugin's
// provider tags while preserving the upstream model key's case and suffixes.
func aiStudioUpstreamModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	for {
		first, rest, ok := strings.Cut(model, "/")
		if !ok || rest == "" {
			break
		}
		first = strings.ToLower(strings.TrimSpace(first))
		if _, known := pluginModelPrefixes[first]; known {
			model = rest
			continue
		}
		if first == "auth" {
			next, tail, nested := strings.Cut(rest, "/")
			if nested && tail != "" {
				if _, known := pluginModelPrefixes[strings.ToLower(strings.TrimSpace(next))]; known {
					model = tail
					continue
				}
			}
		}
		break
	}
	return strings.TrimSpace(strings.TrimPrefix(model, "models/"))
}

func normalizeAIStudioExecutorRequest(req pluginapi.ExecutorRequest) pluginapi.ExecutorRequest {
	if id := aiStudioUpstreamModel(req.Model); id != "" {
		req.Model = id
	}
	return req
}

func aiStudioDisabledCandidates(model string) []string {
	id := aiStudioModelBaseID(model)
	if id == "" {
		return nil
	}
	out := []string{id}
	add := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return
		}
		for _, existing := range out {
			if existing == candidate {
				return
			}
		}
		out = append(out, candidate)
	}
	base := strings.TrimSuffix(id, "-search")
	add(base)
	for _, suffix := range []string{"-minimal", "-low", "-medium", "-high", "-xhigh", "-max"} {
		if trimmed := strings.TrimSuffix(base, suffix); trimmed != base {
			add(trimmed)
			break
		}
	}
	return out
}

func aiStudioModelDisabled(model string) bool {
	if providerDisabled(aiStudioProvider) {
		return true
	}
	for _, id := range aiStudioDisabledCandidates(model) {
		if aiStudioModelExcluded(id) || modelConfigDisabled(aiStudioProvider, id) {
			return true
		}
	}
	return false
}

func aiStudioDisabledModelError(model string) error {
	if providerDisabled(aiStudioProvider) {
		return pluginabi.NewError("unknown_model", "Google AI Studio is disabled in plugin configuration", http.StatusBadRequest)
	}
	if aiStudioModelDisabled(model) {
		return pluginabi.NewError("unknown_model", fmt.Sprintf("Google AI Studio model %q is disabled in plugin configuration", aiStudioModelBaseID(model)), http.StatusBadRequest)
	}
	return nil
}

func aiStudioStaticCatalog() (pluginapi.ModelResponse, error) {
	cfg := getAIStudioConfig()
	raw, err := pluginbridge.StaticModels(cfg.EnableAssistantModels, cfg.SearchModelAliases, cfg.HideModels)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	var out pluginapi.ModelResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return pluginapi.ModelResponse{}, err
	}
	if out.Provider == "" {
		out.Provider = aiStudioProvider
	}
	return out, nil
}

var aiStudioObservedModels struct {
	sync.RWMutex
	models []pluginapi.ModelInfo
}

func aiStudioRememberModels(models []pluginapi.ModelInfo) {
	if len(models) == 0 {
		return
	}
	cloned := make([]pluginapi.ModelInfo, len(models))
	copy(cloned, models)
	if len(cloned) > 500 {
		cloned = cloned[:500]
	}
	aiStudioObservedModels.Lock()
	aiStudioObservedModels.models = cloned
	aiStudioObservedModels.Unlock()
}

func aiStudioObservedCatalog() []pluginapi.ModelInfo {
	aiStudioObservedModels.RLock()
	defer aiStudioObservedModels.RUnlock()
	if len(aiStudioObservedModels.models) == 0 {
		return nil
	}
	out := make([]pluginapi.ModelInfo, len(aiStudioObservedModels.models))
	copy(out, aiStudioObservedModels.models)
	return out
}

func filterAIStudioModelList(models []pluginapi.ModelInfo) []pluginapi.ModelInfo {
	kept := make([]pluginapi.ModelInfo, 0, len(models))
	for _, model := range models {
		if aiStudioModelDisabled(model.ID) {
			continue
		}
		kept = append(kept, model)
	}
	return kept
}

func aiStudioStaticModels() pluginapi.ModelResponse {
	out := pluginapi.ModelResponse{Provider: aiStudioProvider, Models: []pluginapi.ModelInfo{}}
	if providerDisabled(aiStudioProvider) {
		return out
	}
	upstream, err := aiStudioStaticCatalog()
	if err != nil {
		return out
	}
	out.Models = filterAIStudioModelList(upstream.Models)
	return qualifyModelResponse(aiStudioProvider, out)
}

func aiStudioModelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	out := pluginapi.ModelResponse{Provider: aiStudioProvider, Models: []pluginapi.ModelInfo{}}
	if providerDisabled(aiStudioProvider) {
		return out, nil
	}
	var upstream pluginapi.ModelResponse
	if err := aiStudioHandle("model.for_auth", req, &upstream); err != nil {
		return out, aiStudioError(err, "model_error", http.StatusBadGateway)
	}
	aiStudioRememberModels(upstream.Models)
	upstream.Provider = aiStudioProvider
	upstream.Models = filterAIStudioModelList(upstream.Models)
	return qualifyModelResponse(aiStudioProvider, upstream), nil
}

type aiStudioExecutorRPCRequest struct {
	pluginapi.ExecutorRequest
	CallbackID string `json:"host_callback_id,omitempty"`
	StreamID   string `json:"stream_id,omitempty"`
}

func executeAIStudio(req pluginapi.ExecutorRequest, callbackID string) (pluginapi.ExecutorResponse, error) {
	if err := aiStudioDisabledModelError(req.Model); err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	req = normalizeAIStudioExecutorRequest(req)
	var out pluginapi.ExecutorResponse
	rpcReq := aiStudioExecutorRPCRequest{ExecutorRequest: req, CallbackID: callbackID}
	if err := aiStudioHandle("executor.execute", rpcReq, &out); err != nil {
		return pluginapi.ExecutorResponse{}, aiStudioError(err, "executor_error", http.StatusBadGateway)
	}
	return out, nil
}

func executeAIStudioStream(req pluginapi.ExecutorRequest, callbackID, streamID string) (map[string]any, error) {
	if err := aiStudioDisabledModelError(req.Model); err != nil {
		return nil, err
	}
	req = normalizeAIStudioExecutorRequest(req)
	rpcReq := aiStudioExecutorRPCRequest{ExecutorRequest: req, CallbackID: callbackID, StreamID: streamID}
	var out map[string]any
	if err := aiStudioHandle("executor.execute_stream", rpcReq, &out); err != nil {
		return nil, aiStudioError(err, "executor_error", http.StatusBadGateway)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func countAIStudioTokens(req pluginapi.ExecutorRequest, callbackID string) (pluginapi.ExecutorResponse, error) {
	req = normalizeAIStudioExecutorRequest(req)
	var out pluginapi.ExecutorResponse
	rpcReq := aiStudioExecutorRPCRequest{ExecutorRequest: req, CallbackID: callbackID}
	if err := aiStudioHandle("executor.count_tokens", rpcReq, &out); err != nil {
		return out, aiStudioError(err, "executor_error", http.StatusBadGateway)
	}
	return out, nil
}

func fetchAIStudioQuota(req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	var out pluginapi.QuotaFetchResponse
	if err := aiStudioHandle("quota.fetch", req, &out); err != nil {
		return out, aiStudioError(err, "quota_error", http.StatusBadGateway)
	}
	return out, nil
}

func resetAIStudioQuota(req pluginapi.QuotaResetRequest) (pluginapi.QuotaResetResponse, error) {
	var out pluginapi.QuotaResetResponse
	if err := aiStudioHandle("quota.reset", req, &out); err != nil {
		return out, aiStudioError(err, "quota_error", http.StatusBadGateway)
	}
	return out, nil
}

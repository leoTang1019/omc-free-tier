package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Mag1cFall/AIStudio2API/pluginbridge"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func resetAIStudioTestState(t *testing.T) {
	t.Helper()
	resetPluginState()
	stopAIStudioBridge("plugin.shutdown")
	resetAIStudioLoginStates()
	aiStudioObservedModels.Lock()
	aiStudioObservedModels.models = nil
	aiStudioObservedModels.Unlock()
	t.Cleanup(func() {
		stopAIStudioBridge("plugin.shutdown")
		_ = configure(nil)
		aiStudioObservedModels.Lock()
		aiStudioObservedModels.models = nil
		aiStudioObservedModels.Unlock()
	})
}

func configureAIStudioTest(t *testing.T, extra string) string {
	t.Helper()
	dataDir := t.TempDir()
	raw := "aistudio2api:\n  data_dir: " + strconv.Quote(dataDir) + "\n  warm_workers: 0\n  max_active_workers: 1\n  auto_start: false\n"
	if extra != "" {
		raw += extra
	}
	if err := configure([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	return dataDir
}

type fakeAIStudioBridge struct {
	mu    sync.Mutex
	calls []string
	raw   map[string][]byte
	reply func(method string, raw []byte) (any, error)
}

func newFakeAIStudioBridge(reply func(method string, raw []byte) (any, error)) *fakeAIStudioBridge {
	return &fakeAIStudioBridge{raw: map[string][]byte{}, reply: reply}
}

func (f *fakeAIStudioBridge) Handle(method string, raw []byte) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, method)
	f.raw[method] = append([]byte(nil), raw...)
	f.mu.Unlock()
	switch method {
	case "plugin.reconfigure", "plugin.quiesce", "plugin.shutdown":
		return json.RawMessage(`{}`), nil
	}
	if f.reply == nil {
		return json.RawMessage(`{}`), nil
	}
	value, err := f.reply(method, raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func (f *fakeAIStudioBridge) called(method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		if call == method {
			return true
		}
	}
	return false
}

func installFakeAIStudioBridge(t *testing.T, fake *fakeAIStudioBridge) {
	t.Helper()
	previous := newAIStudioBridge
	newAIStudioBridge = func() aiStudioBridge { return fake }
	t.Cleanup(func() { newAIStudioBridge = previous })
}

func TestAIStudioStaticModelsAndConfigFiltering(t *testing.T) {
	resetAIStudioTestState(t)
	dataDir := t.TempDir()
	if err := configure([]byte("aistudio2api:\n  data_dir: " + strconv.Quote(dataDir) + "\n  exclude_models: [gemini-3.1-pro-preview]\ndisabled_models: [aistudio2api:gemini-4-argon, aistudio:gemini-2.5-flash-image]\n")); err != nil {
		t.Fatal(err)
	}

	out, err := handleMethod("model.static", nil)
	if err != nil {
		t.Fatal(err)
	}
	var aiModels []pluginapi.ModelInfo
	for _, reg := range out.(pluginapi.ModelResponse).Registrations {
		if reg.Provider == aiStudioProvider {
			aiModels = reg.Models
		}
	}
	if len(aiModels) == 0 {
		t.Fatal("Google AI Studio static models are empty")
	}
	seen := map[string]pluginapi.ModelInfo{}
	for _, model := range aiModels {
		base := aiStudioModelBaseID(model.ID)
		if base == "gemini-3.1-pro-preview" || base == "gemini-4-argon" || base == "gemini-2.5-flash-image" {
			t.Fatalf("disabled AI Studio model was advertised: %+v", model)
		}
		if !strings.HasPrefix(model.ID, aiStudioProvider+"/") {
			t.Fatalf("AI Studio model id is not qualified: %+v", model)
		}
		if !strings.HasPrefix(model.DisplayName, aiStudioDisplayName+" · ") {
			t.Fatalf("AI Studio model display name is not qualified: %+v", model)
		}
		seen[base] = model
	}
	if _, ok := seen["gemini-3.8-flash"]; !ok {
		t.Fatalf("expected gemini-3.8-flash in AI Studio catalogue: %v", seen)
	}
	for _, model := range []string{"gemini-4-argon-high", "aistudio/gemini-4-argon", "auth/aistudio2api/gemini-2.5-flash-image", "google-aistudio/gemini-3.1-pro-preview"} {
		if !aiStudioModelDisabled(model) {
			t.Fatalf("model %q was not disabled by provider aliases and suffixes", model)
		}
	}

	for _, bad := range []string{
		"aistudio2api:\n  exclude_models: [not a model]\n",
		"disabled_models: [aistudio2api:not a model]\n",
	} {
		if err := configure([]byte(bad)); err == nil {
			t.Fatalf("invalid AI Studio configuration accepted: %s", bad)
		}
	}

	if err := configure([]byte("aistudio2api:\n  data_dir: " + strconv.Quote(dataDir) + "\ndisabled_providers: [aistudio]\n")); err != nil {
		t.Fatal(err)
	}
	if !providerDisabled(aiStudioProvider) {
		t.Fatal("aistudio provider alias did not disable aistudio2api")
	}
	if models := aiStudioStaticModels(); len(models.Models) != 0 {
		t.Fatalf("disabled AI Studio still advertised models: %+v", models.Models)
	}
	fake := newFakeAIStudioBridge(nil)
	installFakeAIStudioBridge(t, fake)
	_, err = executeAIStudio(pluginapi.ExecutorRequest{Model: "gemini-4-argon"}, "")
	detail := pluginError(t, err)
	if detail.Code != "unknown_model" || detail.HTTPStatus != http.StatusBadRequest || fake.called("executor.execute") {
		t.Fatalf("disabled AI Studio execution = %+v calls=%v", detail, fake.calls)
	}
}

func TestAIStudioAuthDispatchAndValidation(t *testing.T) {
	resetAIStudioTestState(t)
	configureAIStudioTest(t, "")

	for _, provider := range []string{aiStudioProvider, "aistudio", "google-aistudio"} {
		if got := dispatchProviderKind(provider, nil); got != aiStudioProvider {
			t.Fatalf("dispatchProviderKind(%q) = %q", provider, got)
		}
	}
	if got := dispatchProviderKind("", []byte(`{"type":"aistudio2api","account_id":"a@example.com"}`)); got != aiStudioProvider {
		t.Fatalf("dispatchProviderKind persisted credential = %q", got)
	}
	if got := dispatchParseKind("", []byte(`{"type":"aistudio2api"}`)); got != aiStudioProvider {
		t.Fatalf("dispatchParseKind type = %q", got)
	}

	_, err := handleMethod("auth.parse", mustJSON(t, pluginapi.AuthParseRequest{
		FileName: "aistudio2api-user@example.com.json",
		RawJSON:  []byte(`{"type":"aistudio2api","account_id":"user@example.com","storage_state":{"cookies":[]}}`),
	}))
	detail := pluginError(t, err)
	if detail.Code != "invalid_auth" || detail.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("invalid AI Studio auth.parse = %+v", detail)
	}
	if strings.Contains(detail.Message, "user@example.com") || strings.Contains(detail.Message, "SAPISID") {
		t.Fatalf("AI Studio parse error leaked credential material: %q", detail.Message)
	}

	bridge, err := aiStudioRuntime()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := bridge.Handle("auth.identifier", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"identifier":"aistudio2api"`) {
		t.Fatalf("embedded AI Studio auth.identifier = %s", raw)
	}
}

func TestAIStudioRealBridgeLifecycle(t *testing.T) {
	resetAIStudioTestState(t)
	dataDir := configureAIStudioTest(t, "")

	var models pluginapi.ModelResponse
	if err := aiStudioHandle("model.static", map[string]any{}, &models); err != nil {
		t.Fatalf("embedded model.static failed: %v", err)
	}
	if len(models.Models) == 0 {
		t.Fatal("embedded AI Studio model.static returned no fallback models")
	}
	found := false
	for _, model := range models.Models {
		if strings.TrimPrefix(model.ID, "models/") == "gemini-3.8-flash" {
			found = true
		}
	}
	if !found {
		t.Fatalf("embedded AI Studio catalogue is missing gemini-3.8-flash: %+v", models.Models)
	}
	accountsDir := filepath.Join(dataDir, "accounts")
	info, err := os.Stat(accountsDir)
	if err != nil {
		t.Fatalf("AI Studio accounts directory was not created: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("AI Studio accounts directory mode = %o", info.Mode().Perm())
	}
}

func TestAIStudioDispatchWithFakeBridge(t *testing.T) {
	resetAIStudioTestState(t)
	configureAIStudioTest(t, "  exclude_models: [gemini-3.1-pro-preview]\n")

	fake := newFakeAIStudioBridge(func(method string, raw []byte) (any, error) {
		switch method {
		case "auth.login.start":
			return pluginapi.AuthLoginStartResponse{
				Provider: aiStudioProvider,
				URL:      "http://upstream.invalid/login",
				State:    "state-1",
			}, nil
		case "auth.login.poll":
			return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: "waiting"}, nil
		case "auth.refresh":
			return pluginapi.AuthRefreshResponse{Auth: pluginapi.AuthData{
				Provider: aiStudioProvider, ID: "aistudio2api-a@example.com.json", Label: "a@example.com",
				StorageJSON: []byte(`{"type":"aistudio2api","account_id":"a@example.com"}`),
				Metadata:    map[string]any{"note": "keep me"},
			}}, nil
		case "model.for_auth":
			return pluginapi.ModelResponse{Provider: aiStudioProvider, Models: []pluginapi.ModelInfo{
				{ID: "gemini-4-argon", DisplayName: "Gemini 4 Argon", ContextLength: 1048576},
				{ID: "gemini-3.1-pro-preview", DisplayName: "Gemini 3.1 Pro Preview"},
			}}, nil
		case "executor.execute", "executor.count_tokens":
			return pluginapi.ExecutorResponse{
				Payload: []byte(`{"id":"chatcmpl-1"}`),
				Headers: http.Header{"Content-Type": {"application/json"}},
			}, nil
		case "executor.execute_stream":
			return map[string]any{"headers": http.Header{"Content-Type": {"text/event-stream"}}}, nil
		case "quota.fetch":
			return pluginapi.QuotaFetchResponse{}, nil
		case "quota.reset":
			return pluginapi.QuotaResetResponse{Success: true, Message: "cleared"}, nil
		default:
			return map[string]any{}, nil
		}
	})
	installFakeAIStudioBridge(t, fake)

	startOut, err := handleMethod("auth.login.start", mustJSON(t, map[string]any{
		"Provider": aiStudioProvider,
		"BaseURL":  "http://127.0.0.1:9000",
	}))
	if err != nil {
		t.Fatal(err)
	}
	started := startOut.(pluginapi.AuthLoginStartResponse)
	if started.URL != "http://127.0.0.1:9000/v0/resource/plugins/omc-free-tier/aistudio-login" || started.State != "state-1" {
		t.Fatalf("AI Studio login start = %+v", started)
	}
	pollOut, err := handleMethod("auth.login.poll", mustJSON(t, map[string]any{
		"State": "state-1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if polled := pollOut.(pluginapi.AuthLoginPollResponse); polled.Status != pluginapi.AuthLoginStatusPending {
		t.Fatalf("AI Studio login poll = %+v", polled)
	}

	rawAuth := []byte(`{"type":"aistudio2api","account_id":"a@example.com","storage_state":{"cookies":[]}}`)
	refreshOut, err := handleMethod("auth.refresh", mustJSON(t, map[string]any{
		"AuthID": "aistudio2api-a@example.com.json", "AuthProvider": aiStudioProvider, "StorageJSON": rawAuth,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if refreshed := refreshOut.(pluginapi.AuthRefreshResponse); refreshed.Auth.Metadata["note"] != "keep me" {
		t.Fatalf("AI Studio refresh = %+v", refreshed)
	}

	modelsOut, err := handleMethod("model.for_auth", mustJSON(t, map[string]any{
		"AuthProvider": aiStudioProvider, "StorageJSON": rawAuth,
	}))
	if err != nil {
		t.Fatal(err)
	}
	models := modelsOut.(pluginapi.ModelResponse)
	if models.Provider != aiStudioProvider || len(models.Models) != 1 || models.Models[0].ID != "aistudio2api/gemini-4-argon" || models.Models[0].DisplayName != "Google AI Studio · Gemini 4 Argon" {
		t.Fatalf("AI Studio models = %+v", models)
	}
	console := consoleAIStudioProvider()
	byID := map[string]consoleModelEntry{}
	for _, model := range console.Models {
		byID[model.ID] = model
	}
	if !byID["gemini-3.1-pro-preview"].Disabled || byID["gemini-4-argon"].Disabled {
		t.Fatalf("AI Studio console disable state = %+v", byID)
	}

	execOut, err := handleMethod("executor.execute", mustJSON(t, map[string]any{
		"AuthProvider": aiStudioProvider,
		"Model":        "auth/aistudio2api/gemini-4-argon",
		"Payload":      []byte(`{"model":"gemini-4-argon","messages":[{"role":"user","content":"hi"}]}`),
		"StorageJSON":  rawAuth,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(execOut.(pluginapi.ExecutorResponse).Payload), "chatcmpl-1") {
		t.Fatalf("AI Studio execute = %+v", execOut)
	}
	var execReq map[string]any
	if err := json.Unmarshal(fake.raw["executor.execute"], &execReq); err != nil {
		t.Fatalf("recorded executor request = %s", fake.raw["executor.execute"])
	}
	if execReq["Model"] != "gemini-4-argon" {
		t.Fatalf("executor request model was not normalized: %v", execReq["Model"])
	}

	streamOut, err := handleMethod("executor.execute_stream", mustJSON(t, map[string]any{
		"AuthProvider": aiStudioProvider,
		"Model":        "gemini-4-argon",
		"Payload":      []byte(`{"model":"gemini-4-argon","messages":[]}`),
		"StorageJSON":  rawAuth,
		"StreamID":     "stream-1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	headers, _ := streamOut.(map[string]any)["headers"].(map[string]any)
	if headers == nil {
		t.Fatalf("AI Studio stream response = %+v", streamOut)
	}
	countOut, err := handleMethod("executor.count_tokens", mustJSON(t, map[string]any{
		"AuthProvider": aiStudioProvider, "Model": "gemini-4-argon", "Payload": []byte(`{"messages":[]}`), "StorageJSON": rawAuth,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(countOut.(pluginapi.ExecutorResponse).Payload) == 0 {
		t.Fatal("AI Studio count_tokens returned no payload")
	}

	if _, err := handleMethod("quota.fetch", mustJSON(t, map[string]any{
		"Provider": aiStudioProvider, "StorageJSON": rawAuth,
	})); err != nil {
		t.Fatal(err)
	}
	resetOut, err := handleMethod("quota.reset", mustJSON(t, map[string]any{
		"Provider": aiStudioProvider, "StorageJSON": rawAuth,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !resetOut.(pluginapi.QuotaResetResponse).Success {
		t.Fatalf("AI Studio quota.reset = %+v", resetOut)
	}

	if err := configure([]byte("aistudio2api:\n  data_dir: " + strconv.Quote(t.TempDir()) + "\ndisabled_models: [aistudio2api:gemini-4-argon]\n")); err != nil {
		t.Fatal(err)
	}
	before := len(fake.calls)
	_, err = handleMethod("executor.execute", mustJSON(t, map[string]any{
		"AuthProvider": aiStudioProvider, "Model": "gemini-4-argon", "Payload": []byte(`{"messages":[]}`), "StorageJSON": rawAuth,
	}))
	detail := pluginError(t, err)
	if detail.Code != "unknown_model" || detail.HTTPStatus != http.StatusBadRequest || len(fake.calls) != before {
		t.Fatalf("disabled AI Studio model = %+v calls=%v", detail, fake.calls)
	}
}

func TestAIStudioBridgeErrorMapping(t *testing.T) {
	resetAIStudioTestState(t)
	dataDir := configureAIStudioTest(t, "")

	fake := newFakeAIStudioBridge(func(method string, raw []byte) (any, error) {
		return nil, &pluginbridge.RPCError{
			Code:       "rate_limited",
			Message:    "slow down at " + dataDir + "/accounts/" + "state.json",
			Retryable:  true,
			HTTPStatus: http.StatusTooManyRequests,
		}
	})
	installFakeAIStudioBridge(t, fake)

	_, err := handleMethod("executor.execute", mustJSON(t, map[string]any{
		"AuthProvider": aiStudioProvider, "Model": "gemini-4-argon", "Payload": []byte(`{"messages":[]}`),
		"StorageJSON": []byte(`{"type":"aistudio2api","account_id":"a@example.com"}`),
	}))
	detail := pluginError(t, err)
	if detail.Code != "rate_limited" || detail.HTTPStatus != http.StatusTooManyRequests || !detail.Retryable || detail.RetryAfterSeconds != 0 {
		t.Fatalf("AI Studio rate limit detail = %+v", detail)
	}
	if strings.Contains(detail.Message, dataDir) || !strings.Contains(detail.Message, "[path]") {
		t.Fatalf("AI Studio error message leaked data directory: %q", detail.Message)
	}
}

func TestAIStudioResourcesAndPublishedAssetParity(t *testing.T) {
	for _, tc := range []struct {
		path        string
		method      string
		status      int
		contentType string
		body        []byte
	}{
		{resourcePrefix + "/" + aiStudioMark, http.MethodGet, http.StatusOK, "image/svg+xml", aiStudioLogo},
		{resourcePrefix + "/" + aiStudioLoginResourceName, http.MethodGet, http.StatusOK, "text/plain; charset=utf-8", []byte(aiStudioLoginInstructions)},
		{resourcePrefix + "/" + aiStudioLoginResourceName, http.MethodPost, http.StatusMethodNotAllowed, "", nil},
	} {
		resp, err := handleManagementResource(pluginapi.ManagementRequest{Method: tc.method, Path: tc.path})
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		}
		if resp.StatusCode != tc.status {
			t.Fatalf("%s %s status = %d", tc.method, tc.path, resp.StatusCode)
		}
		if tc.status == http.StatusOK {
			if resp.Headers.Get("Content-Type") != tc.contentType || string(resp.Body) != string(tc.body) {
				t.Fatalf("%s body/content-type mismatch", tc.path)
			}
		} else if resp.Headers.Get("Allow") != http.MethodGet {
			t.Fatalf("%s Allow = %q", tc.path, resp.Headers.Get("Allow"))
		}
	}
	if resourceAssetURL(aiStudioMark) != publicAssetBaseURL+aiStudioMark {
		t.Fatalf("AI Studio asset URL = %q", resourceAssetURL(aiStudioMark))
	}
	published, err := os.ReadFile(filepath.Join("..", "assets", aiStudioMark))
	if err != nil {
		t.Fatal(err)
	}
	if string(published) != string(aiStudioLogo) {
		t.Fatal("assets/aistudio.svg is not byte-identical to go/assets/aistudio.svg")
	}
}

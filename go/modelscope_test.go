package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func modelScopeTestCredential(label string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"type":    modelScopeProvider,
		"api_key": "ms-test-token",
		"label":   label,
	})
	return raw
}

func resetModelScopeTestState(t *testing.T) {
	t.Helper()
	modelScopeConfigMu.Lock()
	oldConfig := currentModelScopeConfig
	currentModelScopeConfig = defaultModelScopeConfig()
	modelScopeConfigMu.Unlock()
	modelScopeModelsMu.Lock()
	oldModels := modelScopeModelsCache
	modelScopeModelsCache = map[string]modelScopeModelCacheEntry{}
	modelScopeModelsMu.Unlock()
	t.Cleanup(func() {
		modelScopeConfigMu.Lock()
		currentModelScopeConfig = oldConfig
		modelScopeConfigMu.Unlock()
		modelScopeModelsMu.Lock()
		modelScopeModelsCache = oldModels
		modelScopeModelsMu.Unlock()
	})
}

func TestModelScopeAuthPreservesManagedFieldsAndHidesKey(t *testing.T) {
	resetPluginState()
	raw, _ := json.Marshal(map[string]any{
		"type":    modelScopeProvider,
		"api_key": "ms-test-token",
		"label":   "ModelScope Lab",
		"note":    "team key",
	})
	parsed := parseModelScopeAuth(pluginapi.AuthParseRequest{
		Provider: modelScopeProvider,
		FileName: "modelscope.json",
		RawJSON:  raw,
	})
	if !parsed.Handled || parsed.Auth.Provider != modelScopeProvider || parsed.Auth.Label != "ModelScope Lab" {
		t.Fatalf("parse = %+v", parsed)
	}
	if parsed.Auth.Metadata["api_key"] != nil || parsed.Auth.Metadata["access_token"] != nil {
		t.Fatalf("credential leaked in metadata = %+v", parsed.Auth.Metadata)
	}
	if parsed.Auth.Metadata["note"] != "team key" {
		t.Fatalf("host-managed note lost: %+v", parsed.Auth.Metadata)
	}

	refreshed, err := refreshModelScopeAuth(pluginapi.AuthRefreshRequest{
		AuthID:      "modelscope.json",
		StorageJSON: raw,
		Metadata:    map[string]any{"priority": int64(7)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Auth.Metadata["priority"] != int64(7) || refreshed.Auth.Metadata["note"] != "team key" {
		t.Fatalf("refresh metadata = %+v", refreshed.Auth.Metadata)
	}
	if refreshed.Auth.Metadata["api_key"] != nil {
		t.Fatalf("refresh leaked credential: %+v", refreshed.Auth.Metadata)
	}
}

func TestModelScopeModelsQualifyAndDiscoverCatalogue(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })

	static := modelScopeStaticModels()
	if len(static.Models) == 0 {
		t.Fatal("ModelScope has no static fallback models")
	}
	for _, model := range static.Models {
		base := modelScopeRequestedModel(model.ID)
		if base == model.ID || !strings.HasPrefix(model.ID, "modelscope/"+strings.ToLower(base)) {
			t.Fatalf("unqualified static model = %+v (base %q)", model, base)
		}
		if !displayNameHasProvider(model.DisplayName, modelScopeDisplayName) {
			t.Fatalf("static model display name = %+v", model)
		}
	}

	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if !strings.HasSuffix(req.URL, modelScopeModelsPath) || req.Headers.Get("Authorization") != "Bearer ms-test-token" {
			t.Fatalf("model request = %+v", req)
		}
		return jsonReply(http.StatusOK, `{"data":[{"id":"ZhipuAI/GLM-5.2"},{"id":"Qwen/Qwen3.8-Embedding"}]}`), nil
	}}
	models, err := modelScopeModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: modelScopeTestCredential("ModelScope Lab")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if len(models.Models) != 1 || models.Models[0].ID != "modelscope/zhipuai/glm-5.2" || models.Models[0].DisplayName != "ModelScope · GLM-5.2" {
		t.Fatalf("discovered models = %+v", models.Models)
	}
}

func TestModelScopeExecutionNormalizesOpenAIRequest(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })

	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasSuffix(req.URL, modelScopeModelsPath):
			return jsonReply(http.StatusOK, `{"data":[{"id":"ZhipuAI/GLM-5.2"}]}`), nil
		case strings.HasSuffix(req.URL, modelScopeChatPath):
			var body map[string]any
			if err := json.Unmarshal(req.Body, &body); err != nil {
				t.Fatalf("chat body: %v", err)
			}
			if req.Headers.Get("Authorization") != "Bearer ms-test-token" || body["model"] != "ZhipuAI/GLM-5.2" {
				t.Fatalf("chat request headers=%v body=%v", req.Headers, body)
			}
			if body["stream"] != true || body["max_tokens"] != float64(64) || body["max_completion_tokens"] != nil {
				t.Fatalf("chat normalization = %+v", body)
			}
			options := body["stream_options"].(map[string]any)
			if options["include_usage"] != true {
				t.Fatalf("stream options = %+v", options)
			}
			return jsonReply(http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`), nil
		default:
			t.Fatalf("unexpected URL %s", req.URL)
			return pluginapi.HTTPResponse{}, nil
		}
	}}
	payload, _ := json.Marshal(map[string]any{
		"model":                 "auth/modelscope/zhipuai/glm-5.2",
		"messages":              []map[string]any{{"role": "developer", "content": "be brief"}},
		"max_completion_tokens": 64,
	})
	resp, err := executeModelScope(pluginapi.ExecutorRequest{
		Model:       "auth/modelscope/zhipuai/glm-5.2",
		Payload:     payload,
		StorageJSON: modelScopeTestCredential("ModelScope Lab"),
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	var completion map[string]any
	if err := json.Unmarshal(resp.Payload, &completion); err != nil {
		t.Fatal(err)
	}
	if completion["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["content"] != "ok" {
		t.Fatalf("completion = %+v", completion)
	}
}

func TestModelScopeAccountEndpointSavesWithoutEchoingToken(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	dir := t.TempDir()
	useTestAuthDir(t, dir)
	t.Cleanup(func() { _ = configure(nil) })

	resp, err := handleModelScopeAccountManagement(pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   modelScopeAccountsPath,
		Body:   []byte(`{"api_key":" ms-secret-token ","label":"Team"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated || strings.Contains(string(resp.Body), "ms-secret-token") {
		t.Fatalf("response status=%d body=%s", resp.StatusCode, resp.Body)
	}
	var saved struct {
		Name  string `json:"name"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal(resp.Body, &saved); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, saved.Name)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["api_key"] != "ms-secret-token" || stored["type"] != modelScopeProvider || stored["label"] != "Team" {
		t.Fatalf("stored credential = %+v", stored)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credential mode = %s", info.Mode())
	}
}

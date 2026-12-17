package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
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

	for _, tc := range []struct {
		name   string
		method string
		body   []byte
		status int
	}{
		{name: "method not allowed", method: http.MethodGet, status: http.StatusMethodNotAllowed},
		{name: "invalid key", method: http.MethodPost, body: []byte(`{"api_key":"bad key"}`), status: http.StatusBadRequest},
		{name: "invalid base url", method: http.MethodPost, body: []byte(`{"api_key":"ms-secret-token","base_url":"ftp://bad"}`), status: http.StatusBadRequest},
		{name: "invalid json", method: http.MethodPost, body: []byte(`not-json`), status: http.StatusBadRequest},
		{name: "too large", method: http.MethodPost, body: bytes.Repeat([]byte("a"), 9<<10), status: http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := handleModelScopeAccountManagement(pluginapi.ManagementRequest{
				Method: tc.method,
				Path:   modelScopeAccountsPath,
				Body:   tc.body,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", got.StatusCode, tc.status, got.Body)
			}
		})
	}
}

func TestModelScopeConfigurationAndModelIDValidation(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })

	raw := []byte("modelscope:\n  max_concurrency: 3\n  base_url: https://api-inference.modelscope.cn/v1/\n  exclude_models: [Qwen/Qwen3.5-27B, deepseek-ai/DeepSeek-V4.1-Flash]\n")
	if err := configure(raw); err != nil {
		t.Fatal(err)
	}
	cfg := getModelScopeConfig()
	if cfg.MaxConcurrency != 3 || cfg.BaseURL != defaultModelScopeBaseURL {
		t.Fatalf("ModelScope config = %+v", cfg)
	}
	if len(cfg.ExcludeModels) != 2 || cfg.ExcludeModels[0] != "qwen/qwen3.5-27b" || cfg.ExcludeModels[1] != "deepseek-ai/deepseek-v4.1-flash" {
		t.Fatalf("ModelScope exclude_models = %+v", cfg.ExcludeModels)
	}
	if !modelScopeModelExcluded("Qwen/Qwen3.5-27B") || modelScopeModelExcluded("ZhipuAI/GLM-5.2") {
		t.Fatal("ModelScope exclusion did not match vendor-qualified model ids")
	}

	if err := configure([]byte("disabled_models: [modelscope:ZhipuAI/GLM-5.2]\nmodelscope:\n  max_concurrency: 4\n  exclude_models: [Qwen/Qwen3.5-27B]\n")); err != nil {
		t.Fatalf("valid ModelScope configuration rejected: %v", err)
	}
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	cfg = getModelScopeConfig()
	if cfg.MaxConcurrency != 1 || cfg.BaseURL != defaultModelScopeBaseURL || len(cfg.ExcludeModels) != 0 {
		t.Fatalf("ModelScope defaults were not restored: %+v", cfg)
	}
	if len(getConfig().DisabledModels) != 0 {
		t.Fatalf("disabled models were not reset: %+v", getConfig().DisabledModels)
	}

	for _, bad := range []string{
		"modelscope:\n  max_concurrency: 0\n",
		"modelscope:\n  max_concurrency: 101\n",
		"modelscope:\n  base_url: ftp://api-inference.modelscope.cn/v1\n",
		"modelscope:\n  base_url: https://user:pass@api-inference.modelscope.cn/v1\n",
		"modelscope:\n  exclude_models: [\"not a model\"]\n",
		"modelscope:\n  exclude_models: [a/b/c]\n",
		"disabled_models: [modelscope:not a model]\n",
		"disabled_models: [modelscope:a/b/c]\n",
	} {
		if err := configure([]byte(bad)); err == nil {
			t.Fatalf("invalid ModelScope configuration accepted: %q", bad)
		}
	}
}

func TestModelScopeDispatchAuthAndOAuthBoundary(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })

	raw := []byte(`{"type":"modelscope","access_token":"ms-alias-token","note":"team key"}`)
	out, err := handleMethod("auth.parse", mustJSON(t, pluginapi.AuthParseRequest{
		Provider: modelScopeProvider,
		FileName: "modelscope-team.json",
		RawJSON:  raw,
	}))
	if err != nil {
		t.Fatal(err)
	}
	parsed := out.(pluginapi.AuthParseResponse)
	if !parsed.Handled || parsed.Auth.Provider != modelScopeProvider || parsed.Auth.ID != "modelscope-team.json" || parsed.Auth.Metadata["note"] != "team key" {
		t.Fatalf("parse = %+v", parsed)
	}
	if parsed.Auth.Metadata["api_key"] != nil || parsed.Auth.Metadata["access_token"] != nil {
		t.Fatalf("credential leaked in metadata = %+v", parsed.Auth.Metadata)
	}
	if !bytes.Equal(parsed.Auth.StorageJSON, raw) {
		t.Fatal("ModelScope auth storage did not round-trip")
	}

	refreshedOut, err := handleMethod("auth.refresh", mustJSON(t, map[string]any{
		"AuthID":      "modelscope-team.json",
		"StorageJSON": raw,
		"Metadata":    map[string]any{"priority": 2},
	}))
	if err != nil {
		t.Fatal(err)
	}
	refreshed := refreshedOut.(pluginapi.AuthRefreshResponse)
	if refreshed.Auth.Provider != modelScopeProvider || refreshed.Auth.Metadata["note"] != "team key" || refreshed.Auth.Metadata["priority"] != float64(2) {
		t.Fatalf("refresh = %+v", refreshed.Auth)
	}
	if refreshed.Auth.Metadata["access_token"] != nil {
		t.Fatalf("refresh leaked credential: %+v", refreshed.Auth.Metadata)
	}

	_, err = handleMethod("auth.login.start", mustJSON(t, map[string]any{"Provider": modelScopeProvider}))
	detail := pluginError(t, err)
	if detail.Code != "auth_error" || detail.HTTPStatus != http.StatusBadRequest || !strings.Contains(detail.Message, "API-key") {
		t.Fatalf("ModelScope OAuth login start = %+v", detail)
	}

	for _, bad := range []string{
		`{"type":"modelscope","api_key":"bad key"}`,
		`{"type":"modelscope","api_key":"ms-alias-token","base_url":"ftp://bad"}`,
		`{"type":"qoder","api_key":"ms-alias-token"}`,
	} {
		if parseModelScopeAuth(pluginapi.AuthParseRequest{RawJSON: []byte(bad)}).Handled {
			t.Fatalf("%s was accepted by the ModelScope parser", bad)
		}
	}
	_, err = refreshModelScopeAuth(pluginapi.AuthRefreshRequest{StorageJSON: []byte(`{"type":"modelscope"}`)})
	detail = pluginError(t, err)
	if detail.Code != "reauth_required" || detail.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("invalid refresh = %+v", detail)
	}
}

func TestModelScopeDisabledAndExcludedModelsAreIsolated(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })

	if err := configure([]byte("disabled_models: [modelscope:Qwen/Qwen3.5-27B]\nmodelscope:\n  exclude_models: [deepseek-ai/DeepSeek-V4.1-Flash]\n")); err != nil {
		t.Fatal(err)
	}
	blocked := map[string]bool{
		"qwen/qwen3.5-27b":                true,
		"deepseek-ai/deepseek-v4.1-flash": true,
	}
	for _, model := range modelScopeStaticModels().Models {
		if blocked[strings.ToLower(modelScopeRequestedModel(model.ID))] {
			t.Fatalf("static models advertised blocked id %q", model.ID)
		}
	}

	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL, modelScopeModelsPath) {
			return jsonReply(http.StatusOK, `{"data":[{"id":"Qwen/Qwen3.5-27B"},{"id":"deepseek-ai/DeepSeek-V4.1-Flash"},{"id":"ZhipuAI/GLM-5.2"}]}`), nil
		}
		t.Fatalf("unexpected request %s %s", req.Method, req.URL)
		return pluginapi.HTTPResponse{}, nil
	}}
	models, err := modelScopeModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: modelScopeTestCredential("ModelScope Lab")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if len(models.Models) != 1 || models.Models[0].ID != "modelscope/zhipuai/glm-5.2" {
		t.Fatalf("filtered ModelScope models = %+v", models.Models)
	}
	for _, model := range []string{"qwen/qwen3.5-27b", "deepseek-ai/deepseek-v4.1-flash"} {
		before := sender.count()
		_, err := prepareModelScopeRequest(pluginapi.ExecutorRequest{
			Model:       "auth/modelscope/" + model,
			Payload:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
			StorageJSON: modelScopeTestCredential("ModelScope Lab"),
		}, sender)
		detail := pluginError(t, err)
		if detail.Code != "unknown_model" || detail.HTTPStatus != http.StatusBadRequest || sender.count() != before {
			t.Fatalf("blocked model %q = %+v calls=%d", model, detail, sender.count()-before)
		}
	}
}

func TestModelScopeExecutionAggregatesReasoningAndToolCalls(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })

	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case req.Method == http.MethodGet && strings.HasSuffix(req.URL, modelScopeModelsPath):
			return jsonReply(http.StatusOK, `{"data":[{"id":"ZhipuAI/GLM-5.2"}]}`), nil
		case req.Method == http.MethodPost && strings.HasSuffix(req.URL, modelScopeChatPath):
			if req.URL != defaultModelScopeBaseURL+modelScopeChatPath {
				t.Fatalf("chat URL = %s", req.URL)
			}
			if req.Headers.Get("Authorization") != "Bearer ms-test-token" || req.Headers.Get("Accept") != "text/event-stream" || req.Headers.Get("Content-Type") != "application/json" || !strings.HasPrefix(req.Headers.Get("User-Agent"), "omc-free-tier/") {
				t.Fatalf("chat headers = %v", req.Headers)
			}
			var sent map[string]any
			if err := json.Unmarshal(req.Body, &sent); err != nil {
				t.Fatal(err)
			}
			if sent["model"] != "ZhipuAI/GLM-5.2" || sent["stream"] != true || sent["max_tokens"] != float64(32) || sent["temperature"] != float64(0.2) {
				t.Fatalf("sent request = %#v", sent)
			}
			if _, exists := sent["max_completion_tokens"]; exists {
				t.Fatalf("max_completion_tokens survived normalization: %#v", sent)
			}
			options, _ := sent["stream_options"].(map[string]any)
			if options["include_usage"] != true {
				t.Fatalf("stream_options = %#v", sent["stream_options"])
			}
			messages, _ := sent["messages"].([]any)
			first, _ := messages[0].(map[string]any)
			if first["role"] != "system" {
				t.Fatalf("developer role was not mapped: %#v", messages)
			}
			body := strings.Join([]string{
				`data: {"id":"ms1","model":"ZhipuAI/GLM-5.2","created":1700,"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"think "}}]}`,
				``,
				`data: {"id":"ms1","model":"ZhipuAI/GLM-5.2","created":1700,"choices":[{"index":0,"delta":{"reasoning":"plan "}}]}`,
				``,
				`data: {"id":"ms1","model":"ZhipuAI/GLM-5.2","created":1700,"choices":[{"index":0,"delta":{"content":"Checking "}}]}`,
				``,
				`data: {"id":"ms1","model":"ZhipuAI/GLM-5.2","created":1700,"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":"}}]}}]}`,
				``,
				`data: {"id":"ms1","model":"ZhipuAI/GLM-5.2","created":1700,"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ms\"}"}}]}}]}`,
				``,
				`data: {"id":"ms1","model":"ZhipuAI/GLM-5.2","created":1700,"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")
			return pluginapi.HTTPResponse{StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: []byte(body)}, nil
		default:
			t.Fatalf("unexpected request = %s %s", req.Method, req.URL)
			return pluginapi.HTTPResponse{}, nil
		}
	}}
	payload := []byte(`{"model":"auth/modelscope/zhipuai/glm-5.2","messages":[{"role":"developer","content":"Be brief."},{"role":"user","content":"Hi"}],"max_completion_tokens":32,"temperature":0.2}`)
	resp, err := executeModelScope(pluginapi.ExecutorRequest{
		AuthID:       "modelscope-1",
		AuthProvider: modelScopeProvider,
		Model:        "auth/modelscope/zhipuai/glm-5.2",
		Payload:      payload,
		StorageJSON:  modelScopeTestCredential("ModelScope Lab"),
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				Reasoning        string `json:"reasoning"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(resp.Payload, &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.Choices) != 1 {
		t.Fatalf("choices = %+v", answer.Choices)
	}
	choice := answer.Choices[0]
	if choice.Message.Content != "Checking " || choice.Message.ReasoningContent != "think " || choice.Message.Reasoning != "plan " || choice.FinishReason != "tool_calls" {
		t.Fatalf("aggregated message = %+v finish=%q", choice.Message, choice.FinishReason)
	}
	if len(choice.Message.ToolCalls) != 1 || choice.Message.ToolCalls[0].ID != "call_1" || choice.Message.ToolCalls[0].Type != "function" || choice.Message.ToolCalls[0].Function.Name != "lookup" || choice.Message.ToolCalls[0].Function.Arguments != `{"q":"ms"}` {
		t.Fatalf("tool calls = %+v", choice.Message.ToolCalls)
	}
	if answer.Usage.TotalTokens != 12 {
		t.Fatalf("usage = %+v", answer.Usage)
	}
	if resp.Metadata["upstream_model"] != "ZhipuAI/GLM-5.2" || resp.Metadata["upstream_host"] != modelScopeProvider {
		t.Fatalf("metadata = %#v", resp.Metadata)
	}
}

func TestModelScopeErrorClassificationAndRetryHints(t *testing.T) {
	cred := modelScopeCredential{APIKey: "ms-secret-token"}
	cases := []struct {
		name       string
		status     int
		headers    http.Header
		body       string
		code       string
		httpStatus int
		retryAfter int
		scoped     bool
	}{
		{name: "unauthorized live shape", status: 401, body: `{"error":{"message":"Authentication failed, please make sure that a valid ModelScope token is supplied: ms-secret-token","request_id":"req-1"}}`, code: "reauth_required", httpStatus: 401},
		{name: "payment required", status: 402, body: `{"error":{"message":"insufficient Magicube balance: ms-secret-token"}}`, code: "payment_required", httpStatus: 402},
		{name: "retry after seconds", status: 429, headers: http.Header{"Retry-After": {"9"}}, body: `{"error":{"message":"rpm exhausted"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 9, scoped: true},
		{name: "tpm retry hint", status: 429, body: `{"error":{"message":"inference tpm exhausted"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 5, scoped: true},
		{name: "retry after capped", status: 429, headers: http.Header{"Retry-After": {"999"}}, body: `{"error":{"message":"rpm exhausted"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 300, scoped: true},
		{name: "balance retry hint", status: 429, body: `{"error":{"message":"balance exhausted"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 30, scoped: true},
		{name: "model not available", status: 403, body: `{"error":{"message":"model GLM-5.2 is not available for this account"}}`, code: "unknown_model", httpStatus: 400},
		{name: "model not found", status: 404, body: `{"error":{"type":"not_found_error","message":"model not found"}}`, code: "unknown_model", httpStatus: 400},
		{name: "invalid request redacts token", status: 400, body: `{"error":{"type":"invalid_request_error","message":"bad temperature for ms-secret-token"}}`, code: pluginabi.ErrorCodeRequestScoped, httpStatus: 400},
		{name: "upstream timeout", status: 408, body: `{}`, code: "upstream_timeout", httpStatus: http.StatusGatewayTimeout},
		{name: "upstream server", status: 500, body: `{"error":{"message":"internal failure"}}`, code: "upstream_error", httpStatus: http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := modelScopeHTTPFailure(cred, tc.status, tc.headers, []byte(tc.body))
			detail := pluginError(t, err)
			if detail.Code != tc.code || detail.HTTPStatus != tc.httpStatus || detail.RetryAfterSeconds != tc.retryAfter || detail.CredentialScoped != tc.scoped {
				t.Fatalf("detail = %+v", detail)
			}
			if strings.Contains(detail.Message, "ms-secret-token") {
				t.Fatalf("message leaked API key: %q", detail.Message)
			}
		})
	}

	frame := modelScopeFrameFailure(cred, []byte(`{"error":{"type":"rate_limit_error","code":"429","message":"too many requests for ms-secret-token"}}`))
	frameDetail := pluginError(t, frame)
	if frameDetail.Code != "rate_limited" || frameDetail.HTTPStatus != http.StatusTooManyRequests || frameDetail.RetryAfterSeconds != 15 || !frameDetail.CredentialScoped || strings.Contains(frameDetail.Message, "ms-secret-token") {
		t.Fatalf("frame classifier = %+v", frameDetail)
	}

	for _, tc := range []struct {
		err    error
		code   string
		status int
	}{
		{errors.New("context canceled by caller"), "client_closed", 499},
		{errors.New("context deadline exceeded"), "upstream_timeout", http.StatusGatewayTimeout},
		{errors.New("dial tcp: connection refused"), "transport_error", http.StatusServiceUnavailable},
	} {
		detail := pluginError(t, modelScopeTransportFailure(tc.err))
		if detail.Code != tc.code || detail.HTTPStatus != tc.status {
			t.Fatalf("transport %q = %+v", tc.err, detail)
		}
	}
}

func TestModelScopeStreamPumpDeliversFramedEvents(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	oldOpen, oldRead, oldEmit, oldClose, oldFinished := msOpenHTTPStream, msReadStreamChunk, msEmitStreamFrame, msCloseHostStreamWith, msPumpFinished
	t.Cleanup(func() {
		msOpenHTTPStream, msReadStreamChunk, msEmitStreamFrame, msCloseHostStreamWith, msPumpFinished = oldOpen, oldRead, oldEmit, oldClose, oldFinished
	})
	chunks := make(chan hostReadResponse, 2)
	chunks <- hostReadResponse{Payload: []byte("data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"}}]}\n\n")}
	chunks <- hostReadResponse{Payload: []byte("data: [DONE]\n\n"), Done: true}
	emitted := make(chan []byte, 4)
	finished := make(chan struct{}, 1)
	msOpenHTTPStream = func(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
		return hostStreamResponse{StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": {"text/event-stream"}}, StreamID: "src"}, nil
	}
	msReadStreamChunk = func(id string) (hostReadResponse, error) {
		return <-chunks, nil
	}
	msEmitStreamFrame = func(id string, payload []byte, _ []usageMeasurement) error {
		emitted <- append([]byte(nil), payload...)
		return nil
	}
	msCloseHostStreamWith = func(id, message string, err error) {
		t.Errorf("stream closed with error: %v", err)
	}
	msPumpFinished = func(source string) { finished <- struct{}{} }
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, modelScopeModelsPath) {
			return jsonReply(http.StatusOK, `{"data":[{"id":"ZhipuAI/GLM-5.2"}]}`), nil
		}
		t.Fatalf("unexpected request %s %s", req.Method, req.URL)
		return pluginapi.HTTPResponse{}, nil
	}}
	payload := []byte(`{"model":"modelscope/zhipuai/glm-5.2","messages":[{"role":"user","content":"Hi"}]}`)
	res, err := executeModelScopeStream(pluginapi.ExecutorRequest{
		AuthID:       "modelscope-stream",
		AuthProvider: modelScopeProvider,
		Model:        "modelscope/zhipuai/glm-5.2",
		Payload:      payload,
		StorageJSON:  modelScopeTestCredential("ModelScope Lab"),
	}, "cb", "dst", sender)
	if err != nil {
		t.Fatal(err)
	}
	if res["headers"].(http.Header).Get("Content-Type") != "text/event-stream" {
		t.Fatalf("headers = %#v", res)
	}
	select {
	case frame := <-emitted:
		if !bytes.HasPrefix(frame, []byte("data: ")) || !bytes.Contains(frame, []byte(`"content":"Hi"`)) {
			t.Fatalf("frame = %q", frame)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no stream frame delivered")
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("stream pump did not finish")
	}
}

func TestModelScopeStreamRejectsRefusalBeforeOpeningClientStream(t *testing.T) {
	resetPluginState()
	resetModelScopeTestState(t)
	oldOpen, oldRead, oldEmit, oldClose, oldFinished := msOpenHTTPStream, msReadStreamChunk, msEmitStreamFrame, msCloseHostStreamWith, msPumpFinished
	t.Cleanup(func() {
		msOpenHTTPStream, msReadStreamChunk, msEmitStreamFrame, msCloseHostStreamWith, msPumpFinished = oldOpen, oldRead, oldEmit, oldClose, oldFinished
	})
	chunks := make(chan hostReadResponse, 1)
	chunks <- hostReadResponse{Payload: []byte("data: {\"error\":{\"type\":\"rate_limit_error\",\"code\":\"429\",\"message\":\"rpm exhausted\"}}\n\n"), Done: true}
	finished := make(chan struct{}, 1)
	msOpenHTTPStream = func(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
		return hostStreamResponse{StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": {"text/event-stream"}}, StreamID: "src"}, nil
	}
	msReadStreamChunk = func(id string) (hostReadResponse, error) { return <-chunks, nil }
	msEmitStreamFrame = func(id string, payload []byte, _ []usageMeasurement) error {
		t.Fatal("refused stream emitted a frame")
		return nil
	}
	msCloseHostStreamWith = func(id, message string, err error) {}
	msPumpFinished = func(source string) { finished <- struct{}{} }
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, modelScopeModelsPath) {
			return jsonReply(http.StatusOK, `{"data":[{"id":"ZhipuAI/GLM-5.2"}]}`), nil
		}
		return pluginapi.HTTPResponse{}, nil
	}}
	payload := []byte(`{"model":"modelscope/zhipuai/glm-5.2","messages":[{"role":"user","content":"Hi"}]}`)
	_, err := executeModelScopeStream(pluginapi.ExecutorRequest{
		AuthID:       "modelscope-refusal",
		AuthProvider: modelScopeProvider,
		Model:        "modelscope/zhipuai/glm-5.2",
		Payload:      payload,
		StorageJSON:  modelScopeTestCredential("ModelScope Lab"),
	}, "cb", "dst", sender)
	detail := pluginError(t, err)
	if detail.Code != "rate_limited" || detail.HTTPStatus != http.StatusTooManyRequests || detail.RetryAfterSeconds != 15 {
		t.Fatalf("detail = %+v", detail)
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("refused stream pump did not finish")
	}
}

func TestModelScopeQuotaAndCountTokensPlaceholders(t *testing.T) {
	resetPluginState()
	cred := modelScopeTestCredential("ModelScope Lab")
	resp, err := modelScopeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: cred})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Subscription == nil || resp.Subscription.Plan != "ModelScope Free (API-Inference)" || len(resp.Groups) != 0 {
		t.Fatalf("quota = %+v", resp)
	}
	_, err = modelScopeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: []byte(`{"type":"modelscope"}`)})
	detail := pluginError(t, err)
	if detail.Code != "invalid_auth" || detail.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("invalid quota = %+v", detail)
	}
	_, err = handleMethod("executor.count_tokens", mustJSON(t, map[string]any{
		"AuthProvider": modelScopeProvider,
		"StorageJSON":  cred,
	}))
	detail = pluginError(t, err)
	if detail.Code != "not_supported" || detail.HTTPStatus != http.StatusNotImplemented {
		t.Fatalf("count_tokens = %+v", detail)
	}
}

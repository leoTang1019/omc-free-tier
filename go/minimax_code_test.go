package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func miniMaxCodeTestCredential(region string) []byte {
	return miniMaxCodeTestQuotaCredential(region, "")
}

func miniMaxCodeTestQuotaCredential(region, groupID string) []byte {
	raw, _ := json.Marshal(miniMaxCodeCredential{
		Type:    miniMaxCodeProvider,
		Access:  "mmoat-test-access",
		Refresh: "mmort-test-refresh",
		Expires: time.Now().Add(time.Hour).UnixMilli(),
		Region:  region,
		GroupID: groupID,
	})
	return raw
}

func miniMaxCodeTestChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func jsonInt(value int64) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestMiniMaxCodeConfigValidation(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	raw := []byte("minimax_code:\n  max_concurrency: 4\n  region: en\n  base_url: https://proxy.example.test/minimax\n  exclude_models: [MiniMax-M2.7]\ndisabled_providers: [minimax-code-global]\n")
	if err := configure(raw); err != nil {
		t.Fatal(err)
	}
	cfg := getMiniMaxCodeConfig()
	if cfg.MaxConcurrency != 4 || cfg.Region != "global" || cfg.BaseURL != "https://proxy.example.test/minimax" || len(cfg.ExcludeModels) != 1 || cfg.ExcludeModels[0] != "minimax-m2.7" {
		t.Fatalf("minimax_code config = %+v", cfg)
	}
	if !providerDisabled(miniMaxCodeProvider) {
		t.Fatal("minimax-code-global alias did not disable minimax-code")
	}
	for _, bad := range []string{
		"minimax_code:\n  max_concurrency: 0",
		"minimax_code:\n  region: moon",
		"minimax_code:\n  base_url: ftp://example.test",
		"minimax_code:\n  exclude_models: [not a model]",
	} {
		if err := configure([]byte(bad)); err == nil {
			t.Fatalf("invalid configuration accepted: %s", bad)
		}
	}
}

func TestMiniMaxCodeOAuthDeviceFlowCN(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	var (
		deviceChallenge string
		tokenForms      []url.Values
	)
	pollCalls := 0
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasSuffix(req.URL, "/oauth2/device/code"):
			if req.URL != "https://account.minimax.cn/oauth2/device/code" || req.Method != http.MethodPost {
				t.Fatalf("device request = %s %s", req.Method, req.URL)
			}
			form, err := url.ParseQuery(string(req.Body))
			if err != nil {
				t.Fatal(err)
			}
			if form.Get("client_id") != "mcode-public" || form.Get("scope") != "agent.default" || form.Get("audience") != "agent-backend" || form.Get("code_challenge_method") != "S256" {
				t.Fatalf("device form = %v", form)
			}
			deviceChallenge = form.Get("code_challenge")
			expires := time.Now().Add(10 * time.Minute).UnixMilli()
			return jsonReply(200, `{"user_code":"ABCD-EFGH","verification_uri":"https://account.minimax.cn/oauth-authorize","expired_in":`+jsonInt(expires)+`,"interval":2000}`), nil
		case strings.HasSuffix(req.URL, "/oauth2/token"):
			if req.URL != "https://account.minimax.cn/oauth2/token" {
				t.Fatalf("token URL = %s", req.URL)
			}
			form, err := url.ParseQuery(string(req.Body))
			if err != nil {
				t.Fatal(err)
			}
			tokenForms = append(tokenForms, form)
			pollCalls++
			if pollCalls == 1 {
				return jsonReply(200, `{"status":"pending"}`), nil
			}
			return jsonReply(200, `{"access_token":"mmoat-access","refresh_token":"mmort-refresh","token_type":"Bearer","expires_in":3600}`), nil
		default:
			t.Fatalf("unexpected URL %s", req.URL)
		}
		return pluginapi.HTTPResponse{}, nil
	}}

	start, err := miniMaxCodeStartLogin(pluginapi.AuthLoginStartRequest{Provider: miniMaxCodeProvider}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if start.Provider != miniMaxCodeProvider || !strings.HasPrefix(start.State, miniMaxCodeStatePrefix) {
		t.Fatalf("start = %+v", start)
	}
	page, err := url.Parse(start.URL)
	if err != nil || page.Host != "account.minimax.cn" {
		t.Fatalf("login page = %q err=%v", start.URL, err)
	}
	if page.Path != "/unified-login" {
		t.Fatalf("china login path = %s", page.Path)
	}
	redirect, err := url.Parse(page.Query().Get("login_redirect"))
	if err != nil || redirect.Path != "/oauth-authorize" || redirect.Query().Get("client_id") != miniMaxCodeClientID || redirect.Query().Get("user_code") != "ABCD-EFGH" {
		t.Fatalf("china login redirect = %q err=%v", redirect, err)
	}
	if start.Metadata["region"] != "cn" || start.Metadata["oauth_provider"] != miniMaxCodeProvider {
		t.Fatalf("start metadata = %#v", start.Metadata)
	}
	miniMaxCodeLoginMu.Lock()
	session := miniMaxCodeLoginSessions[start.State]
	miniMaxCodeLoginMu.Unlock()
	if session == nil || !session.PollByUser || session.UserCode != "ABCD-EFGH" {
		t.Fatalf("session = %+v", session)
	}
	if deviceChallenge != miniMaxCodeTestChallenge(session.Verifier) {
		t.Fatalf("challenge = %q, want %q", deviceChallenge, miniMaxCodeTestChallenge(session.Verifier))
	}

	poll, err := miniMaxCodePollLogin(pluginapi.AuthLoginPollRequest{Provider: miniMaxCodeProvider, State: start.State}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if poll.Status != pluginapi.AuthLoginStatusPending {
		t.Fatalf("first poll = %+v", poll)
	}
	poll, err = miniMaxCodePollLogin(pluginapi.AuthLoginPollRequest{Provider: miniMaxCodeProvider, State: start.State}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if poll.Status != pluginapi.AuthLoginStatusSuccess || poll.Auth.Provider != miniMaxCodeProvider {
		t.Fatalf("second poll = %+v", poll)
	}
	if len(tokenForms) != 2 {
		t.Fatalf("token forms = %v", tokenForms)
	}
	for _, form := range tokenForms {
		if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" || form.Get("user_code") != "ABCD-EFGH" || form.Get("device_code") != "" || form.Get("code_verifier") == "" {
			t.Fatalf("token form = %v", form)
		}
	}
	var stored miniMaxCodeCredential
	if err := json.Unmarshal(poll.Auth.StorageJSON, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Access != "mmoat-access" || stored.Refresh != "mmort-refresh" || stored.Region != "cn" || stored.OAuthProvider != miniMaxCodeProvider {
		t.Fatalf("stored credential = %+v", stored)
	}
	for _, value := range poll.Auth.Metadata {
		if text, ok := value.(string); ok && (strings.Contains(text, "mmoat-access") || strings.Contains(text, "mmort-refresh")) {
			t.Fatalf("metadata leaked token: %#v", poll.Auth.Metadata)
		}
	}
}

func TestMiniMaxCodeOAuthGlobalAndTerminalStatuses(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	var tokenForm url.Values
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasSuffix(req.URL, "/oauth2/device/code"):
			if req.URL != "https://account.minimax.io/oauth2/device/code" {
				t.Fatalf("global device URL = %s", req.URL)
			}
			return jsonReply(200, `{"device_code":"dev-1","user_code":"CODE-1","verification_uri_complete":"https://account.minimax.io/device?user_code=CODE-1","expires_in":600,"interval":5}`), nil
		case strings.HasSuffix(req.URL, "/oauth2/token"):
			tokenForm, _ = url.ParseQuery(string(req.Body))
			return jsonReply(200, `{"access_token":"global-access","refresh_token":"global-refresh","expires_in":3600}`), nil
		}
		return jsonReply(500, `{}`), nil
	}}
	start, err := miniMaxCodeStartLogin(pluginapi.AuthLoginStartRequest{Provider: miniMaxCodeGlobalEntry}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(start.URL, "https://account.minimax.io/") {
		t.Fatalf("global URL = %s", start.URL)
	}
	parsedGlobal, err := url.Parse(start.URL)
	if err != nil || parsedGlobal.Path != "/device" {
		t.Fatalf("global login path = %s err=%v", parsedGlobal.Path, err)
	}
	poll, err := miniMaxCodePollLogin(pluginapi.AuthLoginPollRequest{Provider: miniMaxCodeGlobalEntry, State: start.State}, sender)
	if err != nil || poll.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("global poll = %+v err=%v", poll, err)
	}
	if tokenForm.Get("device_code") != "dev-1" || tokenForm.Get("user_code") != "" || poll.Auth.Metadata["oauth_provider"] != miniMaxCodeGlobalEntry {
		t.Fatalf("global token form=%v auth=%+v", tokenForm, poll.Auth)
	}
	var stored miniMaxCodeCredential
	if err := json.Unmarshal(poll.Auth.StorageJSON, &stored); err != nil || stored.Region != "global" || stored.OAuthProvider != miniMaxCodeGlobalEntry {
		t.Fatalf("global stored=%+v err=%v", stored, err)
	}

	for _, status := range []string{"denied", "expired"} {
		badSender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
			if strings.HasSuffix(req.URL, "/oauth2/device/code") {
				return jsonReply(200, `{"user_code":"CODE-2","verification_uri":"https://account.minimax.cn/device","expired_in":`+jsonInt(time.Now().Add(5*time.Minute).UnixMilli())+`}`), nil
			}
			return jsonReply(200, `{"status":"`+status+`"}`), nil
		}}
		started, err := miniMaxCodeStartLogin(pluginapi.AuthLoginStartRequest{Provider: miniMaxCodeProvider}, badSender)
		if err != nil {
			t.Fatal(err)
		}
		got, err := miniMaxCodePollLogin(pluginapi.AuthLoginPollRequest{State: started.State}, badSender)
		if err != nil || got.Status != pluginapi.AuthLoginStatusError {
			t.Fatalf("%s poll = %+v err=%v", status, got, err)
		}
		again, err := miniMaxCodePollLogin(pluginapi.AuthLoginPollRequest{State: started.State}, badSender)
		if err != nil || again.Status != pluginapi.AuthLoginStatusError {
			t.Fatalf("removed state %s poll = %+v err=%v", status, again, err)
		}
	}
}

func TestMiniMaxCodeParseAuthPreservesMetadata(t *testing.T) {
	resetPluginState()
	raw, _ := json.Marshal(map[string]any{
		"type":           "minimax-code",
		"access_token":   "mmoat-imported",
		"refresh_token":  "mmort-imported",
		"expires_at":     time.Now().Add(time.Hour).UnixMilli(),
		"region":         "global",
		"oauth_provider": "minimax-code-global",
		"note":           "team account",
		"priority":       7,
		"proxy_url":      "http://proxy.test:8080",
		"headers":        map[string]any{"X-Test": "1"},
	})
	resp := parseMiniMaxCodeAuth(pluginapi.AuthParseRequest{
		Provider: miniMaxCodeGlobalEntry,
		FileName: "minimax-code-team.json",
		RawJSON:  raw,
	})
	if !resp.Handled || resp.Auth.Provider != miniMaxCodeProvider || resp.Auth.Metadata["oauth_provider"] != miniMaxCodeGlobalEntry || resp.Auth.Metadata["region"] != "global" {
		t.Fatalf("parse = %+v", resp)
	}
	if resp.Auth.Metadata["note"] != "team account" || resp.Auth.Metadata["priority"] != float64(7) {
		t.Fatalf("host metadata = %#v", resp.Auth.Metadata)
	}
	if _, leaked := resp.Auth.Metadata["access_token"]; leaked {
		t.Fatalf("credential key echoed in metadata: %#v", resp.Auth.Metadata)
	}
	if !bytes.Equal(resp.Auth.StorageJSON, raw) {
		t.Fatal("parse did not preserve raw storage")
	}
	if resp.Auth.NextRefreshAfter.IsZero() || !strings.Contains(resp.Auth.Label, "MiniMax Code") {
		t.Fatalf("auth = %+v", resp.Auth)
	}
}

func TestMiniMaxCodeRefreshSingleFlightAndReplayProtection(t *testing.T) {
	resetPluginState()
	raw, _ := json.Marshal(miniMaxCodeCredential{
		Type:    miniMaxCodeProvider,
		Access:  "old-access",
		Refresh: "old-refresh",
		Expires: time.Now().Add(time.Hour).UnixMilli(),
		Region:  "cn",
	})
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if req.URL != "https://account.minimax.cn/oauth2/token" {
			t.Fatalf("refresh URL = %s", req.URL)
		}
		form, _ := url.ParseQuery(string(req.Body))
		if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "old-refresh" || form.Get("client_id") != "mcode-public" {
			t.Fatalf("refresh form = %v", form)
		}
		mu.Lock()
		calls++
		mu.Unlock()
		started <- struct{}{}
		<-release
		return jsonReply(200, `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`), nil
	}}
	req := pluginapi.AuthRefreshRequest{
		AuthID:       "minimax-code-test.json",
		AuthProvider: miniMaxCodeProvider,
		StorageJSON:  raw,
		Metadata:     map[string]any{"note": "keep me", "priority": 5},
		Attributes:   map[string]string{"source": "test"},
		Host:         pluginapi.HostConfigSummary{AuthDir: t.TempDir()},
	}
	type result struct {
		resp pluginapi.AuthRefreshResponse
		err  error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			resp, err := refreshMiniMaxCodeAuth(req, sender)
			results <- result{resp: resp, err: err}
		}()
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh did not start")
	}
	close(release)
	for i := 0; i < 2; i++ {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		var stored miniMaxCodeCredential
		if err := json.Unmarshal(got.resp.Auth.StorageJSON, &stored); err != nil {
			t.Fatal(err)
		}
		if stored.Access != "new-access" || stored.Refresh != "new-refresh" {
			t.Fatalf("refreshed = %+v", stored)
		}
		if got.resp.Auth.Metadata["note"] != "keep me" || got.resp.Auth.NextRefreshAfter.IsZero() {
			t.Fatalf("refresh auth = %+v", got.resp.Auth)
		}
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("refresh calls = %d, want 1", gotCalls)
	}

	replayed, err := refreshMiniMaxCodeAuth(req, sender)
	if err != nil {
		t.Fatal(err)
	}
	var replayedCredential miniMaxCodeCredential
	if err := json.Unmarshal(replayed.Auth.StorageJSON, &replayedCredential); err != nil || replayedCredential.Access != "new-access" {
		t.Fatalf("replayed refresh = %+v err=%v", replayedCredential, err)
	}
	if sender.count() != 1 {
		t.Fatalf("spent refresh token was sent again: calls=%d", sender.count())
	}
}

func TestMiniMaxCodeRefreshInvalidGrant(t *testing.T) {
	resetPluginState()
	raw, _ := json.Marshal(miniMaxCodeCredential{Type: miniMaxCodeProvider, Access: "a", Refresh: "revoked", Expires: time.Now().Add(time.Hour).UnixMilli(), Region: "cn"})
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonReply(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"refresh token expired"}`), nil
	}}
	_, err := refreshMiniMaxCodeAuth(pluginapi.AuthRefreshRequest{AuthID: "minimax-code-revoked.json", StorageJSON: raw}, sender)
	detail := pluginError(t, err)
	if detail.Code != "reauth_required" || detail.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestMiniMaxCodeModelsDiscoveryUsesOfficialSnapshot(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	body := `{"version":"v1","ttlSeconds":60,"providers":[{"providerId":"minimax","config":{"model_order":["MiniMax-M3.1-Flash","MiniMax-M4","MiniMax-Hailuo-2.3"],"models":{` +
		`"MiniMax-M4":{"name":"M4","reasoning":true,"attachment":true,"modalities":{"input":["text","image","video"],"output":["text"]},"limit":{"context":1000000,"output":262144},"thinking":{"effortOptions":["default","low","high"]},"thinking_config":{"mode":"forced_on"}},` +
		`"MiniMax-M3.1-Flash":{"name":"M3.1-Flash","modalities":{"input":["text","image"],"output":["text"]},"limit":{"context":512000,"output":128000},"thinking_config":{"mode":"forced_on"}},` +
		`"MiniMax-Hailuo-2.3":{"name":"Hailuo","modalities":{"input":["text"],"output":["video"]}},` +
		`"MiniMax-M3":{"name":"M3","modalities":{"input":["text"],"output":["text"]},"limit":{"context":512000,"output":128000},"thinking_config":{"mode":"switchable"}}}}}]}`
	var target string
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		target = req.URL
		if req.Method != http.MethodGet || req.Headers.Get("Authorization") != "Bearer mmoat-test-access" {
			t.Fatalf("model request = %s %v", req.Method, req.Headers)
		}
		return jsonReply(200, body), nil
	}}
	resp, err := miniMaxCodeModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: miniMaxCodeTestCredential("cn")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if target != "https://agent.minimax.cn/mavis/api/v1/models?region=cn&buildEnv=prod" {
		t.Fatalf("model URL = %s", target)
	}
	if len(resp.Models) != 3 {
		t.Fatalf("models = %+v", resp.Models)
	}
	if resp.Models[0].ID != "minimax-code/minimax-m3.1-flash" || resp.Models[1].ID != "minimax-code/minimax-m4" || resp.Models[2].ID != "minimax-code/minimax-m3" {
		t.Fatalf("order = %+v", resp.Models)
	}
	if !strings.HasPrefix(resp.Models[0].DisplayName, "MiniMax Code · ") || resp.Models[1].ContextLength != 1_000_000 || resp.Models[1].Thinking == nil {
		t.Fatalf("metadata = %+v", resp.Models)
	}

	globalSender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		target = req.URL
		return jsonReply(500, `{}`), nil
	}}
	globalResp, err := miniMaxCodeModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: miniMaxCodeTestCredential("global")}, globalSender)
	if err != nil {
		t.Fatal(err)
	}
	if target != "https://agent.minimax.io/mavis/api/v1/models?region=en&buildEnv=prod" {
		t.Fatalf("global model URL = %s", target)
	}
	if len(globalResp.Models) != 4 || globalResp.Models[0].ID != "minimax-code/minimax-m4" {
		t.Fatalf("global fallback models = %+v", globalResp.Models)
	}
	fallbackIDs := make([]string, 0, len(globalResp.Models))
	for _, model := range globalResp.Models {
		fallbackIDs = append(fallbackIDs, model.ID)
	}
	wantFallbackIDs := []string{
		"minimax-code/minimax-m4",
		"minimax-code/minimax-m3.1-flash",
		"minimax-code/minimax-m3",
		"minimax-code/deepseek-flash",
	}
	for _, want := range wantFallbackIDs {
		if !slices.Contains(fallbackIDs, want) {
			t.Fatalf("fallback missing %s in %+v", want, fallbackIDs)
		}
	}
}

func TestMiniMaxCodeModelsDiscoveryKeepsServedModelsAndSkipsDisabled(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	// The snapshot's whitelist is not a model filter: MiniMax Code keeps every
	// model the service delivered and only skips the ones disabled for it.
	body := `{"version":"v1","ttlSeconds":60,"providers":[{"providerId":"minimax","config":{"model_order":["MiniMax-M4"],` +
		`"whitelist":["MiniMax-M4"],"models":{` +
		`"MiniMax-M4":{"name":"M4","modalities":{"input":["text"],"output":["text"]}},` +
		`"DeepSeek-Flash":{"name":"DeepSeek V4.1 Flash","modalities":{"input":["text","image"],"output":["text"]}},` +
		`"MiniMax-M3":{"name":"M3","enabled":false,"modalities":{"input":["text"],"output":["text"]}}}}}]}`
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonReply(200, body), nil
	}}
	resp, err := miniMaxCodeModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: miniMaxCodeTestCredential("cn")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(resp.Models))
	for _, model := range resp.Models {
		ids = append(ids, model.ID)
	}
	want := []string{"minimax-code/minimax-m4", "minimax-code/deepseek-flash"}
	if !slices.Equal(ids, want) {
		t.Fatalf("models = %+v, want %+v", ids, want)
	}
}

func TestMiniMaxCodeExecuteConvertsOpenAIRequestAndResponse(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	var captured pluginapi.HTTPRequest
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		captured = req
		return jsonReply(200, `{"id":"msg_1","type":"message","role":"assistant","model":"MiniMax-M3","content":[{"type":"thinking","thinking":"plan "},{"type":"text","text":"Hello"},{"type":"tool_use","id":"toolu_1","name":"lookup","input":{"q":"x"}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":4}}`), nil
	}}
	payload := mustJSON(t, map[string]any{
		"messages": []any{
			map[string]any{"role": "developer", "content": "Be brief."},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "Describe this"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
			}},
			map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{
				map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": `{"q":"a"}`}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "result"},
			map[string]any{"role": "user", "content": "Continue"},
		},
		"max_completion_tokens": 999,
		"temperature":           0.2,
		"top_p":                 0.9,
		"stop":                  []any{"END"},
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{
			"name": "lookup", "description": "find", "parameters": map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
		}}},
		"tool_choice":      map[string]any{"type": "function", "function": map[string]any{"name": "lookup"}},
		"reasoning_effort": "high",
	})
	resp, err := executeMiniMaxCode(pluginapi.ExecutorRequest{
		AuthID:       "minimax-code-one",
		AuthProvider: miniMaxCodeProvider,
		Model:        "minimax-code/MiniMax-M3",
		Payload:      payload,
		StorageJSON:  miniMaxCodeTestCredential("cn"),
		Headers:      http.Header{"X-Mavis-Session-Id": {"session-123"}},
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if captured.URL != "https://agent.minimax.cn/mavis/api/v1/llm/v1/messages" || captured.Headers.Get("Authorization") != "Bearer mmoat-test-access" || captured.Headers.Get("X-Api-Key") != "sk-xxx" || captured.Headers.Get("Anthropic-Version") != "2023-06-01" || captured.Headers.Get("X-Mavis-Agent-Id") != "main" || captured.Headers.Get("X-Mavis-Session-Id") != "session-123" || captured.Headers.Get("X-Mavis-Timezone-Offset") == "" {
		t.Fatalf("captured request = %s %v", captured.URL, captured.Headers)
	}
	var sent map[string]any
	if err := json.Unmarshal(captured.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["model"] != "MiniMax-M3" || sent["max_tokens"].(float64) != 999 || sent["system"] != "Be brief." || sent["stop_sequences"].([]any)[0] != "END" {
		t.Fatalf("sent body = %#v", sent)
	}
	if sent["thinking"].(map[string]any)["type"] != "adaptive" || sent["output_config"].(map[string]any)["effort"] != "high" {
		t.Fatalf("reasoning body = %#v", sent)
	}
	if sent["tool_choice"].(map[string]any)["type"] != "tool" || len(sent["tools"].([]any)) != 1 {
		t.Fatalf("tools body = %#v", sent)
	}
	messages := sent["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("messages = %#v", messages)
	}
	firstUser := messages[0].(map[string]any)["content"].([]any)
	if len(firstUser) != 2 || firstUser[1].(map[string]any)["source"].(map[string]any)["type"] != "base64" {
		t.Fatalf("first user = %#v", firstUser)
	}
	assistantBlocks := messages[1].(map[string]any)["content"].([]any)
	if len(assistantBlocks) != 1 || assistantBlocks[0].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("assistant = %#v", assistantBlocks)
	}
	lastUser := messages[2].(map[string]any)["content"].([]any)
	if len(lastUser) != 2 || lastUser[0].(map[string]any)["type"] != "tool_result" || lastUser[1].(map[string]any)["type"] != "text" {
		t.Fatalf("last user = %#v", lastUser)
	}

	var answer struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(resp.Payload, &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.Choices) != 1 || answer.Choices[0].Message.Content != "Hello" || answer.Choices[0].Message.ReasoningContent != "plan " || answer.Choices[0].FinishReason != "tool_calls" || len(answer.Choices[0].Message.ToolCalls) != 1 || answer.Choices[0].Message.ToolCalls[0].Function.Name != "lookup" || answer.Choices[0].Message.ToolCalls[0].Function.Arguments != `{"q":"x"}` {
		t.Fatalf("answer = %+v", answer)
	}
	if answer.Usage.PromptTokens != 10 || answer.Usage.CompletionTokens != 4 || answer.Usage.TotalTokens != 14 {
		t.Fatalf("usage = %+v", answer.Usage)
	}
}

func TestMiniMaxCodeStreamPumpConvertsAnthropicEvents(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	oldRead, oldEmit, oldClose, oldOpen, oldFinished, oldWindow := mmReadStreamChunk, mmEmitStreamFrame, mmCloseHostStreamWith, mmOpenHTTPStream, mmPumpFinished, mmFirstFrameWindow
	t.Cleanup(func() {
		mmReadStreamChunk, mmEmitStreamFrame, mmCloseHostStreamWith, mmOpenHTTPStream, mmPumpFinished, mmFirstFrameWindow = oldRead, oldEmit, oldClose, oldOpen, oldFinished, oldWindow
	})
	chunks := make(chan hostReadResponse, 12)
	events := []string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_s\",\"model\":\"MiniMax-M3\",\"usage\":{\"input_tokens\":7,\"output_tokens\":0}}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"plan \"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"lookup\",\"input\":{}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"q\\\":\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"x\\\"}\"}}\n\n",
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":5}}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}
	for i, event := range events {
		chunks <- hostReadResponse{Payload: []byte(event), Done: i == len(events)-1}
	}
	emitted := make(chan []byte, 32)
	finished := make(chan struct{}, 1)
	mmOpenHTTPStream = func(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
		return hostStreamResponse{StatusCode: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, StreamID: "src-stream"}, nil
	}
	mmReadStreamChunk = func(id string) (hostReadResponse, error) { return <-chunks, nil }
	mmEmitStreamFrame = func(id string, payload []byte, _ []usageMeasurement) error {
		emitted <- append([]byte(nil), payload...)
		return nil
	}
	mmCloseHostStreamWith = func(id, message string, err error) {}
	mmFirstFrameWindow = time.Second
	mmPumpFinished = func(source string) {
		close(emitted)
		finished <- struct{}{}
	}
	payload := mustJSON(t, map[string]any{"messages": []any{map[string]any{"role": "user", "content": "Hi"}}})
	if _, err := executeMiniMaxCodeStream(pluginapi.ExecutorRequest{
		AuthID:       "minimax-code-stream",
		AuthProvider: miniMaxCodeProvider,
		Model:        "minimax-code/MiniMax-M3",
		Payload:      payload,
		StorageJSON:  miniMaxCodeTestCredential("cn"),
	}, "cb", "dst", &fakeSender{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("stream pump did not finish")
	}
	var reasoning, content, arguments, finish string
	toolName := ""
	promptTokens, completionTokens := 0, 0
	frames := 0
	for frame := range emitted {
		frames++
		if !bytes.HasPrefix(frame, []byte("data: ")) {
			t.Fatalf("frame = %q", frame)
		}
		data := bytes.TrimSpace(bytes.TrimPrefix(frame, []byte("data: ")))
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(data, &chunk); err != nil {
			t.Fatalf("chunk = %q err=%v", data, err)
		}
		if len(chunk.Choices) > 0 {
			reasoning += chunk.Choices[0].Delta.ReasoningContent
			content += chunk.Choices[0].Delta.Content
			for _, call := range chunk.Choices[0].Delta.ToolCalls {
				if call.Function.Name != "" {
					toolName = call.Function.Name
				}
				arguments += call.Function.Arguments
			}
			if chunk.Choices[0].FinishReason != nil {
				finish = *chunk.Choices[0].FinishReason
			}
		}
		if chunk.Usage != nil {
			promptTokens = chunk.Usage.PromptTokens
			completionTokens = chunk.Usage.CompletionTokens
		}
	}
	if frames == 0 || reasoning != "plan " || content != "Hi" || toolName != "lookup" || arguments != `{"q":"x"}` || finish != "tool_calls" || promptTokens != 7 || completionTokens != 5 {
		t.Fatalf("frames=%d reasoning=%q content=%q tool=%q args=%q finish=%q usage=%d/%d", frames, reasoning, content, toolName, arguments, finish, promptTokens, completionTokens)
	}
}

func TestMiniMaxCodeStreamRefusalBeforeOpen(t *testing.T) {
	resetPluginState()
	oldRead, oldEmit, oldClose, oldOpen, oldFinished, oldWindow := mmReadStreamChunk, mmEmitStreamFrame, mmCloseHostStreamWith, mmOpenHTTPStream, mmPumpFinished, mmFirstFrameWindow
	t.Cleanup(func() {
		mmReadStreamChunk, mmEmitStreamFrame, mmCloseHostStreamWith, mmOpenHTTPStream, mmPumpFinished, mmFirstFrameWindow = oldRead, oldEmit, oldClose, oldOpen, oldFinished, oldWindow
	})
	chunks := make(chan hostReadResponse, 1)
	chunks <- hostReadResponse{Payload: []byte("data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"too busy\"}}\n\n"), Done: true}
	finished := make(chan struct{}, 1)
	emitted := 0
	mmOpenHTTPStream = func(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
		return hostStreamResponse{StatusCode: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, StreamID: "src-refusal"}, nil
	}
	mmReadStreamChunk = func(id string) (hostReadResponse, error) { return <-chunks, nil }
	mmEmitStreamFrame = func(id string, payload []byte, _ []usageMeasurement) error { emitted++; return nil }
	mmCloseHostStreamWith = func(id, message string, err error) {}
	mmFirstFrameWindow = time.Second
	mmPumpFinished = func(source string) { finished <- struct{}{} }
	payload := mustJSON(t, map[string]any{"messages": []any{map[string]any{"role": "user", "content": "Hi"}}})
	_, err := executeMiniMaxCodeStream(pluginapi.ExecutorRequest{
		AuthID:       "minimax-code-refusal",
		AuthProvider: miniMaxCodeProvider,
		Model:        "MiniMax-M3",
		Payload:      payload,
		StorageJSON:  miniMaxCodeTestCredential("cn"),
	}, "cb", "dst", &fakeSender{})
	detail := pluginError(t, err)
	if detail.Code != "upstream_error" || detail.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("detail = %+v", detail)
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("refused stream pump did not finish")
	}
	if emitted != 0 {
		t.Fatalf("refused stream emitted %d frames", emitted)
	}
}

func TestMiniMaxCodeQuotaNormalizationAndFetch(t *testing.T) {
	resetPluginState()
	now := time.Now()
	end := now.Add(4 * time.Hour).UnixMilli()
	weekEnd := now.Add(6 * 24 * time.Hour).UnixMilli()
	body := `{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","start_time":` + jsonInt(end-5*3600*1000) + `,"end_time":` + jsonInt(end) + `,"current_interval_status":0,"current_interval_total_count":150,"current_interval_usage_count":120,"current_interval_remaining_percent":80,"current_weekly_status":0,"current_weekly_total_count":100,"current_weekly_usage_count":70,"weekly_end_time":` + jsonInt(weekEnd) + `},{"model_name":"video","current_interval_status":3,"current_weekly_status":3,"current_interval_total_count":0,"current_weekly_total_count":0}]}`
	quota, hasWindows, err := normalizeMiniMaxCodeQuota([]byte(body), "cn", now)
	if err != nil || !hasWindows || len(quota.Groups) != 1 || len(quota.Groups[0].Buckets) != 2 {
		t.Fatalf("quota = %+v has=%v err=%v", quota, hasWindows, err)
	}
	rolling, weekly := quota.Groups[0].Buckets[0], quota.Groups[0].Buckets[1]
	if rolling.Window != "rolling" || rolling.RemainingFraction != 0.8 || !strings.Contains(rolling.Description, "5h") || rolling.ResetTime == "" {
		t.Fatalf("rolling = %+v", rolling)
	}
	if weekly.Window != "weekly" || weekly.RemainingFraction != 0.7 || !strings.Contains(weekly.Description, "7d") || weekly.ResetTime == "" {
		t.Fatalf("weekly = %+v", weekly)
	}

	var targets []string
	calls := 0
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		targets = append(targets, req.URL)
		if req.Headers.Get("Authorization") != "Bearer mmoat-test-access" {
			t.Fatalf("quota headers = %v", req.Headers)
		}
		calls++
		if calls == 1 {
			return jsonReply(500, `{}`), nil
		}
		return jsonReply(200, body), nil
	}}
	fetched, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{Provider: miniMaxCodeProvider, StorageJSON: miniMaxCodeTestCredential("cn")}, sender)
	if err != nil || len(fetched.Groups) != 1 {
		t.Fatalf("fetched = %+v err=%v", fetched, err)
	}
	userInfoTarget := strings.Split(targets[0], "?")[0]
	if len(targets) != 2 || userInfoTarget != "https://agent.minimax.cn/v1/api/user/info" || targets[1] != "https://www.minimaxi.com/v1/api/openplatform/coding_plan/remains?business=Agent&device_platform=desktop" {
		t.Fatalf("quota targets = %v", targets)
	}

	globalTarget := ""
	globalSender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		globalTarget = req.URL
		return jsonReply(200, body), nil
	}}
	if _, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: miniMaxCodeTestCredential("global")}, globalSender); err != nil {
		t.Fatal(err)
	}
	if globalTarget != "https://platform.minimax.io/v1/api/openplatform/coding_plan/remains?business=Agent&device_platform=desktop" {
		t.Fatalf("global quota target = %s", globalTarget)
	}
}

func TestMiniMaxCodeCredentialRegionAndGroupPreservation(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	cases := []struct {
		provider string
		region   string
	}{
		{provider: miniMaxCodeProvider, region: "cn"},
		{provider: miniMaxCodeGlobalEntry, region: "global"},
		{provider: "minimax-code-intl", region: "global"},
		{provider: "mcode", region: "cn"},
		{provider: "minimax", region: "cn"},
	}
	for _, tc := range cases {
		raw, _ := json.Marshal(map[string]any{
			"type":          tc.provider,
			"access_token":  "mmoat-import-access",
			"refresh_token": "mmort-import-refresh",
			"expires_at":    time.Now().Add(time.Hour).UnixMilli(),
			"group_id":      "mm-group",
			"note":          "operator note",
			"priority":      float64(7),
			"proxy_url":     "https://proxy.example.test",
		})
		parsed, err := parseMiniMaxCodeCredential(raw, "")
		if err != nil {
			t.Fatalf("%s: parse = %v", tc.provider, err)
		}
		if parsed.Region != tc.region || parsed.OAuthProvider != miniMaxCodeSiteForRegion(tc.region).Entry {
			t.Fatalf("%s: region=%q provider=%q raw=%s", tc.provider, parsed.Region, parsed.OAuthProvider, raw)
		}
		if parsed.GroupID != "mm-group" {
			t.Fatalf("%s: group ID = %q", tc.provider, parsed.GroupID)
		}
	}
}

func TestMiniMaxCodeQuotaResolvesPersonalWorkspaceMembership(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	usage := `{"model_remains":[{"model_name":"general","current_interval_status":2,"current_weekly_status":2,"current_interval_total_count":100,"current_weekly_total_count":100}]}`
	var (
		usageGroupID  string
		membershipIDs []string
	)
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/v1/api/user/info"):
			if req.Method != http.MethodGet || len(req.Headers["yy"]) == 0 || len(req.Headers["x-signature"]) == 0 {
				t.Fatalf("user request = %s %v", req.Method, req.Headers)
			}
			return jsonReply(200, `{"data":{"userInfo":{"realUserID":"user-42"}}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/matrix/api/v1/user/get_user_extra_info"):
			if req.Method != http.MethodPost || string(req.Body) != "{}" {
				t.Fatalf("extra request = %s %s", req.Method, req.Body)
			}
			return jsonReply(200, `{"data":{"workspaces":[{"workspace_type":0,"workspace_id":"workspace-7","op_group_id":"personal-group","has_token_plan":true}]}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/matrix/api/v1/commerce/get_membership_info"):
			var body struct {
				WorkspaceID any `json:"workspace_id"`
			}
			if err := json.Unmarshal(req.Body, &body); err != nil {
				t.Fatal(err)
			}
			membershipIDs = append(membershipIDs, body.WorkspaceID.(string))
			return jsonReply(200, `{"data":{"op_group_id":"membership-group"}}`), nil
		case strings.HasPrefix(req.URL, "https://www.minimaxi.com/v1/api/openplatform/coding_plan/remains"):
			usageGroupID = req.Headers.Get("X-Group-Id")
			return jsonReply(200, usage), nil
		default:
			t.Fatalf("unexpected quota request %s %s", req.Method, req.URL)
		}
		return pluginapi.HTTPResponse{}, nil
	}}
	quota, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: miniMaxCodeTestCredential("cn")}, sender)
	if err != nil || len(quota.Groups) != 1 {
		t.Fatalf("quota = %+v err=%v", quota, err)
	}
	if len(membershipIDs) != 1 || membershipIDs[0] != "workspace-7" || usageGroupID != "personal-group" {
		t.Fatalf("membership calls=%q usage group=%q", membershipIDs, usageGroupID)
	}
}

func TestMiniMaxCodeQuotaShortCircuitsWhenTokenPlanMissing(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasPrefix(req.URL, "https://agent.minimax.io/v1/api/user/info"):
			return jsonReply(200, `{"data":{"user_info":{"real_user_id":"user-99"}}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.io/matrix/api/v1/user/get_user_extra_info"):
			return jsonReply(200, `{"data":{"workspaces":[{"workspace_type":0,"workspace_id":"workspace-99","has_token_plan":false}]}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.io/matrix/api/v1/commerce/get_membership_info"):
			return jsonReply(200, `{}`), nil
		default:
			t.Fatalf("unexpected request after no token plan: %s %s", req.Method, req.URL)
		}
		return pluginapi.HTTPResponse{}, nil
	}}
	quota, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: miniMaxCodeTestCredential("global")}, sender)
	if err != nil || quota.Subscription == nil || len(quota.Groups) != 0 {
		t.Fatalf("quota = %+v err=%v", quota, err)
	}
	if sender.count() != 3 {
		t.Fatalf("request count = %d, want 3", sender.count())
	}
}

func TestMiniMaxCodeQuotaContinuesWhenMembershipDiscoveryFails(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	var sawGroupID bool
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasPrefix(req.URL, "https://www.minimaxi.com/v1/api/openplatform/coding_plan/remains") {
			sawGroupID = req.Headers.Get("X-Group-Id") != ""
			return jsonReply(200, `{"base_resp":{"status_code":0}}`), nil
		}
		return jsonReply(500, `{}`), nil
	}}
	quota, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: miniMaxCodeTestCredential("cn")}, sender)
	if err != nil || quota.Subscription == nil || len(quota.Groups) != 0 {
		t.Fatalf("quota = %+v err=%v", quota, err)
	}
	if sawGroupID || sender.count() != 3 {
		t.Fatalf("saw group=%v calls=%d", sawGroupID, sender.count())
	}
}

func TestMiniMaxCodeQuotaCandidatesPreferDocumentedPlatformHosts(t *testing.T) {
	cn, err := miniMaxCodeQuotaCandidates(miniMaxCodeSiteForRegion("cn"), "")
	if err != nil || len(cn) != 2 ||
		cn[0] != "https://www.minimaxi.com/v1/api/openplatform/coding_plan/remains?business=Agent&device_platform=desktop" ||
		cn[1] != "https://www.minimax.cn/backend/account/token_plan/remains_percent" {
		t.Fatalf("cn candidates = %v err=%v", cn, err)
	}
	global, err := miniMaxCodeQuotaCandidates(miniMaxCodeSiteForRegion("global"), "")
	if err != nil || len(global) != 1 ||
		global[0] != "https://platform.minimax.io/v1/api/openplatform/coding_plan/remains?business=Agent&device_platform=desktop" {
		t.Fatalf("global candidates = %v err=%v", global, err)
	}
	override, err := miniMaxCodeQuotaCandidates(miniMaxCodeSiteForRegion("cn"), "https://proxy.example.test/minimax")
	if err != nil || len(override) != 1 || override[0] != "https://proxy.example.test/minimax/v1/api/openplatform/coding_plan/remains?business=Agent&device_platform=desktop" {
		t.Fatalf("override candidates = %v err=%v", override, err)
	}
}

func TestMiniMaxCodeQuotaReportsTokenPlanSummaryAndExpiry(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	expiresAt := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli()
	usageGroupID := ""
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/v1/api/user/info"):
			return jsonReply(200, `{"data":{"userInfo":{"realUserID":"user-42"}}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/matrix/api/v1/user/get_user_extra_info"):
			return jsonReply(200, `{"data":{"workspaces":[{"workspace_type":0,"workspace_id":"workspace-42","op_group_id":"personal-group","has_token_plan":true}]}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/matrix/api/v1/commerce/get_membership_info"):
			return jsonReply(200, `{"data":{"has_token_plan":true,"token_plan_tier":"go","token_plan_expires_at":`+jsonInt(expiresAt)+`,"tp_remains":123456.5,"op_group_id":"membership-group","op_credit_summary":{"total_remaining_amount":25,"free_remaining_amount":10,"purchased_remaining_amount":15}}}`), nil
		case strings.HasPrefix(req.URL, "https://www.minimaxi.com/v1/api/openplatform/coding_plan/remains"):
			usageGroupID = req.Headers.Get("X-Group-Id")
			return jsonReply(200, `{"model_remains":[{"model_name":"general","current_interval_status":1,"current_interval_total_count":150,"current_interval_usage_count":120,"current_interval_remaining_percent":"80","current_weekly_status":1,"current_weekly_total_count":100,"current_weekly_usage_count":70,"current_weekly_remaining_percent":70}]}`), nil
		default:
			t.Fatalf("unexpected quota request: %s %s", req.Method, req.URL)
		}
		return pluginapi.HTTPResponse{}, nil
	}}

	quota, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: miniMaxCodeTestCredential("cn")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if quota.Subscription == nil || quota.Subscription.Plan != "MiniMax Token Plan Go" || quota.Subscription.TierID != "minimax-token-plan" || quota.Subscription.TierName != "China" {
		t.Fatalf("subscription = %+v", quota.Subscription)
	}
	metrics := make(map[string]float64, len(quota.Summary))
	for _, metric := range quota.Summary {
		metrics[metric.Key] = metric.Value
	}
	if len(quota.Summary) != 4 || metrics["remaining"] != 25 || metrics["free"] != 10 || metrics["purchased"] != 15 || metrics["token_remaining"] != 123456.5 {
		t.Fatalf("summary = %+v", quota.Summary)
	}
	if len(quota.Groups) != 2 || len(quota.Groups[0].Buckets) != 2 {
		t.Fatalf("groups = %+v", quota.Groups)
	}
	if quota.Groups[0].Buckets[0].RemainingFraction != 0.8 || quota.Groups[0].Buckets[1].RemainingFraction != 0.7 {
		t.Fatalf("buckets = %+v", quota.Groups[0].Buckets)
	}
	if quota.Groups[1].DisplayName != "Plan expiry" || len(quota.Groups[1].Buckets) != 1 || !strings.Contains(quota.Groups[1].Buckets[0].Description, "2030-01-02T03:04:05Z") {
		t.Fatalf("expiry group = %+v", quota.Groups[1])
	}
	if usageGroupID != "personal-group" {
		t.Fatalf("usage group ID = %q", usageGroupID)
	}
}

func TestMiniMaxCodeQuotaUsesOpCreditsWithoutTokenPlan(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasPrefix(req.URL, "https://agent.minimax.io/v1/api/user/info"):
			return jsonReply(200, `{"data":{"user_info":{"real_user_id":"user-99"}}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.io/matrix/api/v1/user/get_user_extra_info"):
			return jsonReply(200, `{"data":{"workspaces":[{"workspace_type":0,"workspace_id":"workspace-99","has_token_plan":false}]}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.io/matrix/api/v1/commerce/get_membership_info"):
			return jsonReply(200, `{"data":{"has_token_plan":false,"plan_name":"Basic","opcredit_balance":"500"}}`), nil
		default:
			t.Fatalf("unexpected request without token plan: %s %s", req.Method, req.URL)
		}
		return pluginapi.HTTPResponse{}, nil
	}}

	quota, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: miniMaxCodeTestCredential("global")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if quota.Subscription == nil || quota.Subscription.Plan != "Basic" || quota.Subscription.TierID != "minimax" {
		t.Fatalf("subscription = %+v", quota.Subscription)
	}
	if len(quota.Groups) != 0 || len(quota.Summary) != 1 || quota.Summary[0].Key != "remaining" || quota.Summary[0].Value != 500 {
		t.Fatalf("quota = %+v", quota)
	}
	if sender.count() != 3 {
		t.Fatalf("request count = %d, want 3", sender.count())
	}
}

func TestMiniMaxCodeQuotaKeepsTokenPlanSummaryWhenWindowsFail(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	expiresAt := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli()
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/v1/api/user/info"):
			return jsonReply(200, `{"data":{"userInfo":{"realUserID":"user-42"}}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/matrix/api/v1/user/get_user_extra_info"):
			return jsonReply(200, `{"data":{"workspaces":[{"workspace_type":0,"workspace_id":"workspace-42","has_token_plan":true}]}}`), nil
		case strings.HasPrefix(req.URL, "https://agent.minimax.cn/matrix/api/v1/commerce/get_membership_info"):
			return jsonReply(200, `{"data":{"has_token_plan":true,"token_plan_tier":"Pro","token_plan_expires_at":`+jsonInt(expiresAt)+`,"tp_remains":1000}}`), nil
		default:
			return jsonReply(500, `{}`), nil
		}
	}}

	quota, err := miniMaxCodeQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: miniMaxCodeTestCredential("cn")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if quota.Subscription == nil || quota.Subscription.Plan != "MiniMax Token Plan Pro" || quota.Subscription.TierID != "minimax-token-plan" {
		t.Fatalf("subscription = %+v", quota.Subscription)
	}
	if len(quota.Summary) != 1 || quota.Summary[0].Key != "token_remaining" || quota.Summary[0].Value != 1000 {
		t.Fatalf("summary = %+v", quota.Summary)
	}
	if len(quota.Groups) != 1 || quota.Groups[0].DisplayName != "Plan expiry" {
		t.Fatalf("groups = %+v", quota.Groups)
	}
	if sender.count() != 5 {
		t.Fatalf("request count = %d, want 5", sender.count())
	}
}

func TestMiniMaxCodeQuotaWindowStatusAndCountFallbacks(t *testing.T) {
	body := `{"model_remains":[` +
		`{"model_name":"general","current_interval_status":1,"current_interval_total_count":100,"current_interval_usage_count":30,"current_weekly_status":1,"current_weekly_total_count":100,"current_weekly_usage_count":"40"},` +
		`{"model_name":"dropped","current_interval_status":3,"current_weekly_status":3,"current_interval_total_count":100,"current_weekly_total_count":100,"current_interval_remaining_percent":50},` +
		`{"model_name":"bad-percent","current_interval_status":1,"current_interval_remaining_percent":"-inf"}]}`
	quota, hasWindows, err := normalizeMiniMaxCodeQuota([]byte(body), "cn", time.Now())
	if err != nil || !hasWindows || len(quota.Groups) != 1 || len(quota.Groups[0].Buckets) != 2 {
		t.Fatalf("quota = %+v has=%v err=%v", quota, hasWindows, err)
	}
	rolling, weekly := quota.Groups[0].Buckets[0], quota.Groups[0].Buckets[1]
	if rolling.RemainingFraction != 0.3 || !strings.Contains(rolling.Description, "30 of 100 requests remaining") {
		t.Fatalf("rolling = %+v", rolling)
	}
	if weekly.RemainingFraction != 0.4 || !strings.Contains(weekly.Description, "40 of 100 requests remaining") {
		t.Fatalf("weekly = %+v", weekly)
	}
}

func TestMiniMaxCodeStreamInitialToolInputIsEmitted(t *testing.T) {
	resetPluginState()
	converter := newMiniMaxCodeStreamConverter("MiniMax-M4", miniMaxCodeCredential{})
	chunks, err := converter.processBlock(0, map[string]any{
		"type":  "tool_use",
		"id":    "tool-1",
		"name":  "lookup",
		"input": map[string]any{"query": "hello"},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	var arguments strings.Builder
	for _, raw := range chunks {
		var decoded struct {
			Choices []struct {
				Delta struct {
					ToolCalls []struct {
						Function struct {
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		for _, choice := range decoded.Choices {
			for _, call := range choice.Delta.ToolCalls {
				arguments.WriteString(call.Function.Arguments)
			}
		}
	}
	if arguments.String() != `{"query":"hello"}` {
		t.Fatalf("streamed tool arguments = %q", arguments.String())
	}
}

func TestMiniMaxCodeModelSnapshotTTLIsClamped(t *testing.T) {
	body := `{"ttlSeconds":` + jsonInt(36000) + `,"models":{"MiniMax-M4":{"name":"M4"}}}`
	_, ttl, err := parseMiniMaxCodeModelsSnapshot([]byte(body))
	if err != nil || ttl != miniMaxCodeModelsMaxTTL {
		t.Fatalf("maximum ttl=%v err=%v", ttl, err)
	}
	_, ttl, err = parseMiniMaxCodeModelsSnapshot([]byte(`{"ttlSeconds":0.2,"models":{"MiniMax-M4":{"name":"M4"}}}`))
	if err != nil || ttl != miniMaxCodeModelsMinTTL {
		t.Fatalf("minimum ttl=%v err=%v", ttl, err)
	}
}

func TestMiniMaxCodeErrorClassificationAndRedaction(t *testing.T) {
	credential := miniMaxCodeCredential{Access: "mmoat-secret", Refresh: "mmort-secret", Region: "cn"}
	cases := []struct {
		name       string
		status     int
		body       string
		code       string
		httpStatus int
		retryAfter int
		scoped     bool
	}{
		{name: "unauthorized code", status: 200, body: `{"base_resp":{"status_code":1004,"status_msg":"invalid access token mmoat-secret"}}`, code: "reauth_required", httpStatus: 401},
		{name: "balance exhausted", status: 200, body: `{"base_resp":{"status_code":1008,"status_msg":"insufficient balance"}}`, code: "payment_required", httpStatus: 402, retryAfter: 60, scoped: true},
		{name: "plan exhausted", status: 200, body: `{"base_resp":{"status_code":2053,"status_msg":"plan usage exceeded"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 60, scoped: true},
		{name: "rate limited", status: 429, body: `{"error":{"type":"rate_limit_error","message":"too many requests"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 30, scoped: true},
		{name: "overloaded", status: 529, body: `{"error":{"type":"overloaded_error","message":"overloaded"}}`, code: "upstream_error", httpStatus: 503, retryAfter: 15},
		{name: "invalid parameter", status: 400, body: `{"error":{"type":"invalid_request_error","message":"bad parameter for mmoat-secret"}}`, code: pluginabi.ErrorCodeRequestScoped, httpStatus: 400},
		{name: "unknown model", status: 200, body: `{"base_resp":{"status_code":2022,"status_msg":"unknown model"}}`, code: "unknown_model", httpStatus: 400},
		{name: "plan model denial", status: 403, body: `{"error":{"type":"permission_error","message":"model is not available in token plan"}}`, code: "unknown_model", httpStatus: 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := miniMaxCodeHTTPFailure(credential, tc.status, nil, []byte(tc.body))
			detail := pluginError(t, err)
			if detail.Code != tc.code || detail.HTTPStatus != tc.httpStatus || detail.RetryAfterSeconds != tc.retryAfter || detail.CredentialScoped != tc.scoped {
				t.Fatalf("detail = %+v", detail)
			}
			if strings.Contains(detail.Message, "mmoat-secret") || strings.Contains(detail.Message, "mmort-secret") {
				t.Fatalf("secret leaked: %q", detail.Message)
			}
		})
	}
	if miniMaxCodeFailurePresent(parseMiniMaxCodeFailure([]byte(`{"type":"message","content":[]}`))) {
		t.Fatal("normal message response treated as an error")
	}
}

func TestMiniMaxCodeDispatchAndDisabledProvider(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	for _, provider := range []string{miniMaxCodeProvider, miniMaxCodeGlobalEntry, "minimax", "mcode"} {
		if got := dispatchProviderKind(provider, nil); got != miniMaxCodeProvider {
			t.Fatalf("dispatchProviderKind(%q) = %q", provider, got)
		}
	}
	if got := dispatchProviderKind("", miniMaxCodeTestCredential("cn")); got != miniMaxCodeProvider {
		t.Fatalf("storage dispatch = %q", got)
	}
	raw := miniMaxCodeTestCredential("cn")
	out, err := handleMethod("auth.parse", mustJSON(t, pluginapi.AuthParseRequest{Provider: miniMaxCodeProvider, FileName: "minimax-code-cn.json", RawJSON: raw}))
	if err != nil {
		t.Fatal(err)
	}
	if !out.(pluginapi.AuthParseResponse).Handled || out.(pluginapi.AuthParseResponse).Auth.Provider != miniMaxCodeProvider {
		t.Fatalf("auth.parse = %+v", out)
	}
	_, err = handleMethod("executor.count_tokens", mustJSON(t, map[string]any{"AuthProvider": miniMaxCodeProvider, "StorageJSON": raw}))
	if err == nil {
		t.Fatal("count_tokens unexpectedly succeeded")
	}
	if detail := pluginError(t, err); detail.Code != "not_supported" || detail.HTTPStatus != http.StatusNotImplemented {
		t.Fatalf("count_tokens = %+v", detail)
	}
	_, err = handleMethod("quota.reset", mustJSON(t, map[string]any{"Provider": miniMaxCodeProvider, "StorageJSON": raw}))
	if err == nil {
		t.Fatal("quota.reset unexpectedly succeeded")
	}
	poll, err := handleMethod("auth.login.poll", mustJSON(t, map[string]any{"Provider": miniMaxCodeProvider, "State": "minimax-code.unknown"}))
	if err != nil {
		t.Fatal(err)
	}
	if poll.(pluginapi.AuthLoginPollResponse).Status != pluginapi.AuthLoginStatusError {
		t.Fatalf("unknown poll = %+v", poll)
	}

	if err := configure([]byte("disabled_providers: [minimax-code]\n")); err != nil {
		t.Fatal(err)
	}
	if static := miniMaxCodeStaticModels(); len(static.Models) != 0 {
		t.Fatalf("disabled static models = %+v", static.Models)
	}
	sender := &fakeSender{}
	if models, err := miniMaxCodeModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: raw}, sender); err != nil || len(models.Models) != 0 || sender.count() != 0 {
		t.Fatalf("disabled models = %+v err=%v calls=%d", models.Models, err, sender.count())
	}
	if _, err := executeMiniMaxCode(pluginapi.ExecutorRequest{Model: "MiniMax-M3", Payload: []byte(`{"messages":[{"role":"user","content":"hi"}]}`), StorageJSON: raw}, sender); err == nil || pluginError(t, err).Code != "unknown_model" {
		t.Fatalf("disabled execution err = %v", err)
	}
}

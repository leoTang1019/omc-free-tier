package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// selfTestSeams swaps the credential and executor seams for the duration of one
// test and restores them on cleanup.
func selfTestSeams(t *testing.T, creds []automation.Credential, load func(automation.Credential) (automation.Credential, error), run func(pluginapi.ExecutorRequest, string) (pluginapi.ExecutorResponse, error)) {
	t.Helper()
	oldCreds, oldLoad, oldRun := selfTestCredentials, selfTestLoadCredential, selfTestRun
	t.Cleanup(func() {
		selfTestCredentials, selfTestLoadCredential, selfTestRun = oldCreds, oldLoad, oldRun
	})
	selfTestCredentials = func() ([]automation.Credential, error) { return creds, nil }
	if load != nil {
		selfTestLoadCredential = load
	}
	if run != nil {
		selfTestRun = run
	}
}

func selfTestBody(t *testing.T, resp pluginapi.ManagementResponse) selfTestResult {
	t.Helper()
	var result selfTestResult
	if err := json.Unmarshal(resp.Body, &result); err != nil {
		t.Fatalf("self test body = %s (%v)", resp.Body, err)
	}
	return result
}

func selfTestChatReply(content string) pluginapi.ExecutorResponse {
	payload, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}},
		"usage":   map[string]int{"prompt_tokens": 9, "completion_tokens": 3, "total_tokens": 12},
	})
	return pluginapi.ExecutorResponse{Headers: http.Header{"Content-Type": {"application/json"}}, Payload: payload}
}

func TestSelfTestRouteRegistered(t *testing.T) {
	registered, err := handleMethod("management.register", nil)
	if err != nil {
		t.Fatal(err)
	}
	routes := registered.(map[string]any)["routes"].([]map[string]any)
	for _, route := range routes {
		if route["path"] == "/plugins/omc-free-tier/models/test" {
			if route["method"] != http.MethodPost {
				t.Fatalf("models/test route = %+v", route)
			}
			return
		}
	}
	t.Fatalf("models/test route missing from %d routes", len(routes))
}

func TestSelfTestRequiresPostAndExactPath(t *testing.T) {
	resp, _ := handleConsoleSelfTest(pluginapi.ManagementRequest{Method: http.MethodGet, Path: selfTestModelsPath, Body: []byte("{}")}, "cb")
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Headers.Get("Allow") != http.MethodPost {
		t.Fatalf("GET = %+v", resp)
	}
	resp, _ = handleConsoleSelfTest(pluginapi.ManagementRequest{Method: http.MethodPost, Path: resourcePrefix + "/models", Body: []byte("{}")}, "cb")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("models path = %+v", resp)
	}
	resp, _ = handleConsoleSelfTest(pluginapi.ManagementRequest{Method: http.MethodPost, Path: selfTestModelsPath + "/extra", Body: []byte("{}")}, "cb")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("extra path = %+v", resp)
	}
}

func TestSelfTestRejectsUnknownProviderAndMissingModel(t *testing.T) {
	resp, _ := selfTestCall(t, `{"provider":"nope","model":"glm-4.7"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown provider = %+v", resp)
	}
	resp, _ = selfTestCall(t, `{"provider":"sensenova","model":""}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing model = %+v", resp)
	}
}

func selfTestCall(t *testing.T, body string) (pluginapi.ManagementResponse, error) {
	t.Helper()
	return handleConsoleSelfTest(pluginapi.ManagementRequest{Method: http.MethodPost, Path: selfTestModelsPath, Body: []byte(body)}, "cb")
}

func TestSelfTestDispatchesExecutorWithCredential(t *testing.T) {
	resetPluginState()
	storage := testCredential(siteWorkBuddyAI)
	var seen pluginapi.ExecutorRequest
	var seenCallback string
	selfTestSeams(t,
		[]automation.Credential{{AuthIndex: "wb-1", Label: "wb main", Provider: "workbuddy"}},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = storage
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, callbackID string) (pluginapi.ExecutorResponse, error) {
			seen = req
			seenCallback = callbackID
			return selfTestChatReply("OK"), nil
		})
	resp, err := selfTestCall(t, `{"provider":"workbuddy-ai","model":"glm-4.7"}`)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %+v", resp)
	}
	if seenCallback != "cb" {
		t.Fatalf("callback id = %q", seenCallback)
	}
	if seen.AuthProvider != credentialProvider || seen.Model != "glm-4.7" || seen.Stream {
		t.Fatalf("executor request = %+v", seen)
	}
	var payload struct {
		Messages  []map[string]string `json:"messages"`
		MaxTokens int                 `json:"max_tokens"`
		Stream    bool                `json:"stream"`
	}
	if err := json.Unmarshal(seen.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Messages) != 1 || payload.Messages[0]["role"] != "user" || payload.Messages[0]["content"] == "" {
		t.Fatalf("payload messages = %+v", payload.Messages)
	}
	if payload.MaxTokens != 16 || payload.Stream {
		t.Fatalf("payload caps = %+v", payload)
	}
	result := selfTestBody(t, resp)
	if !result.OK || result.Reply != "OK" || result.LatencyMS < 0 {
		t.Fatalf("result = %+v", result)
	}
	if result.AuthIndex != "wb-1" || result.AuthLabel != "wb main" {
		t.Fatalf("credential echo = %+v", result)
	}
	if result.Usage == nil || result.Usage.TotalTokens != 12 {
		t.Fatalf("usage = %+v", result.Usage)
	}
	// The raw storage JSON holds an access token; it must never surface.
	if strings.Contains(string(resp.Body), "at-test-token") {
		t.Fatalf("token leaked: %s", resp.Body)
	}
}

func TestSelfTestSelectsFirstUsableCredential(t *testing.T) {
	resetPluginState()
	storage := testCredential(siteWorkBuddyAI)
	selfTestSeams(t,
		[]automation.Credential{
			{AuthIndex: "dead", Provider: "workbuddy", Disabled: true},
			{AuthIndex: "cn", Provider: "workbuddy"},
			{AuthIndex: "intl", Provider: "workbuddy"},
		},
		func(cred automation.Credential) (automation.Credential, error) {
			if cred.AuthIndex == "cn" {
				cred.Raw = testCredential(siteWorkBuddy)
			} else {
				cred.Raw = storage
			}
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			return selfTestChatReply("OK"), nil
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy-ai","model":"glm-4.7"}`)
	result := selfTestBody(t, resp)
	if !result.OK || result.AuthIndex != "intl" {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestAuthIndexOverridesSelection(t *testing.T) {
	resetPluginState()
	storage := testCredential(siteWorkBuddy)
	selfTestSeams(t,
		[]automation.Credential{{AuthIndex: "other", Provider: "workbuddy"}},
		func(cred automation.Credential) (automation.Credential, error) {
			if cred.AuthIndex != "chosen" {
				return automation.Credential{}, nil
			}
			cred.Raw = storage
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			return selfTestChatReply("OK"), nil
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6","auth_index":"chosen"}`)
	result := selfTestBody(t, resp)
	if !result.OK || result.AuthIndex != "chosen" {
		t.Fatalf("result = %+v", result)
	}
	resp, _ = selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6","auth_index":"ghost"}`)
	result = selfTestBody(t, resp)
	if result.OK || !strings.Contains(result.Error, "ghost") {
		t.Fatalf("missing credential result = %+v", result)
	}
}

func TestSelfTestReportsExecutorFailure(t *testing.T) {
	resetPluginState()
	storage := testCredential(siteWorkBuddy)
	selfTestSeams(t,
		[]automation.Credential{{AuthIndex: "wb-1", Provider: "workbuddy"}},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = storage
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("auth_expired", "refresh failed", 401)
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if result.OK || result.Error != "refresh failed" || result.Status != http.StatusUnauthorized || result.FailureKind != selfTestFailureAuth {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestSurfacesEmptyAnswer(t *testing.T) {
	resetPluginState()
	storage := testCredential(siteWorkBuddy)
	selfTestSeams(t,
		[]automation.Credential{{AuthIndex: "wb-1", Provider: "workbuddy"}},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = storage
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			payload, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": "  "}}}})
			return pluginapi.ExecutorResponse{Payload: payload}, nil
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if result.OK || result.Error != "model returned an empty answer" || result.FailureKind != selfTestFailureInvalidResponse {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestTimesOut(t *testing.T) {
	resetPluginState()
	storage := testCredential(siteWorkBuddy)
	selfTestSeams(t,
		[]automation.Credential{{AuthIndex: "wb-1", Provider: "workbuddy"}},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = storage
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			time.Sleep(300 * time.Millisecond)
			return selfTestChatReply("late"), nil
		})
	old := selfTestTimeout
	selfTestTimeout = 30 * time.Millisecond
	t.Cleanup(func() { selfTestTimeout = old })
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if result.OK || !strings.Contains(result.Error, "timed out") || result.Status != http.StatusGatewayTimeout || result.FailureKind != selfTestFailureTimeout {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestReportsNoCredential(t *testing.T) {
	resetPluginState()
	selfTestSeams(t, []automation.Credential{}, nil, nil)
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if result.OK || !strings.Contains(result.Error, "no available credential") || result.FailureKind != selfTestFailureNoCredential {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestReportsDisabledProviderAndModel(t *testing.T) {
	resetPluginState()
	cfg := "disabled_providers: [opencode-zen-free]\ndisabled_models: [sensenova:glm-5.3]\n"
	if err := configure([]byte(cfg)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = configure(nil) })
	selfTestSeams(t, []automation.Credential{}, nil, nil)
	resp, _ := selfTestCall(t, `{"provider":"opencode-zen-free","model":"glm-4.7"}`)
	result := selfTestBody(t, resp)
	if result.OK || !strings.Contains(result.Error, "provider is disabled") || result.FailureKind != selfTestFailureConfig {
		t.Fatalf("result = %+v", result)
	}
	resp, _ = selfTestCall(t, `{"provider":"sensenova","model":"glm-5.3"}`)
	result = selfTestBody(t, resp)
	if result.OK || !strings.Contains(result.Error, "model is disabled") || result.FailureKind != selfTestFailureConfig {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestFailureForError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "unknown model", err: pluginabi.NewError("unknown_model", "missing", http.StatusBadRequest), want: selfTestFailureModelUnavailable},
		{name: "model not found", err: pluginabi.NewError(pluginabi.ErrorCodeModelNotFound, "missing", http.StatusBadRequest), want: selfTestFailureModelUnavailable},
		{name: "rate limited", err: pluginabi.NewError("rate_limited", "slow down", http.StatusTooManyRequests), want: selfTestFailureRateLimited},
		{name: "auth", err: pluginabi.NewError("invalid_auth", "sign in", http.StatusUnauthorized), want: selfTestFailureAuth},
		{name: "timeout", err: pluginabi.NewError("upstream_timeout", "late", http.StatusGatewayTimeout), want: selfTestFailureTimeout},
		{name: "network", err: pluginabi.NewError("transport_error", "dial", http.StatusServiceUnavailable), want: selfTestFailureNetwork},
		{name: "server", err: pluginabi.NewError("upstream_error", "bad gateway", http.StatusBadGateway), want: selfTestFailureServer},
		{name: "invalid response", err: pluginabi.NewError("invalid_response", "bad body", http.StatusBadRequest), want: selfTestFailureInvalidResponse},
		{name: "ambiguous not found", err: pluginabi.NewError("not_found", "route missing", http.StatusNotFound), want: selfTestFailureUnknown},
		{name: "plain error", err: errors.New("plain"), want: selfTestFailureUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := selfTestFailureForError(tc.err); got != tc.want {
				t.Fatalf("failure kind = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSelfTestReportsModelUnavailable(t *testing.T) {
	resetPluginState()
	storage := testCredential(siteWorkBuddy)
	selfTestSeams(t,
		[]automation.Credential{{AuthIndex: "wb-1", Provider: "workbuddy"}},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = storage
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("unknown_model", "model is unavailable", http.StatusBadRequest)
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"retired-model"}`)
	result := selfTestBody(t, resp)
	if result.OK || result.FailureKind != selfTestFailureModelUnavailable {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestFallsBackWhenFirstCredentialIsPlanLimited(t *testing.T) {
	resetPluginState()
	var calls []string
	selfTestSeams(t,
		[]automation.Credential{
			{AuthIndex: "plan-limited", AuthID: "plan-limited", Provider: "workbuddy"},
			{AuthIndex: "healthy", AuthID: "healthy", Provider: "workbuddy"},
		},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = testCredential(siteWorkBuddy)
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			calls = append(calls, req.AuthID)
			if req.AuthID == "plan-limited" {
				return pluginapi.ExecutorResponse{}, pluginabi.NewError("unknown_model", "model is not available for your plan", http.StatusBadRequest)
			}
			return selfTestChatReply("OK"), nil
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if !result.OK || result.AuthIndex != "healthy" || result.AuthLabel != "" || result.Tried != 2 || len(calls) != 2 {
		t.Fatalf("result = %+v calls = %v", result, calls)
	}
}

func TestSelfTestFallsBackWhenFirstCredentialIsRateLimited(t *testing.T) {
	resetPluginState()
	var calls []string
	selfTestSeams(t,
		[]automation.Credential{
			{AuthIndex: "limited", AuthID: "limited", Provider: "workbuddy"},
			{AuthIndex: "healthy", AuthID: "healthy", Provider: "workbuddy"},
		},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = testCredential(siteWorkBuddy)
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			calls = append(calls, req.AuthID)
			if req.AuthID == "limited" {
				return pluginapi.ExecutorResponse{}, pluginabi.NewError("rate_limited", "too many requests", http.StatusTooManyRequests)
			}
			return selfTestChatReply("OK"), nil
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if !result.OK || result.AuthIndex != "healthy" || result.Tried != 2 || len(calls) != 2 {
		t.Fatalf("result = %+v calls = %v", result, calls)
	}
}

func TestSelfTestMixedFailuresNeverReportModelUnavailable(t *testing.T) {
	resetPluginState()
	selfTestSeams(t,
		[]automation.Credential{
			{AuthIndex: "plan-limited", AuthID: "plan-limited", Provider: "workbuddy"},
			{AuthIndex: "limited", AuthID: "limited", Provider: "workbuddy"},
		},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = testCredential(siteWorkBuddy)
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			if req.AuthID == "plan-limited" {
				return pluginapi.ExecutorResponse{}, pluginabi.NewError("unknown_model", "model is unavailable", http.StatusBadRequest)
			}
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("rate_limited", "too many requests", http.StatusTooManyRequests)
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if result.OK || result.FailureKind != selfTestFailureRateLimited || result.Tried != 2 || result.AuthIndex != "limited" {
		t.Fatalf("result = %+v", result)
	}
}

func TestSelfTestReportsModelUnavailableOnlyWhenAllCredentialsSaySo(t *testing.T) {
	resetPluginState()
	calls := 0
	selfTestSeams(t,
		[]automation.Credential{
			{AuthIndex: "first", AuthID: "first", Provider: "workbuddy"},
			{AuthIndex: "second", AuthID: "second", Provider: "workbuddy"},
		},
		func(cred automation.Credential) (automation.Credential, error) {
			cred.Raw = testCredential(siteWorkBuddy)
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			calls++
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("unknown_model", "model is unavailable", http.StatusBadRequest)
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"retired-model"}`)
	result := selfTestBody(t, resp)
	if result.OK || result.FailureKind != selfTestFailureModelUnavailable || result.Tried != 2 || calls != 2 || result.AuthIndex != "first" {
		t.Fatalf("result = %+v calls = %d", result, calls)
	}
}

func TestSelfTestExplicitAuthIndexDoesNotFallBack(t *testing.T) {
	resetPluginState()
	calls := 0
	selfTestSeams(t,
		[]automation.Credential{
			{AuthIndex: "pinned", AuthID: "pinned", Provider: "workbuddy"},
			{AuthIndex: "healthy", AuthID: "healthy", Provider: "workbuddy"},
		},
		func(cred automation.Credential) (automation.Credential, error) {
			if cred.AuthIndex != "pinned" {
				return automation.Credential{}, nil
			}
			cred.Raw = testCredential(siteWorkBuddy)
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			calls++
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("rate_limited", "too many requests", http.StatusTooManyRequests)
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6","auth_index":"pinned"}`)
	result := selfTestBody(t, resp)
	if result.OK || result.FailureKind != selfTestFailureRateLimited || result.Tried != 1 || calls != 1 || result.AuthIndex != "pinned" {
		t.Fatalf("result = %+v calls = %d", result, calls)
	}
}

func TestSelfTestCandidatesKeepWorkBuddySitesApart(t *testing.T) {
	resetPluginState()
	storageCN := testCredential(siteWorkBuddy)
	storageAI := testCredential(siteWorkBuddyAI)
	selfTestSeams(t,
		[]automation.Credential{
			{AuthIndex: "intl", Provider: "workbuddy"},
			{AuthIndex: "cn", Provider: "workbuddy"},
		},
		func(cred automation.Credential) (automation.Credential, error) {
			if cred.AuthIndex == "cn" {
				cred.Raw = storageCN
			} else {
				cred.Raw = storageAI
			}
			return cred, nil
		},
		func(req pluginapi.ExecutorRequest, _ string) (pluginapi.ExecutorResponse, error) {
			return selfTestChatReply("OK"), nil
		})
	resp, _ := selfTestCall(t, `{"provider":"workbuddy","model":"claude-opus-4-6"}`)
	result := selfTestBody(t, resp)
	if !result.OK || result.AuthIndex != "cn" || result.Tried != 1 {
		t.Fatalf("China result = %+v", result)
	}
	resp, _ = selfTestCall(t, `{"provider":"workbuddy-ai","model":"glm-4.7"}`)
	result = selfTestBody(t, resp)
	if !result.OK || result.AuthIndex != "intl" || result.Tried != 1 {
		t.Fatalf("AI result = %+v", result)
	}
}

func TestSelfTestProviderAliases(t *testing.T) {
	if got := normalizeSelfTestProvider("MiniMax-Code-Global"); got != miniMaxCodeProvider {
		t.Fatalf("alias = %q", got)
	}
	if got := normalizeSelfTestProvider(" nope "); got != "" {
		t.Fatalf("unknown = %q", got)
	}
	if got := normalizeSelfTestProvider("opencode-go-oauth"); got != "opencode-go" {
		t.Fatalf("OpenCode Go alias = %q", got)
	}
	if !selfTestProviderMatches("opencode-go", automation.Credential{Type: "opencode-go-oauth"}) {
		t.Fatal("OpenCode Go OAuth alias should match opencode-go family")
	}
	if !selfTestProviderMatches(miniMaxCodeProvider, automation.Credential{Provider: "minimax-code-global"}) {
		t.Fatal("global alias should match minimax family")
	}
	if !selfTestProviderMatches(aiStudioProvider, automation.Credential{Type: "aistudio2api"}) {
		t.Fatal("aistudio2api should match aistudio family")
	}
	if selfTestProviderMatches(senseNovaProvider, automation.Credential{Provider: "workbuddy"}) {
		t.Fatal("cross-family match must fail")
	}
}

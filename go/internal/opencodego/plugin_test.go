package opencodego

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type fakeSender struct {
	mu    sync.Mutex
	calls []pluginapi.HTTPRequest
	reply func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
}

func (f *fakeSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()
	return f.reply(req)
}

func (f *fakeSender) requests() []pluginapi.HTTPRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]pluginapi.HTTPRequest(nil), f.calls...)
}

func jsonReply(status int, body string) pluginapi.HTTPResponse {
	return pluginapi.HTTPResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": {"application/json"}},
		Body:       []byte(body),
	}
}

func resetPluginState() {
	configMu.Lock()
	currentConfig = defaults()
	configMu.Unlock()
	loginMu.Lock()
	loginSessions = map[string]*loginSession{}
	loginMu.Unlock()
	gateMu.Lock()
	gates = map[string]*credentialGate{}
	gateMu.Unlock()
	resetTestPlanCache()
}

func configure(raw []byte) error {
	next, err := parseConfig(raw)
	if err != nil {
		return err
	}
	applyConfig(next)
	return nil
}

func testCredential(token string) []byte {
	raw, _ := json.Marshal(credential{
		Type:        credentialProvider,
		AccessToken: token,
		OrgID:       "org_test",
		OrgName:     "Personal",
		Email:       "user@example.com",
	})
	return raw
}

const listingFixture = `{"object":"list","data":[
  {"id":"glm-5.3","name":"GLM-5.3","type":"chat","modalities":{"input":["text","image/png"],"output":["text"]},"capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"effort":["low","high","max"]}},"limit":{"context":1000000,"output":131072},"api":{"chat-completions":{}}},
  {"id":"gpt-6-luna","name":"GPT-6 Luna","type":"chat","modalities":{"input":["text","application/pdf"],"output":["text"]},"capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"effort":["none","high"]}},"limit":{"context":1050000,"input":922000,"output":128000},"api":{"responses":{}}},
  {"id":"qwen3.8-max","name":"Qwen3.8 Max","type":"chat","modalities":{"input":["text","image/jpeg"],"output":["text"]},"capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"toggle":true,"effort":["low","medium","xhigh"]}},"limit":{"context":1000000,"output":131072},"api":{"messages":{}}},
  {"id":"gemini-4-argon","name":"Gemini 4 Argon","type":"chat","modalities":{"input":["text","video/mp4"],"output":["text"]},"capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"effort":["low","medium","high"]}},"limit":{"context":1048576,"output":65536},"api":{"generate-content":{},"interactions":{}}},
  {"id":"gpt-6-luna-decision","name":"Decision","type":"decision","limit":{"context":1050000,"output":128000},"api":{"systemone":{}}},
  {"id":"gemini-embedding-2","name":"Embedding","type":"embedding","limit":{"context":8192,"output":3072},"api":{"embeddings":{}}}
]}`

func discoverySender(extra func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)) *fakeSender {
	return &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, "/v1/models") {
			return jsonReply(http.StatusOK, listingFixture), nil
		}
		if extra != nil {
			return extra(req)
		}
		return jsonReply(http.StatusNotFound, `{"error":{"message":"unexpected"}}`), nil
	}}
}

func TestDeviceLoginRefreshAndCredentialParse(t *testing.T) {
	resetPluginState()
	refreshCalls := 0
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasSuffix(req.URL, "/auth/device/code"):
			return jsonReply(http.StatusOK, `{"device_code":"dev-123","user_code":"ABCD-EFGH","verification_uri":"/console/device","verification_uri_complete":"/console/device?user_code=ABCD-EFGH&client_id=opencode-cli","expires_in":600,"interval":5}`), nil
		case strings.HasSuffix(req.URL, "/auth/device/token"):
			var body map[string]any
			_ = json.Unmarshal(req.Body, &body)
			if body["grant_type"] == "refresh_token" {
				refreshCalls++
				return jsonReply(http.StatusOK, `{"access_token":"st_new","refresh_token":"rt_new","expires_in":3600,"org_id":"org_123"}`), nil
			}
			return jsonReply(http.StatusOK, `{"access_token":"st_test","refresh_token":"rt_test","expires_in":3600,"org_id":"org_123"}`), nil
		case strings.HasSuffix(req.URL, "/api/user"):
			return jsonReply(http.StatusOK, `{"id":"user_123","email":"user@example.com"}`), nil
		case strings.HasSuffix(req.URL, "/api/orgs"):
			return jsonReply(http.StatusOK, `[{"id":"org_123","name":"Personal"}]`), nil
		default:
			t.Fatalf("unexpected login URL: %s", req.URL)
			return pluginapi.HTTPResponse{}, nil
		}
	}}

	started, err := startLogin(pluginapi.AuthLoginStartRequest{Provider: credentialProvider}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if started.Provider != credentialProvider || !strings.Contains(started.URL, "user_code=ABCD-EFGH") || !strings.HasPrefix(started.State, statePrefix) {
		t.Fatalf("start = %+v", started)
	}
	if _, leaked := started.Metadata["device_code"]; leaked {
		t.Fatal("device_code leaked into login metadata")
	}
	polled, err := pollLogin(pluginapi.AuthLoginPollRequest{Provider: credentialProvider, State: started.State}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if polled.Status != pluginapi.AuthLoginStatusSuccess || polled.Auth.Provider != credentialProvider {
		t.Fatalf("poll = %+v", polled)
	}
	if polled.Auth.Metadata["email"] != "user@example.com" || polled.Auth.Attributes["org_id"] != "org_123" {
		t.Fatalf("auth metadata/attributes = %#v / %#v", polled.Auth.Metadata, polled.Auth.Attributes)
	}
	for key := range polled.Auth.Metadata {
		switch key {
		case "access_token", "refresh_token", "api_key":
			t.Fatalf("credential leaked into metadata: %s", key)
		}
	}

	raw := []byte(`{"type":"opencode-go","access_token":"st_old","refresh_token":"rt_old","org_id":"org_123","note":"work account","priority":7,"proxy_url":"http://proxy.test:8080","headers":{"X-Test":"1"}}`)
	parsed := parseAuth(pluginapi.AuthParseRequest{
		Provider: credentialProvider,
		FileName: "opencode-go-work.json",
		RawJSON:  raw,
	})
	if !parsed.Handled || parsed.Auth.Metadata["note"] != "work account" || parsed.Auth.Metadata["priority"] != float64(7) {
		t.Fatalf("parsed = %+v", parsed)
	}
	refreshed, err := refreshCredential(pluginapi.AuthRefreshRequest{
		AuthID:      "opencode-go-work.json",
		StorageJSON: raw,
		Metadata: map[string]any{
			"note":      "work account",
			"priority":  float64(7),
			"proxy_url": "http://proxy.test:8080",
		},
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if refreshCalls != 1 || refreshed.Auth.Metadata["note"] != "work account" || refreshed.Auth.Metadata["type"] != credentialProvider {
		t.Fatalf("refresh = %+v calls=%d", refreshed, refreshCalls)
	}
	var stored credential
	if json.Unmarshal(refreshed.Auth.StorageJSON, &stored) != nil || stored.AccessToken != "st_new" || stored.RefreshToken != "rt_new" {
		t.Fatalf("stored = %+v raw=%s", stored, refreshed.Auth.StorageJSON)
	}
	if refreshed.Auth.NextRefreshAfter.IsZero() {
		t.Fatal("refresh did not schedule the next refresh")
	}
}

func TestLoginPendingAndExpiredState(t *testing.T) {
	resetPluginState()
	attempt := 0
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, "/auth/device/code") {
			return jsonReply(http.StatusOK, `{"device_code":"dev-1","user_code":"CODE","verification_uri":"https://opencode.ai/console/device","expires_in":600}`), nil
		}
		attempt++
		if attempt == 1 {
			return jsonReply(http.StatusBadRequest, `{"error":"authorization_pending"}`), nil
		}
		return jsonReply(http.StatusBadRequest, `{"error":"access_denied"}`), nil
	}}
	started, err := startLogin(pluginapi.AuthLoginStartRequest{Provider: credentialProvider}, sender)
	if err != nil {
		t.Fatal(err)
	}
	pending, _ := pollLogin(pluginapi.AuthLoginPollRequest{Provider: credentialProvider, State: started.State}, sender)
	if pending.Status != pluginapi.AuthLoginStatusPending || !strings.Contains(pending.Message, "CODE") {
		t.Fatalf("pending = %+v", pending)
	}
	denied, _ := pollLogin(pluginapi.AuthLoginPollRequest{Provider: credentialProvider, State: started.State}, sender)
	if denied.Status != pluginapi.AuthLoginStatusError {
		t.Fatalf("denied = %+v", denied)
	}
	expired, _ := pollLogin(pluginapi.AuthLoginPollRequest{Provider: credentialProvider, State: started.State}, sender)
	if expired.Status != pluginapi.AuthLoginStatusError || !strings.Contains(expired.Message, "expired") {
		t.Fatalf("expired = %+v", expired)
	}
}

func TestModelsDiscoveryProtocolsAndExclusions(t *testing.T) {
	resetPluginState()
	sender := discoverySender(nil)
	response, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: testCredential("st_test")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]pluginapi.ModelInfo{}
	for _, model := range response.Models {
		got[model.ID] = model
	}
	if len(got) != 4 {
		t.Fatalf("models = %+v", response.Models)
	}
	for _, id := range []string{"glm-5.3", "gpt-6-luna", "qwen3.8-max", "gemini-4-argon"} {
		if _, ok := got[id]; !ok {
			t.Fatalf("missing %s in %+v", id, got)
		}
	}
	if got["gpt-6-luna"].InputTokenLimit != 922000 || got["gpt-6-luna"].OutputTokenLimit != 128000 {
		t.Fatalf("gpt limits = %+v", got["gpt-6-luna"])
	}
	if got["qwen3.8-max"].Thinking == nil || len(got["qwen3.8-max"].Thinking.Levels) != 3 || !got["qwen3.8-max"].Thinking.ZeroAllowed {
		t.Fatalf("qwen thinking = %+v", got["qwen3.8-max"].Thinking)
	}
	if err := configure([]byte("exclude_models: [glm-5.3]\n")); err != nil {
		t.Fatal(err)
	}
	filtered, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: testCredential("st_test")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range filtered.Models {
		if model.ID == "glm-5.3" {
			t.Fatal("configured exclusion was still offered")
		}
	}
	if len(catalogModels()) != 4 || !ModelExcluded("glm-5.3") {
		t.Fatalf("catalog/excluded = %+v", catalogModels())
	}
}

func TestExecuteRoutesAllProtocolsAndTranslatesResponses(t *testing.T) {
	resetPluginState()
	sender := discoverySender(func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.HasSuffix(req.URL, "/openai/v1/chat/completions"):
			return jsonReply(http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","model":"glm-5.3","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"opencode":{"billing_source":"go-plus"}}}`), nil
		case strings.HasSuffix(req.URL, "/openai/v1/responses"):
			return jsonReply(http.StatusOK, `{"id":"resp_1","object":"response","status":"completed","model":"gpt-6-luna","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15,"opencode":{"billing_source":"go-plus"}}}`), nil
		case strings.HasSuffix(req.URL, "/anthropic/v1/messages"):
			return jsonReply(http.StatusOK, `{"id":"msg_1","type":"message","role":"assistant","model":"qwen3.8-max","stop_reason":"end_turn","content":[{"type":"text","text":"hello"}],"usage":{"input_tokens":10,"output_tokens":5,"opencode":{"billing_source":"go-plus"}}}`), nil
		case strings.Contains(req.URL, "/google/v1beta/models/gemini-4-argon:generateContent"):
			return jsonReply(http.StatusOK, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15,"opencode":{"billing_source":"go-plus"}}}`), nil
		case strings.HasSuffix(req.URL, "/v1/usage"):
			return jsonReply(http.StatusOK, `{"usage":{"rolling":{"status":"ok","percent":30,"resetsAt":"2026-12-25T15:00:00Z"},"weekly":{"status":"rate-limited","percent":100,"resetsAt":"2026-12-28T00:00:00Z"},"monthly":{"status":"ok","percent":55,"resetsAt":"2027-01-01T00:00:00Z"}}}`), nil
		default:
			t.Fatalf("unexpected upstream URL: %s", req.URL)
			return pluginapi.HTTPResponse{}, nil
		}
	})
	cases := []struct {
		model    string
		wantPath string
	}{
		{"glm-5.3", "/openai/v1/chat/completions"},
		{"gpt-6-luna", "/openai/v1/responses"},
		{"qwen3.8-max", "/anthropic/v1/messages"},
		{"gemini-4-argon", "/google/v1beta/models/gemini-4-argon:generateContent"},
	}
	seenBodies := map[string]string{}
	for _, tc := range cases {
		resp, err := execute(pluginapi.ExecutorRequest{
			AuthID:         "opencode-go-test.json",
			AuthProvider:   credentialProvider,
			Model:          tc.model,
			Format:         "openai",
			Payload:        []byte(`{"model":"old","messages":[{"role":"user","content":"hi"}],"max_tokens":64}`),
			StorageJSON:    testCredential("st_test"),
			Headers:        http.Header{"X-Session-Id": {"session-test"}},
			AuthAttributes: map[string]string{"org_id": "org_test"},
		}, sender)
		if err != nil {
			t.Fatalf("%s: %v", tc.model, err)
		}
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal(resp.Payload, &out) != nil || len(out.Choices) == 0 || out.Choices[0].Message.Content != "hello" {
			t.Fatalf("%s output = %s", tc.model, resp.Payload)
		}
	}
	for _, req := range sender.requests() {
		if strings.HasSuffix(req.URL, "/v1/models") || strings.Contains(req.URL, "/v1/usage") {
			continue
		}
		if req.Method != http.MethodPost || req.Headers.Get("Authorization") != "Bearer st_test" || req.Headers.Get("User-Agent") != defaultUserAgent {
			t.Fatalf("execution headers = %#v", req.Headers)
		}
		if req.Headers.Get("x-opencode-session") != "session-test" || req.Headers.Get("x-opencode-org-id") != "org_test" {
			t.Fatalf("session/org headers = %#v", req.Headers)
		}
		for _, tc := range cases {
			if strings.HasSuffix(req.URL, tc.wantPath) {
				seenBodies[tc.wantPath] = string(req.Body)
			}
		}
	}
	if !strings.Contains(seenBodies["/openai/v1/chat/completions"], `"messages"`) || !strings.Contains(seenBodies["/openai/v1/chat/completions"], `"stream":false`) {
		t.Fatalf("chat request body = %s", seenBodies["/openai/v1/chat/completions"])
	}
	if !strings.Contains(seenBodies["/openai/v1/responses"], `"input"`) || !strings.Contains(seenBodies["/openai/v1/responses"], `"gpt-6-luna"`) {
		t.Fatalf("responses request body = %s", seenBodies["/openai/v1/responses"])
	}
	if !strings.Contains(seenBodies["/anthropic/v1/messages"], `"messages"`) || !strings.Contains(seenBodies["/anthropic/v1/messages"], `"max_tokens"`) {
		t.Fatalf("anthropic request body = %s", seenBodies["/anthropic/v1/messages"])
	}
	if !strings.Contains(seenBodies["/google/v1beta/models/gemini-4-argon:generateContent"], `"contents"`) {
		t.Fatalf("gemini request body = %s", seenBodies["/google/v1beta/models/gemini-4-argon:generateContent"])
	}
	quota, err := quotaFetch(pluginapi.QuotaFetchRequest{AuthID: "opencode-go-test.json", StorageJSON: testCredential("st_test")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if quota.Subscription == nil || quota.Subscription.TierID != "go-plus" {
		t.Fatalf("subscription = %+v", quota.Subscription)
	}
}

func TestQuotaFetchAndErrors(t *testing.T) {
	resetPluginState()
	var last pluginapi.HTTPRequest
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		last = req
		switch {
		case strings.HasSuffix(req.URL, "/v1/usage") && strings.Contains(string(req.Headers.Get("Authorization")), "st_bad"):
			return jsonReply(http.StatusForbidden, `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}`), nil
		case strings.HasSuffix(req.URL, "/v1/usage"):
			return jsonReply(http.StatusOK, `{"usage":{"rolling":{"status":"ok","percent":30,"resetsAt":"2026-12-25T15:00:00.000Z"},"weekly":{"status":"rate-limited","percent":100,"resetsAt":"2026-12-28T00:00:00.000Z"},"monthly":{"status":"ok","percent":55,"resetsAt":"2027-01-01T00:00:00.000Z"}}}`), nil
		default:
			return jsonReply(http.StatusNotFound, `{}`), nil
		}
	}}
	req := pluginapi.QuotaFetchRequest{AuthID: "quota-test", StorageJSON: testCredential("st_test")}
	got, err := quotaFetch(req, sender)
	if err != nil {
		t.Fatal(err)
	}
	if last.Method != http.MethodGet || !strings.HasSuffix(last.URL, "/v1/usage") || last.Headers.Get("x-opencode-org-id") != "org_test" || last.Headers.Get("User-Agent") != defaultUserAgent {
		t.Fatalf("usage request = %+v", last)
	}
	if got.Subscription != nil {
		t.Fatalf("unknown plan should omit subscription: %+v", got.Subscription)
	}
	if len(got.Groups) != 1 || len(got.Groups[0].Buckets) != 3 {
		t.Fatalf("quota = %+v", got)
	}
	buckets := got.Groups[0].Buckets
	if buckets[0].RemainingFraction != 0.7 || buckets[0].ResetTime != "2026-12-25T15:00:00.000Z" {
		t.Fatalf("rolling = %+v", buckets[0])
	}
	if buckets[1].RemainingFraction != 0 {
		t.Fatalf("weekly = %+v", buckets[1])
	}
	if buckets[2].RemainingFraction != 0.45 {
		t.Fatalf("monthly = %+v", buckets[2])
	}
	req.Attributes = map[string]string{"plan": "go-teams"}
	got, err = quotaFetch(req, sender)
	if err != nil || got.Subscription == nil || got.Subscription.TierID != "go-teams" {
		t.Fatalf("plan override = %+v err=%v", got.Subscription, err)
	}
	_, err = quotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: testCredential("st_bad")}, sender)
	var detail *pluginabi.Error
	if !errorsAs(err, &detail) || detail.Code != "subscription_required" || detail.HTTPStatus != http.StatusForbidden {
		t.Fatalf("entitlement error = %#v", err)
	}
}

func errorsAs(err error, target **pluginabi.Error) bool {
	if err == nil {
		return false
	}
	detail, ok := err.(*pluginabi.Error)
	if ok {
		*target = detail
	}
	return ok
}

func TestStreamingClaudeTranslation(t *testing.T) {
	resetPluginState()
	sender := discoverySender(nil)
	oldOpen, oldRead, oldEmit, oldClose, oldCloseHTTP, oldFinished := openHTTPStream, readStreamChunk, emitStreamFrame, closeHostStreamWith, closeHTTPStream, pumpFinished
	defer func() {
		openHTTPStream, readStreamChunk, emitStreamFrame, closeHostStreamWith, closeHTTPStream, pumpFinished = oldOpen, oldRead, oldEmit, oldClose, oldCloseHTTP, oldFinished
	}()
	var mu sync.Mutex
	var emitted [][]byte
	var closeErr error
	done := make(chan struct{}, 1)
	openHTTPStream = func(string, pluginapi.HTTPRequest) (hostStreamResponse, error) {
		return hostStreamResponse{StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": {"text/event-stream"}}, StreamID: "upstream-1"}, nil
	}
	closeHTTPStream = func(string) {}
	chunks := []hostReadResponse{
		{Payload: []byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"qwen3.8-max\",\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n")},
		{Payload: []byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\n\n")},
		{Payload: []byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n"), Done: true},
	}
	index := 0
	readStreamChunk = func(string) (hostReadResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		if index >= len(chunks) {
			return hostReadResponse{Done: true}, nil
		}
		chunk := chunks[index]
		index++
		return chunk, nil
	}
	emitStreamFrame = func(_ string, payload []byte) error {
		mu.Lock()
		emitted = append(emitted, append([]byte(nil), payload...))
		mu.Unlock()
		return nil
	}
	closeHostStreamWith = func(_ string, message string, err error) {
		mu.Lock()
		closeErr = err
		mu.Unlock()
	}
	pumpFinished = func(string) { done <- struct{}{} }
	_, err := executeStream(pluginapi.ExecutorRequest{
		AuthID:       "stream-test",
		AuthProvider: credentialProvider,
		Model:        "qwen3.8-max",
		Format:       "openai",
		Payload:      []byte(`{"model":"qwen3.8-max","messages":[{"role":"user","content":"hi"}]}`),
		StorageJSON:  testCredential("st_test"),
	}, "cb-1", "client-stream", sender)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	mu.Lock()
	defer mu.Unlock()
	if closeErr != nil {
		t.Fatalf("stream close error = %v", closeErr)
	}
	if len(emitted) == 0 {
		t.Fatal("no OpenAI frames were emitted")
	}
	var sawContent bool
	for _, frame := range emitted {
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(frame, []byte("data: "))), &chunk) == nil {
			for _, choice := range chunk.Choices {
				if choice.Delta.Content == "hello" {
					sawContent = true
				}
			}
		}
	}
	if !sawContent {
		t.Fatalf("translated frames = %s", bytesJoinForTest(emitted))
	}
}

func bytesJoinForTest(values [][]byte) string {
	var b strings.Builder
	for _, value := range values {
		b.Write(value)
		b.WriteByte('\n')
	}
	return b.String()
}

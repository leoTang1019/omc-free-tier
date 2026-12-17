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

func resetSenseNovaTestState(t *testing.T) {
	t.Helper()
	_ = configure(nil)
	senseNovaModelsMu.Lock()
	senseNovaModelsCache = map[string]senseNovaModelCacheEntry{}
	senseNovaModelsMu.Unlock()
	senseNovaGateMu.Lock()
	senseNovaGates = map[string]*senseNovaGate{}
	senseNovaGateMu.Unlock()
}

func senseNovaTestCredential(t *testing.T, label string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"type":    senseNovaProvider,
		"api_key": "sk-test-1234",
		"label":   label,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func pluginError(t *testing.T, err error) *pluginabi.Error {
	t.Helper()
	var detail *pluginabi.Error
	if !errors.As(err, &detail) {
		t.Fatalf("error = %T %v, want *pluginabi.Error", err, err)
	}
	return detail
}

func TestSenseNovaParseAuthPreservesManagementFields(t *testing.T) {
	resetSenseNovaTestState(t)
	raw := []byte(`{"type":"sensenova","api_key":"sk-test-1234","label":"Nova Lab","note":"primary key","priority":4}`)
	req := mustJSON(t, pluginapi.AuthParseRequest{
		Provider: senseNovaProvider,
		FileName: "sensenova-lab.json",
		RawJSON:  raw,
	})
	out, err := handleMethod("auth.parse", req)
	if err != nil {
		t.Fatal(err)
	}
	resp := out.(pluginapi.AuthParseResponse)
	if !resp.Handled || resp.Auth.Provider != senseNovaProvider {
		t.Fatalf("parse = %+v", resp)
	}
	if resp.Auth.Label != "Nova Lab" || resp.Auth.ID != "sensenova-lab.json" {
		t.Fatalf("auth identity = %+v", resp.Auth)
	}
	if resp.Auth.Metadata["note"] != "primary key" || resp.Auth.Metadata["priority"] != float64(4) {
		t.Fatalf("metadata = %#v", resp.Auth.Metadata)
	}
	if resp.Auth.Metadata["type"] != senseNovaProvider || resp.Auth.Metadata["oauth_provider"] != senseNovaProvider {
		t.Fatalf("provider metadata = %#v", resp.Auth.Metadata)
	}
	if _, leaked := resp.Auth.Metadata["api_key"]; leaked {
		t.Fatalf("credential key leaked into metadata: %#v", resp.Auth.Metadata)
	}
	if !bytes.Equal(resp.Auth.StorageJSON, raw) {
		t.Fatal("SenseNova auth storage did not round-trip")
	}

	for _, bad := range []string{
		`{"type":"sensenova","api_key":"plain-key"}`,
		`{"type":"sensenova","api_key":"sk-test-1234","base_url":"ftp://bad"}`,
		`{"type":"opencode-zen-free","access":"public"}`,
		`{"type":"qoder","api_key":"sk-test-1234"}`,
	} {
		if parseSenseNovaAuth(pluginapi.AuthParseRequest{RawJSON: []byte(bad)}).Handled {
			t.Fatalf("%s was accepted by the SenseNova parser", bad)
		}
	}
}

func TestSenseNovaModelsFilterAndNormalize(t *testing.T) {
	resetSenseNovaTestState(t)
	cred := senseNovaTestCredential(t, "Nova Lab")
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if req.Method != http.MethodGet || !strings.HasSuffix(req.URL, "/models") {
			t.Fatalf("request = %s %s", req.Method, req.URL)
		}
		if req.Headers.Get("Authorization") != "Bearer sk-test-1234" {
			t.Fatalf("authorization = %q", req.Headers.Get("Authorization"))
		}
		return jsonReply(200, `{"data":[
			{"id":"sensenova-u1.6-lite","context_length":131072,"max_output_length":65536,"input_modalities":["text"],"output_modalities":["image"]},
			{"id":"deepseek-v4.1-flash","context_length":1048576,"max_output_length":393216,"input_modalities":["text"],"output_modalities":["text"]},
			{"id":"sensenova-6.9-flash","created":1700,"context_length":1048576,"max_output_length":393216,"input_modalities":["text","image"],"output_modalities":["text"]},
			{"id":"deepseek-flash","created":1701,"context_length":1000000,"max_output_length":131072,"input_modalities":["text","image"],"output_modalities":["text"]}
		]}`), nil
	}}
	resp, err := senseNovaModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: cred}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Provider != senseNovaProvider || len(resp.Models) != 2 {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Models[0].ID != "sensenova/deepseek-flash" || resp.Models[1].ID != "sensenova/sensenova-6.9-flash" {
		t.Fatalf("model order = %+v", resp.Models)
	}
	if resp.Models[0].DisplayName != "SenseNova · DeepSeek V4.1 Flash" || resp.Models[1].DisplayName != "SenseNova 6.9 Flash" {
		t.Fatalf("display names = %q, %q", resp.Models[0].DisplayName, resp.Models[1].DisplayName)
	}
	flash := resp.Models[1]
	if flash.ContextLength != 1_048_576 || flash.MaxCompletionTokens != 393_216 {
		t.Fatalf("limits = %+v", flash)
	}
	if len(flash.SupportedInputModalities) != 2 || flash.SupportedInputModalities[1] != "image" {
		t.Fatalf("modalities = %+v", flash.SupportedInputModalities)
	}
	if flash.Thinking == nil || len(flash.Thinking.Levels) != 4 || !flash.Thinking.ZeroAllowed {
		t.Fatalf("thinking = %+v", flash.Thinking)
	}
}

func TestSenseNovaExecuteAggregatesStreamAndNormalizesRequest(t *testing.T) {
	resetSenseNovaTestState(t)
	cred := senseNovaTestCredential(t, "Nova Lab")
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case req.Method == http.MethodGet && strings.HasSuffix(req.URL, "/models"):
			return jsonReply(200, `{"data":[{"id":"sensenova-6.9-flash","context_length":1048576,"max_output_length":393216,"input_modalities":["text","image"],"output_modalities":["text"]}]}`), nil
		case req.Method == http.MethodPost && strings.HasSuffix(req.URL, "/chat/completions"):
			if req.Headers.Get("Authorization") != "Bearer sk-test-1234" {
				t.Fatalf("authorization = %q", req.Headers.Get("Authorization"))
			}
			var sent map[string]any
			if err := json.Unmarshal(req.Body, &sent); err != nil {
				t.Fatal(err)
			}
			if sent["model"] != "sensenova-6.9-flash" || sent["stream"] != true || sent["max_tokens"] != float64(99) {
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
				`data: {"id":"c1","model":"sensenova-6.9-flash","created":1700,"choices":[{"index":0,"delta":{"role":"assistant","reasoning":"think "}}]}`,
				``,
				`data: {"id":"c1","model":"sensenova-6.9-flash","created":1700,"choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
				``,
				`data: {"id":"c1","model":"sensenova-6.9-flash","created":1700,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":5,"total_tokens":9}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")
			return pluginapi.HTTPResponse{StatusCode: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: []byte(body)}, nil
		default:
			t.Fatalf("unexpected request = %s %s", req.Method, req.URL)
			return pluginapi.HTTPResponse{}, nil
		}
	}}
	payload := []byte(`{"model":"sensenova/sensenova-6.9-flash","messages":[{"role":"developer","content":"Be brief."},{"role":"user","content":"Hi"}],"max_completion_tokens":99}`)
	resp, err := executeSenseNova(pluginapi.ExecutorRequest{
		AuthID:       "nova-1",
		AuthProvider: senseNovaProvider,
		Model:        "sensenova/sensenova-6.9-flash",
		Payload:      payload,
		StorageJSON:  cred,
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				Reasoning string `json:"reasoning"`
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
	if len(answer.Choices) != 1 || answer.Choices[0].Message.Content != "Hello" || answer.Choices[0].Message.Reasoning != "think " || answer.Choices[0].FinishReason != "stop" {
		t.Fatalf("answer = %+v", answer)
	}
	if answer.Usage.TotalTokens != 9 {
		t.Fatalf("usage = %+v", answer.Usage)
	}
	if resp.Metadata["upstream_model"] != "sensenova-6.9-flash" || resp.Metadata["upstream_host"] != senseNovaProvider {
		t.Fatalf("metadata = %#v", resp.Metadata)
	}
}

func TestSenseNovaErrorClassificationAndRetryHints(t *testing.T) {
	cred := senseNovaCredential{APIKey: "sk-secret-1234"}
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
		{name: "unauthorized", status: 401, body: `{"error":{"type":"authentication_error","code":"401","message":"bad key sk-secret-1234"}}`, code: "reauth_required", httpStatus: 401},
		{name: "quota rate code 8", status: 429, body: `{"error":{"type":"quota_exceeded_error","code":"8","message":"rpm exhausted"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 15, scoped: true},
		{name: "tpm code", status: 429, body: `{"error":{"type":"quota_exceeded_error","code":429001,"message":"inference tpm exhausted"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 5, scoped: true},
		{name: "retry after capped", status: 429, headers: http.Header{"Retry-After": {"999"}}, body: `{"error":{"type":"quota_exceeded_error","code":"8","message":"rpm exhausted"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 300, scoped: true},
		{name: "model plan refusal", status: 403, body: `{"error":{"type":"permission_denied_error","code":"7","message":"model is not available in the current token plan"}}`, code: "unknown_model", httpStatus: 400},
		{name: "model not found", status: 404, body: `{"error":{"type":"not_found_error","code":"404","message":"model not found"}}`, code: "unknown_model", httpStatus: 400},
		{name: "invalid request", status: 400, body: `{"error":{"type":"invalid_request_error","code":"3","message":"bad temperature for sk-secret-1234"}}`, code: pluginabi.ErrorCodeRequestScoped, httpStatus: 400},
		{name: "terminal throttle", status: 424, body: `{"error":{"type":"rate_limit_error","code":"bili_throttle_terminal","message":"upstream rate-limited"}}`, code: "rate_limited", httpStatus: 429, retryAfter: 30, scoped: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := senseNovaHTTPFailure(cred, tc.status, tc.headers, []byte(tc.body))
			detail := pluginError(t, err)
			if detail.Code != tc.code || detail.HTTPStatus != tc.httpStatus || detail.RetryAfterSeconds != tc.retryAfter || detail.CredentialScoped != tc.scoped {
				t.Fatalf("detail = %+v", detail)
			}
			if strings.Contains(detail.Message, "sk-secret-1234") {
				t.Fatalf("message leaked API key: %q", detail.Message)
			}
		})
	}
}

func TestSenseNovaStreamPumpDeliversFramedEvents(t *testing.T) {
	resetSenseNovaTestState(t)
	cred := senseNovaTestCredential(t, "Nova Lab")
	oldOpen, oldRead, oldEmit, oldClose, oldFinished := snOpenHTTPStream, snReadStreamChunk, snEmitStreamFrame, snCloseHostStreamWith, snPumpFinished
	t.Cleanup(func() {
		snOpenHTTPStream, snReadStreamChunk, snEmitStreamFrame, snCloseHostStreamWith, snPumpFinished = oldOpen, oldRead, oldEmit, oldClose, oldFinished
	})
	chunks := make(chan hostReadResponse, 2)
	chunks <- hostReadResponse{Payload: []byte("data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"}}]}\n\n")}
	chunks <- hostReadResponse{Payload: []byte("data: [DONE]\n\n"), Done: true}
	emitted := make(chan []byte, 4)
	finished := make(chan struct{}, 1)
	snOpenHTTPStream = func(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
		return hostStreamResponse{StatusCode: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, StreamID: "src"}, nil
	}
	snReadStreamChunk = func(id string) (hostReadResponse, error) {
		return <-chunks, nil
	}
	snEmitStreamFrame = func(id string, payload []byte, _ []usageMeasurement) error {
		emitted <- append([]byte(nil), payload...)
		return nil
	}
	snCloseHostStreamWith = func(id, message string, err error) {
		t.Errorf("stream closed with error: %v", err)
	}
	snPumpFinished = func(source string) { finished <- struct{}{} }
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, "/models") {
			return jsonReply(200, `{"data":[{"id":"sensenova-6.9-flash","context_length":1048576,"max_output_length":393216,"input_modalities":["text"],"output_modalities":["text"]}]}`), nil
		}
		t.Fatalf("unexpected request %s %s", req.Method, req.URL)
		return pluginapi.HTTPResponse{}, nil
	}}
	payload := []byte(`{"model":"sensenova-6.9-flash","messages":[{"role":"user","content":"Hi"}]}`)
	res, err := executeSenseNovaStream(pluginapi.ExecutorRequest{
		AuthID:       "nova-stream",
		AuthProvider: senseNovaProvider,
		Model:        "sensenova-6.9-flash",
		Payload:      payload,
		StorageJSON:  cred,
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

func TestSenseNovaStreamRejectsARefusalBeforeOpeningClientStream(t *testing.T) {
	resetSenseNovaTestState(t)
	cred := senseNovaTestCredential(t, "Nova Lab")
	oldOpen, oldRead, oldEmit, oldClose, oldFinished := snOpenHTTPStream, snReadStreamChunk, snEmitStreamFrame, snCloseHostStreamWith, snPumpFinished
	t.Cleanup(func() {
		snOpenHTTPStream, snReadStreamChunk, snEmitStreamFrame, snCloseHostStreamWith, snPumpFinished = oldOpen, oldRead, oldEmit, oldClose, oldFinished
	})
	chunks := make(chan hostReadResponse, 1)
	chunks <- hostReadResponse{Payload: []byte("data: {\"error\":{\"type\":\"quota_exceeded_error\",\"code\":\"8\",\"message\":\"rpm exhausted\"}}\n\n"), Done: true}
	finished := make(chan struct{}, 1)
	snOpenHTTPStream = func(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
		return hostStreamResponse{StatusCode: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, StreamID: "src"}, nil
	}
	snReadStreamChunk = func(id string) (hostReadResponse, error) { return <-chunks, nil }
	snEmitStreamFrame = func(id string, payload []byte, _ []usageMeasurement) error {
		t.Fatal("refused stream emitted a frame")
		return nil
	}
	snCloseHostStreamWith = func(id, message string, err error) {}
	snPumpFinished = func(source string) { finished <- struct{}{} }
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, "/models") {
			return jsonReply(200, `{"data":[{"id":"sensenova-6.9-flash","context_length":1048576,"max_output_length":393216,"input_modalities":["text"],"output_modalities":["text"]}]}`), nil
		}
		return pluginapi.HTTPResponse{}, nil
	}}
	payload := []byte(`{"model":"sensenova-6.9-flash","messages":[{"role":"user","content":"Hi"}]}`)
	_, err := executeSenseNovaStream(pluginapi.ExecutorRequest{
		AuthID:       "nova-refusal",
		AuthProvider: senseNovaProvider,
		Model:        "sensenova-6.9-flash",
		Payload:      payload,
		StorageJSON:  cred,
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

func TestSenseNovaQuotaDescribesPlanWithoutInventingBalances(t *testing.T) {
	cred := senseNovaTestCredential(t, "Nova Lab")
	resp, err := senseNovaQuotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: cred})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Subscription == nil || resp.Subscription.Plan != "SenseNova Free (Public Beta)" || len(resp.Groups) != 0 {
		t.Fatalf("quota = %+v", resp)
	}
}

func TestSenseNovaAccountManagementSavesKeyWithoutEcho(t *testing.T) {
	resetSenseNovaTestState(t)
	dir := t.TempDir()
	useTestAuthDir(t, dir)
	body := mustJSON(t, map[string]any{
		"api_key": "sk-manage-9876",
		"label":   "Managed Nova",
	})
	out, err := handleMethod("management.handle", mustJSON(t, map[string]any{
		"Method": http.MethodPost,
		"Path":   senseNovaAccountsPath,
		"Body":   body,
	}))
	if err != nil {
		t.Fatal(err)
	}
	resp := out.(pluginapi.ManagementResponse)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d body = %s", resp.StatusCode, resp.Body)
	}
	if strings.Contains(string(resp.Body), "sk-manage-9876") {
		t.Fatalf("response echoed API key: %s", resp.Body)
	}
	var result map[string]any
	if err := json.Unmarshal(resp.Body, &result); err != nil {
		t.Fatal(err)
	}
	name, _ := result["name"].(string)
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(name, ".json") {
		t.Fatalf("saved name = %q", name)
	}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	cred, err := readSenseNovaCredential(raw)
	if err != nil || cred.key() != "sk-manage-9876" || cred.Label != "Managed Nova" {
		t.Fatalf("saved credential = %+v err=%v", cred, err)
	}

	for _, tc := range []struct {
		method string
		body   []byte
		status int
	}{
		{method: http.MethodGet, status: http.StatusMethodNotAllowed},
		{method: http.MethodPost, body: []byte(`{"api_key":"plain"}`), status: http.StatusBadRequest},
		{method: http.MethodPost, body: []byte(`not-json`), status: http.StatusBadRequest},
	} {
		out, err := handleMethod("management.handle", mustJSON(t, map[string]any{
			"Method": tc.method,
			"Path":   senseNovaAccountsPath,
			"Body":   tc.body,
		}))
		if err != nil {
			t.Fatal(err)
		}
		if got := out.(pluginapi.ManagementResponse).StatusCode; got != tc.status {
			t.Fatalf("%s %s status = %d, want %d", tc.method, tc.body, got, tc.status)
		}
	}
}

package opencodego

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestChatStreamFramesWorkWithCPAClaudeTranslator(t *testing.T) {
	raw := []byte(`{"id":"chatcmpl-review","object":"chat.completion.chunk","created":42,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"hello CPA"},"finish_reason":null}]}`)
	previousEmit := emitStreamFrame
	t.Cleanup(func() { emitStreamFrame = previousEmit })
	var delivered []byte
	emitStreamFrame = func(_ string, frame []byte) error {
		delivered = bytes.Clone(frame)
		return nil
	}
	pump := streamPump{wireFormat: sdktranslator.FormatOpenAI, protocol: protocolChat}
	if err := pump.handleEvents([]sseFrame{{Data: raw}}); err != nil {
		t.Fatal(err)
	}
	wantFrame := append(append([]byte("data: "), raw...), '\n', '\n')
	var param any
	request := []byte(`{"model":"test","stream":true,"messages":[]}`)
	claude := sdktranslator.TranslateStream(context.Background(), sdktranslator.FormatOpenAI, sdktranslator.FormatClaude, "test", request, request, delivered, &param)
	if !bytes.Equal(delivered, wantFrame) || !bytes.Contains(bytes.Join(claude, nil), []byte("hello CPA")) {
		t.Fatalf("host input = %q, Claude output = %q", delivered, claude)
	}
}

func TestChatStreamEOFRequiresTerminalFrame(t *testing.T) {
	oldHost, oldRead, oldClose, oldEmit := host, readStreamChunk, closeHostStreamWith, emitStreamFrame
	t.Cleanup(func() {
		host, readStreamChunk, closeHostStreamWith, emitStreamFrame = oldHost, oldRead, oldClose, oldEmit
	})
	emitStreamFrame = func(string, []byte) error { return nil }
	for _, tc := range []struct {
		name, body string
		truncated  bool
	}{
		{"partial", "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n", true},
		{"finish reason", "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\n", false},
		{"done marker", "data: [DONE]\n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var closed bool
			var closeErr error
			host.RPC = func(method string, _ any, _ any) error {
				if method != "host.stream.close" {
					t.Fatalf("unexpected host method %q", method)
				}
				closed = true
				return nil
			}
			closeHostStreamWith = func(_, _ string, err error) { closed, closeErr = true, err }
			readStreamChunk = func(string) (hostReadResponse, error) {
				return hostReadResponse{Payload: []byte(tc.body), Done: true}, nil
			}
			pump := streamPump{wireFormat: sdktranslator.FormatOpenAI, protocol: protocolChat}
			pump.run()
			var detail *pluginabi.Error
			if !closed || (tc.truncated && (!errors.As(closeErr, &detail) || detail.Code != pluginabi.ErrorCodeStreamTruncated)) || (!tc.truncated && closeErr != nil) {
				t.Fatalf("closed = %t, stream error = %v", closed, closeErr)
			}
		})
	}
}

func TestResponsesIncompleteReportsLengthAndUsage(t *testing.T) {
	var translator responsesStreamTranslator
	if _, err := translator.translate([]byte(`{"type":"response.output_text.delta","delta":"partial"}`), "test"); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}`)
	frames, err := translator.translate(raw, "test")
	if err != nil {
		t.Fatal(err)
	}
	output := bytes.Join(frames, nil)
	if !bytes.Contains(output, []byte(`"finish_reason":"length"`)) || !bytes.Contains(output, []byte(`"total_tokens":6`)) {
		t.Fatalf("incomplete response output = %s", output)
	}
}

func TestDiscoveryUsesCurrentEndpoint(t *testing.T) {
	resetPluginState()
	t.Cleanup(resetPluginState)
	const first = "https://first.example.test/inference/go"
	const second = "https://second.example.test/inference/go"
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		id := "first-model"
		if req.URL == second+"/v1/models" {
			id = "second-model"
		}
		return jsonReply(http.StatusOK, `{"data":[{"id":"`+id+`","type":"chat","api":{"chat-completions":{}}}]}`), nil
	}}
	for _, tc := range []struct{ endpoint, model string }{{first, "first-model"}, {second, "second-model"}} {
		if err := configure([]byte("base_url: " + tc.endpoint)); err != nil {
			t.Fatal(err)
		}
		models, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: testCredential("synthetic")}, sender)
		if err != nil || len(models.Models) != 1 || models.Models[0].ID != tc.model {
			t.Fatalf("%s returned %+v, %v", tc.endpoint, models.Models, err)
		}
	}
}

func TestDiscoveryBacksOffAfterFailure(t *testing.T) {
	resetPluginState()
	t.Cleanup(resetPluginState)
	sender := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonReply(http.StatusServiceUnavailable, "{}"), nil
	}}
	for range 3 {
		if _, ok := getConfig().findModel(sender, "glm-5.3"); !ok {
			t.Fatal("discovery failure should retain a bootstrap model")
		}
	}
	if calls := sender.requests(); len(calls) != 1 {
		t.Fatalf("expected one listing attempt during backoff, got %d", len(calls))
	}
}

func TestDiscoveryPreviousEndpointCannotReplaceNewCatalogue(t *testing.T) {
	resetPluginState()
	t.Cleanup(resetPluginState)
	cfg := getConfig()
	firstStarted := make(chan struct{})
	firstReleased := make(chan struct{})
	firstDone := make(chan struct{})
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		id := "new-model"
		if req.URL == cfg.BaseURL+"/v1/models" {
			close(firstStarted)
			<-firstReleased
			id = "old-model"
		}
		return jsonReply(http.StatusOK, `{"data":[{"id":"`+id+`","type":"chat","api":{"chat-completions":{}}}]}`), nil
	}}
	go func() {
		defer close(firstDone)
		cfg.discover(sender, false)
	}()
	defer func() {
		close(firstReleased)
		<-firstDone
		models := catalogModels()
		if len(models) != 1 || models[0].ID != "new-model" {
			t.Errorf("active catalogue = %+v", models)
		}
	}()
	<-firstStarted
	if err := configure([]byte("base_url: https://new.example.test/inference/go")); err != nil {
		t.Fatal(err)
	}
	if models := getConfig().discover(sender, false); models["new-model"].Key == "" {
		t.Fatalf("new endpoint catalogue = %+v", models)
	}
}

func TestOpenCodeGoHTTPRequestUsesConfiguredInferenceEndpoint(t *testing.T) {
	resetPluginState()
	t.Cleanup(resetPluginState)
	const base = "https://inference.example.test/custom/go"
	if err := configure([]byte("base_url: " + base)); err != nil {
		t.Fatal(err)
	}
	const endpoint = base + "/v1/usage?locale=en"
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if req.URL != endpoint || req.Headers.Get("Authorization") != "Bearer synthetic" {
			t.Fatal("request did not carry the credential to the configured endpoint")
		}
		return jsonReply(http.StatusOK, "{}"), nil
	}}
	response, err := httpRequest(pluginapi.ExecutorHTTPRequest{
		Method: http.MethodGet, URL: endpoint, StorageJSON: testCredential("synthetic"),
	}, sender)
	if err != nil || response.StatusCode != http.StatusOK || len(sender.requests()) != 1 {
		t.Fatalf("status = %d, requests = %d, error = %v", response.StatusCode, len(sender.requests()), err)
	}
}

func TestOpenCodeGoRequiresHTTPSForCredentialEndpoints(t *testing.T) {
	resetPluginState()
	t.Cleanup(resetPluginState)
	for _, field := range []string{"base_url", "console_url"} {
		if err := configure([]byte(field + ": http://example.test")); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s configuration error = %v", field, err)
		}
	}
}

func TestOpenCodeGoRejectsRequestsOutsideConfiguredEndpoint(t *testing.T) {
	resetPluginState()
	t.Cleanup(resetPluginState)
	if err := configure([]byte("base_url: https://inference.example.test/custom/go")); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		t.Fatal("requests outside the configured endpoint must be rejected before transport")
		return pluginapi.HTTPResponse{}, nil
	}}
	for _, endpoint := range []string{
		"https://other.example.test/custom/go/v1/usage",
		"https://inference.example.test/other",
		"http://inference.example.test/custom/go/v1/usage",
	} {
		_, err := httpRequest(pluginapi.ExecutorHTTPRequest{
			Method: http.MethodGet, URL: endpoint, StorageJSON: testCredential("synthetic"),
		}, sender)
		var detail *pluginabi.Error
		if !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeRequestScoped {
			t.Errorf("unexpected error for %s: %v", endpoint, err)
		}
	}
}

func TestOpenCodeGoRefreshRequiresMatchingConsoleIssuer(t *testing.T) {
	resetPluginState()
	t.Cleanup(resetPluginState)
	if err := configure([]byte("console_url: https://console.example.test/console")); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		t.Fatal("refresh with a mismatched issuer must be rejected before transport")
		return pluginapi.HTTPResponse{}, nil
	}}
	_, err := refreshCredential(pluginapi.AuthRefreshRequest{
		AuthID:      "imported-fixture",
		StorageJSON: []byte(`{"type":"opencode-go","access_token":"synthetic","refresh_token":"synthetic","console_url":"https://previous.example.test/console"}`),
	}, sender)
	var detail *pluginabi.Error
	if !errors.As(err, &detail) || detail.Code != "reauth_required" {
		t.Fatalf("refresh error = %v", err)
	}
}

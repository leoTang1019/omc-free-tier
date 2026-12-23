package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type proxyRouteSpy struct {
	mu     sync.Mutex
	routes []proxyRoute
	rt     http.RoundTripper
}

func (s *proxyRouteSpy) factory(route proxyRoute) http.RoundTripper {
	s.mu.Lock()
	s.routes = append(s.routes, route)
	s.mu.Unlock()
	return s.rt
}

func (s *proxyRouteSpy) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.routes)
}

func useProxySpy(t *testing.T, rt http.RoundTripper) *proxyRouteSpy {
	t.Helper()
	spy := &proxyRouteSpy{rt: rt}
	old := proxyTransportFactory
	proxyTransportFactory = spy.factory
	resetProxyTransports()
	t.Cleanup(func() {
		proxyTransportFactory = old
		resetProxyTransports()
	})
	return spy
}

func TestProxyRouteParsingAndPrecedence(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		enabled bool
		direct  bool
	}{
		{"", false, false},
		{"direct", true, true},
		{"NONE", true, true},
		{"127.0.0.1:7890", true, false},
		{"http://user:pass@127.0.0.1:8080", true, false},
		{"socks5://127.0.0.1:1080", true, false},
		{"socks5h://127.0.0.1:1081", true, false},
	} {
		route, err := parseProxyRoute(tc.raw)
		if err != nil || route.enabled != tc.enabled || route.direct != tc.direct {
			t.Fatalf("parseProxyRoute(%q) = %+v, %v", tc.raw, route, err)
		}
	}
	for _, bad := range []string{"ftp://user:supersecret@127.0.0.1:21", "http://user:supersecret@", "http://user:supersecret@ host:80"} {
		if _, err := parseProxyRoute(bad); err == nil || strings.Contains(err.Error(), "supersecret") {
			t.Fatalf("bad proxy %q: err = %v", bad, err)
		}
	}

	storage := []byte(`{"proxy_url":"http://proxy-one.example:8080"}`)
	route, err := resolveProxyRoute(storage, nil)
	if err != nil || route.url.Host != "proxy-one.example:8080" {
		t.Fatalf("storage route = %+v, %v", route, err)
	}
	route, err = resolveProxyRoute(storage, map[string]any{"proxy_url": "http://proxy-two.example:8080"})
	if err != nil || route.url.Host != "proxy-two.example:8080" {
		t.Fatalf("metadata override route = %+v, %v", route, err)
	}
	route, err = resolveProxyRoute(storage, map[string]any{"proxy_url": ""})
	if err != nil || route.enabled {
		t.Fatalf("cleared metadata route = %+v, %v", route, err)
	}
}

func TestExecuteAndQuotaUseCredentialProxy(t *testing.T) {
	resetPluginState()
	useTestAuthDir(t, t.TempDir())
	proxyRT := &wbTestTransport{route: func(r wbRecordedRequest) (int, string) {
		switch {
		case strings.HasSuffix(r.Path, modelsPath):
			return 200, `{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3"}]}}`
		case strings.Contains(r.Path, "summary"):
			return 200, `{"code":0,"data":{}}`
		default:
			return 200, "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"proxied-ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
		}
	}}
	spy := useProxySpy(t, proxyRT)
	base := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		t.Fatal("host sender used despite credential proxy_url")
		return pluginapi.HTTPResponse{}, nil
	}}
	raw := wbCredJSON(t, siteWorkBuddy, "", time.Now().Add(time.Hour), map[string]any{"proxy_url": "http://proxy.example.test:8080"})
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	out, err := execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: raw}, base)
	if err != nil || !strings.Contains(string(out.Payload), "proxied-ok") {
		t.Fatalf("proxied execute = %s, %v", out.Payload, err)
	}
	modelCalls, chatCalls := 0, 0
	for _, r := range proxyRT.requests() {
		if r.Path == modelsPath {
			modelCalls++
		}
		if r.Path == chatPath {
			chatCalls++
		}
	}
	if modelCalls != 1 || chatCalls != 1 {
		t.Fatalf("proxy transport requests = %+v", proxyRT.requests())
	}
	// Credential without proxy_url keeps using the host sender.
	plainBase := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, modelsPath) {
			return jsonReply(200, `{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3"}]}}`), nil
		}
		return jsonReply(200, "data: {\"choices\":[{\"delta\":{\"content\":\"host\"},\"finish_reason\":\"stop\"}]}\n\n"), nil
	}}
	plainOut, err := execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: testCredential(siteWorkBuddy)}, plainBase)
	if err != nil || !strings.Contains(string(plainOut.Payload), "host") {
		t.Fatalf("plain execute: %v", err)
	}
	if plainBase.count() < 1 || spy.count() != 1 {
		// Same proxy route key reuses one cached transport entry.
		t.Fatalf("plain calls = %d, proxy transport creations = %d", plainBase.count(), spy.count())
	}
	// Quota reads also leave through the credential's proxy route.
	_, _ = quotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: raw}, base)
	summaryHit := false
	for _, r := range proxyRT.requests() {
		if strings.Contains(r.Path, summaryPath) {
			summaryHit = true
		}
	}
	if !summaryHit {
		t.Fatalf("quota summary did not go through proxy transport: %+v", proxyRT.requests())
	}
}

func TestExecuteStreamThroughCredentialProxyUsesLocalBridge(t *testing.T) {
	resetPluginState()
	useTestAuthDir(t, t.TempDir())
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, modelsPath) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3"}]}}`)), Request: req}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"stream-proxied\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")), Request: req}, nil
	})
	useProxySpy(t, rt)
	oldOpen, oldRead, oldEmit, oldClose, oldFinished := openHTTPStream, readStreamChunk, emitStreamFrame, closeHostStreamWith, pumpFinished
	defer func() {
		openHTTPStream, readStreamChunk, emitStreamFrame, closeHostStreamWith, pumpFinished = oldOpen, oldRead, oldEmit, oldClose, oldFinished
	}()
	openHTTPStream = openUpstreamStream
	readStreamChunk = readHostStream
	var mu sync.Mutex
	var emitted []string
	emitStreamFrame = func(_ string, payload []byte, _ []usageMeasurement) error {
		mu.Lock()
		emitted = append(emitted, string(payload))
		mu.Unlock()
		return nil
	}
	closedWithErr := false
	closeHostStreamWith = func(_, _ string, _ error) { closedWithErr = true }
	finished := make(chan struct{})
	pumpFinished = func(string) { close(finished) }

	raw := wbCredJSON(t, siteWorkBuddy, "", time.Now().Add(time.Hour), map[string]any{"proxy_url": "http://proxy.example.test:8080"})
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	if _, err := executeStream(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: raw}, "cb", "target-stream", nil); err != nil {
		t.Fatalf("executeStream: %v", err)
	}
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("proxied stream pump did not finish")
	}
	mu.Lock()
	joined := strings.Join(emitted, "")
	mu.Unlock()
	if closedWithErr || !strings.Contains(joined, "stream-proxied") {
		t.Fatalf("closedWithErr=%v emitted=%q", closedWithErr, joined)
	}
	localProxyStreams.Lock()
	leftover := len(localProxyStreams.items)
	localProxyStreams.Unlock()
	if leftover != 0 {
		t.Fatalf("%d local proxy streams left open after pump", leftover)
	}
}

func TestProxyFailuresAreTransientTransportAndSecretFree(t *testing.T) {
	resetPluginState()
	useTestAuthDir(t, t.TempDir())
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, modelsPath) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3"}]}}`)), Request: req}, nil
		}
		return nil, errors.New(`proxyconnect tcp: dial tcp user:supersecret@proxy.internal: connect timeout`)
	})
	useProxySpy(t, rt)
	raw := wbCredJSON(t, siteWorkBuddy, "", time.Now().Add(time.Hour), map[string]any{"proxy_url": "http://user:supersecret@proxy.internal:8080"})
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	_, err := execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: raw}, &fakeSender{})
	var detail *pluginabi.Error
	if !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeTransientTransport || detail.CredentialScoped {
		t.Fatalf("proxy failure error = %#v", err)
	}
	if strings.Contains(detail.Message, "supersecret") || strings.Contains(detail.Message, "proxy.internal") {
		t.Fatalf("proxy failure leaked endpoint secret: %s", detail.Message)
	}

	// Invalid proxy fails closed with a request-scoped error before any network call.
	badRT := &wbTestTransport{}
	useProxySpy(t, badRT)
	badRaw := wbCredJSON(t, siteWorkBuddy, "", time.Now().Add(time.Hour), map[string]any{"proxy_url": "ftp://user:supersecret@127.0.0.1:21"})
	_, err = execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: badRaw}, &fakeSender{})
	if !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeRequestScoped || strings.Contains(detail.Message, "supersecret") {
		t.Fatalf("invalid proxy error = %#v", err)
	}
	if len(badRT.requests()) != 0 {
		t.Fatal("invalid proxy still contacted upstream")
	}
}

func TestAutomationUsesCredentialProxyForRefreshAndCheckin(t *testing.T) {
	resetPluginState()
	proxyRT := &wbTestTransport{route: func(r wbRecordedRequest) (int, string) {
		switch {
		case strings.Contains(r.Path, "token/refresh"):
			return 200, `{"code":0,"data":{"accessToken":"at-proxy","refreshToken":"rt-proxy","expiresIn":3600}}`
		case strings.HasSuffix(r.Path, "checkin-activity-status"):
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":false}}`
		case strings.HasSuffix(r.Path, "daily-checkin"):
			return 200, `{"code":0,"data":{"credit":50,"streak_days":1}}`
		default:
			return 404, `{"code":404,"msg":"not found"}`
		}
	}}
	spy := useProxySpy(t, proxyRT)
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", time.Now().Add(-time.Hour), map[string]any{"proxy_url": "http://proxy.example.test:8080"})
	baseRT := &wbTestTransport{route: func(r wbRecordedRequest) (int, string) {
		return 500, `{"code":1,"msg":"wrong egress"}`
	}}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	var saved [][]byte
	env := &automation.Env{
		Credential: automation.Credential{Provider: credentialProvider, AuthID: "wb-proxy.json", Name: "wb-proxy.json", Type: credentialProvider, Raw: raw},
		Now:        time.Now(),
		Location:   loc,
		HTTP:       &http.Client{Transport: baseRT},
		Reload: func(context.Context) (automation.Credential, error) {
			return automation.Credential{Provider: credentialProvider, AuthID: "wb-proxy.json", Raw: raw}, nil
		},
		Save: func(_ context.Context, updated []byte) error {
			saved = append(saved, updated)
			return nil
		},
	}
	res, err := (&workbuddyAutomationProvider{}).Run(context.Background(), findWBJob(t, wbJobCheckin), env)
	if err != nil || res.Status != automation.StatusOK {
		t.Fatalf("automation run = %+v, %v", res, err)
	}
	if len(baseRT.requests()) != 0 {
		t.Fatalf("automation used env.HTTP despite credential proxy: %d calls", len(baseRT.requests()))
	}
	if spy.count() != 1 || len(saved) != 1 {
		t.Fatalf("proxy transports = %d, saved credentials = %d", spy.count(), len(saved))
	}
	foundRefresh, foundClaim := false, false
	for _, r := range proxyRT.requests() {
		if strings.Contains(r.Path, "token/refresh") {
			foundRefresh = true
		}
		if strings.HasSuffix(r.Path, "daily-checkin") {
			foundClaim = true
		}
	}
	if !foundRefresh || !foundClaim {
		t.Fatalf("proxy transport did not carry refresh and claim: %+v", proxyRT.requests())
	}
	var savedFields map[string]any
	if json.Unmarshal(saved[0], &savedFields) != nil || savedFields["proxy_url"] != "http://proxy.example.test:8080" {
		t.Fatalf("saved credential lost proxy_url: %s", saved[0])
	}
}

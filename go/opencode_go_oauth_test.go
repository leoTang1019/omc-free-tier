package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestOpenCodeGoOAuthReturnsRedirectAndUsesCredentialProxy(t *testing.T) {
	const endpoint = "https://console.example.test/auth/device/token"
	calls := 0
	spy := useProxySpy(t, roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != endpoint || req.Method != http.MethodPost {
			t.Fatalf("unexpected OAuth request %s %s", req.Method, req.URL)
		}
		return &http.Response{
			StatusCode: http.StatusTemporaryRedirect,
			Header:     http.Header{"Location": {"/auth/device/token-new"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	}))
	sender := openCodeGoOAuthSender{
		hostProxy: "http://global.example.test:8080",
		storage:   []byte(`{"proxy_url":"http://account.example.test:8080"}`),
	}
	response, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodPost, URL: endpoint})
	if err != nil || response.StatusCode != http.StatusTemporaryRedirect || calls != 1 {
		t.Fatalf("status = %d, calls = %d, error = %v", response.StatusCode, calls, err)
	}
	if spy.count() != 1 || spy.routes[0].url.Hostname() != "account.example.test" {
		t.Fatal("OAuth refresh did not use the account proxy")
	}
}

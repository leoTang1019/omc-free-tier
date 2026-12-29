package opencodego

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestBuildAPIKeyAccountValidatesAndIsIdempotent(t *testing.T) {
	first, err := BuildAPIKeyAccount(" oc_sk_secret ", " Team ")
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildAPIKeyAccount("oc_sk_secret", "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	if first.Name != second.Name || !strings.HasPrefix(first.Name, "opencode-go-") || !strings.HasSuffix(first.Name, ".json") {
		t.Fatalf("names = %q / %q", first.Name, second.Name)
	}
	var stored map[string]any
	if json.Unmarshal(first.JSON, &stored) != nil {
		t.Fatalf("stored JSON = %s", first.JSON)
	}
	if stored["type"] != credentialProvider || stored["api_key"] != "oc_sk_secret" || stored["label"] != "Team" {
		t.Fatalf("stored credential = %+v", stored)
	}
	if first.Label != "Team" {
		t.Fatalf("label = %q", first.Label)
	}
	unlabeled, err := BuildAPIKeyAccount("oc_sk_secret", "")
	if err != nil {
		t.Fatal(err)
	}
	if unlabeled.Label != "OpenCode Go · …cret" {
		t.Fatalf("unlabeled = %q", unlabeled.Label)
	}
	for _, tc := range []struct {
		name  string
		key   string
		label string
	}{
		{"empty", "", ""},
		{"too short", "abc", ""},
		{"whitespace inside", "oc_sk bad", ""},
		{"control character", "oc_sk_\nbad", ""},
		{"too long", strings.Repeat("a", 513), ""},
		{"label control character", "oc_sk_test", "bad\nlabel"},
		{"label too long", "oc_sk_test", strings.Repeat("a", 129)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildAPIKeyAccount(tc.key, tc.label); err == nil {
				t.Fatal("invalid API key account was accepted")
			}
		})
	}
}

func TestAPIKeyCredentialAuthenticatesWithoutRefresh(t *testing.T) {
	resetPluginState()
	account, err := BuildAPIKeyAccount("oc_sk_test", "Main")
	if err != nil {
		t.Fatal(err)
	}
	parsed := parseAuth(pluginapi.AuthParseRequest{Provider: credentialProvider, FileName: account.Name, RawJSON: account.JSON})
	if !parsed.Handled || parsed.Auth.Provider != credentialProvider || parsed.Auth.Label != "Main" || parsed.Auth.FileName != account.Name {
		t.Fatalf("parsed = %+v", parsed)
	}
	if strings.Contains(string(account.JSON), "access_token") || strings.Contains(string(account.JSON), "refresh_token") {
		t.Fatalf("API key account stored OAuth fields: %s", account.JSON)
	}
	refreshed, err := refreshCredential(pluginapi.AuthRefreshRequest{AuthID: account.Name, StorageJSON: account.JSON}, &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		t.Fatalf("API key credential attempted refresh: %s", req.URL)
		return pluginapi.HTTPResponse{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Auth.NextRefreshAfter.IsZero() || !strings.Contains(string(refreshed.Auth.StorageJSON), `"api_key":"oc_sk_test"`) || refreshed.Auth.Metadata["note"] == "oc_sk_test" {
		t.Fatalf("refreshed = %+v storage=%s", refreshed, refreshed.Auth.StorageJSON)
	}
	var last pluginapi.HTTPRequest
	sender := discoverySender(func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		last = req
		switch {
		case strings.HasSuffix(req.URL, "/v1/usage"):
			return jsonReply(http.StatusOK, `{"usage":{"rolling":{"status":"ok","percent":10,"resetsAt":"2026-12-25T15:00:00Z"},"weekly":{"status":"ok","percent":20,"resetsAt":"2026-12-28T00:00:00Z"},"monthly":{"status":"ok","percent":30,"resetsAt":"2027-01-01T00:00:00Z"}}}`), nil
		case strings.HasSuffix(req.URL, "/openai/v1/chat/completions"):
			return jsonReply(http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","model":"glm-5.3","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`), nil
		default:
			t.Fatalf("unexpected upstream URL: %s", req.URL)
			return pluginapi.HTTPResponse{}, nil
		}
	})
	if _, err := quotaFetch(pluginapi.QuotaFetchRequest{AuthID: account.Name, StorageJSON: account.JSON}, sender); err != nil {
		t.Fatal(err)
	}
	if last.Headers.Get("Authorization") != "Bearer oc_sk_test" || last.Headers.Get("x-opencode-org-id") != "" {
		t.Fatalf("quota headers = %#v", last.Headers)
	}
	if _, err := execute(pluginapi.ExecutorRequest{
		AuthID:       account.Name,
		AuthProvider: credentialProvider,
		Model:        "glm-5.3",
		Format:       "openai",
		Payload:      []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}],"max_tokens":32}`),
		StorageJSON:  account.JSON,
	}, sender); err != nil {
		t.Fatal(err)
	}
	if last.Headers.Get("Authorization") != "Bearer oc_sk_test" || last.Headers.Get("x-opencode-org-id") != "" {
		t.Fatalf("execution headers = %#v", last.Headers)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestOpenCodeGoAccountEndpointSavesAPIKeyWithoutEchoingIt(t *testing.T) {
	resetPluginState()
	dir := t.TempDir()
	useTestAuthDir(t, dir)
	t.Cleanup(func() { _ = configure(nil) })

	resp, err := handleOpenCodeGoAccountManagement(pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   openCodeGoAccountsPath,
		Body:   []byte(`{"api_key":" oc_sk_secret ","label":"Main"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated || strings.Contains(string(resp.Body), "oc_sk_secret") {
		t.Fatalf("response status=%d body=%s", resp.StatusCode, resp.Body)
	}
	var saved struct {
		Name     string `json:"name"`
		Label    string `json:"label"`
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal(resp.Body, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Label != "Main" || saved.Provider != "opencode-go" || !strings.HasPrefix(saved.Name, "opencode-go-") {
		t.Fatalf("saved = %+v", saved)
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
	if stored["api_key"] != "oc_sk_secret" || stored["type"] != "opencode-go" || stored["label"] != "Main" {
		t.Fatalf("stored credential = %+v", stored)
	}
	if _, ok := stored["access_token"]; ok {
		t.Fatalf("API-key credential stored OAuth fields: %+v", stored)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credential mode = %s", info.Mode())
	}

	again, err := handleOpenCodeGoAccountManagement(pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   openCodeGoAccountsPath,
		Body:   []byte(`{"api_key":"oc_sk_secret","label":"Renamed"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var repeated struct {
		Name  string `json:"name"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal(again.Body, &repeated); err != nil {
		t.Fatal(err)
	}
	if repeated.Name != saved.Name || repeated.Label != "Renamed" {
		t.Fatalf("repeated = %+v saved = %+v", repeated, saved)
	}

	parsedOut, err := handleMethod("auth.parse", mustJSON(t, pluginapi.AuthParseRequest{
		Provider: "opencode-go",
		FileName: saved.Name,
		RawJSON:  raw,
	}))
	if err != nil {
		t.Fatal(err)
	}
	parsed := parsedOut.(pluginapi.AuthParseResponse)
	if !parsed.Handled || parsed.Auth.Provider != "opencode-go" || parsed.Auth.Label != "Main" {
		t.Fatalf("parsed = %+v", parsed)
	}

	for _, tc := range []struct {
		name   string
		method string
		body   []byte
		status int
	}{
		{name: "method not allowed", method: http.MethodGet, status: http.StatusMethodNotAllowed},
		{name: "missing key", method: http.MethodPost, body: []byte(`{"api_key":"  "}`), status: http.StatusBadRequest},
		{name: "invalid key", method: http.MethodPost, body: []byte(`{"api_key":"oc_sk bad"}`), status: http.StatusBadRequest},
		{name: "invalid label", method: http.MethodPost, body: []byte(`{"api_key":"oc_sk_secret","label":"bad\u0000label"}`), status: http.StatusBadRequest},
		{name: "invalid json", method: http.MethodPost, body: []byte(`not-json`), status: http.StatusBadRequest},
		{name: "too large", method: http.MethodPost, body: bytes.Repeat([]byte("a"), 9<<10), status: http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := handleOpenCodeGoAccountManagement(pluginapi.ManagementRequest{
				Method: tc.method,
				Path:   openCodeGoAccountsPath,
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

func TestOpenCodeGoAccountManagementRouteIsDispatched(t *testing.T) {
	resetPluginState()
	dir := t.TempDir()
	useTestAuthDir(t, dir)
	t.Cleanup(func() { _ = configure(nil) })

	out, err := handleMethod("management.handle", mustJSON(t, map[string]any{
		"Method": http.MethodPost,
		"Path":   openCodeGoAccountsPath,
		"Body":   []byte(`{"api_key":"oc_sk_route","label":"Route"}`),
	}))
	if err != nil {
		t.Fatal(err)
	}
	resp := out.(pluginapi.ManagementResponse)
	if resp.StatusCode != http.StatusCreated || strings.Contains(string(resp.Body), "oc_sk_route") {
		t.Fatalf("status=%d body=%s", resp.StatusCode, resp.Body)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "opencode-go-") {
		t.Fatalf("saved entries = %+v", entries)
	}
}

func TestOpenCodeGoConsoleExposesAPIKeyForm(t *testing.T) {
	page, err := os.ReadFile("../assets/automation-ui.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{`id="btnShowOpenCodeGoKeyForm"`, `id="openCodeGoKeyPanel"`, `id="openCodeGoKeyForm"`, `id="openCodeGoKey"`} {
		if !bytes.Contains(page, []byte(marker)) {
			t.Fatalf("console page is missing %s", marker)
		}
	}
	script, err := os.ReadFile("../assets/automation-ui.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{`OPENCODE_GO_ACCOUNTS_PATH`, `submitOpenCodeGoKey`, `btnShowOpenCodeGoKeyForm`, `openCodeGoKeyForm`} {
		if !bytes.Contains(script, []byte(marker)) {
			t.Fatalf("console script is missing %s", marker)
		}
	}
}

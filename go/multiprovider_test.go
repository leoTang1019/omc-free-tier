package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestStateKeyUsesNeutralNameWithLegacyFallback(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadStateKey(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, stateKeyFileName)); err != nil {
		t.Fatalf("new state key was not created: %v", err)
	}

	legacyDir := t.TempDir()
	legacyKey := bytes.Repeat([]byte{7}, 32)
	if err := os.WriteFile(filepath.Join(legacyDir, legacyStateKeyFileName), legacyKey, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := loadStateKey(legacyDir)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, legacyKey) {
		t.Fatal("legacy WorkBuddy state key was not reused")
	}
}

func TestDispatchRoutesEveryProvider(t *testing.T) {
	resetPluginState()
	resetSenseNovaTestState(t)

	out, err := handleMethod("auth.identifier", nil)
	if err != nil {
		t.Fatal(err)
	}
	auth := out.(map[string]any)
	if auth["identifier"] != siteWorkBuddy {
		t.Fatalf("primary OAuth identifier = %v", auth["identifier"])
	}
	providers := auth["credential_providers"].([]string)
	if len(providers) != 9 || providers[0] != credentialProvider || providers[1] != senseNovaProvider || providers[2] != modelScopeProvider || providers[3] != "opencode-zen-free" || providers[4] != "opencode-go" || providers[5] != miniMaxCodeProvider || providers[6] != aiStudioProvider || providers[7] != "aistudio" || providers[8] != "google-aistudio" {
		t.Fatalf("credential_providers = %v", providers)
	}

	startOut, err := handleMethod("auth.login.start", mustJSON(t, map[string]any{"Provider": "opencode-zen-free"}))
	if err != nil {
		t.Fatal(err)
	}
	started := startOut.(pluginapi.AuthLoginStartResponse)
	if started.Provider != "opencode-zen-free" || started.URL == "" || started.State == "" {
		t.Fatalf("Zen login start = %+v", started)
	}
	pollOut, err := handleMethod("auth.login.poll", mustJSON(t, map[string]any{"Provider": "opencode-zen-free", "State": started.State}))
	if err != nil {
		t.Fatal(err)
	}
	polled := pollOut.(pluginapi.AuthLoginPollResponse)
	if polled.Status != pluginapi.AuthLoginStatusSuccess || polled.Auth.Provider != "opencode-zen-free" {
		t.Fatalf("Zen login poll = %+v", polled)
	}
	var stored map[string]any
	if err := json.Unmarshal(polled.Auth.StorageJSON, &stored); err != nil || stored["access"] != "public" {
		t.Fatalf("Zen storage = %s", polled.Auth.StorageJSON)
	}

	zenParseOut, err := handleMethod("auth.parse", mustJSON(t, pluginapi.AuthParseRequest{
		Provider: "opencode-zen-free",
		FileName: "opencode-zen-free-public.json",
		RawJSON:  []byte(`{"type":"opencode-zen-free","access":"public","note":"keep me"}`),
	}))
	if err != nil {
		t.Fatal(err)
	}
	zenParsed := zenParseOut.(pluginapi.AuthParseResponse)
	if !zenParsed.Handled || zenParsed.Auth.Provider != "opencode-zen-free" || zenParsed.Auth.Metadata["note"] != "keep me" {
		t.Fatalf("Zen parse = %+v", zenParsed)
	}

	goParseOut, err := handleMethod("auth.parse", mustJSON(t, pluginapi.AuthParseRequest{
		Provider: "opencode-go",
		FileName: "opencode-go-work.json",
		RawJSON:  []byte(`{"type":"opencode-go","api_key":"oc_sk_test","note":"go subscription"}`),
	}))
	if err != nil {
		t.Fatal(err)
	}
	goParsed := goParseOut.(pluginapi.AuthParseResponse)
	if !goParsed.Handled || goParsed.Auth.Provider != "opencode-go" || goParsed.Auth.Metadata["note"] != "go subscription" {
		t.Fatalf("OpenCode Go parse = %+v", goParsed)
	}
	if dispatchProviderKind("opencode-go-oauth", nil) != "opencode-go" ||
		dispatchProviderKind("", []byte(`{"metadata":{"server":"https://opencode.ai/console"},"access":"st_native"}`)) != "opencode-go" ||
		dispatchProviderKind("", []byte(`{"type":"omc-free-tier","api_key":"oc_sk_test","org_id":"org_test"}`)) != "opencode-go" {
		t.Fatal("OpenCode Go provider aliases did not dispatch to opencode-go")
	}

	staticOut, err := handleMethod("model.static", nil)
	if err != nil {
		t.Fatal(err)
	}
	static := staticOut.(pluginapi.ModelResponse)
	gotProviders := make([]string, 0, len(static.Registrations))
	for _, reg := range static.Registrations {
		gotProviders = append(gotProviders, reg.Provider)
		if len(reg.Models) == 0 {
			t.Fatalf("provider %q has no fallback models", reg.Provider)
		}
	}
	if len(gotProviders) != 7 || gotProviders[0] != credentialProvider || gotProviders[1] != "opencode-zen-free" || gotProviders[2] != "opencode-go" || gotProviders[3] != senseNovaProvider || gotProviders[4] != modelScopeProvider || gotProviders[5] != miniMaxCodeProvider || gotProviders[6] != aiStudioProvider {
		t.Fatalf("static registrations = %v", gotProviders)
	}

	describeOut, err := handleMethod("quota.describe", nil)
	if err != nil {
		t.Fatal(err)
	}
	describe := describeOut.(pluginapi.QuotaDescribeResponse)
	if len(describe.SupportedProviders) != 7 || describe.DisplayName != "OMC Free Tier" {
		t.Fatalf("quota describe = %+v", describe)
	}

	_, err = handleMethod("executor.count_tokens", mustJSON(t, map[string]any{
		"AuthProvider": senseNovaProvider,
		"StorageJSON":  senseNovaTestCredential(t, "Nova Lab"),
	}))
	detail := pluginError(t, err)
	if detail.Code != "not_supported" || detail.HTTPStatus != 501 {
		t.Fatalf("count_tokens = %+v", detail)
	}
}

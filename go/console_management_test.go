package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestProviderAndModelDisableConfigValidation(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })

	raw := []byte("disabled_providers: [workbuddy-ai, workbuddyai, opencode-zen-free]\ndisabled_models: [sensenova:GLM-5.3, workbuddy:deepseek-v4.1-flash, sensenova:glm-5.3, modelscope:Qwen/Qwen3.5-27B]\n")
	if err := configure(raw); err != nil {
		t.Fatal(err)
	}
	cfg := getConfig()
	if len(cfg.DisabledProviders) != 2 || cfg.DisabledProviders[0] != siteWorkBuddyAI || cfg.DisabledProviders[1] != "opencode-zen-free" {
		t.Fatalf("disabled providers = %#v", cfg.DisabledProviders)
	}
	if len(cfg.DisabledModels) != 3 || cfg.DisabledModels[0] != "sensenova:glm-5.3" || cfg.DisabledModels[1] != "workbuddy:deepseek-v4.1-flash" || cfg.DisabledModels[2] != "modelscope:qwen/qwen3.5-27b" {
		t.Fatalf("disabled models = %#v", cfg.DisabledModels)
	}
	if !providerDisabled(siteWorkBuddyAI) || !providerDisabled("opencode-zen-free") || providerDisabled(siteWorkBuddy) {
		t.Fatal("providerDisabled did not reflect configuration")
	}
	if !modelConfigDisabled(senseNovaProvider, "glm-5.3") || !modelDisabled(siteWorkBuddy, "deepseek-v4.1-flash") || modelConfigDisabled(siteWorkBuddyAI, "deepseek-v4.1-flash") || !modelConfigDisabled(modelScopeProvider, "qwen/qwen3.5-27b") {
		t.Fatal("modelDisabled did not isolate provider scopes")
	}

	for _, bad := range []string{
		"disabled_providers: [qoder]\n",
		"disabled_models: [glm-5.3]\n",
		"disabled_models: [qoder:glm-5.3]\n",
		"disabled_models: [sensenova:not a model]\n",
		"disabled_models: [modelscope:not a model]\n",
		"disabled_models: [modelscope:a/b/c]\n",
	} {
		if err := configure([]byte(bad)); err == nil {
			t.Fatalf("invalid configuration accepted: %s", bad)
		}
	}
}

func TestDisabledWorkBuddyBuildIsIsolated(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	if err := configure([]byte("disabled_providers: [workbuddy-ai]\n")); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonReply(http.StatusInternalServerError, `{}`), nil
	}}

	aiModels, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: testCredential(siteWorkBuddyAI)}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if len(aiModels.Models) != 0 || sender.count() != 0 {
		t.Fatalf("disabled AI models = %+v calls=%d", aiModels.Models, sender.count())
	}

	cnModels, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: testCredential(siteWorkBuddy)}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if len(cnModels.Models) == 0 {
		t.Fatal("disabling WorkBuddy AI also removed WorkBuddy China models")
	}

	before := sender.count()
	_, err = execute(pluginapi.ExecutorRequest{
		Model:       "glm-5.3",
		Payload:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		StorageJSON: testCredential(siteWorkBuddyAI),
	}, sender)
	detail := pluginError(t, err)
	if detail.Code != "unknown_model" || detail.HTTPStatus != http.StatusBadRequest || sender.count() != before {
		t.Fatalf("disabled AI execution = %+v calls=%d", detail, sender.count()-before)
	}
}

func TestDisabledModelsAreFilteredAndCatalogued(t *testing.T) {
	resetPluginState()
	resetSenseNovaTestState(t)
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })
	if err := configure([]byte("disabled_models: [sensenova:glm-5.3, workbuddy:glm-5.3, modelscope:Qwen/Qwen3.5-27B, opencode-zen-free:big-pickle, opencode-go:glm-5.3]\n")); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL, "/models") {
			return jsonReply(200, `{"data":[
				{"id":"glm-5.3","context_length":1048576,"max_output_length":131072,"input_modalities":["text"],"output_modalities":["text"]},
				{"id":"deepseek-flash","context_length":1048576,"max_output_length":393216,"input_modalities":["text","image"],"output_modalities":["text"]}
			]}`), nil
		}
		return jsonReply(500, `{}`), nil
	}}
	models, err := senseNovaModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: senseNovaTestCredential(t, "Nova Lab")}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if len(models.Models) != 1 || models.Models[0].ID != "sensenova/deepseek-flash" {
		t.Fatalf("SenseNova models = %+v", models.Models)
	}

	before := sender.count()
	_, err = prepareSenseNovaRequest(pluginapi.ExecutorRequest{
		Model:       "glm-5.3",
		Payload:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		StorageJSON: senseNovaTestCredential(t, "Nova Lab"),
	}, sender)
	detail := pluginError(t, err)
	if detail.Code != "unknown_model" || sender.count() != before {
		t.Fatalf("disabled SenseNova execution = %+v calls=%d", detail, sender.count()-before)
	}

	_, err = prepareRequest(pluginapi.ExecutorRequest{
		Model:       "glm-5.3",
		Payload:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		StorageJSON: testCredential(siteWorkBuddy),
	}, sender)
	detail = pluginError(t, err)
	if detail.Code != "unknown_model" || sender.count() != before {
		t.Fatalf("disabled WorkBuddy execution = %+v calls=%d", detail, sender.count()-before)
	}

	if err := openCodeZenDisabledModelError("big-pickle"); err == nil {
		t.Fatal("disabled OpenCode Zen model was not rejected")
	}
	for _, id := range []string{"opencode-zen-free/big-pickle", "auth/opencode-zen-free/big-pickle"} {
		if err := openCodeZenDisabledModelError(id); err == nil {
			t.Fatalf("disabled OpenCode Zen model %q was not rejected", id)
		}
	}
	for _, reg := range combinedStaticModels().Registrations {
		for _, model := range reg.Models {
			if modelDisabled(reg.Provider, trimModelPrefix(model.ID)) {
				t.Fatalf("static models still advertise disabled model %s/%s", reg.Provider, model.ID)
			}
		}
	}

	res, err := handleMethod("management.handle", mustJSON(t, map[string]any{
		"Method": http.MethodGet,
		"Path":   consoleModelsPath,
	}))
	if err != nil {
		t.Fatal(err)
	}
	resp := res.(pluginapi.ManagementResponse)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("catalog status = %d body=%s", resp.StatusCode, resp.Body)
	}
	var catalog struct {
		Providers []consoleProviderModels `json:"providers"`
	}
	if err := json.Unmarshal(resp.Body, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Providers) != 8 {
		t.Fatalf("catalog providers = %+v", catalog.Providers)
	}
	byID := map[string]consoleProviderModels{}
	for _, provider := range catalog.Providers {
		byID[provider.ID] = provider
	}
	if !providerModelDisabled(byID[senseNovaProvider], "glm-5.3") || !providerModelDisabled(byID[siteWorkBuddy], "glm-5.3") {
		t.Fatalf("catalog did not mark scoped disabled models: %+v", catalog.Providers)
	}
	if providerModelDisabled(byID[siteWorkBuddyAI], "glm-5.3") {
		t.Fatal("WorkBuddy AI inherited WorkBuddy China's model disable")
	}
	if !providerModelDisabled(byID["opencode-zen-free"], "big-pickle") {
		t.Fatal("OpenCode Zen catalog did not include disabled model")
	}
	if !providerModelDisabled(byID["opencode-go"], "glm-5.3") {
		t.Fatal("OpenCode Go catalog did not include disabled model")
	}
	if !providerModelDisabled(byID[modelScopeProvider], "qwen/qwen3.5-27b") {
		t.Fatal("ModelScope catalog did not mark disabled model")
	}
	if providerModelDisabled(byID[modelScopeProvider], "zhipuai/glm-5.2") {
		t.Fatal("ModelScope catalog disabled an unrelated model")
	}
	if byID[modelScopeProvider].Name != modelScopeDisplayName || len(byID[modelScopeProvider].Models) == 0 || !byID[modelScopeProvider].Enabled {
		t.Fatalf("ModelScope catalog = %+v", byID[modelScopeProvider])
	}
	if len(byID[miniMaxCodeProvider].Models) == 0 || byID[miniMaxCodeProvider].Name != miniMaxCodeDisplayName {
		t.Fatalf("MiniMax Code catalog = %+v", byID[miniMaxCodeProvider])
	}
	if len(byID[aiStudioProvider].Models) == 0 || byID[aiStudioProvider].Name != aiStudioDisplayName {
		t.Fatalf("Google AI Studio catalog = %+v", byID[aiStudioProvider])
	}

	res, _ = handleMethod("management.handle", mustJSON(t, map[string]any{
		"Method": http.MethodPost,
		"Path":   consoleModelsPath,
	}))
	if got := res.(pluginapi.ManagementResponse); got.StatusCode != http.StatusMethodNotAllowed || got.Headers.Get("Allow") != http.MethodGet {
		t.Fatalf("catalog write = %+v", got)
	}
}

func TestDisabledProvidersBlockKeyedProvidersAndOpenCodeZen(t *testing.T) {
	resetPluginState()
	resetSenseNovaTestState(t)
	resetModelScopeTestState(t)
	t.Cleanup(func() { _ = configure(nil) })
	if err := configure([]byte("disabled_providers: [sensenova, modelscope, opencode-zen-free, opencode-go]\n")); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	if models, err := senseNovaModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: senseNovaTestCredential(t, "Nova")}, sender); err != nil || len(models.Models) != 0 || sender.count() != 0 {
		t.Fatalf("disabled SenseNova models = %+v err=%v calls=%d", models.Models, err, sender.count())
	}
	if models, err := modelScopeModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: modelScopeTestCredential("ModelScope")}, sender); err != nil || len(models.Models) != 0 || sender.count() != 0 {
		t.Fatalf("disabled ModelScope models = %+v err=%v calls=%d", models.Models, err, sender.count())
	}
	if models := modelScopeStaticModels(); len(models.Models) != 0 {
		t.Fatalf("disabled ModelScope static models = %+v", models.Models)
	}
	detail := pluginError(t, func() error {
		_, err := prepareModelScopeRequest(pluginapi.ExecutorRequest{
			Model:       "modelscope/zhipuai/glm-5.2",
			Payload:     []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
			StorageJSON: modelScopeTestCredential("ModelScope"),
		}, sender)
		return err
	}())
	if detail.Code != "unknown_model" || sender.count() != 0 {
		t.Fatalf("disabled ModelScope execution = %+v calls=%d", detail, sender.count())
	}
	if models := openCodeZenStaticModels(); len(models.Models) != 0 {
		t.Fatalf("disabled OpenCode Zen static models = %+v", models.Models)
	}
	if models, err := openCodeZenModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: []byte(`{"type":"opencode-zen-free","access":"public"}`)}, sender); err != nil || len(models.Models) != 0 || sender.count() != 0 {
		t.Fatalf("disabled OpenCode Zen models = %+v err=%v calls=%d", models.Models, err, sender.count())
	}
	detail = pluginError(t, openCodeZenDisabledModelError("big-pickle"))
	if detail.Code != "unknown_model" {
		t.Fatalf("disabled OpenCode Zen execution = %+v", detail)
	}
	if models := openCodeGoStaticModels(); len(models.Models) != 0 {
		t.Fatalf("disabled OpenCode Go static models = %+v", models.Models)
	}
	before := sender.count()
	if models, err := openCodeGoModelsForAuth(pluginapi.AuthModelRequest{StorageJSON: []byte(`{"type":"opencode-go","api_key":"oc_sk_test"}`)}, sender); err != nil || len(models.Models) != 0 || sender.count() != before {
		t.Fatalf("disabled OpenCode Go models = %+v err=%v calls=%d", models.Models, err, sender.count())
	}
	detail = pluginError(t, openCodeGoDisabledModelError("glm-5.3"))
	if detail.Code != "unknown_model" {
		t.Fatalf("disabled OpenCode Go execution = %+v", detail)
	}

	res, err := handleMethod("management.handle", mustJSON(t, map[string]any{
		"Method": http.MethodGet,
		"Path":   consoleModelsPath,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Providers []consoleProviderModels `json:"providers"`
	}
	if err := json.Unmarshal(res.(pluginapi.ManagementResponse).Body, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, provider := range catalog.Providers {
		if (provider.ID == senseNovaProvider || provider.ID == modelScopeProvider || provider.ID == "opencode-zen-free" || provider.ID == "opencode-go") && provider.Enabled {
			t.Fatalf("disabled provider %s reported enabled in catalog", provider.ID)
		}
	}
}

func TestWorkBuddyAutomationSkipsDisabledProvider(t *testing.T) {
	resetPluginState()
	t.Cleanup(func() { _ = configure(nil) })
	if err := configure([]byte("disabled_providers: [workbuddy]\n")); err != nil {
		t.Fatal(err)
	}
	provider := &workbuddyAutomationProvider{}
	result, err := provider.Run(context.Background(), automation.JobSpec{ID: wbJobCheckin}, &automation.Env{
		Credential: automation.Credential{Provider: credentialProvider, Raw: testCredential(siteWorkBuddy)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != automation.StatusSkipped || !strings.Contains(result.Summary, "停用") {
		t.Fatalf("automation result = %+v", result)
	}
}

func providerModelDisabled(provider consoleProviderModels, modelID string) bool {
	for _, model := range provider.Models {
		if model.ID == modelID {
			return model.Disabled
		}
	}
	return false
}

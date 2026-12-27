package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestProviderModelPrefixQualifiesAllProvidersAndBuilds(t *testing.T) {
	resetPluginState()
	resetSenseNovaTestState(t)
	t.Cleanup(func() { _ = configure(nil) })
	if !getConfig().ProviderModelPrefix {
		t.Fatal("provider_model_prefix should default to true")
	}

	listingSender := func() *fakeSender {
		return &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
			if strings.HasSuffix(req.URL, modelsPath) {
				return jsonReply(200, `{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3","name":"GLM-5.3"}]}}`), nil
			}
			return jsonReply(http.StatusInternalServerError, `{}`), nil
		}}
	}

	cn, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: testCredential(siteWorkBuddy)}, listingSender())
	if err != nil {
		t.Fatal(err)
	}
	if len(cn.Models) != 1 || cn.Models[0].ID != "workbuddy/glm-5.3" || cn.Models[0].DisplayName != "WorkBuddy · GLM-5.3" || cn.Models[0].Name != "GLM-5.3" {
		t.Fatalf("WorkBuddy China model = %+v", cn.Models)
	}
	ai, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: testCredential(siteWorkBuddyAI)}, listingSender())
	if err != nil {
		t.Fatal(err)
	}
	if len(ai.Models) != 1 || ai.Models[0].ID != "workbuddy-ai/glm-5.3" || ai.Models[0].DisplayName != "WorkBuddy AI · GLM-5.3" || ai.Models[0].Name != "GLM-5.3" {
		t.Fatalf("WorkBuddy AI model = %+v", ai.Models)
	}
	if cn.Models[0].ID == ai.Models[0].ID {
		t.Fatal("WorkBuddy builds share one qualified routing id")
	}

	senseNova := senseNovaModelResponse([]senseNovaModel{
		{Key: "glm-5.3", Name: "GLM-5.3"},
		{Key: "sensenova-6.9-flash", Name: "SenseNova 6.9 Flash"},
	})
	if len(senseNova.Models) != 2 ||
		senseNova.Models[0].ID != "sensenova/glm-5.3" || senseNova.Models[0].DisplayName != "SenseNova · GLM-5.3" ||
		senseNova.Models[1].ID != "sensenova/sensenova-6.9-flash" || senseNova.Models[1].DisplayName != "SenseNova 6.9 Flash" {
		t.Fatalf("SenseNova models = %+v", senseNova.Models)
	}

	var bigPickle *pluginapi.ModelInfo
	openCodeModels := openCodeZenStaticModels().Models
	for i := range openCodeModels {
		model := &openCodeModels[i]
		if trimModelPrefix(model.ID) == "big-pickle" {
			bigPickle = model
			break
		}
	}
	if bigPickle == nil {
		t.Fatal("OpenCode Zen static models did not include big-pickle")
	}
	if bigPickle.ID != "opencode-zen-free/big-pickle" || bigPickle.DisplayName != "OpenCode Zen · Big Pickle" || bigPickle.Name != "Big Pickle" {
		t.Fatalf("OpenCode Zen model = %+v", bigPickle)
	}

	var glmGo *pluginapi.ModelInfo
	goModels := openCodeGoStaticModels().Models
	for i, model := range goModels {
		if trimModelPrefix(model.ID) == "glm-5.3" {
			glmGo = &goModels[i]
			break
		}
	}
	if glmGo == nil {
		t.Fatal("OpenCode Go static models did not include glm-5.3")
	}
	if glmGo.ID != "opencode-go/glm-5.3" || glmGo.DisplayName != "OpenCode Go · GLM-5.3" {
		t.Fatalf("OpenCode Go model = %+v", glmGo)
	}

	for _, reg := range combinedStaticModels().Registrations {
		if len(reg.Models) == 0 {
			continue
		}
		prefix, _ := providerModelTag(reg.Provider)
		if reg.Provider == credentialProvider {
			prefix, _ = providerModelTag(getConfig().Site)
		}
		for _, model := range reg.Models {
			_, label := providerModelTag(reg.Provider)
			if reg.Provider == credentialProvider {
				_, label = providerModelTag(getConfig().Site)
			}
			if !strings.HasPrefix(model.ID, prefix+"/") || !displayNameHasProvider(model.DisplayName, label) {
				t.Fatalf("static registration %s is not provider-qualified: %+v", reg.Provider, model)
			}
		}
	}
}

func TestProviderModelPrefixCanBeDisabled(t *testing.T) {
	resetPluginState()
	resetSenseNovaTestState(t)
	t.Cleanup(func() { _ = configure(nil) })
	if err := configure([]byte("provider_model_prefix: false\n")); err != nil {
		t.Fatal(err)
	}
	if getConfig().ProviderModelPrefix {
		t.Fatal("provider_model_prefix did not honor false")
	}

	wb := modelResponse(siteWorkBuddy, []workbuddyModel{{Key: "glm-5.3", Name: "GLM-5.3"}})
	if wb.Models[0].ID != "glm-5.3" || wb.Models[0].DisplayName != "GLM-5.3" {
		t.Fatalf("WorkBuddy model = %+v", wb.Models[0])
	}
	sn := senseNovaModelResponse([]senseNovaModel{{Key: "glm-5.3", Name: "GLM-5.3"}})
	if sn.Models[0].ID != "glm-5.3" || sn.Models[0].DisplayName != "GLM-5.3" {
		t.Fatalf("SenseNova model = %+v", sn.Models[0])
	}
	found := false
	for _, model := range openCodeZenStaticModels().Models {
		if model.ID == "big-pickle" {
			found = true
			if model.DisplayName != "Big Pickle" {
				t.Fatalf("OpenCode Zen display name = %q", model.DisplayName)
			}
		}
	}
	if !found {
		t.Fatal("disabling provider_model_prefix did not restore the bare OpenCode Zen id")
	}
}

func TestTrimModelPrefixHandlesProviderAndAuthPrefixes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"glm-5.3", "glm-5.3"},
		{"workbuddy/glm-5.3", "glm-5.3"},
		{"workbuddy-ai/glm-5.3", "glm-5.3"},
		{"sensenova/glm-5.3", "glm-5.3"},
		{"opencode-zen-free/big-pickle", "big-pickle"},
		{"opencode-go/glm-5.3", "glm-5.3"},
		{"opencode-go-oauth/glm-5.3", "glm-5.3"},
		{"auth/workbuddy-ai/glm-5.3", "glm-5.3"},
		{"auth/sensenova/glm-5.3", "glm-5.3"},
		{"auth/opencode-zen-free/big-pickle", "big-pickle"},
		{"auth/opencode-go/glm-5.3", "glm-5.3"},
		{"auth/opencode-go-oauth/glm-5.3", "glm-5.3"},
		{"vendor/model", "model"},
		{"a/b/c", "b/c"},
		{"sensenova/vendor/model", "vendor/model"},
		{"auth/sensenova/vendor/model", "vendor/model"},
	} {
		if got := trimModelPrefix(tc.in); got != tc.want {
			t.Errorf("trimModelPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestQualifiedModelIDsResolveAtExecutors(t *testing.T) {
	resetPluginState()
	resetSenseNovaTestState(t)
	t.Cleanup(func() { _ = configure(nil) })

	wbSender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, modelsPath) {
			return jsonReply(200, `{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3","name":"GLM-5.3"}]}}`), nil
		}
		return jsonReply(http.StatusInternalServerError, `{}`), nil
	}}
	wbPayload, _ := json.Marshal(map[string]any{"model": "auth/workbuddy/glm-5.3", "messages": []map[string]any{{"role": "user", "content": "hi"}}})
	wbPlan, err := prepareRequest(pluginapi.ExecutorRequest{
		Model:       "auth/workbuddy/glm-5.3",
		Payload:     wbPayload,
		StorageJSON: testCredential(siteWorkBuddy),
	}, wbSender)
	if err != nil {
		t.Fatal(err)
	}
	var wbSent map[string]any
	if err := json.Unmarshal(wbPlan.HTTP.Body, &wbSent); err != nil {
		t.Fatal(err)
	}
	if wbPlan.Model != "glm-5.3" || wbSent["model"] != "glm-5.3" {
		t.Fatalf("WorkBuddy upstream model = %q body=%v", wbPlan.Model, wbSent["model"])
	}

	snSender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, senseNovaModelsPath) {
			return jsonReply(200, `{"data":[{"id":"glm-5.3","context_length":1048576,"max_output_length":131072,"input_modalities":["text"],"output_modalities":["text"]}]}`), nil
		}
		return jsonReply(http.StatusInternalServerError, `{}`), nil
	}}
	snPayload, _ := json.Marshal(map[string]any{"model": "auth/sensenova/glm-5.3", "messages": []map[string]any{{"role": "user", "content": "hi"}}})
	snPlan, err := prepareSenseNovaRequest(pluginapi.ExecutorRequest{
		Model:       "auth/sensenova/glm-5.3",
		Payload:     snPayload,
		StorageJSON: senseNovaTestCredential(t, "Nova Lab"),
	}, snSender)
	if err != nil {
		t.Fatal(err)
	}
	var snSent map[string]any
	if err := json.Unmarshal(snPlan.HTTP.Body, &snSent); err != nil {
		t.Fatal(err)
	}
	if snPlan.Model.Key != "glm-5.3" || snSent["model"] != "glm-5.3" {
		t.Fatalf("SenseNova upstream model = %q body=%v", snPlan.Model.Key, snSent["model"])
	}
}

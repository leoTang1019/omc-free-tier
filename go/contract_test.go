package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestRegistrationContract(t *testing.T) {
	out, err := handleMethod("plugin.register", nil)
	if err != nil {
		t.Fatal(err)
	}
	reg, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("registration = %T", out)
	}
	if reg["schema_version"] != pluginabi.SchemaVersion || pluginabi.SchemaVersion != 10 {
		t.Fatalf("schema = %v", reg["schema_version"])
	}
	meta := reg["metadata"].(pluginapi.Metadata)
	if meta.Name != "OMC Free Tier" || meta.Version != pluginVersion {
		t.Fatalf("metadata = %+v", meta)
	}
	if meta.Logo != publicAssetBaseURL+pluginLogo {
		t.Fatalf("logo = %q", meta.Logo)
	}
	if len(meta.ConfigFields) != 22 {
		t.Fatalf("config fields = %+v", meta.ConfigFields)
	}
	for _, field := range meta.ConfigFields {
		if field.Default == nil || field.Description == "" {
			t.Fatalf("field %q has no default or description", field.Name)
		}
	}
	var exclude *pluginapi.ConfigField
	var providerModelPrefix *pluginapi.ConfigField
	var disabledProviders *pluginapi.ConfigField
	var disabledModels *pluginapi.ConfigField
	var automationField *pluginapi.ConfigField
	var zenField *pluginapi.ConfigField
	var openCodeGoField *pluginapi.ConfigField
	var senseNovaField *pluginapi.ConfigField
	var modelScopeField *pluginapi.ConfigField
	var miniMaxCodeField *pluginapi.ConfigField
	var aiStudioField *pluginapi.ConfigField
	for i := range meta.ConfigFields {
		if meta.ConfigFields[i].Name == "exclude_models" {
			exclude = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "provider_model_prefix" {
			providerModelPrefix = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "disabled_providers" {
			disabledProviders = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "disabled_models" {
			disabledModels = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "automation" {
			automationField = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "opencode_zen" {
			zenField = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "opencode_go" {
			openCodeGoField = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "sensenova" {
			senseNovaField = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "modelscope" {
			modelScopeField = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "minimax_code" {
			miniMaxCodeField = &meta.ConfigFields[i]
		}
		if meta.ConfigFields[i].Name == "aistudio2api" {
			aiStudioField = &meta.ConfigFields[i]
		}
	}
	if exclude == nil || exclude.Type != pluginapi.ConfigFieldTypeArray {
		t.Fatalf("exclude_models field = %+v", exclude)
	}
	if providerModelPrefix == nil || providerModelPrefix.Type != pluginapi.ConfigFieldTypeBoolean || providerModelPrefix.Default != true {
		t.Fatalf("provider_model_prefix field = %+v", providerModelPrefix)
	}
	if disabledProviders == nil || disabledProviders.Type != pluginapi.ConfigFieldTypeArray {
		t.Fatalf("disabled_providers field = %+v", disabledProviders)
	}
	if disabledModels == nil || disabledModels.Type != pluginapi.ConfigFieldTypeArray {
		t.Fatalf("disabled_models field = %+v", disabledModels)
	}
	if automationField == nil || automationField.Type != pluginapi.ConfigFieldTypeObject {
		t.Fatalf("automation field = %+v", automationField)
	}
	if zenField == nil || zenField.Type != pluginapi.ConfigFieldTypeObject {
		t.Fatalf("opencode_zen field = %+v", zenField)
	}
	if openCodeGoField == nil || openCodeGoField.Type != pluginapi.ConfigFieldTypeObject {
		t.Fatalf("opencode_go field = %+v", openCodeGoField)
	}
	if senseNovaField == nil || senseNovaField.Type != pluginapi.ConfigFieldTypeObject {
		t.Fatalf("sensenova field = %+v", senseNovaField)
	}
	if modelScopeField == nil || modelScopeField.Type != pluginapi.ConfigFieldTypeObject {
		t.Fatalf("modelscope field = %+v", modelScopeField)
	}
	if miniMaxCodeField == nil || miniMaxCodeField.Type != pluginapi.ConfigFieldTypeObject {
		t.Fatalf("minimax_code field = %+v", miniMaxCodeField)
	}
	if aiStudioField == nil || aiStudioField.Type != pluginapi.ConfigFieldTypeObject {
		t.Fatalf("aistudio2api field = %+v", aiStudioField)
	}
	caps := reg["capabilities"].(map[string]any)
	if caps["executor_input_formats"].([]string)[0] != "openai" || caps["executor_output_formats"].([]string)[0] != "openai" {
		t.Fatalf("formats = %v", caps)
	}
	if caps["executor_model_scope"] != "oauth" {
		t.Fatalf("scope = %v", caps["executor_model_scope"])
	}
}

func TestAuthIdentifierPublishesOAuthEntries(t *testing.T) {
	out, err := handleMethod("auth.identifier", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := out.(map[string]any)
	if got["identifier"] != credentialProvider {
		t.Fatalf("identifier = %v", got)
	}
	providers := got["credential_providers"].([]string)
	if !reflect.DeepEqual(providers, []string{credentialProvider, senseNovaProvider, modelScopeProvider, "opencode-zen-free", "opencode-go", miniMaxCodeProvider, aiStudioProvider, "aistudio", "google-aistudio"}) {
		t.Fatalf("credential_providers = %v", providers)
	}
	ids := got["identifiers"].([]string)
	if !reflect.DeepEqual(ids, []string{siteWorkBuddy, siteWorkBuddyAI, "opencode-zen-free", "opencode-go", miniMaxCodeProvider, miniMaxCodeGlobalEntry, aiStudioProvider}) {
		t.Fatalf("identifiers = %v", ids)
	}
	entries := got["entries"].([]pluginapi.AuthProviderEntry)
	if len(entries) != 7 {
		t.Fatalf("entries = %v", entries)
	}
	if entries[0].Identifier != siteWorkBuddy || entries[0].Name != "WorkBuddy" || entries[1].Name != "WorkBuddy AI" || entries[2].Name != "OpenCode Zen Free" || entries[3].Identifier != "opencode-go" || entries[3].Name != "OpenCode Go" || entries[4].Name != "MiniMax Code" || entries[5].Name != "MiniMax Code Global" || entries[6].Identifier != aiStudioProvider || entries[6].Name != aiStudioDisplayName {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Logo == entries[1].Logo || entries[0].Logo == entries[2].Logo || entries[0].Logo == entries[3].Logo || entries[2].Logo == entries[3].Logo || entries[6].Logo == entries[0].Logo || entries[6].Logo == entries[2].Logo || entries[6].Logo == entries[3].Logo || entries[6].Logo == entries[4].Logo {
		t.Fatal("OAuth entries share one logo")
	}
	if entries[0].Logo != publicAssetBaseURL+"workbuddy.svg" || entries[1].Logo != publicAssetBaseURL+"codebuddy-color.svg" || entries[2].Logo != publicAssetBaseURL+"zen.png" || entries[3].Logo != publicAssetBaseURL+"opencode-go.png" || entries[4].Logo != publicAssetBaseURL+"minimax.png" || entries[5].Logo != publicAssetBaseURL+"minimax.png" || entries[6].Logo != publicAssetBaseURL+"aistudio.svg" {
		t.Fatalf("logos = %q %q %q %q %q", entries[0].Logo, entries[1].Logo, entries[2].Logo, entries[3].Logo, entries[6].Logo)
	}
	for _, method := range []string{"executor.identifier", "quota.identifier"} {
		out, err := handleMethod(method, nil)
		if err != nil {
			t.Fatal(err)
		}
		if out.(map[string]string)["identifier"] != senseNovaProvider {
			t.Fatalf("%s = %v", method, out)
		}
	}
}

func TestParseAuthReadsPersistedFile(t *testing.T) {
	raw := map[string]any{
		"type":            "workbuddy",
		"site":            siteWorkBuddyAI,
		"access":          "at",
		"refresh":         "rt",
		"expires":         1900000000000,
		"uid":             "u-1",
		"name":            "Ada",
		"enterprise_id":   "ent-1",
		"enterprise_name": "Acme",
		"oauth_provider":  siteWorkBuddyAI,
	}
	body, _ := json.Marshal(raw)
	req, _ := json.Marshal(pluginapi.AuthParseRequest{Provider: siteWorkBuddyAI, FileName: "workbuddy-x.json", RawJSON: body})
	out, err := handleMethod("auth.parse", req)
	if err != nil {
		t.Fatal(err)
	}
	resp := out.(pluginapi.AuthParseResponse)
	if !resp.Handled || resp.Auth.Provider != credentialProvider {
		t.Fatalf("parse = %+v", resp)
	}
	if resp.Auth.Metadata["oauth_provider"] != siteWorkBuddyAI {
		t.Fatalf("auth = %+v", resp.Auth)
	}
	if resp.Auth.Label != "Ada · Acme" {
		t.Fatalf("label = %q", resp.Auth.Label)
	}
	if resp.Auth.ID != "workbuddy-x.json" || resp.Auth.FileName != "workbuddy-x.json" {
		t.Fatalf("identity = %q %q", resp.Auth.ID, resp.Auth.FileName)
	}
}

// The management API writes fields such as note next to the credential, and CPA
// rebuilds the runtime auth from parseAuth's metadata on every reload. A parser
// that republishes identity keys alone makes those writes read back as
// unpersisted (the console reports "CPA did not persist note").
func TestParseAuthPreservesManagementFields(t *testing.T) {
	persisted := map[string]any{
		"type":            "workbuddy",
		"site":            siteWorkBuddyAI,
		"access":          "at",
		"refresh":         "rt",
		"expires":         1900000000000,
		"uid":             "u-1",
		"name":            "Ada",
		"enterprise_id":   "ent-1",
		"enterprise_name": "Acme",
		"email":           "dev@example.test",
		"oauth_provider":  "stale-entry",
		"note":            "work account",
		"prefix":          "w",
		"priority":        7,
		"weight":          3,
		"proxy_url":       "http://proxy.test:8080",
		"disable_cooling": true,
		"websockets":      false,
		"using_api":       true,
		"expired":         "2030-01-01T00:00:00Z",
		"request_retry":   2,
		"headers":         map[string]any{"X-Test": "1"},
		"excluded_models": []any{"m1"},
		"model_aliases":   []any{map[string]any{"name": "m", "alias": "a"}},
	}
	body, err := json.Marshal(persisted)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(body, &want); err != nil {
		t.Fatal(err)
	}
	credentialKeys := map[string]bool{"site": true, "access": true, "refresh": true, "expires": true, "uid": true, "name": true, "enterprise_id": true, "enterprise_name": true}
	resp := parseAuth(pluginapi.AuthParseRequest{Provider: siteWorkBuddyAI, FileName: "workbuddy-x.json", RawJSON: body})
	if !resp.Handled {
		t.Fatal("credential not recognized")
	}
	for key, expected := range want {
		switch key {
		case "type", "email", "oauth_provider":
			continue
		}
		if credentialKeys[key] {
			continue
		}
		if got := resp.Auth.Metadata[key]; !reflect.DeepEqual(got, expected) {
			t.Fatalf("metadata[%q] = %#v, want %#v", key, got, expected)
		}
	}
	if got := resp.Auth.Metadata["type"]; got != credentialProvider {
		t.Fatalf("type = %#v", got)
	}
	if got := resp.Auth.Metadata["email"]; got != want["email"] {
		t.Fatalf("email = %#v", got)
	}
	if got := resp.Auth.Metadata["oauth_provider"]; got != siteWorkBuddyAI {
		t.Fatalf("oauth_provider = %#v", got)
	}
	for key := range credentialKeys {
		if _, ok := resp.Auth.Metadata[key]; ok {
			t.Fatalf("metadata[%q] echoed the credential; a stale copy would overwrite refreshed storage", key)
		}
	}
	if string(resp.Auth.StorageJSON) != string(body) {
		t.Fatal("storage did not round-trip the auth file")
	}
}

func TestParseAuthRejectsForeignFiles(t *testing.T) {
	cases := []string{
		`{"type":"qoder","site":"workbuddy","uid":"u","access":"a"}`,
		`{"type":"workbuddy","site":"elsewhere","uid":"u","access":"a"}`,
		`{"type":"workbuddy","site":"workbuddy","uid":"u"}`,
		`{"type":"workbuddy","site":"workbuddy","access":"a"}`,
	}
	for _, body := range cases {
		req, _ := json.Marshal(pluginapi.AuthParseRequest{RawJSON: []byte(body)})
		out, err := handleMethod("auth.parse", req)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if out.(pluginapi.AuthParseResponse).Handled {
			t.Fatalf("%s was accepted", body)
		}
	}
	req, _ := json.Marshal(pluginapi.AuthParseRequest{Provider: "qoder", RawJSON: []byte(`{"type":"workbuddy","site":"workbuddy","uid":"u","access":"a"}`)})
	out, err := handleMethod("auth.parse", req)
	if err != nil {
		t.Fatal(err)
	}
	if out.(pluginapi.AuthParseResponse).Handled {
		t.Fatal("a qoder login entry claimed a WorkBuddy auth file")
	}
}

func TestManagementServesPublishedBytes(t *testing.T) {
	for name, contentType := range map[string]string{"logo.png": "image/png", "workbuddy.svg": "image/svg+xml", "codebuddy-color.svg": "image/svg+xml", "zen.png": "image/png", "opencode-go.png": "image/png", "sensenova.png": "image/png", "modelscope.svg": "image/svg+xml", "minimax.png": "image/png", "aistudio.svg": "image/svg+xml"} {
		want, err := os.ReadFile("../assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := handleMethod("management.handle", mustJSON(t, map[string]any{
			"Method": http.MethodGet,
			"Path":   resourcePrefix + "/" + name,
		}))
		if err != nil {
			t.Fatal(err)
		}
		got := resp.(pluginapi.ManagementResponse)
		if got.StatusCode != http.StatusOK || !bytes.Equal(got.Body, want) {
			t.Fatalf("%s: status %d, %d bytes", name, got.StatusCode, len(got.Body))
		}
		if got.Headers.Get("Content-Type") != contentType || got.Headers.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s headers = %v", name, got.Headers)
		}
	}
	resp, _ := handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodGet, "Path": omcResourcePath}))
	descriptor := resp.(pluginapi.ManagementResponse)
	if descriptor.Headers.Get("Content-Type") != "application/json; charset=utf-8" || string(descriptor.Body) != omcDescriptorJSON {
		t.Fatal("the declaration is not served as the bytes the plugin embeds")
	}
	var document map[string]any
	if err := json.Unmarshal(descriptor.Body, &document); err != nil {
		t.Fatal(err)
	}
	if document["plugin_id"] != pluginStoreID || document["plugin_version"] != pluginVersion {
		t.Fatalf("declaration = %v", document)
	}
	for _, tc := range []struct {
		path        string
		want        []byte
		contentType string
	}{
		{automationPagePath, automationPageHTML, "text/html; charset=utf-8"},
		{automationCSSPath, automationPageCSS, "text/css; charset=utf-8"},
		{automationJSPath, automationPageJS, "application/javascript; charset=utf-8"},
	} {
		resp, err := handleMethod("management.handle", mustJSON(t, map[string]any{
			"Method": http.MethodGet,
			"Path":   tc.path,
		}))
		if err != nil {
			t.Fatal(err)
		}
		got := resp.(pluginapi.ManagementResponse)
		if got.StatusCode != http.StatusOK || !bytes.Equal(got.Body, tc.want) || got.Headers.Get("Content-Type") != tc.contentType {
			t.Fatalf("%s: status=%d type=%q bytes=%d", tc.path, got.StatusCode, got.Headers.Get("Content-Type"), len(got.Body))
		}
		if tc.path == automationPagePath {
			csp := got.Headers.Get("Content-Security-Policy")
			if !bytes.Contains([]byte(csp), []byte("script-src 'self'")) || !bytes.Contains([]byte(csp), []byte("connect-src 'self'")) {
				t.Fatalf("automation page CSP = %q", csp)
			}
		}
	}
	registered, err := handleMethod("management.register", nil)
	if err != nil {
		t.Fatal(err)
	}
	resources := registered.(map[string]any)["resources"].([]map[string]any)
	foundMenu := false
	for _, resource := range resources {
		if resource["path"] == "/automation" {
			foundMenu = resource["menu"] == "OMC Free Tier 控制台"
		}
	}
	if !foundMenu {
		t.Fatalf("management.register resources = %+v", resources)
	}
}

func TestManagementConsoleAuthenticatesManagementRequests(t *testing.T) {
	page := string(automationPageHTML)
	for _, want := range []string{`id="keyGate"`, `id="keyForm"`, `id="keyInput"`, `id="appContent" hidden`} {
		if !strings.Contains(page, want) {
			t.Fatalf("management page missing %q", want)
		}
	}
	script := string(automationPageJS)
	for _, want := range []string{
		`var PANEL_STORE_KEY = "cli-proxy-auth";`,
		`var OBF_SEED = "cli-proxy-api-webui::secure-storage";`,
		`window.parent.localStorage`,
		`headers["Authorization"] = "Bearer " + key;`,
		`showGate(`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("management script missing %q", want)
		}
	}
}

func TestManagementConsoleModelNavigationTargetsModelsView(t *testing.T) {
	script := string(automationPageJS)
	if strings.Contains(script, `else if (view === "models") navigateRoute(routeFromState());`) {
		t.Fatal("model navigation reuses the current view route instead of targeting the models view")
	}
	if !strings.Contains(script, `else if (view === "models") navigateRoute(modelRouteFromState());`) {
		t.Fatal("model navigation does not target the models route")
	}
	start := strings.Index(script, "function modelRouteFromState() {")
	if start < 0 {
		t.Fatal("missing modelRouteFromState helper")
	}
	end := strings.Index(script[start:], "function routeFromState()")
	if end < 0 {
		t.Fatal("unterminated modelRouteFromState helper")
	}
	if body := script[start : start+end]; !strings.Contains(body, `view: "models"`) {
		t.Fatalf("modelRouteFromState does not select the models view:\n%s", body)
	}
}

func TestManagementConsoleModelSelectionAndKeepControls(t *testing.T) {
	page := string(automationPageHTML)
	for _, want := range []string{
		`id="btnKeepSelected"`,
		`id="btnDisableSelected"`,
		`id="btnEnableSelected"`,
		`id="btnTestSelected"`,
		`复选框用于批量启用、停用、测试或仅保留`,
		`模型开关与批量操作均立即生效`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("management page missing model selection control %q", want)
		}
	}
	for _, stale := range []string{
		`id="btnSaveModels"`,
		`id="btnReloadModels"`,
		`id="modelDirtyBar"`,
		`所有修改保存后生效`,
	} {
		if strings.Contains(page, stale) {
			t.Fatalf("management page still requires a second model save confirmation: %q", stale)
		}
	}
	script := string(automationPageJS)
	for _, want := range []string{
		`function keepOnlyPlan(providerId, selectedModels)`,
		`function keepProviderModels(providerId, selectedModels)`,
		`function keepSelectedModels()`,
		`function enableSelectedModels()`,
		`function disableSelectedModels()`,
		`function undoLastModelAction()`,
		`function commitModelDraft(nextDraft, message, undoMessage)`,
		`patchPluginConfig(modelConfigPatch(nextDraft))`,
		`void commitModelDraft(nextDraft,`,
		`pruneModelSelection();`,
		`其中 " + hiddenSelected + " 个不在当前结果`,
		`仅保留所选只能在单个厂商内使用`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("management script missing model selection behavior %q", want)
		}
	}
	for _, stale := range []string{
		`bulkSetProviderModels(`,
		`参加批量测试`,
		`启用当前结果（`,
		`停用当前结果（`,
		`finishModelMutation(`,
		`saveModels(`,
		`reloadModelDraft`,
		`尚未保存`,
	} {
		if strings.Contains(script, stale) {
			t.Fatalf("management script still contains retired model selection behavior %q", stale)
		}
	}
}

func TestManagementRejectsWritesAndUnknownPaths(t *testing.T) {
	resp, _ := handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodPost, "Path": resourcePrefix + "/workbuddy.svg"}))
	if got := resp.(pluginapi.ManagementResponse); got.StatusCode != http.StatusMethodNotAllowed || got.Headers.Get("Allow") != http.MethodGet {
		t.Fatalf("write = %+v", got)
	}
	resp, _ = handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodGet, "Path": resourcePrefix + "/other.svg"}))
	if got := resp.(pluginapi.ManagementResponse); got.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown path = %+v", got)
	}
	resp, _ = handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodPost, "Path": automationPagePath}))
	if got := resp.(pluginapi.ManagementResponse); got.StatusCode != http.StatusMethodNotAllowed || got.Headers.Get("Allow") != http.MethodGet {
		t.Fatalf("automation page write = %+v", got)
	}
}

func TestEmbeddedAssetsMatchPublishedOnes(t *testing.T) {
	// The declaration is authored where the plugin embeds it; the three marks are
	// published from assets/ and embedded from go/assets/.
	for _, name := range []string{"logo.png", "workbuddy.svg", "codebuddy-color.svg", "zen.png", "opencode-go.png", "sensenova.png", "modelscope.svg", "minimax.png", "aistudio.svg", "automation-ui.html", "automation-ui.js"} {
		published, err := os.ReadFile("../assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		embedded, err := os.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(published, embedded) {
			t.Fatalf("%s differs between assets/ and go/assets/", name)
		}
	}
}

func TestConfigurationValidation(t *testing.T) {
	valid := []string{
		"",
		"site: workbuddy-ai",
		"site: workbuddy\nmax_concurrency: 5",
		"app_version: 5.10.0\ncli_version: 2.200.0",
		"intl_max_concurrency: 2\nintl_app_version: 5.12.4\nintl_cli_version: 2.181.0",
		"risk_control:\n  enabled: true\n  max_global_concurrency: 4\n  max_rpm: 20\n  max_tpm: 120000\n  jitter_milliseconds: 1000",
		"provider_model_prefix: false",
		"opencode_zen:\n  max_concurrency: 4\n  opencode_version: 2.2.6",
		"opencode_go:\n  max_concurrency: 4\n  session_id: cpa-test\n  plan: go-plus",
		"sensenova:\n  max_concurrency: 2\n  base_url: https://token.sensenova.cn/v1",
		"modelscope:\n  max_concurrency: 2\n  base_url: https://api-inference.modelscope.cn/v1\n  exclude_models: [Qwen/Qwen3.5-27B]",
		"minimax_code:\n  max_concurrency: 2\n  region: global\n  exclude_models: [MiniMax-M2.7]",
	}
	for _, raw := range valid {
		if err := configure([]byte(raw)); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
	}
	invalid := []string{
		"site: qoder",
		"max_concurrency: 0",
		"max_concurrency: 101",
		"intl_max_concurrency: 0",
		"risk_control:\n  max_global_concurrency: 0",
		"risk_control:\n  max_rpm: -1",
		"risk_control:\n  max_tpm: -1",
		"risk_control:\n  jitter_milliseconds: 60001",
		"app_version: \"\"",
		"cli_version: 2.165.0 ; rm -rf /",
		"provider_model_prefix: maybe",
		"opencode_zen:\n  max_concurrency: 0",
		"opencode_go:\n  max_concurrency: 0",
		"opencode_go:\n  plan: enterprise",
		"opencode_go:\n  base_url: ftp://example.test",
		"sensenova:\n  max_concurrency: 0",
		"sensenova:\n  base_url: ftp://token.sensenova.cn/v1",
		"modelscope:\n  max_concurrency: 0",
		"modelscope:\n  base_url: ftp://api-inference.modelscope.cn/v1",
		"modelscope:\n  exclude_models: [\"not a model\"]",
		"modelscope:\n  exclude_models: [a/b/c]",
		"disabled_models: [modelscope:not a model]",
		"minimax_code:\n  max_concurrency: 0",
		"minimax_code:\n  region: moon",
		"minimax_code:\n  base_url: ftp://example.test",
	}
	for _, raw := range invalid {
		if err := configure([]byte(raw)); err == nil {
			t.Fatalf("%q was accepted", raw)
		}
	}
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

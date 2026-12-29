package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type testCredentialSource struct {
	mu    sync.Mutex
	creds []automation.Credential
	raws  map[string][]byte
	saved int
}

func (s *testCredentialSource) List(context.Context) ([]automation.Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]automation.Credential, 0, len(s.creds))
	for _, cred := range s.creds {
		if raw, ok := s.raws[cred.Key()]; ok {
			cred.Raw = append([]byte(nil), raw...)
		}
		out = append(out, cred)
	}
	return out, nil
}

func (s *testCredentialSource) Load(_ context.Context, cred automation.Credential) (automation.Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if raw, ok := s.raws[cred.Key()]; ok {
		cred.Raw = append([]byte(nil), raw...)
	}
	return cred, nil
}

func (s *testCredentialSource) Save(_ context.Context, cred automation.Credential, raw []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved++
	s.raws[cred.Key()] = append([]byte(nil), raw...)
	return nil
}

func resetAutomationGlobals(t *testing.T) {
	t.Helper()
	stopAutomationEngine()
	automationMu.Lock()
	oldSource := automationCredentialSource
	oldOptions := automationEngineOptions
	automationEngine = nil
	automationMu.Unlock()
	oldAuthDir := knownAuthDir()
	t.Cleanup(func() {
		stopAutomationEngine()
		automationMu.Lock()
		automationEngine = nil
		automationCredentialSource = oldSource
		automationEngineOptions = oldOptions
		automationMu.Unlock()
		authDirState.Lock()
		authDirState.dir = oldAuthDir
		authDirState.Unlock()
		_ = configure(nil)
	})
}

func TestAutomationConfigResolutionAndValidation(t *testing.T) {
	resetAutomationGlobals(t)
	defer func() { _ = configure(nil) }()
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	cfg := getConfig().automationResolved
	if cfg.Enabled || cfg.Timezone != "Asia/Shanghai" || !cfg.RunOnStart || cfg.AccountDelay != 2*time.Second {
		t.Fatalf("default automation config = %+v", cfg)
	}
	wb := cfg.Providers["workbuddy"]
	if len(wb.Jobs) != 3 || wb.Jobs["checkin"].At[0] != "08:40,20:40" || wb.Jobs["tasks"].At[0] != "09:10" || wb.Jobs["growth"].At[0] != "09:40" {
		t.Fatalf("default workbuddy jobs = %+v", wb.Jobs)
	}
	raw := `
automation:
  enabled: false
  timezone: UTC
  run_on_start: false
  account_delay: 500ms
  providers:
    workbuddy:
      jobs:
        checkin:
          enabled: false
          at: ["07:30", "19:30"]
        tasks:
          at: 10:00
        growth:
          interval: 6h
    future:
      enabled: false
      jobs:
        daily:
          at: "06:00"
`
	if err := configure([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	cfg = getConfig().automationResolved
	if cfg.Enabled || cfg.Timezone != "UTC" || cfg.RunOnStart || cfg.AccountDelay != 500*time.Millisecond {
		t.Fatalf("resolved automation = %+v", cfg)
	}
	wb = cfg.Providers["workbuddy"]
	if wb.Jobs["checkin"].Enabled == nil || *wb.Jobs["checkin"].Enabled || len(wb.Jobs["checkin"].At) != 2 || wb.Jobs["checkin"].At[1] != "19:30" {
		t.Fatalf("checkin override = %+v", wb.Jobs["checkin"])
	}
	if wb.Jobs["tasks"].At[0] != "10:00" || wb.Jobs["growth"].Interval != 6*time.Hour {
		t.Fatalf("overrides = %+v", wb.Jobs)
	}
	future := cfg.Providers["future"]
	if future.Enabled == nil || *future.Enabled || future.Jobs["daily"].At[0] != "06:00" {
		t.Fatalf("future provider config = %+v", future)
	}

	invalid := []string{
		"automation:\n  timezone: Mars/Olympus\n",
		"automation:\n  account_delay: -1s\n",
		"automation:\n  account_delay: 2m\n",
		"automation:\n  account_delay: nope\n",
		"automation:\n  providers:\n    workbuddy:\n      jobs:\n        checkin:\n          at: \"25:00\"\n",
		"automation:\n  providers:\n    workbuddy:\n      jobs:\n        checkin:\n          at: \"8:5\"\n",
		"automation:\n  providers:\n    workbuddy:\n      jobs:\n        growth:\n          interval: 0s\n",
		"automation:\n  providers:\n    future:\n      jobs:\n        daily:\n          enabled: true\n",
	}
	for _, bad := range invalid {
		if err := configure([]byte(bad)); err == nil {
			t.Fatalf("invalid config accepted:\n%s", bad)
		}
	}
}

func TestManagementRoutesAndManualRun(t *testing.T) {
	resetAutomationGlobals(t)
	defer func() { _ = configure(nil) }()
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	transport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		if req.Method == "POST" && req.Host == "www.codebuddy.cn" && req.Path == wbCheckinStatusPath {
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":true,"streak_days":4}}`
		}
		t.Errorf("unexpected request %s %s %s", req.Method, req.Host, req.Path)
		return 500, `{}`
	}}
	source := &testCredentialSource{raws: map[string][]byte{
		"workbuddy:a1.json": raw,
	}}
	source.creds = []automation.Credential{{
		Provider: credentialProvider, AuthID: "a1.json", AuthIndex: "idx-1", Name: "a1.json", Label: "Ada", Type: credentialProvider,
	}}
	automationMu.Lock()
	automationCredentialSource = source
	automationEngineOptions = automation.Options{
		HTTPClient:      &http.Client{Transport: transport},
		Now:             func() time.Time { return now },
		Logger:          func(string, string, ...any) {},
		DefaultStateDir: t.TempDir(),
	}
	automationMu.Unlock()

	out, err := handleMethod("management.register", nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := out.(map[string]any)
	routes := reg["routes"].([]map[string]any)
	if len(routes) != 10 || routes[0]["method"] != "GET" || routes[0]["path"] != "/plugins/"+pluginStoreID+"/automation" {
		t.Fatalf("routes = %+v", routes)
	}
	if routes[1]["method"] != "POST" || routes[1]["path"] != "/plugins/"+pluginStoreID+"/automation/run" {
		t.Fatalf("run route = %+v", routes[1])
	}
	if routes[2]["method"] != "POST" || routes[2]["path"] != "/plugins/"+pluginStoreID+"/sensenova/accounts" {
		t.Fatalf("SenseNova account route = %+v", routes[2])
	}
	if routes[3]["method"] != "POST" || routes[3]["path"] != "/plugins/"+pluginStoreID+"/modelscope/accounts" {
		t.Fatalf("ModelScope account route = %+v", routes[3])
	}
	if routes[4]["method"] != "POST" || routes[4]["path"] != "/plugins/"+pluginStoreID+"/opencode-go/accounts" {
		t.Fatalf("OpenCode Go account route = %+v", routes[4])
	}
	if routes[5]["method"] != "GET" || routes[5]["path"] != "/plugins/"+pluginStoreID+"/models" {
		t.Fatalf("console models route = %+v", routes[5])
	}
	if routes[6]["method"] != "POST" || routes[6]["path"] != "/plugins/"+pluginStoreID+"/models/test" {
		t.Fatalf("console model self-test route = %+v", routes[6])
	}

	res, err := handleMethod("management.handle", mustJSON(t, map[string]any{
		"Method": http.MethodGet,
		"Path":   automationManagementPrefix,
	}))
	if err != nil {
		t.Fatal(err)
	}
	statusResp := res.(pluginapi.ManagementResponse)
	if statusResp.StatusCode != http.StatusOK {
		t.Fatalf("status code = %d body=%s", statusResp.StatusCode, statusResp.Body)
	}
	var status automation.Status
	if err := json.Unmarshal(statusResp.Body, &status); err != nil {
		t.Fatal(err)
	}
	if status.Enabled || status.LoopRunning || len(status.Providers) != 1 || status.Providers[0].ID != credentialProvider || len(status.Accounts) != 1 || status.Accounts[0].Label != "Ada" {
		t.Fatalf("status = %+v", status)
	}
	if status.Providers[0].Jobs[0].Schedule == "" || status.Accounts[0].Jobs[wbJobCheckin].Schedule == "" {
		t.Fatalf("missing schedules in status: %+v", status)
	}

	runBody := []byte(`{"provider":"workbuddy","job":"checkin","account":"Ada"}`)
	res, err = handleMethod("management.handle", mustJSON(t, map[string]any{
		"Method": http.MethodPost,
		"Path":   automationManagementPrefix + "/run",
		"Body":   runBody,
	}))
	if err != nil {
		t.Fatal(err)
	}
	runResp := res.(pluginapi.ManagementResponse)
	if runResp.StatusCode != http.StatusOK {
		t.Fatalf("run status = %d body=%s", runResp.StatusCode, runResp.Body)
	}
	var runOut struct {
		OK      bool                 `json:"ok"`
		Count   int                  `json:"count"`
		Results []automation.Outcome `json:"results"`
	}
	if err := json.Unmarshal(runResp.Body, &runOut); err != nil {
		t.Fatal(err)
	}
	if !runOut.OK || runOut.Count != 1 || len(runOut.Results) != 1 || runOut.Results[0].Status != automation.StatusSkipped {
		t.Fatalf("run response = %s", runResp.Body)
	}
	if !strings.Contains(runOut.Results[0].Summary, "今日已签到") {
		t.Fatalf("run summary = %q", runOut.Results[0].Summary)
	}

	// Method and payload validation.
	res, _ = handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodGet, "Path": automationManagementPrefix + "/run"}))
	if res.(pluginapi.ManagementResponse).StatusCode != http.StatusMethodNotAllowed {
		t.Fatal("GET /run should be 405")
	}
	res, _ = handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodPost, "Path": automationManagementPrefix, "Body": []byte("{}")}))
	if res.(pluginapi.ManagementResponse).StatusCode != http.StatusMethodNotAllowed {
		t.Fatal("POST /automation should be 405")
	}
	res, _ = handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodPost, "Path": automationManagementPrefix + "/run", "Body": []byte("{bad")}))
	if res.(pluginapi.ManagementResponse).StatusCode != http.StatusBadRequest {
		t.Fatal("invalid JSON should be 400")
	}
	res, _ = handleMethod("management.handle", mustJSON(t, map[string]any{"Method": http.MethodPost, "Path": automationManagementPrefix + "/run", "Body": []byte(`{"provider":"workbuddy","job":"nope"}`)}))
	if res.(pluginapi.ManagementResponse).StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown job status = %d body=%s", res.(pluginapi.ManagementResponse).StatusCode, res.(pluginapi.ManagementResponse).Body)
	}
}

func TestHostCredentialSourceDiskFallback(t *testing.T) {
	resetAutomationGlobals(t)
	dir := t.TempDir()
	setAuthDir(dir)
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", time.Now().Add(time.Hour), nil)
	if err := os.WriteFile(filepath.Join(dir, "workbuddy-a.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated.json"), []byte(`{"hello":"world"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err := (hostCredentialSource{}).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 1 || creds[0].Name != "workbuddy-a.json" || creds[0].Provider != credentialProvider {
		t.Fatalf("disk creds = %+v", creds)
	}
	loaded, err := (hostCredentialSource{}).Load(context.Background(), creds[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(loaded.Raw) != string(raw) {
		t.Fatal("disk load did not return file bytes")
	}
	updated := []byte(`{"type":"workbuddy","site":"workbuddy","access":"new","refresh":"rt","uid":"u-1"}`)
	if err := (hostCredentialSource{}).Save(context.Background(), loaded, updated); err != nil {
		t.Fatal(err)
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, "workbuddy-a.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != string(updated) {
		t.Fatalf("saved bytes = %s", onDisk)
	}
	if info, _ := os.Stat(filepath.Join(dir, "workbuddy-a.json")); info.Mode().Perm() != 0o600 {
		t.Fatalf("saved auth file mode = %o", info.Mode().Perm())
	}
}

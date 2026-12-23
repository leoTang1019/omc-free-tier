package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestModelWindowQuotaRecordAndParking(t *testing.T) {
	resetPluginState()
	defer resetPluginState()
	c := testAccount(t)
	future := time.Now().Add(2 * time.Hour).Unix()
	sse := fmt.Sprintf("data: {\"id\":\"x\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1,\"total_tokens\":6,\"quota\":{\"model\":\"glm-5.3\",\"percent\":95,\"reset_at\":\"%d\"}}}\n\ndata: [DONE]\n\n", future)
	payload, _, err := (upstreamResponse{credential: c, model: "glm-5.3", status: 200}).aggregateStream([]byte(sse))
	if err != nil || !strings.Contains(string(payload), `"content":"ok"`) {
		t.Fatalf("aggregate = %s, %v", payload, err)
	}
	// Default threshold 0 never parks.
	if _, _, parked := parkedModelWindow(c, "glm-5.3", 0, time.Now()); parked {
		t.Fatal("window parked while threshold=0")
	}
	if _, _, parked := parkedModelWindow(c, "glm-5.3", 90, time.Now()); !parked {
		t.Fatal("expected model window parking above 90%")
	}
	if _, _, parked := parkedModelWindow(c, "other-model", 90, time.Now()); parked {
		t.Fatal("parking leaked to another model")
	}

	if err := configure([]byte("model_quota_skip_percent: 90\n")); err != nil {
		t.Fatal(err)
	}
	base := &fakeSender{}
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	_, err = execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: testCredential(siteWorkBuddy)}, base)
	var detail *pluginabi.Error
	if !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeTransientRateLimit || detail.HTTPStatus != 429 || detail.CredentialScoped || detail.RetryAfterSeconds <= 0 {
		t.Fatalf("parked execute error = %#v", err)
	}
	if base.count() != 0 {
		t.Fatalf("parked request still reached upstream %d times", base.count())
	}

	// Stream pump also records usage.quota on non-measurement and standalone usage frames.
	c2 := c
	c2.UID = "window-stream-user"
	p := streamPump{reply: upstreamResponse{credential: c2, model: "glm-5.3", status: 200}}
	oldEmit := emitStreamFrame
	defer func() { emitStreamFrame = oldEmit }()
	emitStreamFrame = func(string, []byte, []usageMeasurement) error { return nil }
	frames := p.buffer.push([]byte(fmt.Sprintf("data: {\"type\":\"usage\",\"usage\":{\"credit\":0.01,\"quota\":{\"percent\":92,\"reset_at\":%d}}}\n\n", future)))
	if !p.deliver(frames) {
		t.Fatal("deliver stopped")
	}
	if _, _, parked := parkedModelWindow(c2, "glm-5.3", 90, time.Now()); !parked {
		t.Fatal("streaming standalone usage.quota was not recorded")
	}

	if err := configure([]byte("model_quota_skip_percent: 101\n")); err == nil {
		t.Fatal("model_quota_skip_percent 101 accepted")
	}
}

func TestPaidVariantParsingAndConsoleMetadata(t *testing.T) {
	body := `{"agents":[{"name":"cli","models":["deepseek-v4.1-flash"]}],
		"productFeaturesConfig":{"ModelRateLimitCap":{"lines":[{"freeId":"deepseek-v4.1-flash","paidId":"deepseek-v4.1-flash-sg"}]}},
		"models":[
			{"id":"deepseek-v4.1-flash","name":"DeepSeek-V4.1-Flash","maxInputTokens":128000,"maxOutputTokens":8192},
			{"id":"deepseek-v4.1-flash-sg","name":"DeepSeek-V4.1-Flash","maxInputTokens":128000,"maxOutputTokens":8192}
		]}`
	models, err := parseConfig([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var paid *workbuddyModel
	for i := range models {
		if models[i].Key == "deepseek-v4.1-flash-sg" {
			paid = &models[i]
		}
	}
	if paid == nil || paid.PaidVariantOf != "deepseek-v4.1-flash" {
		t.Fatalf("paid variant missing from parseConfig: %+v", models)
	}
	if !strings.Contains(modelInfo(*paid).Description, "deepseek-v4.1-flash") {
		t.Fatalf("modelInfo description missing paid variant info: %+v", modelInfo(*paid))
	}

	listingCache.Lock()
	if listingCache.entries == nil {
		listingCache.entries = map[string]listingCacheEntry{}
	}
	listingCache.entries["paid-test"] = listingCacheEntry{at: time.Now(), site: siteWorkBuddy, models: models}
	listingCache.Unlock()
	prov := consoleWorkBuddyProvider(siteWorkBuddy, "WorkBuddy")
	found := false
	for _, m := range prov.Models {
		if m.ID == "deepseek-v4.1-flash-sg" && m.PaidVariantOf == "deepseek-v4.1-flash" {
			found = true
		}
	}
	if !found {
		t.Fatal("console models did not expose paid_variant_of")
	}
}

func TestCatalogSnapshotDiffDigest(t *testing.T) {
	resetCatalogWatch()
	defer resetCatalogWatch()
	s1 := []workbuddyModel{{Key: "glm-a", Context: 128000, Output: 8192, Efforts: []string{"high"}}, {Key: "glm-old", Context: 64000}}
	recordCatalogSnapshot(siteWorkBuddy, s1)
	if len(catalogChangesList()) != 0 {
		t.Fatal("baseline snapshot produced changes")
	}
	recordCatalogSnapshot(siteWorkBuddy, s1)
	if len(catalogChangesList()) != 0 {
		t.Fatal("unchanged snapshot produced changes")
	}
	s2 := []workbuddyModel{{Key: "glm-a", Context: 256000, Output: 8192, Efforts: []string{"high", "low"}}, {Key: "glm-new", Context: 128000}}
	recordCatalogSnapshot(siteWorkBuddy, s2)
	events := catalogChangesList()
	kinds := map[string]string{}
	for _, ev := range events {
		kinds[ev.Kind+":"+ev.Model] = ev.Detail
	}
	if _, ok := kinds["added:glm-new"]; !ok {
		t.Fatalf("missing added event: %#v", events)
	}
	if _, ok := kinds["removed:glm-old"]; !ok {
		t.Fatalf("missing removed event: %#v", events)
	}
	if detail, ok := kinds["changed:glm-a"]; !ok || !strings.Contains(detail, "context 128000 -> 256000") {
		t.Fatalf("missing context change detail: %#v", events)
	}
}

func TestModelBusyBatchesHeadersCacheAnd404(t *testing.T) {
	resetModelBusyCache()
	defer resetModelBusyCache()
	oldList, oldLoad := selfTestCredentials, selfTestLoadCredential
	defer func() { selfTestCredentials, selfTestLoadCredential = oldList, oldLoad }()

	rawCN := testCredential(siteWorkBuddy)
	selfTestCredentials = func() ([]automation.Credential, error) {
		return []automation.Credential{
			{Provider: "workbuddy", AuthID: "cn.json", Label: "CN"},
			{Provider: "workbuddy", AuthID: "gl.json", Label: "GL"},
		}, nil
	}
	selfTestLoadCredential = func(c automation.Credential) (automation.Credential, error) {
		if c.AuthID == "cn.json" {
			c.Raw = rawCN
		} else {
			c.Raw = testCredential(siteWorkBuddyAI)
		}
		return c, nil
	}

	var batchSizes []int
	var lastHeaders http.Header
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		lastHeaders = req.Headers.Clone()
		var body struct {
			Models []string `json:"models"`
		}
		_ = json.Unmarshal(req.Body, &body)
		batchSizes = append(batchSizes, len(body.Models))
		rows := make([]map[string]string, 0, len(body.Models))
		for _, m := range body.Models {
			rows = append(rows, map[string]string{"model": m, "busy_level": "busy"})
		}
		raw, _ := json.Marshal(rows)
		return jsonReply(200, string(`{"code":0,"data":`)+string(raw)+`}`), nil
	}}
	models := make([]string, 0, 55)
	for i := 0; i < 55; i++ {
		models = append(models, fmt.Sprintf("model-%02d", i))
	}
	levels, unsupported, cached, errResp := fetchModelBusyLevels(models, true, sender, "cb")
	if errResp != nil || unsupported || cached || len(levels) != 55 {
		t.Fatalf("busy fetch = levels=%d unsupported=%v cached=%v errResp=%+v", len(levels), unsupported, cached, errResp)
	}
	if len(batchSizes) != 2 || batchSizes[0] != 50 || batchSizes[1] != 5 {
		t.Fatalf("busy batch sizes = %v, want [50 5]", batchSizes)
	}
	spec, _ := siteFor(siteWorkBuddy)
	if lastHeaders.Get("User-Agent") != clientName(spec) || lastHeaders.Get("X-Client-Product") != "WorkBuddy" || lastHeaders.Get("X-Client-Platform") != "windows" {
		t.Fatalf("busy lightweight headers missing: %v", lastHeaders)
	}
	for _, banned := range []string{"X-Stainless-OS", "X-Conversation-ID", "baggage", "b3", "Origin", "Referer"} {
		if lastHeaders.Get(banned) != "" {
			t.Fatalf("busy request carried heavy header %s", banned)
		}
	}
	// Cached second call makes no upstream requests.
	_, _, cached, _ = fetchModelBusyLevels(models, false, sender, "cb")
	if !cached || len(batchSizes) != 2 {
		t.Fatalf("busy cache not used: cached=%v batches=%d", cached, len(batchSizes))
	}
	// Only CN credentials queried (all requests went through single batch set -> no 111 GL creds).
	// 404 marks process-local unsupported without further requests.
	notFoundSender := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonReply(404, `{"error_msg":"404 Route Not Found"}`), nil
	}}
	_, unsupported, _, errResp = fetchModelBusyLevels([]string{"glm-5.3"}, true, notFoundSender, "cb")
	if errResp != nil || !unsupported {
		t.Fatalf("404 busy did not mark unsupported: %v %+v", errResp, unsupported)
	}
	failsafe := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonReply(500, `{}`), nil
	}}
	_, unsupported, _, _ = fetchModelBusyLevels([]string{"glm-5.3"}, true, failsafe, "cb")
	if !unsupported || failsafe.count() != 0 {
		t.Fatalf("process-level unsupported cache not respected: unsupported=%v calls=%d", unsupported, failsafe.count())
	}
}

func TestObservabilityWindowRulesAndManagementRoutes(t *testing.T) {
	resetPluginState()
	defer resetPluginState()
	base := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	m := &obsMetrics{}
	for i := 0; i < 9; i++ {
		m.record(200, true, "glm", "Ada", true, 9000, 9000, "", base.Add(time.Duration(i)*time.Second))
	}
	health := m.summary(base.Add(10 * time.Second))["health"].(map[string]any)
	if health["degraded"].(bool) {
		t.Fatal("degraded on 9 slow samples (<10 min samples)")
	}
	m.record(499, false, "glm", "Ada", true, 9000, 9000, "client_closed", base.Add(11*time.Second))
	health = m.summary(base.Add(12 * time.Second))["health"].(map[string]any)
	if health["samples"].(int) != 9 || health["degraded"].(bool) {
		t.Fatalf("499 counted in health samples: %#v", health)
	}
	m.record(200, true, "glm", "Ada", true, 9000, 9000, "", base.Add(12*time.Second))
	health = m.summary(base.Add(13 * time.Second))["health"].(map[string]any)
	if !health["degraded"].(bool) || health["slow"].(int) != 10 {
		t.Fatalf("10/10 slow samples should degrade: %#v", health)
	}
	// Window slides past 5m: old slow samples leave the window.
	health = m.summary(base.Add(6 * time.Minute))["health"].(map[string]any)
	if health["degraded"].(bool) || health["samples"].(int) != 0 {
		t.Fatalf("expired window still degraded: %#v", health)
	}

	// 5xx rule requires both >=10% ratio and >=3 failures.
	m2 := &obsMetrics{}
	for i := 0; i < 2; i++ {
		m2.record(500, false, "m", "A", false, 0, 1000, "upstream_error", base)
	}
	for i := 0; i < 8; i++ {
		m2.record(200, true, "m", "A", true, 1000, 1000, "", base)
	}
	if m2.summary(base)["health"].(map[string]any)["degraded"].(bool) {
		t.Fatal("2 fails out of 10 degraded despite min_fail=3")
	}
	m2.record(500, false, "m", "A", false, 0, 1000, "upstream_error", base)
	if !m2.summary(base)["health"].(map[string]any)["degraded"].(bool) {
		t.Fatal("3 fails out of 11 with 0 slow should degrade via 5xx rule")
	}
}

func TestExecuteMetricsRecordAndSelfTestExcluded(t *testing.T) {
	resetPluginState()
	defer resetPluginState()
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, modelsPath) {
			return jsonReply(200, `{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3"}]}}`), nil
		}
		return jsonReply(200, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n"), nil
	}}
	payload := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	if _, err := execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: payload, StorageJSON: testCredential(siteWorkBuddy)}, sender); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: payload, StorageJSON: testCredential(siteWorkBuddy), Metadata: map[string]any{"omc_self_test": true}}, sender); err != nil {
		t.Fatal(err)
	}
	recent := workBuddyMetrics.summary(time.Now())["recent"].([]requestMetric)
	if len(recent) != 1 || recent[0].Stream || recent[0].Status != 200 || !recent[0].OK {
		t.Fatalf("metrics recent after normal+selftest = %+v", recent)
	}
}

func TestRestrictionReleaseAndObservabilityManagementEndpoints(t *testing.T) {
	resetPluginState()
	defer resetPluginState()
	c1 := credential{Site: siteWorkBuddy, UID: "rel-1"}
	c2 := credential{Site: siteWorkBuddy, UID: "rel-2"}
	now := time.Now()
	wbRestrictionGuard.note(c1, now, time.Hour)
	wbRestrictionGuard.note(c2, now, time.Hour)
	if err := wbRestrictionGuard.admit(credential{Site: siteWorkBuddy, UID: "rel-3"}, now, time.Hour); err == nil {
		t.Fatal("expected active wave hold before release")
	}

	call := func(method, path string, body []byte) pluginapi.ManagementResponse {
		req := map[string]any{"Method": method, "Path": path}
		if body != nil {
			req["Body"] = body
		}
		out, err := handleMethod("management.handle", mustJSON(t, req))
		if err != nil {
			t.Fatalf("handleMethod %s %s: %v", method, path, err)
		}
		return out.(pluginapi.ManagementResponse)
	}
	resp := call(http.MethodGet, observabilityBasePath, nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(resp.Body), "access_token") {
		t.Fatalf("observability GET failed: %d %s", resp.StatusCode, resp.Body)
	}
	var doc map[string]any
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"health", "recent", "catalog_changes", "model_windows", "restrictions", "settings"} {
		if _, ok := doc[key]; !ok {
			t.Fatalf("observability missing key %s", key)
		}
	}

	rel := call(http.MethodPost, observabilityReleasePath, []byte(`{"site":"workbuddy"}`))
	if rel.StatusCode != http.StatusOK {
		t.Fatalf("release status = %d", rel.StatusCode)
	}
	if err := wbRestrictionGuard.admit(credential{Site: siteWorkBuddy, UID: "rel-3"}, time.Now(), time.Hour); err != nil {
		t.Fatalf("release did not clear wave hold: %v", err)
	}
	if err := wbRestrictionGuard.admit(c1, time.Now(), time.Hour); err != nil {
		t.Fatalf("release did not clear local account cooldown: %v", err)
	}
	// Method enforcement via dispatch.handle.
	badMethod := call(http.MethodPost, observabilityBasePath, nil)
	if badMethod.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST on GET observability returned %d", badMethod.StatusCode)
	}
}

func TestAcceptRereadRetryAndStreakSteward(t *testing.T) {
	resetPluginState()
	defer resetPluginState()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	desktopTaskList := `{"code":0,"data":{"tasks":[{"task_code":"retry_task","title":"回读补登任务","accept_status":"not_accepted","progress":{"current":0,"target":1},"reward_credit":50}]}}`
	acceptedOnce := false
	acceptCalls := 0
	transport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		switch {
		case req.Method == "GET" && req.Path == wbGrowthTasksV2Path:
			if acceptedOnce {
				return 200, strings.Replace(desktopTaskList, `"not_accepted"`, `"accepted"`, 1)
			}
			return 200, desktopTaskList
		case req.Method == "GET" && strings.Contains(req.Path, "/activity/growth/tasks"):
			return 200, `{"code":0,"data":{"tasks":[]}}`
		case req.Method == "POST" && strings.HasSuffix(req.Path, "tasks/accept"):
			acceptCalls++
			// First accept returns 200 but fails to register; second registers.
			if acceptCalls >= 2 {
				acceptedOnce = true
			}
			return 200, `{"code":0,"data":{"results":[{"task_code":"retry_task","status":"ok"}]}}`
		case req.Method == "GET" && req.Path == wbGrowthTasksV1Path:
			return 200, `{"code":0,"data":{"tasks":[]}}`
		}
		return 500, `{"code":500,"msg":"unexpected"}`
	}}
	res, err, _ := runWBJob(t, raw, nil, wbJobTasks, now, transport)
	if err != nil {
		t.Fatalf("tasks run err: %v", err)
	}
	details := res.Details.(*wbTasksDetails)
	if acceptCalls != 2 || details.RetryAccepted != 1 || details.Accepted != 1 {
		t.Fatalf("accept retry counts: calls=%d retryAccepted=%d accepted=%d details=%+v", acceptCalls, details.RetryAccepted, details.Accepted, details)
	}

	// Streak steward on checkin: default off, opt-in on.
	stewardTransport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		switch {
		case strings.HasSuffix(req.Path, "checkin-activity-status"):
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":false}}`
		case strings.HasSuffix(req.Path, "daily-checkin"):
			return 200, `{"code":0,"data":{"credit":50,"streak_days":3}}`
		case strings.HasSuffix(req.Path, "activity/growth/streak"):
			return 200, `{"code":0,"data":{"redemption_status":{"tier_7d_status":"ready","tier_14d_status":"locked","tier_28d_status":"claimed"}}}`
		case strings.HasSuffix(req.Path, "growth/redeem"):
			return 200, `{"code":0,"data":{"credit_granted":200}}`
		case strings.HasSuffix(req.Path, "lottery/chances"):
			return 200, `{"code":0,"data":{"balance":1}}`
		case strings.HasSuffix(req.Path, "lottery/draw"):
			return 200, `{"code":0,"data":{"prize_name":"10积分","credit":10}}`
		}
		return 404, `{"code":404,"msg":"not found"}`
	}}
	if err := configure(nil); err != nil {
		t.Fatal(err)
	}
	streakCallsOff := 0
	offTransport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		if strings.Contains(req.Path, "lottery") || strings.Contains(req.Path, "streak") {
			streakCallsOff++
		}
		return stewardTransport.route(req)
	}}
	offRes, err, _ := runWBJob(t, raw, nil, wbJobCheckin, now, offTransport)
	if err != nil || streakCallsOff != 0 {
		t.Fatalf("streak steward ran while default off: err=%v streakCalls=%d", err, streakCallsOff)
	}
	_ = offRes

	if err := configure([]byte("automation:\n  streak_redeem_on_checkin: true\n")); err != nil {
		t.Fatal(err)
	}
	onRes, err, _ := runWBJob(t, raw, nil, wbJobCheckin, now, stewardTransport)
	if err != nil || onRes.Status != automation.StatusOK {
		t.Fatalf("streak steward checkin failed: %+v %v", onRes, err)
	}
	// 50 checkin + 200 redeem + 10 lottery prize = 260 credits total.
	if onRes.Credits != 260 {
		t.Fatalf("streak credits = %v, want 260 (result=%+v)", onRes.Credits, onRes)
	}
	detailMap, ok := onRes.Details.(map[string]any)
	if !ok || detailMap["lottery_draws"] != 1 || detailMap["streak_redeemed"] == nil {
		t.Fatalf("streak details missing: %#v", onRes.Details)
	}
}
func TestConsoleObservabilityAndBusyControlsPresent(t *testing.T) {
	page := string(automationPageHTML)
	for _, want := range []string{`id="btnModelBusy"`, `id="modelBusyHint"`, `id="btnRefreshObservability"`, `id="overviewObservability"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("console HTML missing %q", want)
		}
	}
	script := string(automationPageJS)
	for _, want := range []string{
		`var MODELS_BUSY_PATH = "/v0/management/plugins/omc-free-tier/models/busy";`,
		`var OBSERVABILITY_PATH = "/v0/management/plugins/omc-free-tier/observability";`,
		`var OBSERVABILITY_RELEASE_PATH = "/v0/management/plugins/omc-free-tier/observability/release-restriction";`,
		`"付费变体"`, `function renderOverviewObservability()`, `function queryModelBusy(force)`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("console JS missing %q", want)
		}
	}
}

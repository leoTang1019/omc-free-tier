package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestUpstream11140FormsStaySeparated(t *testing.T) {
	resetPluginState()
	useTestAuthDir(t, t.TempDir())
	for i, tc := range []struct {
		body          string
		status        int
		code          string
		httpStatus    int
		minRetry      int
		localCooldown bool
	}{
		{`{"code":11140,"msg":"request illegal"}`, 403, pluginabi.ErrorCodeRequestScoped, 403, 0, true},
		{`{"code":11140,"msg":"账号存在异常行为，已被限制使用"}`, 403, pluginabi.ErrorCodeRequestScoped, 403, 0, true},
		{`{"code":11140,"msg":"Account unusual activity detected"}`, 403, pluginabi.ErrorCodeRequestScoped, 403, 0, true},
		{`{"code":11140,"msg":"The model provider is rate-limiting requests."}`, 200, pluginabi.ErrorCodeTransientRateLimit, 429, 30, false},
		{`{"code":11140,"msg":"content failed safety review"}`, 400, pluginabi.ErrorCodeRequestScoped, 400, 0, false},
		{`{"code":11140,"msg":"ambiguous policy notice"}`, 403, pluginabi.ErrorCodeRequestScoped, 403, 0, false},
		{`{"code":"11-128","msg":"request illegal"}`, 400, pluginabi.ErrorCodeRequestScoped, 400, 0, false},
		{`{"error":{"code":11140,"message":"request illegal","request_id":"req-xyz"}}`, 200, pluginabi.ErrorCodeRequestScoped, 403, 0, true},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			resetRestrictionGuard()
			c := testAccount(t)
			c.UID = fmt.Sprintf("wb11140-%d", i)
			reply := upstreamResponse{credential: c, model: "glm-5.3", status: tc.status}
			err := reply.httpFailure([]byte(tc.body))
			var detail *pluginabi.Error
			if !errors.As(err, &detail) || detail.Code != tc.code || detail.HTTPStatus != tc.httpStatus || detail.CredentialScoped {
				t.Fatalf("err = %#v, want code=%s status=%d", err, tc.code, tc.httpStatus)
			}
			if detail.RetryAfterSeconds < tc.minRetry {
				t.Fatalf("RetryAfterSeconds = %d, want >= %d", detail.RetryAfterSeconds, tc.minRetry)
			}
			admitErr := wbRestrictionGuard.admit(c, time.Now(), time.Hour)
			if tc.localCooldown {
				if admitErr == nil {
					t.Fatal("restricted account was not placed in local cooldown")
				}
			} else if admitErr != nil {
				t.Fatalf("non-restriction 11140 triggered local account cooldown: %v", admitErr)
			}
		})
	}
}

func TestBatch1ErrorMatrixAndRetryHints(t *testing.T) {
	resetPluginState()
	dir := t.TempDir()
	useTestAuthDir(t, dir)
	c := testAccount(t)

	for _, tc := range []struct {
		name       string
		status     int
		body       string
		wantCode   string
		wantStatus int
		wantScope  bool
	}{
		{"11158 user type", 400, `{"code":11158,"msg":"model [glm-special] is not allowed for user type [personal]"}`, "unknown_model", 400, false},
		{"11102 missing", 400, `{"code":11102,"msg":"service info not found"}`, pluginabi.ErrorCodeRequestScoped, 400, false},
		{"14401 route", 404, `{"code":14401,"msg":"route config not found"}`, pluginabi.ErrorCodeRequestScoped, 400, false},
		{"11102 sse frame", 200, `{"error":{"code":11102,"message":"model route missing"}}`, pluginabi.ErrorCodeRequestScoped, 400, false},
		{"11129 schema", 400, `{"code":11129,"msg":"invalid function call parameters"}`, pluginabi.ErrorCodeRequestScoped, 400, false},
		{"11152 name", 400, `{"error":{"code":11152,"message":"工具名称不规范"}}`, pluginabi.ErrorCodeRequestScoped, 400, false},
		{"11148 mismatch 5xx wrapper", 500, `{"error":{"code":11148,"message":"tool calls and tool results do not match"}}`, pluginabi.ErrorCodeRequestScoped, 400, false},
		{"14017 trial", 400, `{"code":14017,"msg":"trial not activated"}`, pluginabi.ErrorCodeCredentialQuota, 429, true},
		{"6020 queue", 429, `{"code":6020,"msg":"queue.waiting","data":{"retry_after":40}}`, pluginabi.ErrorCodeTransientRateLimit, 429, false},
		{"6021 queue full", 429, `{"code":6021,"msg":"queue.full"}`, pluginabi.ErrorCodeTransientRateLimit, 429, false},
		{"11134 overload", 500, `{"code":11134,"msg":"provider overloaded","retry_policy":{"retry":true,"retry_after":12}}`, pluginabi.ErrorCodeTransientRateLimit, 429, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := (upstreamResponse{credential: c, model: "glm-special", status: tc.status}).httpFailure([]byte(tc.body))
			var detail *pluginabi.Error
			if !errors.As(err, &detail) || detail.Code != tc.wantCode || detail.HTTPStatus != tc.wantStatus || detail.CredentialScoped != tc.wantScope {
				t.Fatalf("err = %#v", err)
			}
		})
	}

	if !modelDenied(c, "glm-special") {
		t.Fatal("11158 did not record per-credential model denial")
	}
	if modelDenied(c, "other-model") {
		t.Fatal("11158 denial leaked to other models")
	}
	if _, err := os.Stat(filepath.Join(dir, denialsFileName)); err != nil {
		t.Fatalf("denial was not persisted: %v", err)
	}
	// 11102 must not poison per-account model denials.
	for _, model := range []string{"glm-5.3", "deepseek-v4.1-flash"} {
		if modelDenied(c, model) {
			t.Fatalf("11102 poisoned model denial for %s", model)
		}
	}
	// 11102 under 429 is a rate limit, not a missing model.
	err := (upstreamResponse{credential: c, model: "m", status: 429}).httpFailure([]byte(`{"code":11102,"msg":"rate limit"}`))
	var detail *pluginabi.Error
	if !errors.As(err, &detail) || detail.HTTPStatus != http.StatusTooManyRequests || detail.Code == pluginabi.ErrorCodeRequestScoped {
		t.Fatalf("429+11102 misclassified: %#v", err)
	}

	checkRetry := func(body string, headers http.Header, want int, min bool) {
		h := headers
		if h == nil {
			h = http.Header{}
		}
		err := (upstreamResponse{credential: c, model: "m", status: 429, headers: h}).httpFailure([]byte(body))
		if !errors.As(err, &detail) {
			t.Fatalf("not pluginabi error: %v", err)
		}
		if min && detail.RetryAfterSeconds < want || !min && detail.RetryAfterSeconds != want {
			t.Fatalf("RetryAfterSeconds = %d, want %d (min=%v), body=%s", detail.RetryAfterSeconds, want, min, body)
		}
	}
	checkRetry(`{"code":6020,"data":{"retry_after":40}}`, http.Header{"Retry-After": {"15"}}, 15, false)
	checkRetry(`{"code":6021,"msg":"full"}`, http.Header{"Retry-After-Ms": {"2500"}}, 3, false)
	checkRetry(`{"code":6021,"data":{"retry_after":999999}}`, nil, 7200, false)
	checkRetry(`{"code":14017,"msg":"trial not activated"}`, nil, 600, false)
	checkRetry(`{"code":11134,"msg":"busy"}`, nil, 5, false)
}

func TestRestrictionGateWaveThresholdsBackoffAndIsolation(t *testing.T) {
	resetRestrictionGuard()
	defer resetRestrictionGuard()
	base := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	mk := func(site string, i int) credential {
		return credential{Site: site, UID: fmt.Sprintf("%s-%d", site, i)}
	}
	g := &wbRestrictionGuard
	holdCap := time.Hour

	// Small pool: one account never triggers a site hold; two distinct accounts do.
	g.note(mk(siteWorkBuddy, 1), base, holdCap)
	if err := g.admit(mk(siteWorkBuddy, 2), base.Add(time.Second), holdCap); err != nil {
		t.Fatalf("single account triggered site hold: %v", err)
	}
	if err := g.admit(mk(siteWorkBuddy, 1), base.Add(time.Second), holdCap); err == nil {
		t.Fatal("restricted account not locally cooled")
	}
	g.note(mk(siteWorkBuddy, 2), base.Add(time.Minute), holdCap)
	at := base.Add(time.Minute + time.Second)
	var errDetail *pluginabi.Error
	err := g.admit(mk(siteWorkBuddy, 3), at, holdCap)
	if !errors.As(err, &errDetail) || errDetail.Code != pluginabi.ErrorCodeRequestScoped || errDetail.HTTPStatus != 503 || errDetail.RetryAfterSeconds <= 0 || errDetail.RetryAfterSeconds > 30 {
		t.Fatalf("wave hold error = %#v", err)
	}
	if err := g.admit(mk(siteWorkBuddyAI, 9), at, holdCap); err != nil {
		t.Fatalf("CN wave hold blocked international site: %v", err)
	}
	// 30s hold expires, but the restricted accounts' own 30m cooldown remains.
	afterHold := at.Add(31 * time.Second)
	if err := g.admit(mk(siteWorkBuddy, 3), afterHold, holdCap); err != nil {
		t.Fatalf("site hold did not expire after 30s: %v", err)
	}
	if err := g.admit(mk(siteWorkBuddy, 1), afterHold, holdCap); err == nil {
		t.Fatal("individual account cooldown ended with short site hold")
	}

	// Repeated hits from one account never trigger a wave hold.
	resetRestrictionGuard()
	for i := 0; i < 4; i++ {
		g.note(mk(siteWorkBuddy, 1), base.Add(time.Duration(i)*time.Minute), holdCap)
	}
	if err := g.admit(mk(siteWorkBuddy, 2), base.Add(4*time.Minute), holdCap); err != nil {
		t.Fatalf("same uid repeated hits triggered wave: %v", err)
	}

	// Large pool scales threshold to healthy/10 (100 active -> 10 accounts).
	resetRestrictionGuard()
	for i := 1; i <= 100; i++ {
		g.noteActive(mk(siteWorkBuddy, i), base)
	}
	for i := 1; i <= 9; i++ {
		g.note(mk(siteWorkBuddy, i), base.Add(time.Duration(i)*time.Second), holdCap)
	}
	if err := g.admit(mk(siteWorkBuddy, 200), base.Add(10*time.Second), holdCap); err != nil {
		t.Fatalf("large pool held after 9 accounts (<10): %v", err)
	}
	g.note(mk(siteWorkBuddy, 10), base.Add(10*time.Second), holdCap)
	if err := g.admit(mk(siteWorkBuddy, 200), base.Add(11*time.Second), holdCap); err == nil {
		t.Fatal("large pool failed to hold at 10 distinct accounts")
	}

	// Backoff doubles from 30s to 60s on consecutive waves and resets after calm.
	resetRestrictionGuard()
	triggerPair := func(now time.Time, firstUID int) {
		g.note(mk(siteWorkBuddy, firstUID), now, holdCap)
		g.note(mk(siteWorkBuddy, firstUID+1), now, holdCap)
	}
	triggerPair(base, 1)
	if got := g.realms[siteWorkBuddy].until.Sub(base); got != 30*time.Second {
		t.Fatalf("first pause = %v, want 30s", got)
	}
	triggerPair(base.Add(5*time.Minute), 3)
	if got := g.realms[siteWorkBuddy].until.Sub(base.Add(5 * time.Minute)); got != 60*time.Second {
		t.Fatalf("second pause = %v, want 60s", got)
	}
	calmAt := base.Add(40 * time.Minute)
	triggerPair(calmAt, 5)
	if got := g.realms[siteWorkBuddy].until.Sub(calmAt); got != 30*time.Second {
		t.Fatalf("pause after calm = %v, want 30s", got)
	}
	// holdCap=0 disables site holds while still cooling each restricted account.
	resetRestrictionGuard()
	g.note(mk(siteWorkBuddy, 1), base, 0)
	g.note(mk(siteWorkBuddy, 2), base, 0)
	if err := g.admit(mk(siteWorkBuddy, 3), base, 0); err != nil {
		t.Fatalf("holdCap=0 still applied site hold: %v", err)
	}
	if err := g.admit(mk(siteWorkBuddy, 1), base, 0); err == nil {
		t.Fatal("holdCap=0 disabled per-account local cooldown")
	}
}

func TestPrepareRequestShortCircuitsRestrictedAccountBeforeUpstream(t *testing.T) {
	resetPluginState()
	useTestAuthDir(t, t.TempDir())
	chats := 0
	sender := &fakeSender{reply: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.HasSuffix(req.URL, modelsPath) {
			return jsonReply(200, `{"code":0,"data":{"agents":[{"name":"cli","models":["glm-5.3"]}],"models":[{"id":"glm-5.3"}]}}`), nil
		}
		chats++
		return jsonReply(403, `{"code":11140,"msg":"request illegal"}`), nil
	}}
	raw := testCredential(siteWorkBuddy)
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	_, err := execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: raw}, sender)
	var detail *pluginabi.Error
	if !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeRequestScoped || chats != 1 {
		t.Fatalf("first restricted chat: calls=%d err=%#v", chats, err)
	}
	// Second dispatch on the same credential is refused locally before any upstream call.
	_, err = execute(pluginapi.ExecutorRequest{Model: "glm-5.3", Payload: body, StorageJSON: raw}, sender)
	if !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeCredentialQuota || detail.HTTPStatus != 429 || detail.RetryAfterSeconds <= 0 {
		t.Fatalf("local cooldown error = %#v", err)
	}
	if chats != 1 || sender.count() != 2 {
		t.Fatalf("local cooldown still hit upstream: chats=%d totalCalls=%d", chats, sender.count())
	}
}

func TestRiskControlRestrictionHoldSecondsValidation(t *testing.T) {
	resetPluginState()
	defer configure(nil)
	if getConfig().RiskControl.RestrictionHoldSeconds != 1800 {
		t.Fatalf("default restriction_hold_seconds = %d", getConfig().RiskControl.RestrictionHoldSeconds)
	}
	for _, bad := range []string{"risk_control:\n  restriction_hold_seconds: -1\n", "risk_control:\n  restriction_hold_seconds: 86401\n"} {
		if err := configure([]byte(bad)); err == nil {
			t.Fatalf("accepted invalid config: %q", bad)
		}
	}
	if err := configure([]byte("risk_control:\n  restriction_hold_seconds: 0\n")); err != nil || restrictionHoldCap() != 0 {
		t.Fatalf("restriction_hold_seconds: 0 rejected: %v", err)
	}
}

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
)

type wbRecordedRequest struct {
	Method string
	Host   string
	Path   string
	Header http.Header
	Body   string
}

type wbTestTransport struct {
	mu    sync.Mutex
	reqs  []wbRecordedRequest
	route func(wbRecordedRequest) (int, string)
}

func (t *wbTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	rec := wbRecordedRequest{
		Method: req.Method,
		Host:   req.URL.Host,
		Path:   req.URL.Path,
		Header: req.Header.Clone(),
		Body:   string(body),
	}
	t.mu.Lock()
	t.reqs = append(t.reqs, rec)
	route := t.route
	t.mu.Unlock()
	status, reply := http.StatusOK, `{"code":0,"data":{}}`
	if route != nil {
		status, reply = route(rec)
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(reply)),
		Request:    req,
	}, nil
}

func (t *wbTestTransport) requests() []wbRecordedRequest {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]wbRecordedRequest(nil), t.reqs...)
}

func (t *wbTestTransport) count(method, host, path string) int {
	n := 0
	for _, req := range t.requests() {
		if req.Method == method && req.Host == host && req.Path == path {
			n++
		}
	}
	return n
}

func wbCredJSON(t *testing.T, site, domain string, expires time.Time, extra map[string]any) []byte {
	t.Helper()
	doc := map[string]any{
		"type":            credentialProvider,
		"site":            site,
		"access":          "access-old",
		"refresh":         "refresh-old",
		"expires":         expires.UnixMilli(),
		"refresh_expires": time.Now().Add(30 * 24 * time.Hour).UnixMilli(),
		"domain":          domain,
		"token_type":      "Bearer",
		"uid":             "u-1",
		"name":            "Ada",
		"email":           "ada@example.test",
		"oauth_provider":  site,
	}
	for k, v := range extra {
		doc[k] = v
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func findWBJob(t *testing.T, id string) automation.JobSpec {
	t.Helper()
	p := &workbuddyAutomationProvider{}
	for _, job := range p.Jobs() {
		if job.ID == id {
			return job
		}
	}
	t.Fatalf("job %q not found", id)
	return automation.JobSpec{}
}

func runWBJob(t *testing.T, raw, reloadRaw []byte, jobID string, now time.Time, transport *wbTestTransport) (automation.Result, error, [][]byte) {
	t.Helper()
	clearRefreshReplayCache()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	current := append([]byte(nil), raw...)
	var saved [][]byte
	if reloadRaw != nil {
		current = append([]byte(nil), reloadRaw...)
	}
	env := &automation.Env{
		Credential: automation.Credential{
			Provider: credentialProvider,
			AuthID:   "wb-a1.json",
			Name:     "wb-a1.json",
			Label:    "Ada",
			Type:     credentialProvider,
			Raw:      append([]byte(nil), raw...),
		},
		Now:      now,
		Location: loc,
		HTTP:     &http.Client{Transport: transport},
		Reload: func(context.Context) (automation.Credential, error) {
			return automation.Credential{
				Provider: credentialProvider,
				AuthID:   "wb-a1.json",
				Name:     "wb-a1.json",
				Label:    "Ada",
				Type:     credentialProvider,
				Raw:      append([]byte(nil), current...),
			}, nil
		},
		Save: func(_ context.Context, updated []byte) error {
			saved = append(saved, append([]byte(nil), updated...))
			current = append([]byte(nil), updated...)
			return nil
		},
		Logf: func(string, string, ...any) {},
	}
	provider := &workbuddyAutomationProvider{}
	res, runErr := provider.Run(context.Background(), findWBJob(t, jobID), env)
	return res, runErr, saved
}

func TestWorkBuddyCheckinClaimsAndReadsBack(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	statusCalls := 0
	transport := &wbTestTransport{}
	transport.route = func(req wbRecordedRequest) (int, string) {
		switch req.Path {
		case wbCheckinStatusPath:
			statusCalls++
			if statusCalls == 1 {
				return 200, `{"code":0,"data":{"active":true,"today_checked_in":false,"streak_days":1,"daily_credit":100}}`
			}
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":true,"streak_days":2,"total_credits":1200}}`
		case wbCheckinClaimPath:
			return 200, `{"code":0,"credit":100,"streak_days":2,"data":{"total_credits":1200}}`
		}
		t.Errorf("unexpected request %s %s %s", req.Method, req.Host, req.Path)
		return 500, `{}`
	}
	res, err, saved := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusOK || res.Credits != 100 || !strings.Contains(res.Summary, "+100 积分") || !strings.Contains(res.Summary, "连续 2 天") {
		t.Fatalf("result = %+v", res)
	}
	if len(saved) != 0 {
		t.Fatalf("unexpected credential rewrite: %d", len(saved))
	}
	reqs := transport.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d: %+v", len(reqs), reqs)
	}
	for _, req := range reqs {
		if req.Host != "www.codebuddy.cn" {
			t.Errorf("checkin host = %q", req.Host)
		}
		if req.Header.Get("Authorization") != "Bearer access-old" {
			t.Errorf("auth header = %q", req.Header.Get("Authorization"))
		}
		if req.Header.Get("X-User-Id") != "u-1" || req.Header.Get("X-Domain") != "www.codebuddy.cn" {
			t.Errorf("identity headers = %v", req.Header)
		}
	}
	details := res.Details.(map[string]any)
	if details["credits_gained"] != int64(100) {
		t.Fatalf("details = %+v", details)
	}
}

func TestWorkBuddyCheckinIdempotentAndSkips(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	transport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		if req.Path == wbCheckinStatusPath {
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":true,"streak_days":5,"total_credits":900}}`
		}
		t.Errorf("unexpected request %s", req.Path)
		return 500, `{}`
	}}
	res, err, _ := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusSkipped || !strings.Contains(res.Summary, "今日已签到") || len(transport.requests()) != 1 {
		t.Fatalf("already checked result=%+v requests=%v", res, transport.requests())
	}

	claimTransport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		if req.Path == wbCheckinStatusPath {
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":false}}`
		}
		if req.Path == wbCheckinClaimPath {
			return 200, `{"code":10001,"msg":"今天已签到，请明天再来"}`
		}
		return 500, `{}`
	}}
	res, err, _ = runWBJob(t, raw, nil, wbJobCheckin, now, claimTransport)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusSkipped || !strings.Contains(res.Summary, "幂等") || len(claimTransport.requests()) != 2 {
		t.Fatalf("idempotent claim result=%+v requests=%v", res, claimTransport.requests())
	}

	enterprise := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(time.Hour), map[string]any{"enterprise_id": "ent-1", "enterprise_name": "Acme"})
	skipTransport := &wbTestTransport{}
	res, err, _ = runWBJob(t, enterprise, nil, wbJobCheckin, now, skipTransport)
	if err != nil || res.Status != automation.StatusSkipped || len(skipTransport.requests()) != 0 {
		t.Fatalf("enterprise skip result=%+v err=%v requests=%d", res, err, len(skipTransport.requests()))
	}
	ai := wbCredJSON(t, siteWorkBuddyAI, "www.workbuddy.ai", now.Add(time.Hour), nil)
	for _, jobID := range []string{wbJobTasks, wbJobGrowth} {
		res, err, _ = runWBJob(t, ai, nil, jobID, now, skipTransport)
		if err != nil || res.Status != automation.StatusSkipped || len(skipTransport.requests()) != 0 {
			t.Fatalf("AI %s skip result=%+v err=%v requests=%d", jobID, res, err, len(skipTransport.requests()))
		}
	}
}

func TestWorkBuddyAICheckinClaimsAndReadsBack(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddyAI, "www.workbuddy.ai", now.Add(24*time.Hour), nil)
	statusCalls := 0
	transport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		switch req.Path {
		case wbCheckinStatusPath:
			statusCalls++
			if statusCalls == 1 {
				return 200, `{"code":0,"data":{"active":true,"today_checked_in":false,"streakDays":1,"dailyCredit":100}}`
			}
			return 200, `{"code":0,"data":{"active":true,"todayCheckedIn":true,"streakDays":2,"totalCredits":1250}}`
		case wbCheckinClaimPath:
			return 200, `{"code":0,"data":{"todayCredit":100,"streakDays":2}}`
		}
		t.Errorf("unexpected request %s %s %s", req.Method, req.Host, req.Path)
		return 500, `{}`
	}}
	res, err, saved := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusOK || res.Credits != 100 || !strings.Contains(res.Summary, "+100 积分") || !strings.Contains(res.Summary, "连续 2 天") {
		t.Fatalf("result = %+v", res)
	}
	if len(saved) != 0 {
		t.Fatalf("unexpected credential rewrite: %d", len(saved))
	}
	reqs := transport.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d: %+v", len(reqs), reqs)
	}
	for _, req := range reqs {
		if req.Host != "www.workbuddy.ai" {
			t.Errorf("checkin host = %q", req.Host)
		}
		if req.Header.Get("Authorization") != "Bearer access-old" || req.Header.Get("X-User-Id") != "u-1" || req.Header.Get("X-Domain") != "www.workbuddy.ai" {
			t.Errorf("identity headers = %v", req.Header)
		}
		if req.Header.Get("Origin") != "https://www.workbuddy.ai" || req.Header.Get("Referer") != "https://www.workbuddy.ai/" || req.Header.Get("X-CodeBuddy-Request") != "1" {
			t.Errorf("web billing headers = %v", req.Header)
		}
	}
	details := res.Details.(map[string]any)
	if details["credits_gained"] != int64(100) || details["total_credits"] != int64(1250) {
		t.Fatalf("details = %+v", details)
	}
}

func TestWorkBuddyAICheckinFallbackDomainAndDelayedCredit(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddyAI, "codebuddy.ai", now.Add(24*time.Hour), nil)
	statusCalls := 0
	transport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		switch req.Path {
		case wbCheckinStatusPath:
			return 404, `{"code":404,"msg":"not found"}`
		case "/billing/meter/checkin-activity-status":
			statusCalls++
			if statusCalls == 1 {
				return 200, `{"code":0,"data":{"active":true,"today_checked_in":false}}`
			}
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":true,"streak_days":3,"total_credits":800}}`
		case wbCheckinClaimPath:
			return 200, `{"code":0,"data":{"credit_delayed":true}}`
		}
		t.Errorf("unexpected request %s %s %s", req.Method, req.Host, req.Path)
		return 500, `{}`
	}}
	res, err, _ := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusOK || res.Credits != 0 || !strings.Contains(res.Summary, "积分待入账") {
		t.Fatalf("result = %+v", res)
	}
	for _, req := range transport.requests() {
		if req.Host != "www.codebuddy.ai" {
			t.Errorf("codebuddy host = %q", req.Host)
		}
		if req.Header.Get("X-Domain") != "codebuddy.ai" {
			t.Errorf("X-Domain = %q", req.Header.Get("X-Domain"))
		}
	}
	details := res.Details.(map[string]any)
	if details["total_credits"] != int64(800) || details["streak_days"] != int64(3) {
		t.Fatalf("details = %+v", details)
	}
}

func TestWorkBuddyAICheckinIdempotentAndInactive(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddyAI, "www.workbuddy.ai", now.Add(time.Hour), nil)
	cases := []struct {
		name    string
		route   func(wbRecordedRequest) (int, string)
		summary string
		calls   int
	}{
		{
			name: "already checked camelCase",
			route: func(req wbRecordedRequest) (int, string) {
				return 200, `{"code":0,"data":{"active":true,"todayCheckedIn":true,"todayCredit":100,"totalCredits":900}}`
			},
			summary: "今日已签到",
			calls:   1,
		},
		{
			name: "duplicate claim wording",
			route: func(req wbRecordedRequest) (int, string) {
				if strings.HasSuffix(req.Path, "/daily-checkin") {
					return 409, `{"code":40901,"msg":"今日已领过奖励"}`
				}
				return 200, `{"code":0,"data":{"active":true,"today_checked_in":false}}`
			},
			summary: "幂等",
			calls:   2,
		},
		{
			name: "activity closed code",
			route: func(req wbRecordedRequest) (int, string) {
				return 200, `{"code":41000,"msg":"活动未开始或已结束"}`
			},
			summary: "未开启",
			calls:   1,
		},
		{
			name: "activity inactive flag",
			route: func(req wbRecordedRequest) (int, string) {
				return 200, `{"code":0,"data":{"active":false,"today_checked_in":false}}`
			},
			summary: "未开启",
			calls:   1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			transport := &wbTestTransport{route: tc.route}
			res, err, _ := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
			if err != nil || res.Status != automation.StatusSkipped || !strings.Contains(res.Summary, tc.summary) {
				t.Fatalf("result=%+v err=%v", res, err)
			}
			if len(transport.requests()) != tc.calls {
				t.Fatalf("requests = %d, want %d", len(transport.requests()), tc.calls)
			}
		})
	}
}

func TestWorkBuddyAICheckinRefreshesExpiredToken(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddyAI, "www.workbuddy.ai", now.Add(-time.Hour), map[string]any{"note": "keep ai"})
	transport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		switch req.Path {
		case "/v2/plugin/auth/token/refresh":
			if req.Host != "www.workbuddy.ai" || req.Header.Get("X-Refresh-Token") != "refresh-old" {
				t.Errorf("refresh request = %+v", req)
			}
			return 200, `{"code":0,"data":{"accessToken":"ai-access-new","refreshToken":"ai-refresh-new","expiresIn":3600,"domain":"www.workbuddy.ai"}}`
		case wbCheckinStatusPath:
			if req.Header.Get("Authorization") != "Bearer ai-access-new" {
				t.Errorf("checkin token = %q", req.Header.Get("Authorization"))
			}
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":true}}`
		}
		return 500, `{}`
	}}
	res, err, saved := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
	if err != nil || res.Status != automation.StatusSkipped || len(saved) != 1 {
		t.Fatalf("result=%+v err=%v saved=%d", res, err, len(saved))
	}
	var doc map[string]any
	if err := json.Unmarshal(saved[0], &doc); err != nil {
		t.Fatal(err)
	}
	if doc["site"] != siteWorkBuddyAI || doc["oauth_provider"] != siteWorkBuddyAI || doc["access"] != "ai-access-new" || doc["note"] != "keep ai" {
		t.Fatalf("saved credential = %+v", doc)
	}
}

func TestWorkBuddyExpiredTokenRotatesAndPreservesFile(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(-time.Hour), map[string]any{
		"note":     "keep me",
		"priority": 5,
	})
	transport := &wbTestTransport{}
	transport.route = func(req wbRecordedRequest) (int, string) {
		switch req.Path {
		case "/v2/plugin/auth/token/refresh":
			if req.Host != "copilot.tencent.com" {
				t.Errorf("refresh host = %q", req.Host)
			}
			if req.Header.Get("X-Refresh-Token") != "refresh-old" || req.Header.Get("X-Auth-Refresh-Source") != "plugin" {
				t.Errorf("refresh headers = %v", req.Header)
			}
			return 200, `{"code":0,"data":{"accessToken":"access-new","refreshToken":"refresh-new","expiresIn":2592000,"domain":"www.codebuddy.cn"}}`
		case wbCheckinStatusPath:
			if req.Header.Get("Authorization") != "Bearer access-new" {
				t.Errorf("checkin used stale token: %q", req.Header.Get("Authorization"))
			}
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":true,"streak_days":3}}`
		}
		return 500, `{}`
	}
	res, err, saved := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusSkipped || len(saved) != 1 {
		t.Fatalf("result=%+v saved=%d", res, len(saved))
	}
	var doc map[string]any
	if err := json.Unmarshal(saved[0], &doc); err != nil {
		t.Fatal(err)
	}
	if doc["access"] != "access-new" || doc["refresh"] != "refresh-new" || doc["note"] != "keep me" || doc["priority"] != float64(5) {
		t.Fatalf("saved credential = %+v", doc)
	}
	if doc["oauth_provider"] != siteWorkBuddy || doc["email"] != "ada@example.test" || doc["type"] != credentialProvider {
		t.Fatalf("saved metadata = %+v", doc)
	}
	if transport.count("POST", "copilot.tencent.com", "/v2/plugin/auth/token/refresh") != 1 {
		t.Fatalf("refresh calls = %d", transport.count("POST", "copilot.tencent.com", "/v2/plugin/auth/token/refresh"))
	}
}

func TestWorkBuddy401TriggersSingleRefreshAndRetry(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	statusCalls := 0
	transport := &wbTestTransport{}
	transport.route = func(req wbRecordedRequest) (int, string) {
		switch req.Path {
		case wbCheckinStatusPath:
			statusCalls++
			if statusCalls == 1 {
				return 401, `{"code":401,"msg":"unauthorized"}`
			}
			if req.Header.Get("Authorization") != "Bearer access-new" {
				t.Errorf("retry auth = %q", req.Header.Get("Authorization"))
			}
			return 200, `{"code":0,"data":{"active":true,"today_checked_in":true}}`
		case "/v2/plugin/auth/token/refresh":
			return 200, `{"code":0,"data":{"accessToken":"access-new","refreshToken":"refresh-new","expiresIn":2592000}}`
		}
		return 500, `{}`
	}
	res, err, saved := runWBJob(t, raw, nil, wbJobCheckin, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusSkipped || statusCalls != 2 || len(saved) != 1 {
		t.Fatalf("result=%+v statusCalls=%d saved=%d", res, statusCalls, len(saved))
	}
	if transport.count("POST", "copilot.tencent.com", "/v2/plugin/auth/token/refresh") != 1 {
		t.Fatal("refresh was not called exactly once")
	}
}

func TestWorkBuddyTasksAcceptAndClaimAcrossChannels(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 30, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	desktopList := `{"code":0,"data":{"tasks":[
		{"task_code":"chat_5","title":"和AI聊天5次","accept_status":"not_accepted","progress":{"current":0,"target":5},"reward_credit":100},
		{"task_code":"RichMeow_Chat","title":"桌面端对话","accept_status":"completed","progress":{"current":1,"target":1},"reward_credit":50,"reward_energy":5},
		{"task_code":"already_claimed","title":"已领","accept_status":"claimed","reward_credit":10}
	]}}`
	mpList := `{"code":0,"data":{"tasks":[
		{"task_code":"Sequential_Tasks_1","title":"小程序对话","accept_status":"not_accepted","progress":{"current":0,"target":1},"reward_credit":80},
		{"task_code":"RichMeow_Chat","title":"桌面端对话","accept_status":"completed","progress":{"current":1,"target":1},"reward_credit":50,"reward_energy":5},
		{"task_code":"mp_done","title":"小程序已完成","accept_status":"completed","progress":{"current":1,"target":1},"reward_credit":70,"reward_energy":2}
	]}}`
	levelList := `{"code":0,"data":{"tasks":[
		{"code":"first_chat","title":"首次对话","status":"completed","reward_credit":20,"reward_energy":1}
	]}}`
	rewards := map[string][2]int64{
		"RichMeow_Chat": {50, 5},
		"mp_done":       {70, 2},
		"first_chat":    {20, 1},
	}
	var desktopAccepted, mpAccepted []string
	desktopAcceptedSet, mpAcceptedSet := map[string]bool{}, map[string]bool{}
	var mu sync.Mutex
	transport := &wbTestTransport{}
	transport.route = func(req wbRecordedRequest) (int, string) {
		mp := req.Header.Get("X-Client-Platform") == "miniprogram"
		switch {
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbGrowthTasksV2Path && mp:
			mu.Lock()
			defer mu.Unlock()
			if mpAcceptedSet["Sequential_Tasks_1"] {
				return 200, strings.Replace(mpList, `"accept_status":"not_accepted"`, `"accept_status":"accepted"`, 1)
			}
			return 200, mpList
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbGrowthTasksV2Path:
			mu.Lock()
			defer mu.Unlock()
			if desktopAcceptedSet["chat_5"] {
				return 200, strings.Replace(desktopList, `"accept_status":"not_accepted"`, `"accept_status":"accepted"`, 1)
			}
			return 200, desktopList
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbGrowthTasksV1Path:
			return 200, levelList
		case req.Method == "POST" && req.Host == "copilot.tencent.com" && req.Path == wbGrowthAcceptPath:
			var body struct {
				TaskCodes []string `json:"task_codes"`
			}
			if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
				t.Errorf("accept body: %v", err)
			}
			mu.Lock()
			if mp {
				mpAccepted = append(mpAccepted, body.TaskCodes...)
				for _, code := range body.TaskCodes {
					mpAcceptedSet[code] = true
				}
			} else {
				desktopAccepted = append(desktopAccepted, body.TaskCodes...)
				for _, code := range body.TaskCodes {
					desktopAcceptedSet[code] = true
				}
			}
			mu.Unlock()
			rows := make([]map[string]any, 0, len(body.TaskCodes))
			for _, code := range body.TaskCodes {
				rows = append(rows, map[string]any{"task_code": code, "status": "ok"})
			}
			reply, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"results": rows}})
			return 200, string(reply)
		case req.Method == "POST" && req.Host == "copilot.tencent.com" && req.Path == "/v2/activity/growth/tasks/mp_done/claim":
			if !mp {
				t.Errorf("mp claim missing miniprogram header")
			}
			return 400, `{"code":400,"msg":"not supported on this route"}`
		case req.Method == "POST" && req.Host == "www.workbuddy.cn" && strings.HasPrefix(req.Path, "/activity/growth/tasks/") && strings.HasSuffix(req.Path, "/claim"):
			if req.Header.Get("X-Client-Platform") != "web" || req.Header.Get("Origin") != "https://www.workbuddy.cn" {
				t.Errorf("web claim headers = %v", req.Header)
			}
			code := strings.TrimSuffix(strings.TrimPrefix(req.Path, "/activity/growth/tasks/"), "/claim")
			rw, ok := rewards[code]
			if !ok {
				t.Errorf("unexpected claim code %q", code)
				return 404, `{"code":404,"msg":"not found"}`
			}
			reply, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"already_claimed": false, "credit": rw[0], "energy": rw[1]}})
			return 200, string(reply)
		}
		t.Errorf("unexpected request %s %s %s headers=%v", req.Method, req.Host, req.Path, req.Header)
		return 500, `{}`
	}
	res, err, _ := runWBJob(t, raw, nil, wbJobTasks, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	details, ok := res.Details.(*wbTasksDetails)
	if !ok {
		t.Fatalf("details type = %T", res.Details)
	}
	if res.Status != automation.StatusOK || details.Accepted != 2 || details.Claimed != 3 || details.CreditsGained != 140 || details.EnergyGained != 8 {
		t.Fatalf("result=%+v details=%+v", res, details)
	}
	if len(details.Failures) != 0 || len(details.Pending) != 2 {
		t.Fatalf("failures=%v pending=%+v", details.Failures, details.Pending)
	}
	pending := map[string]bool{}
	for _, p := range details.Pending {
		pending[p.TaskCode] = true
	}
	if !pending["chat_5"] || !pending["Sequential_Tasks_1"] {
		t.Fatalf("pending codes = %v", pending)
	}
	if len(desktopAccepted) != 1 || desktopAccepted[0] != "chat_5" {
		t.Fatalf("desktop accepted = %v", desktopAccepted)
	}
	if len(mpAccepted) != 1 || mpAccepted[0] != "Sequential_Tasks_1" {
		t.Fatalf("mp accepted = %v", mpAccepted)
	}
	// The mp-only task first tried the chat-domain endpoint and then fell back
	// to the web claim endpoint.
	if transport.count("POST", "copilot.tencent.com", "/v2/activity/growth/tasks/mp_done/claim") != 1 {
		t.Fatal("mp claim fallback was not attempted")
	}
	if transport.count("POST", "www.workbuddy.cn", "/activity/growth/tasks/mp_done/claim") != 1 {
		t.Fatal("web claim fallback was not attempted")
	}
}

func TestWorkBuddyTasksPartialFailureAndForbidden(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 30, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	list := `{"code":0,"data":{"tasks":[{"task_code":"bad_claim","title":"Bad","accept_status":"completed","progress":{"current":1,"target":1},"reward_credit":10}]}}`
	transport := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		switch {
		case req.Method == "GET" && req.Path == wbGrowthTasksV2Path:
			return 200, list
		case req.Method == "GET" && req.Path == wbGrowthTasksV1Path:
			return 404, `{"code":404,"msg":"not found"}`
		case req.Method == "POST" && strings.HasSuffix(req.Path, "/bad_claim/claim"):
			return 400, `{"code":400,"msg":"task not completed"}`
		}
		return 404, `{"code":404,"msg":"not found"}`
	}}
	res, err, _ := runWBJob(t, raw, nil, wbJobTasks, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	details := res.Details.(*wbTasksDetails)
	if res.Status != automation.StatusPartial || len(details.Failures) == 0 || !strings.Contains(details.Failures[0], "bad_claim") {
		t.Fatalf("partial result=%+v details=%+v", res, details)
	}

	forbidden := &wbTestTransport{route: func(req wbRecordedRequest) (int, string) {
		return 403, `{"code":403,"msg":"growth system is only available for personal users"}`
	}}
	res, err, _ = runWBJob(t, raw, nil, wbJobTasks, now, forbidden)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != automation.StatusSkipped || len(forbidden.requests()) != 1 {
		t.Fatalf("forbidden result=%+v requests=%d", res, len(forbidden.requests()))
	}
}

func TestWorkBuddyGrowthJobRunsRewardCycle(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	transport := &wbTestTransport{}
	var seenMu sync.Mutex
	seen := map[string]string{}
	transport.route = func(req wbRecordedRequest) (int, string) {
		seenMu.Lock()
		if req.Body != "" {
			seen[req.Path] = req.Body
		}
		seenMu.Unlock()
		switch {
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbTravelStatusPath:
			return 200, `{"code":0,"data":{"state":"arrived","record_id":42,"daily_limit_reached":false}}`
		case req.Method == "POST" && req.Host == "copilot.tencent.com" && req.Path == wbTravelClaimPath:
			return 200, `{"code":0,"data":{"reward_credit":66}}`
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbTravelConfigPath:
			return 200, `{"code":0,"data":{"locations":[{"id":1,"name":"海边"},{"id":2,"name":"古镇"}]}}`
		case req.Method == "POST" && req.Host == "copilot.tencent.com" && req.Path == wbTravelDepartPath:
			return 200, `{"code":0,"data":{"location":{"name":"海边"}}}`
		case req.Method == "POST" && req.Host == "www.codebuddy.cn" && req.Path == wbGiftStatusPath:
			return 200, `{"code":0,"data":{"active":true,"claimed":false,"credit_num":10}}`
		case req.Method == "POST" && req.Host == "www.codebuddy.cn" && req.Path == wbGiftClaimPath:
			return 200, `{"code":0,"data":{"credit":10}}`
		case req.Method == "POST" && req.Host == "www.codebuddy.cn" && req.Path == wbCompStatusPath:
			return 200, `{"code":0,"data":{"active":true,"claimed":false,"credit_num":500}}`
		case req.Method == "POST" && req.Host == "www.codebuddy.cn" && req.Path == wbCompClaimPath:
			return 200, `{"code":0,"data":{"credit":500}}`
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbHeatmapPath:
			return 200, `{"code":0,"data":{"cells":[{"date":"2026-12-15","score":0},{"date":"2026-12-14","score":1}]}}`
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbStreakPath:
			return 200, `{"code":0,"data":{"makeup_cards":{"balance":1},"streak":{"days":5,"makeup_dates":[]},"redemption_status":{"tier_7d_status":"unlocked","tier_14d_status":"locked","tier_28d_status":"claimed","tiers":[{"tier":"7d","days":7},{"tier":"14d","days":14},{"tier":"28d","days":28}]}}}`
		case req.Method == "POST" && req.Host == "copilot.tencent.com" && req.Path == wbMakeupUsePath:
			return 200, `{"code":0,"data":{}}`
		case req.Method == "POST" && req.Host == "copilot.tencent.com" && req.Path == wbRedeemPath:
			return 200, `{"code":0,"data":{"credit_granted":200,"energy_granted":2}}`
		case req.Method == "GET" && req.Host == "copilot.tencent.com" && req.Path == wbLotteryChancesPath:
			return 200, `{"code":0,"data":{"balance":1}}`
		case req.Method == "POST" && req.Host == "copilot.tencent.com" && req.Path == wbLotteryDrawPath:
			return 200, `{"code":0,"data":{"prize_name":"5积分"}}`
		}
		t.Errorf("unexpected request %s %s %s", req.Method, req.Host, req.Path)
		return 404, `{"code":404,"msg":"not found"}`
	}
	res, err, _ := runWBJob(t, raw, nil, wbJobGrowth, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	details, ok := res.Details.(*wbGrowthDetails)
	if !ok {
		t.Fatalf("details type = %T", res.Details)
	}
	if res.Status != automation.StatusOK || details.CreditsGained != 776 || res.Credits != 776 {
		t.Fatalf("result=%+v details=%+v", res, details)
	}
	if details.Makeup != "2026-12-15" || details.LotteryDraws != 1 || len(details.Redeemed) != 1 || details.Redeemed[0] != "7d" {
		t.Fatalf("details = %+v", details)
	}
	if len(details.Warnings) != 0 {
		t.Fatalf("warnings = %v", details.Warnings)
	}
	seenMu.Lock()
	defer seenMu.Unlock()
	var travelClaim map[string]any
	if err := json.Unmarshal([]byte(seen[wbTravelClaimPath]), &travelClaim); err != nil || travelClaim["record_id"] != float64(42) {
		t.Fatalf("travel claim body = %q err=%v", seen[wbTravelClaimPath], err)
	}
	var depart map[string]any
	if err := json.Unmarshal([]byte(seen[wbTravelDepartPath]), &depart); err != nil || depart["location_id"] != float64(1) {
		t.Fatalf("depart body = %q err=%v", seen[wbTravelDepartPath], err)
	}
	var makeup map[string]any
	if err := json.Unmarshal([]byte(seen[wbMakeupUsePath]), &makeup); err != nil || makeup["target_date"] != "2026-12-15" {
		t.Fatalf("makeup body = %q err=%v", seen[wbMakeupUsePath], err)
	}
	var redeem map[string]any
	if err := json.Unmarshal([]byte(seen[wbRedeemPath]), &redeem); err != nil || redeem["tier"] != "7d" || redeem["client_token"] == "" {
		t.Fatalf("redeem body = %q err=%v", seen[wbRedeemPath], err)
	}
	if transport.count("POST", "copilot.tencent.com", wbRedeemPath) != 1 {
		t.Fatalf("redeem calls = %d, want 1", transport.count("POST", "copilot.tencent.com", wbRedeemPath))
	}
}

func TestWorkBuddyTaskCompletionHookRunsBeforeClaim(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 30, 0, 0, time.FixedZone("CST", 8*3600))
	raw := wbCredJSON(t, siteWorkBuddy, "www.codebuddy.cn", now.Add(24*time.Hour), nil)
	progressed := false
	transport := &wbTestTransport{}
	transport.route = func(req wbRecordedRequest) (int, string) {
		mp := req.Header.Get("X-Client-Platform") == "miniprogram"
		switch {
		case req.Method == "GET" && req.Path == wbGrowthTasksV2Path && !mp:
			if progressed {
				return 200, `{"code":0,"data":{"tasks":[{"task_code":"custom_task","title":"自定义任务","accept_status":"completed","progress":{"current":1,"target":1},"reward_credit":30}]}}`
			}
			return 200, `{"code":0,"data":{"tasks":[{"task_code":"custom_task","title":"自定义任务","accept_status":"not_accepted","progress":{"current":0,"target":1},"reward_credit":30}]}}`
		case req.Method == "GET" && req.Path == wbGrowthTasksV2Path && mp:
			return 200, `{"code":0,"data":{"tasks":[]}}`
		case req.Method == "GET" && req.Path == wbGrowthTasksV1Path:
			return 404, `{"code":404,"msg":"not found"}`
		case req.Method == "POST" && req.Path == wbGrowthAcceptPath:
			return 200, `{"code":0,"data":{"results":[{"task_code":"custom_task","status":"ok"}]}}`
		case req.Method == "POST" && req.Path == "/custom_action":
			progressed = true
			return 200, `{"code":0,"data":{}}`
		case req.Method == "POST" && req.Host == "www.workbuddy.cn" && req.Path == "/activity/growth/tasks/custom_task/claim":
			return 200, `{"code":0,"data":{"credit":30,"energy":3}}`
		}
		t.Errorf("unexpected request %s %s %s", req.Method, req.Host, req.Path)
		return 404, `{"code":404,"msg":"not found"}`
	}
	registerWBTaskCompletion("custom_task", func(ctx context.Context, sess *wbAutomationSession, task wbTaskInfo) (string, error) {
		if _, err := sess.call(ctx, http.MethodPost, wbChatBase(sess.spec)+"/custom_action", sess.authHeaders, map[string]any{}); err != nil {
			return "", err
		}
		return "完成自定义任务", nil
	})
	defer registerWBTaskCompletion("custom_task", nil)
	res, err, _ := runWBJob(t, raw, nil, wbJobTasks, now, transport)
	if err != nil {
		t.Fatal(err)
	}
	details := res.Details.(*wbTasksDetails)
	if res.Status != automation.StatusOK || details.Claimed != 1 || details.CreditsGained != 30 || details.EnergyGained != 3 || len(details.Completed) != 1 {
		t.Fatalf("result=%+v details=%+v", res, details)
	}
	if transport.count("POST", "copilot.tencent.com", "/custom_action") != 1 || transport.count("POST", "www.workbuddy.cn", "/activity/growth/tasks/custom_task/claim") != 1 {
		t.Fatal("completion hook or claim was not called")
	}
}

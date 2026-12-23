package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	wbJobCheckin = "checkin"
	wbJobTasks   = "tasks"
	wbJobGrowth  = "growth"

	wbCheckinStatusPath = "/v2/billing/meter/checkin-activity-status"
	wbCheckinClaimPath  = "/v2/billing/meter/daily-checkin"

	wbGrowthTasksV2Path   = "/v2/activity/growth/tasks"
	wbGrowthTasksV1Path   = "/activity/growth/tasks"
	wbGrowthAcceptPath    = "/v2/activity/growth/tasks/accept"
	wbTaskClaimV1Prefix   = "/activity/growth/tasks/"
	wbTaskClaimV2Prefix   = "/v2/activity/growth/tasks/"
	wbTaskClaimSuffix     = "/claim"
	wbMaxAutoClaimActions = 40
)

// workbuddyAutomationProvider adapts WorkBuddy accounts to the generic
// automation engine. It uses only server-side HTTP APIs and the OAuth
// credential persisted by the host, so no desktop client is needed.
type workbuddyAutomationProvider struct{}

func (p *workbuddyAutomationProvider) ID() string   { return credentialProvider }
func (p *workbuddyAutomationProvider) Name() string { return "WorkBuddy" }
func (p *workbuddyAutomationProvider) CredentialTypes() []string {
	return []string{credentialProvider}
}

func (p *workbuddyAutomationProvider) Jobs() []automation.JobSpec {
	return []automation.JobSpec{
		{
			ID:           wbJobCheckin,
			Name:         "每日签到",
			Description:  "查询签到活动并领取当日积分，已签到视为幂等成功。",
			DefaultAt:    []string{"08:40,20:40"},
			OncePerDay:   true,
			MaxAttempts:  3,
			RetryBackoff: []time.Duration{15 * time.Minute, time.Hour, 4 * time.Hour},
			Timeout:      60 * time.Second,
		},
		{
			ID:           wbJobTasks,
			Name:         "任务中心",
			Description:  "自动接取成长中心任务，并领取已完成任务的奖励（桌面端/小程序/等级任务）。",
			DefaultAt:    []string{"09:10"},
			OncePerDay:   true,
			MaxAttempts:  3,
			RetryBackoff: []time.Duration{15 * time.Minute, time.Hour, 4 * time.Hour},
			Timeout:      120 * time.Second,
		},
		{
			ID:           wbJobGrowth,
			Name:         "成长中心福利",
			Description:  "领取 Buddy 旅行奖励、新手礼包、补偿积分、断登补签、连登兑换与抽奖。",
			DefaultAt:    []string{"09:40"},
			OncePerDay:   true,
			MaxAttempts:  3,
			RetryBackoff: []time.Duration{15 * time.Minute, time.Hour, 4 * time.Hour},
			Timeout:      120 * time.Second,
		},
	}
}

func (p *workbuddyAutomationProvider) Run(ctx context.Context, job automation.JobSpec, env *automation.Env) (automation.Result, error) {
	c, err := readCredential(env.Credential.Raw)
	if err != nil {
		return automation.Result{}, errors.New("invalid WorkBuddy credential")
	}
	spec, ok := configuredSpec(c.Site)
	if !ok {
		return automation.Result{}, errors.New("unsupported WorkBuddy build")
	}
	if providerDisabled(c.Site) {
		return automation.Result{Status: automation.StatusSkipped, Summary: "WorkBuddy 已在控制台停用"}, nil
	}
	// Enterprise accounts and the non-check-in international jobs skip without
	// touching upstream so they do not hammer unsupported endpoints.
	if strings.TrimSpace(c.EnterpriseID) != "" {
		return automation.Result{Status: automation.StatusSkipped, Summary: "企业账号不支持个人签到/成长体系"}, nil
	}
	if spec.AI && job.ID != wbJobCheckin {
		switch job.ID {
		case wbJobTasks, wbJobGrowth:
			return automation.Result{Status: automation.StatusSkipped, Summary: "WorkBuddy AI 仅支持每日签到，任务中心与成长福利暂不自动执行"}, nil
		default:
			return automation.Result{}, fmt.Errorf("unknown WorkBuddy automation job %q", job.ID)
		}
	}
	sess := &wbAutomationSession{
		env:    env,
		spec:   spec,
		cred:   c,
		authID: env.Credential.AuthID,
		client: env.HTTP,
		raw:    append([]byte(nil), env.Credential.Raw...),
	}
	if sess.client == nil {
		sess.client = &http.Client{Timeout: 30 * time.Second}
	}
	route, routeErr := resolveProxyRoute(env.Credential.Raw, nil)
	if routeErr != nil {
		return automation.Result{}, routeErr
	}
	if route.enabled {
		client := *sess.client
		client.Transport = proxyTransportFor(route)
		sess.client = &client
	}
	if err := sess.prepare(ctx); err != nil {
		return automation.Result{}, err
	}
	switch job.ID {
	case wbJobCheckin:
		return sess.runCheckin(ctx)
	case wbJobTasks:
		return sess.runTasks(ctx)
	case wbJobGrowth:
		return sess.runGrowth(ctx)
	default:
		return automation.Result{}, fmt.Errorf("unknown WorkBuddy automation job %q", job.ID)
	}
}

// directHTTPSender lets the existing renewToken() singleflight perform the
// actual token rotation over the plugin's own HTTP client while sharing the
// in-process flight with foreground host refreshes.
type directHTTPSender struct {
	ctx    context.Context
	client *http.Client
}

func (d *directHTTPSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	var out pluginapi.HTTPResponse
	ctx := d.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	var body io.Reader
	if len(req.Body) > 0 {
		body = strings.NewReader(string(req.Body))
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, body)
	if err != nil {
		return out, err
	}
	for key, values := range req.Headers {
		for _, value := range values {
			httpReq.Header.Add(key, value)
		}
	}
	client := d.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return out, err
	}
	out.StatusCode = resp.StatusCode
	out.Headers = resp.Header.Clone()
	out.Body = raw
	return out, nil
}

type wbAutomationSession struct {
	env       *automation.Env
	spec      siteSpec
	cred      credential
	authID    string
	client    *http.Client
	raw       []byte
	refreshed bool
}

func (s *wbAutomationSession) needsRefresh(now time.Time) bool {
	if s.cred.Expires <= 0 {
		return false
	}
	return !now.Add(5 * time.Minute).Before(time.UnixMilli(s.cred.Expires))
}

func (s *wbAutomationSession) prepare(ctx context.Context) error {
	if !s.needsRefresh(s.env.Now) {
		return nil
	}
	if !s.cred.refreshable(s.env.Now) {
		return signInExpired(s.spec)
	}
	return s.refreshToken(ctx, false)
}

// refreshToken reloads the latest persisted credential, then shares the
// plugin-wide singleflight in renewToken(). The reload is what prevents a
// background refresh from replaying a refresh token the host already rotated.
func (s *wbAutomationSession) refreshToken(ctx context.Context, force bool) error {
	oldAccess := s.cred.Access
	if s.env.Reload != nil {
		fresh, err := s.env.Reload(ctx)
		if err != nil {
			return fmt.Errorf("reload WorkBuddy credential: %w", err)
		}
		if len(fresh.Raw) > 0 {
			reloaded, errParse := readCredential(fresh.Raw)
			if errParse != nil {
				return errors.New("invalid WorkBuddy credential")
			}
			if spec, ok := configuredSpec(reloaded.Site); ok {
				s.spec = spec
			}
			s.cred = reloaded
			s.raw = append([]byte(nil), fresh.Raw...)
			if fresh.AuthID != "" {
				s.authID = fresh.AuthID
			}
		}
	}
	if s.refreshed {
		return nil
	}
	if !force {
		if !s.needsRefresh(s.env.Now) {
			return nil
		}
	} else if s.cred.Access != "" && s.cred.Access != oldAccess && !s.needsRefresh(s.env.Now) {
		// The host already rotated the token while this session was idle.
		return nil
	}
	if !s.cred.refreshable(s.env.Now) {
		return signInExpired(s.spec)
	}
	renewed, err := renewToken(s.authID, &directHTTPSender{ctx: ctx, client: s.client}, s.spec, s.cred)
	if err != nil {
		return err
	}
	merged, err := mergeCredentialFile(s.raw, renewed)
	if err != nil {
		return errors.New("could not encode refreshed WorkBuddy credential")
	}
	if s.env.Save != nil {
		if err := s.env.Save(ctx, merged); err != nil {
			return fmt.Errorf("persist refreshed WorkBuddy credential: %w", err)
		}
	}
	s.cred = renewed
	s.raw = merged
	s.refreshed = true
	return nil
}

func mergeCredentialFile(original []byte, c credential) ([]byte, error) {
	doc := map[string]json.RawMessage{}
	if len(original) > 0 {
		_ = json.Unmarshal(original, &doc)
	}
	if doc == nil {
		doc = map[string]json.RawMessage{}
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var own map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &own); err != nil {
		return nil, err
	}
	for key, value := range own {
		doc[key] = value
	}
	if _, ok := doc["type"]; !ok {
		doc["type"] = json.RawMessage(`"` + credentialProvider + `"`)
	}
	if _, ok := doc["email"]; !ok {
		if label, err := json.Marshal(c.label()); err == nil {
			doc["email"] = label
		}
	}
	if _, ok := doc["oauth_provider"]; !ok {
		if site, err := json.Marshal(c.Site); err == nil {
			doc["oauth_provider"] = site
		}
	}
	return json.MarshalIndent(doc, "", "  ")
}

type wbCallResult struct {
	Status int
	Header http.Header
	Env    apiEnvelope
	Data   json.RawMessage
	Top    map[string]json.RawMessage
}

func (s *wbAutomationSession) authHeaders() http.Header {
	h := http.Header{}
	signHeaders(s.spec, s.cred, h)
	h.Set("Accept", "application/json")
	h.Set("Content-Type", "application/json")
	return h
}

func (s *wbAutomationSession) webHeaders() http.Header {
	h := s.authHeaders()
	base := wbWebBase(s.spec)
	h.Set("Origin", base)
	h.Set("Referer", base+"/profile/growth-center")
	h.Set("X-Client-Platform", "web")
	return h
}

func (s *wbAutomationSession) billingHeaders() http.Header {
	h := s.authHeaders()
	if s.spec.AI {
		base := wbBillingBase(s.spec, s.cred)
		h.Set("Origin", base)
		h.Set("Referer", base+"/")
		h.Set("X-CodeBuddy-Request", "1")
		return h
	}
	// Billing lives on the codebuddy host for the China build; give it the
	// matching X-Domain even when the stored credential carries no domain.
	host := strings.TrimPrefix(wbBillingBase(s.spec, s.cred), "https://")
	h.Set("X-Domain", host)
	return h
}

func (s *wbAutomationSession) doOnce(ctx context.Context, method, target string, headers http.Header, body any) (wbCallResult, error) {
	var out wbCallResult
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return out, err
		}
	}
	var reader io.Reader
	if payload != nil {
		reader = strings.NewReader(string(payload))
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return out, errors.New("WorkBuddy request could not be prepared")
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	if body == nil {
		req.Header.Del("Content-Type")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, errors.New("WorkBuddy request failed")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return out, errors.New("WorkBuddy response could not be read")
	}
	out.Status = resp.StatusCode
	out.Header = resp.Header.Clone()
	env, data := parseEnvelope(raw)
	out.Env = env
	out.Data = data
	_ = json.Unmarshal(raw, &out.Top)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || env.refused() {
		message := env.message()
		if message == "" && len(raw) > 0 && !isJSONObject(raw) {
			message = strings.TrimSpace(string(raw))
			if len(message) > 200 {
				message = message[:200]
			}
		}
		return out, &wbError{Status: resp.StatusCode, Code: env.code(), Message: message}
	}
	return out, nil
}

func isJSONObject(raw []byte) bool {
	for _, b := range raw {
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		case '{':
			return true
		default:
			return false
		}
	}
	return false
}

func codeOf(err error) string {
	var e *wbError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func (s *wbAutomationSession) call(ctx context.Context, method, target string, headersFn func() http.Header, body any) (wbCallResult, error) {
	res, err := s.doOnce(ctx, method, target, headersFn(), body)
	if err == nil || statusOf(err) != http.StatusUnauthorized {
		return res, err
	}
	if !s.cred.refreshable(s.env.Now) {
		return res, err
	}
	if refreshErr := s.refreshToken(ctx, true); refreshErr != nil {
		return res, refreshErr
	}
	return s.doOnce(ctx, method, target, headersFn(), body)
}

func (s *wbAutomationSession) callPaths(ctx context.Context, method, base string, paths []string, headersFn func() http.Header, body any) (wbCallResult, error) {
	var res wbCallResult
	var err error
	for i, path := range paths {
		res, err = s.call(ctx, method, strings.TrimRight(base, "/")+path, headersFn, body)
		if err == nil {
			return res, nil
		}
		if statusOf(err) != http.StatusNotFound || i == len(paths)-1 {
			return res, err
		}
	}
	return res, err
}

func wbChatBase(spec siteSpec) string { return strings.TrimRight(spec.Endpoint, "/") }

func wbWebBase(spec siteSpec) string {
	if spec.AI {
		return strings.TrimRight(spec.Endpoint, "/")
	}
	return "https://www.workbuddy.cn"
}

func wbBillingBase(spec siteSpec, c credential) string {
	if spec.AI {
		domain := strings.ToLower(strings.TrimSpace(c.Domain))
		if domain == "codebuddy.ai" || strings.HasSuffix(domain, ".codebuddy.ai") {
			return "https://www.codebuddy.ai"
		}
		return strings.TrimRight(spec.Endpoint, "/")
	}
	if domain := strings.ToLower(strings.TrimSpace(c.Domain)); domain == "www.codebuddy.cn" || strings.HasSuffix(domain, ".codebuddy.cn") {
		return "https://" + domain
	}
	return "https://www.codebuddy.cn"
}

func (s *wbAutomationSession) billingPaths(path string) []string {
	if strings.HasPrefix(path, "/v2/") {
		return []string{path, strings.TrimPrefix(path, "/v2")}
	}
	if strings.HasPrefix(path, "/billing/") {
		return []string{path, "/v2" + path}
	}
	return []string{path}
}

func (s *wbAutomationSession) growthPaths(path string) []string {
	if strings.HasPrefix(path, "/v2/") {
		return []string{path, strings.TrimPrefix(path, "/v2")}
	}
	if strings.HasPrefix(path, "/activity/") {
		return []string{path, "/v2" + path}
	}
	return []string{path}
}

func (s *wbAutomationSession) billingCall(ctx context.Context, method, path string, body any) (wbCallResult, error) {
	return s.callPaths(ctx, method, wbBillingBase(s.spec, s.cred), s.billingPaths(path), s.billingHeaders, body)
}

func (s *wbAutomationSession) growthCall(ctx context.Context, method, path string, body any) (wbCallResult, error) {
	return s.callPaths(ctx, method, wbChatBase(s.spec), s.growthPaths(path), s.authHeaders, body)
}

func (s *wbAutomationSession) mpHeaders() http.Header {
	h := s.authHeaders()
	h.Set("X-Client-Platform", "miniprogram")
	return h
}

func (s *wbAutomationSession) mpGrowthCall(ctx context.Context, method, path string, body any) (wbCallResult, error) {
	return s.callPaths(ctx, method, wbChatBase(s.spec), s.growthPaths(path), s.mpHeaders, body)
}

func (s *wbAutomationSession) webCall(ctx context.Context, method, path string, body any) (wbCallResult, error) {
	return s.call(ctx, method, wbWebBase(s.spec)+path, s.webHeaders, body)
}

func rawInt64(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		if v, err := n.Int64(); err == nil {
			return v, true
		}
		if f, err := n.Float64(); err == nil {
			return int64(f), true
		}
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, false
		}
		var v int64
		if _, err := fmt.Sscanf(s, "%d", &v); err == nil {
			return v, true
		}
	}
	return 0, false
}

func mapInt64(m map[string]json.RawMessage, keys ...string) (int64, bool) {
	for _, key := range keys {
		if raw, ok := m[key]; ok {
			if v, ok := rawInt64(raw); ok {
				return v, true
			}
		}
	}
	return 0, false
}

func rawBool(raw json.RawMessage) (bool, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true", "1":
			return true, true
		case "false", "0":
			return false, true
		}
	}
	return false, false
}

func mapBool(m map[string]json.RawMessage, keys ...string) (bool, bool) {
	for _, key := range keys {
		if raw, ok := m[key]; ok {
			if b, ok := rawBool(raw); ok {
				return b, true
			}
		}
	}
	return false, false
}

func decodeObject(raw json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		out = map[string]json.RawMessage{}
	}
	return out
}

func firstJSONString(m map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		raw, ok := m[key]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return strings.TrimSpace(s)
		}
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			return n.String()
		}
	}
	return ""
}

func isAlreadyCheckin(err error) bool {
	if err == nil {
		return false
	}
	var wbErr *wbError
	if !errors.As(err, &wbErr) {
		return false
	}
	msg := strings.ToLower(wbErr.Message)
	if strings.Contains(msg, "已签到") || strings.Contains(msg, "已签") || strings.Contains(msg, "已领") || strings.Contains(msg, "already") {
		return true
	}
	return wbErr.Code == "10001" && !strings.Contains(msg, "企业账号")
}

func isEnterpriseUnsupported(err error) bool {
	var wbErr *wbError
	if !errors.As(err, &wbErr) {
		return false
	}
	msg := strings.ToLower(wbErr.Message)
	return strings.Contains(msg, "企业账号") || (strings.Contains(msg, "enterprise") && (strings.Contains(msg, "not support") || strings.Contains(msg, "unsupported")))
}

type wbCheckinStatus struct {
	Active       *bool
	CheckedIn    bool
	StreakDays   int64
	TodayCredit  int64
	DailyCredit  int64
	TotalCredits int64
	HasTotal     bool
}

func parseCheckinStatus(m map[string]json.RawMessage) wbCheckinStatus {
	var st wbCheckinStatus
	if active, ok := mapBool(m, "active"); ok {
		st.Active = &active
	}
	if checked, ok := mapBool(m, "today_checked_in", "checked_in", "todayCheckedIn"); ok {
		st.CheckedIn = checked
	}
	st.StreakDays, _ = mapInt64(m, "streak_days", "streakDays")
	st.TodayCredit, _ = mapInt64(m, "today_credit", "todayCredit")
	st.DailyCredit, _ = mapInt64(m, "daily_credit", "dailyCredit")
	if total, ok := mapInt64(m, "total_credits", "totalCredits", "total_credit", "credits", "balance"); ok {
		st.TotalCredits = total
		st.HasTotal = true
	}
	return st
}

func (s *wbAutomationSession) runCheckin(ctx context.Context) (automation.Result, error) {
	body := map[string]any{}
	res, err := s.billingCall(ctx, http.MethodPost, wbCheckinStatusPath, body)
	if err != nil {
		if codeOf(err) == "41000" {
			return automation.Result{Status: automation.StatusSkipped, Summary: "签到活动未开启或已结束"}, nil
		}
		if statusOf(err) == http.StatusNotFound {
			return automation.Result{Status: automation.StatusSkipped, Summary: "签到活动当前不可用"}, nil
		}
		if isEnterpriseUnsupported(err) {
			return automation.Result{Status: automation.StatusSkipped, Summary: "企业账号不支持签到"}, nil
		}
		return automation.Result{}, fmt.Errorf("查询签到状态失败: %v", err)
	}
	data := decodeObject(res.Data)
	if len(data) == 0 {
		data = res.Top
	}
	st := parseCheckinStatus(data)
	if st.Active != nil && !*st.Active {
		return automation.Result{Status: automation.StatusSkipped, Summary: "签到活动未开启"}, nil
	}
	if st.CheckedIn {
		credits := st.TodayCredit
		if credits == 0 {
			credits = st.DailyCredit
		}
		summary := "今日已签到"
		if st.StreakDays > 0 {
			summary = fmt.Sprintf("今日已签到（连续 %d 天）", st.StreakDays)
		}
		return s.withStreakSteward(ctx, automation.Result{
			Status:  automation.StatusSkipped,
			Summary: summary,
			Details: map[string]any{
				"already_checked_in": true,
				"streak_days":        st.StreakDays,
				"today_credit":       credits,
				"total_credits":      st.TotalCredits,
			},
		}), nil
	}

	claim, err := s.billingCall(ctx, http.MethodPost, wbCheckinClaimPath, body)
	if err != nil {
		if codeOf(err) == "41000" {
			return automation.Result{Status: automation.StatusSkipped, Summary: "签到活动未开启或已结束"}, nil
		}
		if isEnterpriseUnsupported(err) {
			return automation.Result{Status: automation.StatusSkipped, Summary: "企业账号不支持签到"}, nil
		}
		if isAlreadyCheckin(err) {
			return s.withStreakSteward(ctx, automation.Result{Status: automation.StatusSkipped, Summary: "今日已签到（幂等）"}), nil
		}
		return automation.Result{}, fmt.Errorf("领取签到积分失败: %v", err)
	}
	credit, _ := mapInt64(claim.Top, "credit", "credits", "today_credit", "todayCredit", "reward", "amount")
	claimData := decodeObject(claim.Data)
	if credit == 0 {
		credit, _ = mapInt64(claimData, "credit", "credits", "today_credit", "todayCredit", "reward", "amount", "credit_granted")
	}
	delayed, _ := mapBool(claimData, "credit_delayed", "creditDelayed")
	if !delayed {
		delayed, _ = mapBool(claim.Top, "credit_delayed", "creditDelayed")
	}
	streak, _ := mapInt64(claim.Top, "streak_days", "streakDays")
	if streak == 0 {
		streak, _ = mapInt64(claimData, "streak_days", "streakDays")
	}
	total, hasTotal := mapInt64(claimData, "total_credits", "totalCredits", "total_credit", "credits", "balance")
	if !hasTotal {
		total, hasTotal = mapInt64(claim.Top, "total_credits", "totalCredits")
	}
	// One best-effort read-back gives the streak/total when the claim response
	// only contains the immediate reward.
	if statusRes, statusErr := s.billingCall(ctx, http.MethodPost, wbCheckinStatusPath, body); statusErr == nil {
		freshData := decodeObject(statusRes.Data)
		if len(freshData) == 0 {
			freshData = statusRes.Top
		}
		fresh := parseCheckinStatus(freshData)
		if streak == 0 {
			streak = fresh.StreakDays
		}
		if !hasTotal && fresh.HasTotal {
			total, hasTotal = fresh.TotalCredits, true
		}
		if credit == 0 {
			credit = fresh.TodayCredit
			if credit == 0 {
				credit = fresh.DailyCredit
			}
		}
	}
	summary := "签到成功"
	if delayed {
		summary = "签到成功，积分待入账"
	} else if credit > 0 {
		summary += fmt.Sprintf(" +%d 积分", credit)
	}
	if streak > 0 {
		summary += fmt.Sprintf("（连续 %d 天）", streak)
	}
	return s.withStreakSteward(ctx, automation.Result{
		Status:  automation.StatusOK,
		Summary: summary,
		Credits: float64(credit),
		Details: map[string]any{
			"already_checked_in": false,
			"credits_gained":     credit,
			"streak_days":        streak,
			"total_credits":      total,
			"has_total":          hasTotal,
		},
	}), nil
}

// withStreakSteward optionally closes the streak redemption + lottery loop after
// a China personal account check-in. Reward claiming only; no activity is
// fabricated and failures stay warnings on the completed check-in result.
func (s *wbAutomationSession) withStreakSteward(ctx context.Context, res automation.Result) automation.Result {
	if !getConfig().Automation.StreakRedeemOnCheckin || s.spec.AI || strings.TrimSpace(s.cred.EnterpriseID) != "" {
		return res
	}
	g := &wbGrowthDetails{}
	steps := []struct {
		name string
		run  func(context.Context, *wbGrowthDetails) error
	}{{"redeem", s.stepRedeem}, {"lottery", s.stepLottery}}
	for _, step := range steps {
		if ctx.Err() != nil {
			return res
		}
		if err := step.run(ctx, g); err != nil {
			g.warnf("%s: %v", step.name, err)
		}
	}
	details := map[string]any{}
	if existing, ok := res.Details.(map[string]any); ok && existing != nil {
		for k, v := range existing {
			details[k] = v
		}
	}
	if len(g.Redeemed) > 0 {
		details["streak_redeemed"] = append([]string(nil), g.Redeemed...)
	}
	if g.LotteryDraws > 0 {
		details["lottery_draws"] = g.LotteryDraws
	}
	if len(g.Actions) > 0 {
		details["streak_actions"] = append([]string(nil), g.Actions...)
		res.Summary += fmt.Sprintf("，连登补领 %d 项", len(g.Actions))
	}
	if len(g.Warnings) > 0 {
		details["streak_warnings"] = append([]string(nil), g.Warnings...)
	}
	res.Credits += float64(g.CreditsGained)
	res.Details = details
	return res
}

package main

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	miniMaxCodeQuotaLegacyPath    = "/v1/api/openplatform/coding_plan/remains?business=Agent&device_platform=desktop"
	miniMaxCodeQuotaCurrentCNPath = "/backend/account/token_plan/remains_percent"
	miniMaxCodeMatrixSalt         = "I*7Cf%WZ#S&%1RlZJ&C2"
)

type miniMaxCodeQuotaRemain struct {
	ModelName            string   `json:"model_name"`
	StartTime            *float64 `json:"start_time"`
	EndTime              *float64 `json:"end_time"`
	RemainsTime          *float64 `json:"remains_time"`
	IntervalStatus       *float64 `json:"current_interval_status"`
	IntervalTotal        *float64 `json:"current_interval_total_count"`
	IntervalUsage        *float64 `json:"current_interval_usage_count"`
	IntervalPercent      *float64 `json:"current_interval_remaining_percent"`
	IntervalUsedPercent  *float64 `json:"current_interval_used_percent"`
	IntervalTotalPercent *float64 `json:"current_interval_total_percent"`
	WeeklyStatus         *float64 `json:"current_weekly_status"`
	WeeklyStartTime      *float64 `json:"weekly_start_time"`
	WeeklyTotal          *float64 `json:"current_weekly_total_count"`
	WeeklyUsage          *float64 `json:"current_weekly_usage_count"`
	WeeklyPercent        *float64 `json:"current_weekly_remaining_percent"`
	WeeklyUsedPercent    *float64 `json:"current_weekly_used_percent"`
	WeeklyTotalPercent   *float64 `json:"current_weekly_total_percent"`
	WeeklyEndTime        *float64 `json:"weekly_end_time"`
	WeeklyRemainsTime    *float64 `json:"weekly_remains_time"`
	WeeklyBoostPermille  *float64 `json:"weekly_boost_permille"`
}

type miniMaxCodeQuotaMembership struct {
	GroupID              string
	HasTokenPlan         *bool
	PlanName             string
	TokenPlanTier        string
	TokenPlanExpiresAtMs int64
	TokenPlanRemains     *float64
	OpRemaining          *float64
	OpFreeRemaining      *float64
	OpPurchasedRemaining *float64
}

type miniMaxCodeQuotaWorkspace struct {
	id         any
	membership miniMaxCodeQuotaMembership
}

func miniMaxCodeQuotaSubscription(site miniMaxCodeSite, membership miniMaxCodeQuotaMembership) *pluginapi.QuotaSubscription {
	plan, tierID := miniMaxCodeQuotaPlan(membership)
	return &pluginapi.QuotaSubscription{
		Plan:     plan,
		TierName: miniMaxCodeRegionName(site.Region),
		TierID:   tierID,
	}
}

func miniMaxCodeQuotaPlan(membership miniMaxCodeQuotaMembership) (string, string) {
	if miniMaxCodeQuotaTokenPlanActive(membership) {
		plan := "MiniMax Token Plan"
		if tier := strings.TrimSpace(membership.TokenPlanTier); tier != "" {
			runes := []rune(tier)
			plan += " " + strings.ToUpper(string(runes[0])) + string(runes[1:])
		}
		return plan, "minimax-token-plan"
	}
	if plan := strings.TrimSpace(membership.PlanName); plan != "" {
		return plan, "minimax"
	}
	return "MiniMax Code M Plan", "minimax"
}

func miniMaxCodeQuotaTokenPlanActive(membership miniMaxCodeQuotaMembership) bool {
	if membership.HasTokenPlan != nil {
		return *membership.HasTokenPlan
	}
	return strings.TrimSpace(membership.TokenPlanTier) != "" ||
		membership.TokenPlanExpiresAtMs > 0 ||
		membership.TokenPlanRemains != nil
}

func miniMaxCodeQuotaCandidates(site miniMaxCodeSite, override string) ([]string, error) {
	base, err := miniMaxCodeQuotaBase(site, override)
	if err != nil {
		return nil, err
	}
	base = strings.TrimRight(base, "/")
	candidates := []string{base + miniMaxCodeQuotaLegacyPath}
	if strings.TrimSpace(override) == "" && site.Region == "cn" {
		candidates = append(candidates, "https://www.minimax.cn"+miniMaxCodeQuotaCurrentCNPath)
	}
	return candidates, nil
}

func miniMaxCodeQuotaMembershipFromMap(source map[string]any) miniMaxCodeQuotaMembership {
	var out miniMaxCodeQuotaMembership
	if source == nil {
		return out
	}
	out.GroupID = miniMaxCodeFirstScalarString(source, "op_group_id", "group_id")
	out.PlanName = miniMaxCodeFirstString(source, "plan_name", "planName")
	out.TokenPlanTier = miniMaxCodeFirstString(source, "token_plan_tier", "tokenPlanTier")
	if value, ok := miniMaxCodeQuotaFirstTimestampMs(source, "token_plan_expires_at", "tokenPlanExpiresAt"); ok {
		out.TokenPlanExpiresAtMs = value
	}
	out.TokenPlanRemains = miniMaxCodeQuotaNumberPointer(source, "tp_remains", "token_plan_remains", "tokenPlanRemains")
	if value, ok := miniMaxCodeAsBool(source["has_token_plan"]); ok {
		out.HasTokenPlan = &value
	} else if value, ok := miniMaxCodeAsBool(source["hasTokenPlan"]); ok {
		out.HasTokenPlan = &value
	}
	if summary := miniMaxCodeNestedMap(source, "op_credit_summary", "opCreditSummary"); summary != nil {
		out.OpRemaining = miniMaxCodeQuotaNumberPointer(summary, "total_remaining_amount", "totalRemainingAmount")
		out.OpFreeRemaining = miniMaxCodeQuotaNumberPointer(summary, "free_remaining_amount", "freeRemainingAmount")
		out.OpPurchasedRemaining = miniMaxCodeQuotaNumberPointer(summary, "purchased_remaining_amount", "purchasedRemainingAmount")
	}
	if out.OpRemaining == nil {
		out.OpRemaining = miniMaxCodeQuotaNumberPointer(source, "opcredit_balance", "op_credit_balance", "total_remains_credit")
	}
	return out
}

func miniMaxCodeQuotaMergeMembership(first, second miniMaxCodeQuotaMembership) miniMaxCodeQuotaMembership {
	out := miniMaxCodeQuotaMembership{
		GroupID:              firstNonEmpty(first.GroupID, second.GroupID),
		PlanName:             firstNonEmpty(first.PlanName, second.PlanName),
		TokenPlanTier:        firstNonEmpty(first.TokenPlanTier, second.TokenPlanTier),
		TokenPlanExpiresAtMs: first.TokenPlanExpiresAtMs,
		TokenPlanRemains:     miniMaxCodeQuotaFirstNumber(first.TokenPlanRemains, second.TokenPlanRemains),
		OpRemaining:          miniMaxCodeQuotaFirstNumber(first.OpRemaining, second.OpRemaining),
		OpFreeRemaining:      miniMaxCodeQuotaFirstNumber(first.OpFreeRemaining, second.OpFreeRemaining),
		OpPurchasedRemaining: miniMaxCodeQuotaFirstNumber(first.OpPurchasedRemaining, second.OpPurchasedRemaining),
	}
	if out.TokenPlanExpiresAtMs <= 0 {
		out.TokenPlanExpiresAtMs = second.TokenPlanExpiresAtMs
	}
	switch {
	case first.HasTokenPlan != nil && *first.HasTokenPlan:
		out.HasTokenPlan = first.HasTokenPlan
	case second.HasTokenPlan != nil && *second.HasTokenPlan:
		out.HasTokenPlan = second.HasTokenPlan
	case first.HasTokenPlan != nil:
		out.HasTokenPlan = first.HasTokenPlan
	case second.HasTokenPlan != nil:
		out.HasTokenPlan = second.HasTokenPlan
	}
	return out
}

func miniMaxCodeQuotaMembershipFromBody(body map[string]any) miniMaxCodeQuotaMembership {
	root := miniMaxCodeQuotaMembershipFromMap(body)
	data := miniMaxCodeAsMap(body["data"])
	return miniMaxCodeQuotaMergeMembership(miniMaxCodeQuotaMembershipFromMap(data), root)
}

func miniMaxCodeQuotaNumberPointer(source map[string]any, keys ...string) *float64 {
	if source == nil {
		return nil
	}
	for _, key := range keys {
		raw, ok := source[key]
		if !ok || raw == nil {
			continue
		}
		if value, ok := miniMaxCodeAsNumber(raw); ok {
			return &value
		}
	}
	return nil
}

func miniMaxCodeQuotaFirstNumber(first, second *float64) *float64 {
	if first != nil {
		return first
	}
	return second
}

func miniMaxCodeQuotaFirstTimestampMs(source map[string]any, keys ...string) (int64, bool) {
	if source == nil {
		return 0, false
	}
	for _, key := range keys {
		raw, ok := source[key]
		if !ok || raw == nil {
			continue
		}
		if value, ok := miniMaxCodeQuotaTimestampMs(raw); ok {
			return value, true
		}
	}
	return 0, false
}

func miniMaxCodeQuotaTimestampMs(raw any) (int64, bool) {
	if number, ok := miniMaxCodeAsNumber(raw); ok {
		if number <= 0 {
			return 0, false
		}
		if number > 1_000_000_000_000 {
			return int64(number), true
		}
		return int64(number * 1000), true
	}
	if text, ok := raw.(string); ok {
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(text)); err == nil {
			return parsed.UnixMilli(), true
		}
	}
	return 0, false
}

func miniMaxCodeQuotaWorkspaceID(value any) (any, bool) {
	switch typed := value.(type) {
	case string:
		if text := strings.TrimSpace(typed); text != "" {
			return text, true
		}
	case float64:
		if !math.IsNaN(typed) && !math.IsInf(typed, 0) && typed >= 0 {
			return typed, true
		}
	case int:
		if typed >= 0 {
			return typed, true
		}
	case int64:
		if typed >= 0 {
			return typed, true
		}
	case json.Number:
		if number, err := typed.Float64(); err == nil && number >= 0 {
			return number, true
		}
	}
	return nil, false
}

func miniMaxCodeQuotaPersonalWorkspace(body map[string]any) *miniMaxCodeQuotaWorkspace {
	if body == nil {
		return nil
	}
	data := miniMaxCodeAsMap(body["data"])
	workspaces, _ := body["workspaces"].([]any)
	if len(workspaces) == 0 && data != nil {
		workspaces, _ = data["workspaces"].([]any)
	}
	for _, raw := range workspaces {
		workspace := miniMaxCodeAsMap(raw)
		if workspace == nil {
			continue
		}
		kind, ok := miniMaxCodeAsNumber(workspace["workspace_type"])
		if !ok || kind != 0 {
			continue
		}
		id, ok := miniMaxCodeQuotaWorkspaceID(workspace["workspace_id"])
		if !ok {
			continue
		}
		return &miniMaxCodeQuotaWorkspace{
			id:         id,
			membership: miniMaxCodeQuotaMembershipFromMap(workspace),
		}
	}
	return nil
}

func miniMaxCodeMD5(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

// miniMaxCodeEncodeURIComponent matches JavaScript's encodeURIComponent for
// the ASCII paths and query strings used by MiniMax's signed matrix endpoints.
func miniMaxCodeEncodeURIComponent(value string) string {
	var builder strings.Builder
	for index := 0; index < len(value); index++ {
		ch := value[index]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.' || ch == '!' || ch == '~' || ch == '*' || ch == '\'' || ch == '(' || ch == ')' {
			builder.WriteByte(ch)
			continue
		}
		builder.WriteByte('%')
		const hexDigits = "0123456789ABCDEF"
		builder.WriteByte(hexDigits[ch>>4])
		builder.WriteByte(hexDigits[ch&0x0f])
	}
	return builder.String()
}

func miniMaxCodeMatrixQuery(site miniMaxCodeSite, now time.Time, realUserID string) string {
	language := strings.TrimSpace(site.Lang)
	if language == "" {
		language = "zh"
		if site.Region == "global" {
			language = "en"
		}
	}
	region := strings.TrimSpace(site.QueryRegion)
	if region == "" {
		region = "cn"
		if site.Region == "global" {
			region = "en"
		}
	}
	if strings.TrimSpace(realUserID) == "" {
		realUserID = "0"
	}
	pairs := [][2]string{
		{"device_platform", "web"},
		{"biz_id", "3"},
		{"app_id", "3001"},
		{"version_code", "22201"},
		{"unix", strconv.FormatInt(now.UnixMilli(), 10)},
		{"timezone_offset", miniMaxCodeTimezoneOffset()},
		{"sys_language", language},
		{"lang", language},
		{"device_id", "0"},
		{"user_id", realUserID},
		{"client", "desktop"},
		{"region", region},
		{"is_desktop", "1"},
	}
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		parts = append(parts, pair[0]+"="+url.QueryEscape(pair[1]))
	}
	return strings.Join(parts, "&")
}

func miniMaxCodeMatrixRequest(sender httpSender, credential miniMaxCodeCredential, site miniMaxCodeSite, method, endpoint, body, realUserID string, now time.Time) (map[string]any, error) {
	target := endpoint + "?" + miniMaxCodeMatrixQuery(site, now, realUserID)
	parsed, err := url.Parse(target)
	if err != nil {
		return nil, errors.New("invalid MiniMax Code account endpoint")
	}
	bodyForSignature := body
	yyBody := body
	if method == http.MethodGet {
		bodyForSignature = ""
		yyBody = "{}"
	}
	pathWithSearch := parsed.EscapedPath() + "?" + parsed.RawQuery
	yy := miniMaxCodeMD5(miniMaxCodeEncodeURIComponent(pathWithSearch) + "_" + yyBody + miniMaxCodeMD5(strconv.FormatInt(now.UnixMilli(), 10)) + "ooui")
	second := strconv.FormatInt(now.Unix(), 10)
	headers := http.Header{
		"Accept":        {"application/json"},
		"Content-Type":  {"application/json"},
		"User-Agent":    {"MiniMaxCode"},
		"Authorization": {miniMaxCodeBearer(credential)},
		"yy":            {yy},
		"x-timestamp":   {second},
		"x-signature":   {miniMaxCodeMD5(second + miniMaxCodeMatrixSalt + bodyForSignature)},
	}
	var payload []byte
	if method != http.MethodGet && body != "" {
		payload = []byte(body)
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{Method: method, URL: target, Headers: headers, Body: payload})
	if err != nil {
		return nil, pluginabi.NewError("transport_error", "MiniMax Code account request failed", http.StatusServiceUnavailable)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("MiniMax Code account request failed (HTTP %d)", resp.StatusCode)
	}
	if info := parseMiniMaxCodeFailure(resp.Body); miniMaxCodeFailurePresent(info) {
		classified := miniMaxCodeClassifiedError(credential, resp.StatusCode, resp.Headers, info)
		var detail *pluginabi.Error
		if errors.As(classified, &detail) && detail.Code == "reauth_required" {
			return nil, classified
		}
		return nil, errors.New("MiniMax Code account request was refused")
	}
	var root map[string]any
	if json.Unmarshal(resp.Body, &root) != nil || root == nil {
		return nil, errors.New("MiniMax Code returned an invalid account response")
	}
	return root, nil
}

func miniMaxCodeQuotaResolveMembership(sender httpSender, credential miniMaxCodeCredential, site miniMaxCodeSite) (miniMaxCodeQuotaMembership, error) {
	base := strings.TrimRight(site.AgentBase, "/")
	now := time.Now()
	info, err := miniMaxCodeMatrixRequest(sender, credential, site, http.MethodGet, base+"/v1/api/user/info", "", "", now)
	if err != nil {
		return miniMaxCodeQuotaMembership{}, err
	}
	realUserID := ""
	data := miniMaxCodeAsMap(info["data"])
	for _, user := range []map[string]any{
		miniMaxCodeAsMap(data["userInfo"]),
		miniMaxCodeAsMap(data["user_info"]),
		miniMaxCodeAsMap(info["userInfo"]),
		miniMaxCodeAsMap(info["user_info"]),
		data,
	} {
		if user == nil {
			continue
		}
		if value := miniMaxCodeFirstScalarString(user, "realUserID", "real_user_id"); value != "" {
			realUserID = value
			break
		}
	}
	if realUserID == "" {
		return miniMaxCodeQuotaMembership{}, errors.New("MiniMax Code account ID is unavailable")
	}
	extra, err := miniMaxCodeMatrixRequest(sender, credential, site, http.MethodPost, base+"/matrix/api/v1/user/get_user_extra_info", "{}", realUserID, time.Now())
	if err != nil {
		var detail *pluginabi.Error
		if errors.As(err, &detail) && detail.Code == "reauth_required" {
			return miniMaxCodeQuotaMembership{}, err
		}
		extra = nil
	}
	if workspace := miniMaxCodeQuotaPersonalWorkspace(extra); workspace != nil {
		payload, _ := json.Marshal(map[string]any{"workspace_id": workspace.id})
		membershipBody, membershipErr := miniMaxCodeMatrixRequest(sender, credential, site, http.MethodPost, base+"/matrix/api/v1/commerce/get_membership_info", string(payload), realUserID, time.Now())
		if membershipErr != nil {
			var detail *pluginabi.Error
			if errors.As(membershipErr, &detail) && detail.Code == "reauth_required" {
				return miniMaxCodeQuotaMembership{}, membershipErr
			}
			return workspace.membership, nil
		}
		return miniMaxCodeQuotaMergeMembership(workspace.membership, miniMaxCodeQuotaMembershipFromBody(membershipBody)), nil
	}
	fallback, err := miniMaxCodeMatrixRequest(sender, credential, site, http.MethodPost, base+"/matrix/api/v1/commerce/get_membership_info", "{}", realUserID, time.Now())
	if err != nil {
		return miniMaxCodeQuotaMembership{}, err
	}
	return miniMaxCodeQuotaMembershipFromBody(fallback), nil
}

func miniMaxCodeQuotaFetch(req pluginapi.QuotaFetchRequest, sender httpSender) (pluginapi.QuotaFetchResponse, error) {
	credential, err := readMiniMaxCodeCredential(req.StorageJSON)
	if err != nil || credential.accessToken() == "" {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	site := miniMaxCodeSiteForRegion(credential.Region)
	membership := miniMaxCodeQuotaMembership{GroupID: strings.TrimSpace(credential.GroupID)}
	membershipResolved := false
	if strings.TrimSpace(miniMaxCodeBaseOverride(credential)) == "" {
		resolved, resolveErr := miniMaxCodeQuotaResolveMembership(sender, credential, site)
		if resolveErr != nil {
			var detail *pluginabi.Error
			if errors.As(resolveErr, &detail) && detail.Code == "reauth_required" {
				return pluginapi.QuotaFetchResponse{}, resolveErr
			}
		} else {
			membership = miniMaxCodeQuotaMergeMembership(membership, resolved)
			membershipResolved = true
		}
	}
	if membership.HasTokenPlan != nil && !*membership.HasTokenPlan {
		return miniMaxCodeQuotaResponse(site, membership, nil), nil
	}
	candidates, err := miniMaxCodeQuotaCandidates(site, miniMaxCodeBaseOverride(credential))
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	headers := http.Header{
		"Accept":        {"application/json"},
		"Authorization": {miniMaxCodeBearer(credential)},
		"User-Agent":    {"MiniMaxCode"},
	}
	if membership.GroupID != "" {
		headers.Set("X-Group-Id", membership.GroupID)
	}
	groups, answered, usageErr := miniMaxCodeQuotaFetchWindows(sender, credential, site, candidates, headers)
	if usageErr != nil {
		var detail *pluginabi.Error
		if errors.As(usageErr, &detail) && detail.Code == "reauth_required" {
			return pluginapi.QuotaFetchResponse{}, usageErr
		}
		if !membershipResolved && !miniMaxCodeQuotaHasAccountData(membership) {
			return pluginapi.QuotaFetchResponse{}, usageErr
		}
	}
	if len(groups) == 0 && !answered && !membershipResolved && !miniMaxCodeQuotaHasAccountData(membership) {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("usage_error", "MiniMax Code usage could not be read", http.StatusBadGateway)
	}
	return miniMaxCodeQuotaResponse(site, membership, groups), nil
}

func miniMaxCodeQuotaFetchWindows(sender httpSender, credential miniMaxCodeCredential, site miniMaxCodeSite, candidates []string, headers http.Header) ([]pluginapi.QuotaGroup, bool, error) {
	answered := false
	for _, target := range candidates {
		resp, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodGet, URL: target, Headers: headers})
		if err != nil {
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, false, pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}
		if info := parseMiniMaxCodeFailure(resp.Body); miniMaxCodeFailurePresent(info) {
			classified := miniMaxCodeClassifiedError(credential, resp.StatusCode, resp.Headers, info)
			var detail *pluginabi.Error
			if errors.As(classified, &detail) && detail.Code == "reauth_required" {
				return nil, false, classified
			}
			continue
		}
		quota, hasWindows, err := normalizeMiniMaxCodeQuota(resp.Body, site.Region, time.Now())
		if err != nil {
			continue
		}
		answered = true
		if hasWindows {
			return quota.Groups, true, nil
		}
	}
	if answered {
		return nil, true, nil
	}
	return nil, false, pluginabi.NewError("usage_error", "MiniMax Code usage could not be read", http.StatusBadGateway)
}

func miniMaxCodeQuotaHasAccountData(membership miniMaxCodeQuotaMembership) bool {
	return membership.HasTokenPlan != nil ||
		strings.TrimSpace(membership.PlanName) != "" ||
		strings.TrimSpace(membership.TokenPlanTier) != "" ||
		membership.TokenPlanExpiresAtMs > 0 ||
		membership.TokenPlanRemains != nil ||
		membership.OpRemaining != nil ||
		membership.OpFreeRemaining != nil ||
		membership.OpPurchasedRemaining != nil
}

func miniMaxCodeQuotaResponse(site miniMaxCodeSite, membership miniMaxCodeQuotaMembership, groups []pluginapi.QuotaGroup) pluginapi.QuotaFetchResponse {
	tokenPlan := miniMaxCodeQuotaTokenPlanActive(membership)
	response := pluginapi.QuotaFetchResponse{
		Subscription: miniMaxCodeQuotaSubscription(site, membership),
		Summary:      miniMaxCodeQuotaMetrics(membership, tokenPlan),
		Groups:       groups,
	}
	if response.Groups == nil {
		response.Groups = []pluginapi.QuotaGroup{}
	}
	if tokenPlan && membership.TokenPlanExpiresAtMs > 0 {
		response.Groups = append(response.Groups, miniMaxCodeQuotaExpiryGroup(membership.TokenPlanExpiresAtMs))
	}
	return response
}

func miniMaxCodeQuotaMetrics(membership miniMaxCodeQuotaMembership, tokenPlan bool) []pluginapi.QuotaMetric {
	metrics := make([]pluginapi.QuotaMetric, 0, 4)
	if membership.OpRemaining != nil && !(tokenPlan && *membership.OpRemaining == 0) {
		metrics = append(metrics, quotaMetric("remaining", "Total remaining credits", "credits", *membership.OpRemaining))
	}
	if membership.OpFreeRemaining != nil && *membership.OpFreeRemaining > 0 {
		metrics = append(metrics, quotaMetric("free", "Free credits", "credits", *membership.OpFreeRemaining))
	}
	if membership.OpPurchasedRemaining != nil && *membership.OpPurchasedRemaining > 0 {
		metrics = append(metrics, quotaMetric("purchased", "Purchased credits", "credits", *membership.OpPurchasedRemaining))
	}
	if tokenPlan && membership.TokenPlanRemains != nil {
		metrics = append(metrics, quotaMetric("token_remaining", "Token Plan remaining", "tokens", *membership.TokenPlanRemains))
	}
	return metrics
}

func miniMaxCodeQuotaExpiryGroup(expiresAtMs int64) pluginapi.QuotaGroup {
	return pluginapi.QuotaGroup{
		DisplayName: "Plan expiry",
		Buckets: []pluginapi.QuotaBucket{{
			Window:      "Expiry",
			Description: "Plan expires " + time.UnixMilli(expiresAtMs).UTC().Format(time.RFC3339),
		}},
	}
}

func normalizeMiniMaxCodeQuota(body []byte, region string, now time.Time) (pluginapi.QuotaFetchResponse, bool, error) {
	var root map[string]any
	if json.Unmarshal(body, &root) != nil {
		return pluginapi.QuotaFetchResponse{}, false, errors.New("MiniMax Code returned an invalid usage response")
	}
	items, _ := root["model_remains"].([]any)
	if len(items) == 0 {
		data := miniMaxCodeAsMap(root["data"])
		if data != nil {
			items, _ = data["model_remains"].([]any)
		}
	}
	groups := make([]pluginapi.QuotaGroup, 0)
	for _, raw := range items {
		row := miniMaxCodeAsMap(raw)
		if row == nil {
			continue
		}
		entry := miniMaxCodeQuotaRemainFromMap(row)
		name := strings.TrimSpace(entry.ModelName)
		if name == "" {
			name = "MiniMax"
		}
		buckets := make([]pluginapi.QuotaBucket, 0, 2)
		if bucket, ok := miniMaxCodeQuotaBucket("rolling", entry.StartTime, entry.EndTime, entry.RemainsTime, entry.IntervalStatus, entry.IntervalTotal, entry.IntervalUsage, entry.IntervalPercent, entry.IntervalUsedPercent, entry.IntervalTotalPercent, false, now); ok {
			buckets = append(buckets, bucket)
		}
		weeklyTotalPercent := entry.WeeklyTotalPercent
		if weeklyTotalPercent == nil && entry.WeeklyBoostPermille != nil && *entry.WeeklyBoostPermille > 1000 {
			value := *entry.WeeklyBoostPermille / 10
			weeklyTotalPercent = &value
		}
		weeklyStart := entry.WeeklyStartTime
		if weeklyStart == nil {
			weeklyStart = entry.StartTime
		}
		if bucket, ok := miniMaxCodeQuotaBucket("weekly", weeklyStart, entry.WeeklyEndTime, entry.WeeklyRemainsTime, entry.WeeklyStatus, entry.WeeklyTotal, entry.WeeklyUsage, entry.WeeklyPercent, entry.WeeklyUsedPercent, weeklyTotalPercent, true, now); ok {
			buckets = append(buckets, bucket)
		}
		if len(buckets) == 0 {
			continue
		}
		groups = append(groups, pluginapi.QuotaGroup{DisplayName: name, Buckets: buckets})
	}
	response := pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: "MiniMax Code M Plan", TierName: miniMaxCodeRegionName(region), TierID: "minimax"},
		Groups:       groups,
	}
	return response, len(groups) > 0, nil
}

func miniMaxCodeQuotaRemainFromMap(row map[string]any) miniMaxCodeQuotaRemain {
	return miniMaxCodeQuotaRemain{
		ModelName:            miniMaxCodeFirstString(row, "model_name"),
		StartTime:            miniMaxCodeQuotaNumberFromMap(row, "start_time"),
		EndTime:              miniMaxCodeQuotaNumberFromMap(row, "end_time"),
		RemainsTime:          miniMaxCodeQuotaNumberFromMap(row, "remains_time"),
		IntervalStatus:       miniMaxCodeQuotaNumberFromMap(row, "current_interval_status"),
		IntervalTotal:        miniMaxCodeQuotaNumberFromMap(row, "current_interval_total_count"),
		IntervalUsage:        miniMaxCodeQuotaNumberFromMap(row, "current_interval_usage_count"),
		IntervalPercent:      miniMaxCodeQuotaPercentFromMap(row, "current_interval_remaining_percent"),
		IntervalUsedPercent:  miniMaxCodeQuotaPercentFromMap(row, "current_interval_used_percent"),
		IntervalTotalPercent: miniMaxCodeQuotaPercentFromMap(row, "current_interval_total_percent"),
		WeeklyStatus:         miniMaxCodeQuotaNumberFromMap(row, "current_weekly_status"),
		WeeklyStartTime:      miniMaxCodeQuotaNumberFromMap(row, "weekly_start_time"),
		WeeklyTotal:          miniMaxCodeQuotaNumberFromMap(row, "current_weekly_total_count"),
		WeeklyUsage:          miniMaxCodeQuotaNumberFromMap(row, "current_weekly_usage_count"),
		WeeklyPercent:        miniMaxCodeQuotaPercentFromMap(row, "current_weekly_remaining_percent"),
		WeeklyUsedPercent:    miniMaxCodeQuotaPercentFromMap(row, "current_weekly_used_percent"),
		WeeklyTotalPercent:   miniMaxCodeQuotaPercentFromMap(row, "current_weekly_total_percent"),
		WeeklyEndTime:        miniMaxCodeQuotaNumberFromMap(row, "weekly_end_time"),
		WeeklyRemainsTime:    miniMaxCodeQuotaNumberFromMap(row, "weekly_remains_time"),
		WeeklyBoostPermille:  miniMaxCodeQuotaNumberFromMap(row, "weekly_boost_permille"),
	}
}

func miniMaxCodeQuotaNumberFromMap(row map[string]any, keys ...string) *float64 {
	for _, key := range keys {
		raw, ok := row[key]
		if !ok || raw == nil {
			continue
		}
		if value, ok := miniMaxCodeQuotaNumber(raw); ok {
			return &value
		}
	}
	return nil
}

func miniMaxCodeQuotaPercentFromMap(row map[string]any, keys ...string) *float64 {
	for _, key := range keys {
		raw, ok := row[key]
		if !ok || raw == nil {
			continue
		}
		if text, ok := raw.(string); ok {
			raw = strings.TrimSuffix(strings.TrimSpace(text), "%")
		}
		if value, ok := miniMaxCodeQuotaNumber(raw); ok {
			return &value
		}
	}
	return nil
}

func miniMaxCodeQuotaNumber(raw any) (float64, bool) {
	if text, ok := raw.(string); ok {
		text = strings.TrimSpace(text)
		if text == "" {
			return 0, false
		}
		value, err := strconv.ParseFloat(text, 64)
		return value, err == nil && !math.IsNaN(value) && !math.IsInf(value, 0)
	}
	return miniMaxCodeAsNumber(raw)
}

func miniMaxCodeQuotaBucket(window string, startMs, endMs, remainsMs, status, total, usage, percent, usedPercent, totalPercent *float64, weekly bool, now time.Time) (pluginapi.QuotaBucket, bool) {
	valid := func(v *float64) (float64, bool) {
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			return 0, false
		}
		return *v, true
	}
	statusValue, _ := valid(status)
	var fraction float64
	var description string
	switch {
	case statusValue == 3:
		return pluginapi.QuotaBucket{}, false
	case statusValue == 2:
		fraction = 0
		description = "0 remaining"
	default:
		if value, ok := valid(percent); ok && value >= 0 && value <= 100 {
			fraction = value / 100
			description = fmt.Sprintf("%g%% remaining", value)
		} else if used, ok := valid(usedPercent); ok {
			totalValue := 100.0
			if v, ok := valid(totalPercent); ok && v > 0 {
				totalValue = v
			}
			if used < 0 {
				used = 0
			}
			if used > totalValue {
				used = totalValue
			}
			fraction = 1 - used/totalValue
			description = fmt.Sprintf("%.0f%% remaining", fraction*100)
		} else if totalValue, ok := valid(total); ok && totalValue > 0 {
			if remaining, ok := valid(usage); ok && remaining >= 0 && remaining <= totalValue {
				fraction = remaining / totalValue
				description = fmt.Sprintf("%.0f of %.0f requests remaining", remaining, totalValue)
			} else {
				return pluginapi.QuotaBucket{}, false
			}
		} else {
			return pluginapi.QuotaBucket{}, false
		}
	}
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	reset := ""
	if end, ok := valid(endMs); ok && end > 0 {
		reset = miniMaxCodeQuotaTime(end).UTC().Format(time.RFC3339Nano)
	} else if remain, ok := valid(remainsMs); ok && remain > 0 {
		reset = now.Add(time.Duration(remain) * time.Millisecond).UTC().Format(time.RFC3339Nano)
	}
	length := ""
	if weekly {
		length = "7d"
	} else if start, okStart := valid(startMs); okStart && start > 0 {
		if end, okEnd := valid(endMs); okEnd && end > start {
			duration := miniMaxCodeQuotaTime(end).Sub(miniMaxCodeQuotaTime(start))
			if duration >= time.Hour && duration%time.Hour == 0 {
				length = fmt.Sprintf("%dh", int64(duration/time.Hour))
			} else if duration > 0 {
				length = duration.Round(time.Minute).String()
			}
		}
	}
	if length != "" {
		description += " (" + length + " window)"
	}
	return pluginapi.QuotaBucket{Window: window, RemainingFraction: fraction, ResetTime: reset, Description: description}, true
}

func miniMaxCodeQuotaTime(value float64) time.Time {
	if value > 1_000_000_000_000 {
		return time.UnixMilli(int64(value))
	}
	return time.Unix(int64(value), 0)
}

func miniMaxCodeRegionName(region string) string {
	if region == "global" {
		return "Global"
	}
	return "China"
}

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
	GroupID      string
	HasTokenPlan *bool
}

type miniMaxCodeQuotaWorkspace struct {
	id         any
	membership miniMaxCodeQuotaMembership
}

func miniMaxCodeQuotaSubscription(site miniMaxCodeSite) *pluginapi.QuotaSubscription {
	return &pluginapi.QuotaSubscription{
		Plan:     "MiniMax Code M Plan",
		TierName: miniMaxCodeRegionName(site.Region),
	}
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
	if value, ok := miniMaxCodeAsBool(source["has_token_plan"]); ok {
		out.HasTokenPlan = &value
	}
	return out
}

func miniMaxCodeQuotaMergeMembership(first, second miniMaxCodeQuotaMembership) miniMaxCodeQuotaMembership {
	out := miniMaxCodeQuotaMembership{GroupID: firstNonEmpty(first.GroupID, second.GroupID)}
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
	return miniMaxCodeQuotaMergeMembership(root, miniMaxCodeQuotaMembershipFromMap(data))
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
	if membership.GroupID == "" && strings.TrimSpace(miniMaxCodeBaseOverride(credential)) == "" {
		resolved, resolveErr := miniMaxCodeQuotaResolveMembership(sender, credential, site)
		if resolveErr != nil {
			var detail *pluginabi.Error
			if errors.As(resolveErr, &detail) && detail.Code == "reauth_required" {
				return pluginapi.QuotaFetchResponse{}, resolveErr
			}
		} else {
			membership = resolved
		}
	}
	if membership.HasTokenPlan != nil && !*membership.HasTokenPlan {
		return pluginapi.QuotaFetchResponse{Subscription: miniMaxCodeQuotaSubscription(site), Groups: []pluginapi.QuotaGroup{}}, nil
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
	var (
		planOnly *pluginapi.QuotaFetchResponse
		lastErr  error
	)
	for _, target := range candidates {
		resp, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodGet, URL: target, Headers: headers})
		if err != nil {
			lastErr = errors.New("MiniMax Code usage request failed")
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("MiniMax Code usage request failed (HTTP %d)", resp.StatusCode)
			continue
		}
		if info := parseMiniMaxCodeFailure(resp.Body); miniMaxCodeFailurePresent(info) {
			classified := miniMaxCodeClassifiedError(credential, resp.StatusCode, resp.Headers, info)
			var detail *pluginabi.Error
			if errors.As(classified, &detail) && detail.Code == "reauth_required" {
				return pluginapi.QuotaFetchResponse{}, classified
			}
			lastErr = errors.New("MiniMax Code usage response was refused")
			continue
		}
		quota, hasWindows, err := normalizeMiniMaxCodeQuota(resp.Body, site.Region, time.Now())
		if err != nil {
			lastErr = err
			continue
		}
		if hasWindows {
			return quota, nil
		}
		copy := quota
		planOnly = &copy
	}
	if planOnly != nil {
		return *planOnly, nil
	}
	message := "MiniMax Code usage could not be read"
	if lastErr != nil {
		message = "MiniMax Code usage could not be read"
	}
	return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("usage_error", message, http.StatusBadGateway)
}

func normalizeMiniMaxCodeQuota(body []byte, region string, now time.Time) (pluginapi.QuotaFetchResponse, bool, error) {
	var decoded struct {
		ModelRemains []miniMaxCodeQuotaRemain `json:"model_remains"`
		Data         *struct {
			ModelRemains []miniMaxCodeQuotaRemain `json:"model_remains"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &decoded) != nil {
		return pluginapi.QuotaFetchResponse{}, false, errors.New("MiniMax Code returned an invalid usage response")
	}
	items := decoded.ModelRemains
	if len(items) == 0 && decoded.Data != nil {
		items = decoded.Data.ModelRemains
	}
	groups := make([]pluginapi.QuotaGroup, 0)
	for _, entry := range items {
		name := strings.TrimSpace(entry.ModelName)
		if name == "" {
			name = "MiniMax"
		}
		if miniMaxCodeQuotaZeroEntry(entry) {
			continue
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
		Subscription: &pluginapi.QuotaSubscription{Plan: "MiniMax Code M Plan", TierName: miniMaxCodeRegionName(region)},
		Groups:       groups,
	}
	return response, len(groups) > 0, nil
}

func miniMaxCodeQuotaZeroEntry(entry miniMaxCodeQuotaRemain) bool {
	status := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		return *v
	}
	value := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		return *v
	}
	return status(entry.IntervalStatus) == 3 && status(entry.WeeklyStatus) == 3 &&
		value(entry.IntervalTotal) == 0 && value(entry.WeeklyTotal) == 0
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
		fraction = 1
		description = "Unlimited"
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

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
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

func miniMaxCodeQuotaFetch(req pluginapi.QuotaFetchRequest, sender httpSender) (pluginapi.QuotaFetchResponse, error) {
	credential, err := readMiniMaxCodeCredential(req.StorageJSON)
	if err != nil || credential.accessToken() == "" {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	site := miniMaxCodeSiteForRegion(credential.Region)
	base, err := miniMaxCodeQuotaBase(site, miniMaxCodeBaseOverride(credential))
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	headers := http.Header{
		"Accept":        {"application/json"},
		"Authorization": {miniMaxCodeBearer(credential)},
		"User-Agent":    {"MiniMaxCode"},
	}
	if strings.TrimSpace(credential.GroupID) != "" {
		headers.Set("X-Group-Id", strings.TrimSpace(credential.GroupID))
	}
	endpoints := []string{
		"/backend/account/token_plan/remains_percent",
		"/v1/api/openplatform/coding_plan/remains",
	}
	var (
		planOnly *pluginapi.QuotaFetchResponse
		lastErr  error
	)
	for _, endpoint := range endpoints {
		resp, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodGet, URL: base + endpoint, Headers: headers})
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

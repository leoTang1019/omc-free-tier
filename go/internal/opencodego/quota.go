package opencodego

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type usageWindow struct {
	Status   string   `json:"status"`
	Percent  *float64 `json:"percent"`
	ResetsAt string   `json:"resetsAt"`
}

type usageResponse struct {
	Usage *struct {
		Rolling *usageWindow `json:"rolling"`
		Weekly  *usageWindow `json:"weekly"`
		Monthly *usageWindow `json:"monthly"`
	} `json:"usage"`
}

var (
	planMu       sync.RWMutex
	planByAuthID = map[string]string{}
)

func normalizePlanTier(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case value == "auto":
		return "auto"
	case value == "go-plus", value == "goplus", value == "plus",
		strings.Contains(value, "go-plus"), strings.Contains(value, "go plus"),
		strings.Contains(value, "$40"), value == "40":
		return "go-plus"
	case value == "go-teams", value == "goteams", value == "teams",
		strings.Contains(value, "go-teams"), strings.Contains(value, "go teams"),
		strings.Contains(value, "$20"), value == "20":
		return "go-teams"
	case value == "go", strings.Contains(value, "$10"), value == "10":
		return "go"
	default:
		return ""
	}
}

func planTierAndLabel(plan string) (tier, label string) {
	switch normalizePlanTier(plan) {
	case "go-plus":
		return "go-plus", "OpenCode Go Plus ($40/mo)"
	case "go-teams":
		return "go-teams", "OpenCode Go Teams ($20/member/mo)"
	case "go":
		return "go", "OpenCode Go ($10/mo)"
	default:
		return "", ""
	}
}

func recordBillingSource(authID, raw string) {
	authID = strings.TrimSpace(authID)
	tier := normalizePlanTier(raw)
	if authID == "" || tier == "" || tier == "auto" {
		return
	}
	planMu.Lock()
	planByAuthID[authID] = tier
	planMu.Unlock()
}

func quotaDescription() pluginapi.QuotaDescribeResponse {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{credentialProvider},
		DisplayName:        displayName,
		SupportsReset:      false,
	}
}

func quotaFetch(req pluginapi.QuotaFetchRequest, sender httpSender) (pluginapi.QuotaFetchResponse, error) {
	c, err := readCredential(req.StorageJSON)
	if err != nil || c.Token() == "" {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("invalid_auth", "invalid OpenCode Go credential", http.StatusUnauthorized)
	}
	cfg := getConfig()
	headers := http.Header{
		"Authorization": {"Bearer " + c.Token()},
		"Accept":        {"application/json"},
		"User-Agent":    {cfg.UserAgent},
	}
	if c.OrgID != "" {
		headers.Set("x-opencode-org-id", c.OrgID)
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     strings.TrimRight(cfg.BaseURL, "/") + "/v1/usage",
		Headers: headers,
	})
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, transportFailure(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.QuotaFetchResponse{}, classifyUpstream(resp.StatusCode, resp.Headers, resp.Body)
	}
	buckets, err := parseUsageBuckets(resp.Body)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("usage_error", err.Error(), http.StatusBadGateway)
	}
	plan := resolvePlanForRequest(req)
	var subscription *pluginapi.QuotaSubscription
	if tierID, label := planTierAndLabel(plan); tierID != "" {
		subscription = &pluginapi.QuotaSubscription{
			Plan:     label,
			TierName: label,
			TierID:   tierID,
		}
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: subscription,
		Groups: []pluginapi.QuotaGroup{
			{
				DisplayName: "OpenCode Go Allowance",
				Buckets:     buckets,
			},
		},
	}, nil
}

func quotaReset() (pluginapi.QuotaResetResponse, error) {
	return pluginapi.QuotaResetResponse{}, pluginabi.NewError("not_supported", "OpenCode Go quota resets on OpenCode's schedule", http.StatusNotImplemented)
}

func parseUsageBuckets(body []byte) ([]pluginapi.QuotaBucket, error) {
	var parsed usageResponse
	if json.Unmarshal(body, &parsed) != nil || parsed.Usage == nil {
		return nil, errors.New("OpenCode Go returned an invalid usage response")
	}
	windows := []struct {
		name  string
		label string
		src   *usageWindow
	}{
		{"5h", "5h", parsed.Usage.Rolling},
		{"weekly", "Weekly", parsed.Usage.Weekly},
		{"monthly", "Monthly", parsed.Usage.Monthly},
	}
	out := make([]pluginapi.QuotaBucket, 0, len(windows))
	for _, window := range windows {
		if window.src == nil || window.src.Percent == nil {
			return nil, errors.New("OpenCode Go usage response is missing a quota window")
		}
		remaining := math.Min(math.Max(1-*window.src.Percent/100, 0), 1)
		if strings.EqualFold(strings.TrimSpace(window.src.Status), "rate-limited") {
			remaining = 0
		}
		remaining = math.Round(remaining*10000) / 10000
		out = append(out, pluginapi.QuotaBucket{
			Window:            window.name,
			RemainingFraction: remaining,
			ResetTime:         strings.TrimSpace(window.src.ResetsAt),
			Description:       window.label,
		})
	}
	return out, nil
}

func resolvePlanForRequest(req pluginapi.QuotaFetchRequest) string {
	if tier := planFromMap(req.Attributes); tier != "" && tier != "auto" {
		return tier
	}
	if tier := planFromMetadata(req.Metadata); tier != "" && tier != "auto" {
		return tier
	}
	var stored map[string]any
	if json.Unmarshal(req.StorageJSON, &stored) == nil {
		if tier := firstMapString(stored, "plan", "plan_type", "note"); tier != "" {
			if normalized := normalizePlanTier(tier); normalized != "" && normalized != "auto" {
				return normalized
			}
		}
	}
	planMu.RLock()
	cached := planByAuthID[strings.TrimSpace(req.AuthID)]
	planMu.RUnlock()
	if cached != "" {
		return cached
	}
	return normalizePlanTier(getConfig().Plan)
}

func planFromMap(values map[string]string) string {
	if len(values) == 0 {
		return ""
	}
	return normalizePlanTier(firstNonEmpty(
		values["plan"],
		values["plan_type"],
		values["header:x-opencode-plan"],
		values["note"],
	))
}

func planFromMetadata(metadata map[string]any) string {
	if len(metadata) == 0 {
		return ""
	}
	if tier := normalizePlanTier(firstMapString(metadata, "plan", "plan_type", "note")); tier != "" {
		return tier
	}
	if headers, ok := metadata["headers"].(map[string]any); ok {
		if tier := normalizePlanTier(firstMapString(headers, "x-opencode-plan", "X-Opencode-Plan")); tier != "" {
			return tier
		}
	}
	return ""
}

func observeBillingSource(authID string, protocol string, body []byte) {
	if len(body) == 0 {
		return
	}
	var root map[string]any
	if json.Unmarshal(body, &root) != nil {
		return
	}
	usageKey := "usage"
	if protocol == protocolGemini {
		usageKey = "usageMetadata"
	}
	if usage, ok := root[usageKey].(map[string]any); ok {
		if opencode, ok := usage["opencode"].(map[string]any); ok {
			recordBillingSource(authID, firstMapString(opencode, "billing_source"))
		}
	}
	if response, ok := root["response"].(map[string]any); ok {
		if usage, ok := response["usage"].(map[string]any); ok {
			if opencode, ok := usage["opencode"].(map[string]any); ok {
				recordBillingSource(authID, firstMapString(opencode, "billing_source"))
			}
		}
	}
	if message, ok := root["message"].(map[string]any); ok {
		if usage, ok := message["usage"].(map[string]any); ok {
			if opencode, ok := usage["opencode"].(map[string]any); ok {
				recordBillingSource(authID, firstMapString(opencode, "billing_source"))
			}
		}
	}
}

func resetTestPlanCache() {
	planMu.Lock()
	planByAuthID = map[string]string{}
	planMu.Unlock()
}

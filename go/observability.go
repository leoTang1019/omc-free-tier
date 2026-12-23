package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Secret-free request metrics and slow-upstream degradation window for
// WorkBuddy chat traffic. State is process-local and never includes prompts,
// replies, tokens, headers or proxy URLs. Sliding-window thresholds follow the
// reference gateway: 5m window, min 10 samples, slow TTFB>=8s ratio >=30% or 5xx
// ratio >=10% with >=3 failures; 499/client-closed samples never count.

const (
	obsRingMax      = 500
	obsRecentShow   = 30
	obsWindow       = 5 * time.Minute
	obsWarnEvery    = 10 * time.Minute
	obsMinSample    = 10
	obsSlowTTFBMS   = int64(8000)
	obsSlowRatio    = 0.30
	obsFailRatio    = 0.10
	obsMinFailCount = 3
	obsBuckets      = 20
)

var (
	obsWindowWidth = obsWindow / obsBuckets
)

type requestMetric struct {
	Time            string `json:"time"`
	Model           string `json:"model"`
	CredentialLabel string `json:"credential_label,omitempty"`
	Stream          bool   `json:"stream"`
	Status          int    `json:"status"`
	OK              bool   `json:"ok"`
	FailureKind     string `json:"failure_kind,omitempty"`
	TTFBMS          int64  `json:"ttfb_ms,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
}

type obsBucket struct {
	id                int64
	total, slow, fail int
}

type obsMetrics struct {
	mu       sync.Mutex
	ring     []requestMetric
	buckets  [obsBuckets]obsBucket
	lastWarn time.Time
}

var workBuddyMetrics = &obsMetrics{}

func pluginStatusCode(err error, fallback int) int {
	var detail *pluginabi.Error
	if errors.As(err, &detail) && detail.HTTPStatus > 0 {
		return detail.HTTPStatus
	}
	if fallback > 0 {
		return fallback
	}
	if err != nil {
		return http.StatusBadGateway
	}
	return http.StatusOK
}

func isSelfTestMetadata(meta map[string]any) bool {
	if meta == nil {
		return false
	}
	v, ok := meta["omc_self_test"].(bool)
	return ok && v
}

func (m *obsMetrics) record(status int, ok bool, model, label string, stream bool, ttfbMS, durationMS int64, failureKind string, now time.Time) {
	if status == 0 {
		return
	}
	if len(model) > 128 {
		model = model[:128]
	}
	if len(label) > 128 {
		label = label[:128]
	}
	m.mu.Lock()
	m.ring = append(m.ring, requestMetric{
		Time: now.Format(time.RFC3339), Model: model, CredentialLabel: label,
		Stream: stream, Status: status, OK: ok, FailureKind: failureKind,
		TTFBMS: ttfbMS, DurationMS: max(0, durationMS),
	})
	if len(m.ring) > obsRingMax {
		copy(m.ring, m.ring[len(m.ring)-obsRingMax:])
		m.ring = m.ring[:obsRingMax]
	}

	healthOK := status >= 200 && status < 300 && ttfbMS > 0
	fail := status >= 500
	shouldLog := false
	logTotal, logSlow, logFail := 0, 0, 0
	if status != 499 && (healthOK || fail) {
		id := now.UnixNano() / int64(obsWindowWidth)
		b := &m.buckets[id%obsBuckets]
		if b.id != id {
			*b = obsBucket{id: id}
		}
		b.total++
		if fail {
			b.fail++
		} else {
			if ttfbMS >= obsSlowTTFBMS {
				b.slow++
			}
		}
		total, slow, fails := m.windowTotalsLocked(id)
		degraded := total >= obsMinSample && (float64(slow) >= float64(total)*obsSlowRatio || (fails >= obsMinFailCount && float64(fails) >= float64(total)*obsFailRatio))
		if degraded && (m.lastWarn.IsZero() || now.Sub(m.lastWarn) >= obsWarnEvery) {
			m.lastWarn = now
			shouldLog = true
			logTotal, logSlow, logFail = total, slow, fails
		}
	}
	m.mu.Unlock()
	if shouldLog {
		hostAutomationLog("warn", "WorkBuddy upstream degraded: last 5m %d samples, TTFB>=8s on %d, 5xx on %d", logTotal, logSlow, logFail)
	}
}

func (m *obsMetrics) windowTotalsLocked(cur int64) (total, slow, fails int) {
	for _, b := range m.buckets {
		if b.total == 0 || b.id <= cur-obsBuckets || b.id > cur {
			continue
		}
		total += b.total
		slow += b.slow
		fails += b.fail
	}
	return total, slow, fails
}

func recordWorkBuddyRequest(c credential, model string, stream bool, started time.Time, status int, reqErr error, ttfbMS int64) {
	if c.UID == "" {
		return
	}
	failureKind := ""
	if reqErr != nil {
		var detail *pluginabi.Error
		if errors.As(reqErr, &detail) {
			failureKind = detail.Code
		} else {
			failureKind = "error"
		}
	}
	ok := reqErr == nil && status >= 200 && status < 300
	if !ok && failureKind == "" {
		failureKind = fmt.Sprintf("http_%d", status)
	}
	durationMS := time.Since(started).Milliseconds()
	workBuddyMetrics.record(status, ok, strings.ToLower(strings.TrimSpace(model)), c.label(), stream, ttfbMS, durationMS, failureKind, time.Now())
}

func (m *obsMetrics) summary(now time.Time) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	total, slow, fails := m.windowTotalsLocked(now.UnixNano() / int64(obsWindowWidth))
	degraded := total >= obsMinSample && (float64(slow) >= float64(total)*obsSlowRatio || (fails >= obsMinFailCount && float64(fails) >= float64(total)*obsFailRatio))
	slowRatio, failRatio := 0.0, 0.0
	if total > 0 {
		slowRatio = float64(slow) / float64(total)
		failRatio = float64(fails) / float64(total)
	}
	recent := make([]requestMetric, 0, obsRecentShow)
	for i := len(m.ring) - 1; i >= 0 && len(recent) < obsRecentShow; i-- {
		recent = append(recent, m.ring[i])
	}
	return map[string]any{
		"health": map[string]any{
			"window_seconds": int(obsWindow / time.Second),
			"samples":        total,
			"slow":           slow,
			"fails_5xx":      fails,
			"slow_ratio":     slowRatio,
			"fail_ratio":     failRatio,
			"degraded":       degraded,
			"slow_ttfb_ms":   obsSlowTTFBMS,
			"min_samples":    obsMinSample,
		},
		"recent": recent,
	}
}

const (
	observabilityBasePath    = "/v0/management/plugins/omc-free-tier/observability"
	observabilityReleasePath = "/v0/management/plugins/omc-free-tier/observability/release-restriction"
)

func isObservabilityManagementPath(path string) bool {
	clean := strings.TrimRight(strings.TrimSpace(path), "/")
	return clean == observabilityBasePath || clean == observabilityReleasePath
}

func observabilitySnapshot() map[string]any {
	changes := catalogChangesList()
	if len(changes) > 30 {
		changes = changes[:30]
	}
	windows := modelWindowSnapshot()
	if len(windows) > 100 {
		windows = windows[:100]
	}
	out := workBuddyMetrics.summary(time.Now())
	out["catalog_changes"] = changes
	out["model_windows"] = windows
	out["restrictions"] = wbRestrictionGuard.snapshot(time.Now())
	out["settings"] = map[string]any{"model_quota_skip_percent": getConfig().ModelQuotaSkipPercent}
	return out
}

func handleObservabilityManagement(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	clean := strings.TrimRight(strings.TrimSpace(req.Path), "/")
	switch {
	case clean == observabilityBasePath && req.Method == http.MethodGet:
		return managementJSON(http.StatusOK, observabilitySnapshot()), nil
	case clean == observabilityReleasePath && req.Method == http.MethodPost:
		var body struct {
			Site string `json:"site"`
		}
		if len(strings.TrimSpace(string(req.Body))) > 0 {
			if err := json.Unmarshal(req.Body, &body); err != nil {
				return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid JSON body"}), nil
			}
		}
		body.Site = strings.TrimSpace(body.Site)
		if body.Site != "" && body.Site != siteWorkBuddy && body.Site != siteWorkBuddyAI {
			return managementJSON(http.StatusBadRequest, map[string]any{"error": "site must be workbuddy or workbuddy-ai"}), nil
		}
		wbRestrictionGuard.release(body.Site)
		return managementJSON(http.StatusOK, observabilitySnapshot()), nil
	case clean == observabilityBasePath:
		return pluginapi.ManagementResponse{StatusCode: http.StatusMethodNotAllowed, Headers: http.Header{"Allow": {http.MethodGet}}, Body: []byte("method not allowed")}, nil
	case clean == observabilityReleasePath:
		return pluginapi.ManagementResponse{StatusCode: http.StatusMethodNotAllowed, Headers: http.Header{"Allow": {http.MethodPost}}, Body: []byte("method not allowed")}, nil
	default:
		return pluginapi.ManagementResponse{StatusCode: http.StatusNotFound, Body: []byte("not found")}, nil
	}
}

func resetObservability() {
	m := workBuddyMetrics
	m.mu.Lock()
	m.ring = nil
	m.buckets = [obsBuckets]obsBucket{}
	m.lastWarn = time.Time{}
	m.mu.Unlock()
}

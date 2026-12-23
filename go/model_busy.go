package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	consoleBusyPath        = "/v0/management/plugins/omc-free-tier/models/busy"
	modelBusyPath          = "/v2/chat/busy"
	modelBusyBatchSize     = 50
	modelBusyCacheDuration = time.Minute
	modelBusyMaxModels     = 200
	modelBusyMaxAttempts   = 3
)

var modelBusyCache struct {
	sync.Mutex
	at          time.Time
	levels      map[string]string
	unsupported bool
}

var modelBusyUnsupported atomic.Bool

func handleModelBusyManagement(req pluginapi.ManagementRequest, callbackID string) (pluginapi.ManagementResponse, error) {
	if req.Method != http.MethodPost {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    http.Header{"Allow": {http.MethodPost}},
			Body:       []byte("method not allowed"),
		}, nil
	}
	var body struct {
		Fresh  bool     `json:"fresh"`
		Models []string `json:"models"`
	}
	if len(strings.TrimSpace(string(req.Body))) > 0 {
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid JSON body"}), nil
		}
	}
	levels, unsupported, cached, errResp := fetchModelBusyLevels(body.Models, body.Fresh, nil, callbackID)
	if errResp != nil {
		return *errResp, nil
	}
	return managementJSON(http.StatusOK, map[string]any{
		"levels":      levels,
		"unsupported": unsupported,
		"cached":      cached,
		"fetched_at":  time.Now().Unix(),
	}), nil
}

// fetchModelBusyLevels queries official CN /v2/chat/busy for read-only display.
// sender override is for offline tests; nil uses cpaSender with credential proxy.
func fetchModelBusyLevels(requested []string, fresh bool, sender httpSender, callbackID string) (map[string]string, bool, bool, *pluginapi.ManagementResponse) {
	now := time.Now()
	modelBusyCache.Lock()
	if !fresh && modelBusyCache.at.Add(modelBusyCacheDuration).After(now) {
		out := copyLevels(modelBusyCache.levels)
		unsupported := modelBusyCache.unsupported
		modelBusyCache.Unlock()
		return out, unsupported, true, nil
	}
	modelBusyCache.Unlock()

	if unsupportedFlag := modelBusyUnsupported.Load(); unsupportedFlag {
		return map[string]string{}, true, false, nil
	}

	models := cleanBusyModelIDs(requested)
	if len(models) == 0 {
		for _, m := range consoleWorkBuddyProvider(siteWorkBuddy, "WorkBuddy").Models {
			if !m.Disabled {
				models = append(models, strings.ToLower(strings.TrimSpace(m.ID)))
			}
			if len(models) >= modelBusyMaxModels {
				break
			}
		}
	} else if len(models) > modelBusyMaxModels {
		models = models[:modelBusyMaxModels]
	}
	if len(models) == 0 {
		return map[string]string{}, false, false, nil
	}

	creds, listErr := selfTestCredentials()
	if listErr != nil {
		resp := managementJSON(http.StatusServiceUnavailable, map[string]any{"error": "读取凭证列表失败"})
		return nil, false, false, &resp
	}
	spec, _ := siteFor(siteWorkBuddy)
	type busyCandidate struct {
		cred    credential
		storage []byte
	}
	var candidates []busyCandidate
	for _, entry := range creds {
		if entry.Disabled {
			continue
		}
		loaded, loadErr := selfTestLoadCredential(entry)
		if loadErr != nil {
			continue
		}
		c, readErr := readCredential(loaded.Raw)
		if readErr != nil || c.Site != siteWorkBuddy {
			continue
		}
		candidates = append(candidates, busyCandidate{cred: c, storage: loaded.Raw})
	}
	if len(candidates) == 0 {
		resp := managementJSON(http.StatusServiceUnavailable, map[string]any{"error": "没有可用的中国版 WorkBuddy 凭证"})
		return nil, false, false, &resp
	}

	attempts := 0
	for _, cand := range candidates {
		c := cand.cred
		if attempts >= modelBusyMaxAttempts {
			break
		}
		attempts++
		s := sender
		if s == nil {
			route, routeErr := resolveProxyRoute(cand.storage, nil)
			if routeErr != nil {
				continue
			}
			s = senderForProxy(cpaSender{callbackID: callbackID}, route)
		}
		levels := map[string]string{}
		failed, unsupported := false, false
		for i := 0; i < len(models); i += modelBusyBatchSize {
			end := min(len(models), i+modelBusyBatchSize)
			batchLevels, err := queryBusyBatch(s, spec, c, models[i:end])
			if err != nil {
				if statusOf(err) == http.StatusNotFound {
					unsupported = true
					break
				}
				failed = true
				break
			}
			for k, v := range batchLevels {
				levels[k] = v
			}
		}
		if unsupported {
			modelBusyUnsupported.Store(true)
			modelBusyCache.Lock()
			modelBusyCache.at = time.Now()
			modelBusyCache.levels = map[string]string{}
			modelBusyCache.unsupported = true
			modelBusyCache.Unlock()
			return map[string]string{}, true, false, nil
		}
		if !failed {
			modelBusyCache.Lock()
			modelBusyCache.at = time.Now()
			modelBusyCache.levels = copyLevels(levels)
			modelBusyCache.unsupported = false
			modelBusyCache.Unlock()
			return levels, false, false, nil
		}
	}
	resp := managementJSON(http.StatusBadGateway, map[string]any{"error": "模型繁忙度查询失败（已尝试可用中国版凭证）"})
	return nil, false, false, &resp
}

func queryBusyBatch(sender httpSender, spec siteSpec, c credential, models []string) (map[string]string, error) {
	// Lightweight RPC header family captured from /v2/chat/busy: no chat heavy
	// headers (no X-Conversation-*, stainless, baggage/b3) and no identity UA swap.
	h := http.Header{}
	h.Set("Accept", "application/json, text/plain, */*")
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", clientName(spec))
	h.Set("X-Request-ID", randomID())
	h.Set("X-Product", "SaaS")
	h.Set("Authorization", "Bearer "+c.Access)
	if c.UID != "" {
		h.Set("X-User-Id", c.UID)
	}
	h.Set("X-Domain", domainOf(spec, c))
	h.Set("X-Client-Version", spec.App)
	h.Set("X-Client-Platform", "windows")
	h.Set("X-Client-Product", "WorkBuddy")
	raw, err := wbCall(sender, http.MethodPost, spec.Endpoint+modelBusyPath, h, map[string]any{"models": models})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Model string `json:"model"`
		Level string `json:"busy_level"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, row := range rows {
		if row.Model != "" && row.Level != "" {
			out[strings.ToLower(strings.TrimSpace(row.Model))] = strings.ToLower(strings.TrimSpace(row.Level))
		}
	}
	return out, nil
}

func cleanBusyModelIDs(raw []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		id := strings.ToLower(strings.TrimSpace(item))
		if id == "" || !modelIDLike.MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func copyLevels(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func resetModelBusyCache() {
	modelBusyCache.Lock()
	modelBusyCache.at = time.Time{}
	modelBusyCache.levels = nil
	modelBusyCache.unsupported = false
	modelBusyCache.Unlock()
	modelBusyUnsupported.Store(false)
}

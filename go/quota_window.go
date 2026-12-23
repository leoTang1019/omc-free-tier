package main

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Model-window quota (usage.quota) reported on free/promo chat streams.
// Process-local tracking; never used as account-wide health or quota state.

type modelWindowQuota struct {
	Percent int
	ResetAt time.Time
}

type modelWindowRecord struct {
	Percent   int
	ResetAt   time.Time
	UpdatedAt time.Time
	Label     string
	Model     string
}

var modelWindows = struct {
	sync.Mutex
	items map[string]modelWindowRecord
}{items: map[string]modelWindowRecord{}}

func reportedModelWindowQuota(raw json.RawMessage) *modelWindowQuota {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var u struct {
		Quota *struct {
			Percent int             `json:"percent"`
			ResetAt json.RawMessage `json:"reset_at"`
		} `json:"quota"`
	}
	if json.Unmarshal(raw, &u) != nil || u.Quota == nil || u.Quota.Percent < 0 {
		return nil
	}
	sec, ok := unixSecondsRaw(u.Quota.ResetAt)
	if !ok || sec <= 0 {
		return nil
	}
	return &modelWindowQuota{Percent: u.Quota.Percent, ResetAt: time.Unix(sec, 0)}
}

func unixSecondsRaw(raw json.RawMessage) (int64, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = []byte(strings.TrimSpace(s))
	}
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return 0, false
	}
	sec, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, false
	}
	if sec >= 1_000_000_000_000 {
		sec = sec / 1000
	}
	return sec, true
}

func modelWindowKey(c credential, model string) string {
	key := strings.ToLower(strings.TrimSpace(model))
	if c.UID == "" || key == "" {
		return ""
	}
	return listingKey(c) + "\x00" + key
}

func recordModelWindow(c credential, upstreamModel string, q *modelWindowQuota) {
	if q == nil {
		return
	}
	key := modelWindowKey(c, upstreamModel)
	if key == "" {
		return
	}
	now := time.Now()
	modelWindows.Lock()
	defer modelWindows.Unlock()
	if len(modelWindows.items) >= 4096 {
		for k, item := range modelWindows.items {
			if now.Sub(item.UpdatedAt) > 24*time.Hour {
				delete(modelWindows.items, k)
			}
		}
	}
	modelWindows.items[key] = modelWindowRecord{
		Percent: q.Percent, ResetAt: q.ResetAt, UpdatedAt: now,
		Label: c.label(), Model: strings.ToLower(strings.TrimSpace(upstreamModel)),
	}
}

func parkedModelWindow(c credential, model string, threshold int, now time.Time) (time.Time, int, bool) {
	if threshold <= 0 {
		return time.Time{}, 0, false
	}
	key := modelWindowKey(c, model)
	if key == "" {
		return time.Time{}, 0, false
	}
	modelWindows.Lock()
	defer modelWindows.Unlock()
	item, ok := modelWindows.items[key]
	if !ok || item.Percent < threshold || !item.ResetAt.After(now) {
		return time.Time{}, 0, false
	}
	return item.ResetAt, item.Percent, true
}

func modelWindowSnapshot() []map[string]any {
	now := time.Now()
	modelWindows.Lock()
	defer modelWindows.Unlock()
	items := make([]map[string]any, 0, len(modelWindows.items))
	for key, item := range modelWindows.items {
		if now.Sub(item.UpdatedAt) > 48*time.Hour {
			delete(modelWindows.items, key)
			continue
		}
		items = append(items, map[string]any{
			"label":               item.Label,
			"model":               item.Model,
			"percent":             item.Percent,
			"reset_at":            item.ResetAt.Format(time.RFC3339),
			"reset_after_seconds": max(0, int(item.ResetAt.Sub(now).Seconds())),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		pi, _ := items[i]["percent"].(int)
		pj, _ := items[j]["percent"].(int)
		if pi != pj {
			return pi > pj
		}
		mi, _ := items[i]["model"].(string)
		mj, _ := items[j]["model"].(string)
		return mi < mj
	})
	return items
}

func resetModelWindows() {
	modelWindows.Lock()
	modelWindows.items = map[string]modelWindowRecord{}
	modelWindows.Unlock()
}

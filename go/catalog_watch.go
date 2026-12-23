package main

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Catalogue change digest compares successive parsed /v3/config snapshots per
// build. The first observation establishes a baseline and emits no changes.

type catalogChange struct {
	DetectedAt time.Time `json:"detected_at"`
	Site       string    `json:"site"`
	Kind       string    `json:"kind"`
	Model      string    `json:"model"`
	Detail     string    `json:"detail,omitempty"`
}

const maxCatalogChanges = 100

var catalogWatch = struct {
	sync.Mutex
	base   map[string]map[string]string
	events []catalogChange
}{base: map[string]map[string]string{}}

func catalogFingerprint(m workbuddyModel) string {
	return strings.Join([]string{
		strconv.FormatInt(m.Context, 10),
		strconv.FormatInt(m.Output, 10),
		strconv.FormatBool(m.Images),
		strings.Join(m.Efforts, ","),
		m.Default,
		m.PaidVariantOf,
	}, "|")
}

func catalogDiffDetail(oldSig, newSig string) string {
	oldParts, newParts := strings.Split(oldSig, "|"), strings.Split(newSig, "|")
	for len(oldParts) < 6 {
		oldParts = append(oldParts, "")
	}
	for len(newParts) < 6 {
		newParts = append(newParts, "")
	}
	var parts []string
	labels := []string{"context", "max_output", "images", "efforts", "default_effort", "paid_variant_of"}
	for i := range labels {
		if oldParts[i] != newParts[i] {
			parts = append(parts, labels[i]+" "+oldParts[i]+" -> "+newParts[i])
		}
	}
	return strings.Join(parts, "; ")
}

func recordCatalogSnapshot(site string, models []workbuddyModel) {
	snap := make(map[string]string, len(models))
	for _, m := range models {
		key := strings.ToLower(strings.TrimSpace(m.Key))
		if key != "" {
			snap[key] = catalogFingerprint(m)
		}
	}
	now := time.Now()
	catalogWatch.Lock()
	defer catalogWatch.Unlock()
	prev, ok := catalogWatch.base[site]
	if !ok {
		catalogWatch.base[site] = snap
		return
	}
	if len(prev) == 0 && len(snap) == 0 {
		return
	}
	var added, removed, changed []string
	keys := map[string]bool{}
	for k := range prev {
		keys[k] = true
	}
	for k := range snap {
		keys[k] = true
	}
	for k := range keys {
		oldSig, hadOld := prev[k]
		newSig, hasNew := snap[k]
		switch {
		case !hadOld && hasNew:
			added = append(added, k)
		case hadOld && !hasNew:
			removed = append(removed, k)
		case hadOld && hasNew && oldSig != newSig:
			changed = append(changed, k)
			catalogWatch.events = append(catalogWatch.events, catalogChange{
				DetectedAt: now, Site: site, Kind: "changed", Model: k, Detail: catalogDiffDetail(oldSig, newSig),
			})
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	for _, k := range added {
		catalogWatch.events = append(catalogWatch.events, catalogChange{DetectedAt: now, Site: site, Kind: "added", Model: k})
	}
	for _, k := range removed {
		catalogWatch.events = append(catalogWatch.events, catalogChange{DetectedAt: now, Site: site, Kind: "removed", Model: k})
	}
	catalogWatch.base[site] = snap
	if len(catalogWatch.events) > maxCatalogChanges {
		catalogWatch.events = append([]catalogChange(nil), catalogWatch.events[len(catalogWatch.events)-maxCatalogChanges:]...)
	}
}

func catalogChangesList() []catalogChange {
	catalogWatch.Lock()
	defer catalogWatch.Unlock()
	out := make([]catalogChange, len(catalogWatch.events))
	for i, ev := range catalogWatch.events {
		out[len(catalogWatch.events)-1-i] = ev
	}
	return out
}

func resetCatalogWatch() {
	catalogWatch.Lock()
	catalogWatch.base = map[string]map[string]string{}
	catalogWatch.events = nil
	catalogWatch.Unlock()
}

package main

import (
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

// Restriction wave protection follows workbuddy2api-panel's policy: the first
// restricted account stops the current request without rotating, and only a
// wave of distinct accounts inside one site pauses dispatch for that site.
// Holds back off from 30s up to 10m, never exceed the configured cap, and reset
// after 30 calm minutes. All state is process-local and holds no secrets.
const (
	restrictionWaveWindow      = 15 * time.Minute
	restrictionWaveMin         = 2
	restrictionWaveDiv         = 10
	restrictionHoldBase        = 30 * time.Second
	restrictionHoldMax         = 10 * time.Minute
	restrictionCalmReset       = 30 * time.Minute
	accountRestrictionCooldown = 30 * time.Minute
)

type restrictionRealmState struct {
	hits   map[string]time.Time
	until  time.Time
	streak int
	last   time.Time
}

type restrictionGuard struct {
	mu       sync.Mutex
	realms   map[string]*restrictionRealmState
	accounts map[string]time.Time
	active   map[string]map[string]time.Time
}

var wbRestrictionGuard = restrictionGuard{}

func restrictionThreshold(healthy int) int {
	if restrictionWaveDiv <= 0 {
		return restrictionWaveMin
	}
	if n := healthy / restrictionWaveDiv; n > restrictionWaveMin {
		return n
	}
	return restrictionWaveMin
}

func (g *restrictionGuard) ensureLocked() {
	if g.realms == nil {
		g.realms = map[string]*restrictionRealmState{}
	}
	if g.accounts == nil {
		g.accounts = map[string]time.Time{}
	}
	if g.active == nil {
		g.active = map[string]map[string]time.Time{}
	}
}

func (g *restrictionGuard) noteActive(c credential, now time.Time) {
	account := listingKey(c)
	if account == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	g.noteActiveLocked(c.Site, account, now)
}

func (g *restrictionGuard) noteActiveLocked(site, account string, now time.Time) {
	seen := g.active[site]
	if seen == nil {
		seen = map[string]time.Time{}
		g.active[site] = seen
	}
	seen[account] = now
	for key, at := range seen {
		if now.Sub(at) > restrictionWaveWindow {
			delete(seen, key)
		}
	}
}

func (g *restrictionGuard) note(c credential, now time.Time, holdCap time.Duration) {
	if strings.TrimSpace(c.UID) == "" {
		return
	}
	account := listingKey(c)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	g.noteActiveLocked(c.Site, account, now)
	// Reference disables the restricted account; a bounded plugin-local cooldown
	// keeps CPA from immediately picking it again without corrupting host metadata.
	g.accounts[account] = now.Add(accountRestrictionCooldown)
	if holdCap <= 0 {
		return
	}
	st := g.realms[c.Site]
	if st == nil {
		st = &restrictionRealmState{hits: map[string]time.Time{}}
		g.realms[c.Site] = st
	}
	if st.hits == nil {
		st.hits = map[string]time.Time{}
	}
	for key, at := range st.hits {
		if now.Sub(at) > restrictionWaveWindow {
			delete(st.hits, key)
		}
	}
	st.hits[account] = now
	healthy := len(g.active[c.Site])
	if len(st.hits) < restrictionThreshold(healthy) {
		return
	}
	if !st.last.IsZero() && now.Sub(st.last) > restrictionCalmReset {
		st.streak = 0
	}
	st.streak++
	st.last = now
	pause := restrictionHoldBase
	for i := 1; i < st.streak; i++ {
		pause *= 2
		if pause >= restrictionHoldMax {
			break
		}
	}
	if pause > restrictionHoldMax {
		pause = restrictionHoldMax
	}
	if pause > holdCap {
		pause = holdCap
	}
	st.until = now.Add(pause)
	st.hits = map[string]time.Time{}
}

// admit rejects requests before any upstream model lookup or chat call while a
// site wave hold or the account's local cooldown is still running.
func (g *restrictionGuard) admit(c credential, now time.Time, holdCap time.Duration) error {
	account := listingKey(c)
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.realms[c.Site]; st != nil && now.Before(st.until) && holdCap > 0 {
		seconds := int(math.Ceil(st.until.Sub(now).Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		failure := pluginabi.NewError(pluginabi.ErrorCodeRequestScoped,
			"WorkBuddy account-restriction wave protection is holding new requests for this site", http.StatusServiceUnavailable)
		failure.RetryAfterSeconds = seconds
		return failure
	}
	if until, ok := g.accounts[account]; ok && strings.TrimSpace(c.UID) != "" && now.Before(until) {
		seconds := int(math.Ceil(until.Sub(now).Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		failure := pluginabi.NewError(pluginabi.ErrorCodeCredentialQuota,
			"WorkBuddy account is cooling down after an upstream risk-control restriction", http.StatusTooManyRequests)
		failure.CredentialScoped = true
		failure.RetryAfterSeconds = seconds
		return failure
	}
	return nil
}

func restrictionHoldCap() time.Duration {
	seconds := getConfig().RiskControl.RestrictionHoldSeconds
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func admitWorkBuddyDispatch(c credential) error {
	guard := &wbRestrictionGuard
	now := time.Now()
	guard.noteActive(c, now)
	return guard.admit(c, now, restrictionHoldCap())
}

func noteWorkBuddyRestriction(c credential) {
	wbRestrictionGuard.note(c, time.Now(), restrictionHoldCap())
}

func resetRestrictionGuard() {
	g := &wbRestrictionGuard
	g.mu.Lock()
	g.realms = map[string]*restrictionRealmState{}
	g.accounts = map[string]time.Time{}
	g.active = map[string]map[string]time.Time{}
	g.mu.Unlock()
}

func (g *restrictionGuard) snapshot(now time.Time) map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	holds := []map[string]any{}
	for _, site := range []string{siteWorkBuddy, siteWorkBuddyAI} {
		st := g.realms[site]
		if st != nil && now.Before(st.until) {
			seconds := int(math.Ceil(st.until.Sub(now).Seconds()))
			if seconds < 1 {
				seconds = 1
			}
			holds = append(holds, map[string]any{
				"site": site, "until": st.until.Format(time.RFC3339), "remaining_seconds": seconds,
			})
		}
	}
	accounts := 0
	for _, until := range g.accounts {
		if now.Before(until) {
			accounts++
		}
	}
	return map[string]any{"site_holds": holds, "account_cooldowns": accounts}
}

func (g *restrictionGuard) release(siteFilter string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for site, st := range g.realms {
		if siteFilter != "" && site != siteFilter {
			continue
		}
		if st != nil {
			st.until = time.Time{}
			st.hits = map[string]time.Time{}
			st.streak = 0
		}
	}
	for key := range g.accounts {
		if siteFilter == "" || strings.HasPrefix(key, siteFilter+":") || strings.HasPrefix(key, "enterprise:"+siteFilter+":") {
			delete(g.accounts, key)
		}
	}
}

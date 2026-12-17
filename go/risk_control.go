package main

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

// riskSleep is a seam so hermetic tests can exercise waiting without real time.
var riskSleep = time.Sleep

type riskEvent struct {
	at     time.Time
	tokens int
}

type riskWindow struct {
	mu     sync.Mutex
	events []riskEvent
}

var (
	riskMu      sync.Mutex
	riskWindows = map[string]*riskWindow{}
)

// admitRequest applies the opt-in RPM/TPM guard after concurrency admission.
// A local limit never means WorkBuddy rate-limited the account, so the error is
// request-scoped and leaves credential health and cooldown state untouched.
func admitRequest(id string, tokens int) error {
	cfg := getConfig()
	if !cfg.RiskControl.Enabled {
		return nil
	}
	if cfg.RiskControl.JitterMilliseconds > 0 {
		riskSleep(time.Duration(rand.Intn(cfg.RiskControl.JitterMilliseconds+1)) * time.Millisecond)
	}
	if cfg.RiskControl.MaxRPM == 0 && cfg.RiskControl.MaxTPM == 0 {
		return nil
	}
	window := riskWindowFor(id)
	now := time.Now()
	deadline := now.Add(time.Minute)
	if cfg.RiskControl.MaxTPM > 0 && tokens > cfg.RiskControl.MaxTPM {
		tokens = cfg.RiskControl.MaxTPM
	}
	for {
		wait, ok := window.reserve(now, deadline, tokens, cfg.RiskControl)
		if ok {
			return nil
		}
		if !now.Before(deadline) {
			return pluginabi.NewError(pluginabi.ErrorCodeRequestScoped,
				"local WorkBuddy risk-control budget is still saturated", http.StatusTooManyRequests)
		}
		if wait > 0 {
			riskSleep(wait)
		}
		now = time.Now()
	}
}

func riskWindowFor(id string) *riskWindow {
	riskMu.Lock()
	defer riskMu.Unlock()
	window := riskWindows[id]
	if window == nil {
		window = &riskWindow{}
		riskWindows[id] = window
	}
	return window
}

func (w *riskWindow) reserve(now, deadline time.Time, tokens int, cfg riskControlConfig) (time.Duration, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	cutoff := now.Add(-time.Minute)
	kept := w.events[:0]
	for _, event := range w.events {
		if event.at.After(cutoff) {
			kept = append(kept, event)
		}
	}
	w.events = kept
	requests := len(w.events)
	used := 0
	for _, event := range w.events {
		used += event.tokens
	}
	requestsOK := cfg.MaxRPM == 0 || requests < cfg.MaxRPM
	tokensOK := cfg.MaxTPM == 0 || used+tokens <= cfg.MaxTPM
	if requestsOK && tokensOK {
		w.events = append(w.events, riskEvent{at: now, tokens: tokens})
		return 0, true
	}
	if len(w.events) == 0 || !now.Before(deadline) {
		return 0, false
	}
	wait := w.events[0].at.Add(time.Minute).Sub(now)
	if wait <= 0 {
		return 0, false
	}
	return wait, false
}

// estimateTokens uses the serialized request as a conservative input estimate
// and adds the caller's declared output allowance. It is a budget, not a claim
// about WorkBuddy's exact tokenizer.
func estimateTokens(chat map[string]any, body []byte) int {
	estimate := len(body)/4 + 1
	if max, ok := chat["max_tokens"].(float64); ok && max > 0 {
		estimate += int(max)
	} else if raw, ok := chat["max_tokens"].(json.Number); ok {
		if max, err := raw.Int64(); err == nil {
			estimate += int(max)
		}
	}
	return estimate
}

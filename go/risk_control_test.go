package main

import (
	"testing"
	"time"
)

func TestRiskWindowReservesRPMAndTPM(t *testing.T) {
	now := time.Now()
	window := &riskWindow{}
	cfg := riskControlConfig{Enabled: true, MaxRPM: 2, MaxTPM: 100}
	if _, ok := window.reserve(now, now.Add(time.Minute), 60, cfg); !ok {
		t.Fatal("first reservation was rejected")
	}
	if _, ok := window.reserve(now.Add(time.Second), now.Add(time.Minute), 60, cfg); ok {
		t.Fatal("token reservation exceeded the budget")
	}
	if _, ok := window.reserve(now.Add(time.Second), now.Add(time.Minute), 40, cfg); !ok {
		t.Fatal("second request was rejected")
	}
	if _, ok := window.reserve(now.Add(time.Second), now.Add(time.Minute), 1, cfg); ok {
		t.Fatal("request reservation exceeded the budget")
	}
	if _, ok := window.reserve(now.Add(61*time.Second), now.Add(2*time.Minute), 1, cfg); !ok {
		t.Fatal("expired reservations were not reclaimed")
	}
}

func TestEstimateTokensAddsOutputAllowance(t *testing.T) {
	chat := map[string]any{"max_tokens": 128.0}
	if got := estimateTokens(chat, []byte("12345678")); got <= 128 {
		t.Fatalf("estimateTokens = %d, want input plus output", got)
	}
}

package main

import (
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// SenseNova's public beta exposes account point balances and usage windows only
// in the console, not through a documented API. The plugin names the plan and
// reports no buckets rather than inventing remaining fractions.
func senseNovaQuotaFetch(req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	if _, err := readSenseNovaCredential(req.StorageJSON); err != nil {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("invalid_auth", "invalid SenseNova credential", http.StatusUnauthorized)
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: "SenseNova Free (Public Beta)"},
		Groups:       []pluginapi.QuotaGroup{},
	}, nil
}

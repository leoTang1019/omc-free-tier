package main

import (
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// ModelScope exposes its Magicube (魔粒) balance and API-Inference consumption
// only in the web console; the public API has no documented balance endpoint.
// The plugin names the plan and reports no buckets rather than inventing
// remaining fractions.
func modelScopeQuotaFetch(req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	if _, err := readModelScopeCredential(req.StorageJSON); err != nil {
		return pluginapi.QuotaFetchResponse{}, pluginabi.NewError("invalid_auth", "invalid ModelScope credential", http.StatusUnauthorized)
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: "ModelScope Free (API-Inference)"},
		Groups:       []pluginapi.QuotaGroup{},
	}, nil
}

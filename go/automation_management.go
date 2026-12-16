package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/omc-community/omc-workbuddy-oauth/automation"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const automationManagementPrefix = "/v0/management/plugins/" + pluginStoreID + "/automation"

func isAutomationManagementPath(path string) bool {
	clean := strings.TrimRight(strings.TrimSpace(path), "/")
	return clean == automationManagementPrefix || clean == automationManagementPrefix+"/run"
}

func managementJSON(status int, value any) pluginapi.ManagementResponse {
	raw, err := json.Marshal(value)
	if err != nil {
		status = http.StatusInternalServerError
		raw = []byte(`{"error":"could not encode response"}`)
	}
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers: http.Header{
			"Content-Type":           {"application/json; charset=utf-8"},
			"Cache-Control":          {"no-store"},
			"X-Content-Type-Options": {"nosniff"},
		},
		Body: raw,
	}
}

type automationRunRequest struct {
	Provider        string `json:"provider"`
	Job             string `json:"job"`
	Account         string `json:"account"`
	IncludeDisabled bool   `json:"include_disabled"`
}

func handleAutomationManagement(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	path := strings.TrimRight(strings.TrimSpace(req.Path), "/")
	switch {
	case path == automationManagementPrefix && req.Method == http.MethodGet:
		return automationStatusResponse(), nil
	case path == automationManagementPrefix+"/run" && req.Method == http.MethodPost:
		return automationRunResponse(req), nil
	case path == automationManagementPrefix:
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    http.Header{"Allow": {http.MethodGet}},
			Body:       []byte("method not allowed"),
		}, nil
	case path == automationManagementPrefix+"/run":
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    http.Header{"Allow": {http.MethodPost}},
			Body:       []byte("method not allowed"),
		}, nil
	default:
		return pluginapi.ManagementResponse{StatusCode: http.StatusNotFound, Body: []byte("not found")}, nil
	}
}

func automationStatusResponse() pluginapi.ManagementResponse {
	engine, err := automationEngineForAPI()
	if err != nil {
		return managementJSON(http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return managementJSON(http.StatusOK, engine.Status(ctx))
}

func automationRunResponse(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	var body automationRunRequest
	if len(strings.TrimSpace(string(req.Body))) > 0 {
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid JSON request body"})
		}
	}
	if body.Provider == "" && req.Query != nil {
		body.Provider = req.Query.Get("provider")
	}
	if body.Job == "" && req.Query != nil {
		body.Job = req.Query.Get("job")
	}
	if body.Account == "" && req.Query != nil {
		body.Account = req.Query.Get("account")
	}
	engine, err := automationEngineForAPI()
	if err != nil {
		return managementJSON(http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	outcomes, err := engine.RunNow(ctx, automation.RunFilter{
		Provider:        strings.TrimSpace(body.Provider),
		Job:             strings.TrimSpace(body.Job),
		Account:         strings.TrimSpace(body.Account),
		IncludeDisabled: body.IncludeDisabled || strings.TrimSpace(body.Account) != "",
	})
	if err != nil {
		status := http.StatusBadGateway
		if strings.Contains(err.Error(), "unknown automation") || strings.Contains(err.Error(), "invalid") {
			status = http.StatusBadRequest
		}
		return managementJSON(status, map[string]any{"error": err.Error()})
	}
	failed := 0
	for _, outcome := range outcomes {
		if outcome.Status == automation.StatusFailed {
			failed++
		}
	}
	return managementJSON(http.StatusOK, map[string]any{
		"ok":      failed == 0,
		"count":   len(outcomes),
		"failed":  failed,
		"results": outcomes,
	})
}

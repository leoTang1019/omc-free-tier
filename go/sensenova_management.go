package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const senseNovaAccountsPath = "/v0/management/plugins/" + pluginStoreID + "/sensenova/accounts"

func isSenseNovaManagementPath(path string) bool {
	return strings.TrimRight(strings.TrimSpace(path), "/") == senseNovaAccountsPath
}

type senseNovaAccountRequest struct {
	APIKey      string `json:"api_key"`
	AccessToken string `json:"access_token"`
	Label       string `json:"label"`
	BaseURL     string `json:"base_url"`
}

// senseNovaAccountFileName is derived only from the key hash. Re-submitting the
// same key replaces the same file idempotently, while no user input can escape
// the auth directory.
func senseNovaAccountFileName(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "sensenova-" + hex.EncodeToString(sum[:4]) + ".json"
}

// handleSenseNovaAccountManagement stores a SenseNova API key as a private auth
// file through CPA's host callback, falling back to the known auth directory.
// The key is never echoed in the response or logs.
func handleSenseNovaAccountManagement(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	if req.Method != http.MethodPost {
		resp := managementJSON(http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		resp.Headers.Set("Allow", http.MethodPost)
		return resp, nil
	}
	if len(req.Body) > 8<<10 {
		return managementJSON(http.StatusRequestEntityTooLarge, map[string]any{"error": "request_too_large"}), nil
	}
	var input senseNovaAccountRequest
	if json.Unmarshal(req.Body, &input) != nil {
		return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid_request"}), nil
	}
	key := strings.TrimSpace(input.APIKey)
	if key == "" {
		key = strings.TrimSpace(input.AccessToken)
	}
	record := map[string]any{
		"type":    senseNovaProvider,
		"api_key": key,
	}
	if label := strings.TrimSpace(input.Label); label != "" {
		record["label"] = label
	}
	if baseURL := strings.TrimSpace(input.BaseURL); baseURL != "" {
		record["base_url"] = baseURL
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid_request"}), nil
	}
	cred, err := readSenseNovaCredential(raw)
	if err != nil {
		return managementJSON(http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": "api_key must start with sk- and base_url must be an http(s) API base URL",
		}), nil
	}
	name := senseNovaAccountFileName(cred.key())
	var saved pluginapi.HostAuthSaveResponse
	hostErr := hostRPC("host.auth.save", pluginapi.HostAuthSaveRequest{Name: name, JSON: raw}, &saved)
	if hostErr != nil {
		dir := knownAuthDir()
		if dir == "" || writePrivateFileAtomic(filepath.Join(dir, name), raw, 0o600) != nil {
			return managementJSON(http.StatusServiceUnavailable, map[string]any{
				"error":   "save_failed",
				"message": "SenseNova auth file could not be saved",
			}), nil
		}
	}
	return managementJSON(http.StatusCreated, map[string]any{
		"created":  true,
		"name":     name,
		"label":    senseNovaCredentialLabel(cred),
		"provider": senseNovaProvider,
	}), nil
}

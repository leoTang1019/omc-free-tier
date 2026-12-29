package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const openCodeGoAccountsPath = "/v0/management/plugins/" + pluginStoreID + "/opencode-go/accounts"

func isOpenCodeGoManagementPath(path string) bool {
	return strings.TrimRight(strings.TrimSpace(path), "/") == openCodeGoAccountsPath
}

type openCodeGoAccountRequest struct {
	APIKey      string `json:"api_key"`
	AccessToken string `json:"access_token"`
	Label       string `json:"label"`
}

// handleOpenCodeGoAccountManagement stores a directly entered OpenCode Go API
// key as a private auth file through CPA's host callback, falling back to the
// known auth directory. The key is never echoed in the response or logs.
func handleOpenCodeGoAccountManagement(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	if req.Method != http.MethodPost {
		resp := managementJSON(http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		resp.Headers.Set("Allow", http.MethodPost)
		return resp, nil
	}
	if len(req.Body) > 8<<10 {
		return managementJSON(http.StatusRequestEntityTooLarge, map[string]any{"error": "request_too_large"}), nil
	}
	var input openCodeGoAccountRequest
	if json.Unmarshal(req.Body, &input) != nil {
		return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid_request"}), nil
	}
	key := strings.TrimSpace(input.APIKey)
	if key == "" {
		key = strings.TrimSpace(input.AccessToken)
	}
	account, err := opencodego.BuildAPIKeyAccount(key, input.Label)
	if err != nil {
		return managementJSON(http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": "api_key must be a non-empty OpenCode Go API key without whitespace and label at most 128 characters",
		}), nil
	}
	var saved pluginapi.HostAuthSaveResponse
	hostErr := hostRPC("host.auth.save", pluginapi.HostAuthSaveRequest{Name: account.Name, JSON: account.JSON}, &saved)
	if hostErr != nil {
		dir := knownAuthDir()
		if dir == "" || writePrivateFileAtomic(filepath.Join(dir, account.Name), account.JSON, 0o600) != nil {
			return managementJSON(http.StatusServiceUnavailable, map[string]any{
				"error":   "save_failed",
				"message": "OpenCode Go auth file could not be saved",
			}), nil
		}
	}
	return managementJSON(http.StatusCreated, map[string]any{
		"created":  true,
		"name":     account.Name,
		"label":    account.Label,
		"provider": opencodego.Provider(),
	}), nil
}

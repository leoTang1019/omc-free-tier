package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// modelScopeCredential is the persisted auth storage of a ModelScope API-key
// account. access_token is accepted as an import alias for api_key so tokens
// exported from ModelScope tooling keep working.
type modelScopeCredential struct {
	APIKey      string `json:"api_key,omitempty"`
	AccessToken string `json:"access_token,omitempty"`
	BaseURL     string `json:"base_url,omitempty"`
	Label       string `json:"label,omitempty"`
	Name        string `json:"name,omitempty"`
	Email       string `json:"email,omitempty"`
}

func (c modelScopeCredential) key() string {
	if key := strings.TrimSpace(c.APIKey); key != "" {
		return key
	}
	return strings.TrimSpace(c.AccessToken)
}

func (c modelScopeCredential) baseURL() (string, error) {
	if strings.TrimSpace(c.BaseURL) == "" {
		return getModelScopeConfig().BaseURL, nil
	}
	return cleanModelScopeBaseURL(c.BaseURL)
}

// validModelScopeAPIKey accepts any non-empty printable token. ModelScope does
// not document a fixed prefix for its access tokens, so only shape is checked.
func validModelScopeAPIKey(key string) bool {
	if len(key) < 4 || len(key) > 512 {
		return false
	}
	for _, r := range key {
		if r <= 0x20 || r >= 0x7f {
			return false
		}
	}
	return true
}

func readModelScopeCredential(raw []byte) (modelScopeCredential, error) {
	var c modelScopeCredential
	if json.Unmarshal(raw, &c) != nil {
		return c, errors.New("invalid ModelScope credential")
	}
	if !validModelScopeAPIKey(c.key()) {
		return c, errors.New("invalid ModelScope credential")
	}
	if _, err := c.baseURL(); err != nil {
		return c, errors.New("invalid ModelScope credential")
	}
	return c, nil
}

func modelScopeCredentialLabel(c modelScopeCredential) string {
	for _, candidate := range []string{c.Label, c.Name, c.Email} {
		if value := strings.TrimSpace(candidate); value != "" {
			return value
		}
	}
	key := c.key()
	if len(key) > 4 {
		return "ModelScope · …" + key[len(key)-4:]
	}
	return modelScopeDisplayName
}

// parseModelScopeAuth recognizes an API-key credential file with type
// "modelscope" and republishes it under the ModelScope provider key.
func parseModelScopeAuth(req pluginapi.AuthParseRequest) pluginapi.AuthParseResponse {
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider != "" && provider != modelScopeProvider && provider != pluginStoreID {
		return pluginapi.AuthParseResponse{}
	}
	var persisted struct {
		Type  string `json:"type"`
		Email string `json:"email"`
		Label string `json:"label"`
	}
	if json.Unmarshal(req.RawJSON, &persisted) != nil {
		return pluginapi.AuthParseResponse{}
	}
	kind := strings.ToLower(strings.TrimSpace(persisted.Type))
	if kind != modelScopeProvider {
		return pluginapi.AuthParseResponse{}
	}
	c, err := readModelScopeCredential(req.RawJSON)
	if err != nil {
		return pluginapi.AuthParseResponse{}
	}
	name := req.FileName
	if name == "" {
		name = req.Path
	}
	if name == "" {
		name = "modelscope-api-key.json"
	}
	label := strings.TrimSpace(persisted.Label)
	if label == "" {
		label = modelScopeCredentialLabel(c)
	}
	metadata := persistedMetadata(req.RawJSON, c)
	metadata["email"] = label
	metadata["type"] = modelScopeProvider
	metadata["oauth_provider"] = modelScopeProvider
	return pluginapi.AuthParseResponse{
		Handled: true,
		Auth: pluginapi.AuthData{
			Provider:    modelScopeProvider,
			ID:          name,
			FileName:    req.FileName,
			Label:       label,
			StorageJSON: append([]byte(nil), req.RawJSON...),
			Metadata:    metadata,
		},
	}
}

// refreshModelScopeAuth answers the same access token. ModelScope tokens do not
// rotate; the host preserves them across reloads and only re-parses when asked.
func refreshModelScopeAuth(req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	c, err := readModelScopeCredential(req.StorageJSON)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, pluginabi.NewError("reauth_required", "invalid ModelScope credential; update the access token", http.StatusUnauthorized)
	}
	metadata := refreshMetadata(req, c)
	label := modelScopeCredentialLabel(c)
	metadata["email"] = label
	metadata["type"] = modelScopeProvider
	metadata["oauth_provider"] = modelScopeProvider
	return pluginapi.AuthRefreshResponse{
		Auth: pluginapi.AuthData{
			Provider:    modelScopeProvider,
			ID:          req.AuthID,
			FileName:    req.AuthID,
			Label:       label,
			StorageJSON: append([]byte(nil), req.StorageJSON...),
			Metadata:    metadata,
		},
	}, nil
}

func modelScopeAuthTokenError() error {
	return fmt.Errorf("ModelScope uses API-key credentials and has no browser sign-in flow")
}

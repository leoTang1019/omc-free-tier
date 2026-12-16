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

// senseNovaCredential is the persisted auth storage of an API-key account.
// access_token is accepted as an import alias for api_key so credentials copied
// from other OpenAI-compatible plugins keep working.
type senseNovaCredential struct {
	APIKey      string `json:"api_key,omitempty"`
	AccessToken string `json:"access_token,omitempty"`
	BaseURL     string `json:"base_url,omitempty"`
	Label       string `json:"label,omitempty"`
	Name        string `json:"name,omitempty"`
	Email       string `json:"email,omitempty"`
}

func (c senseNovaCredential) key() string {
	if key := strings.TrimSpace(c.APIKey); key != "" {
		return key
	}
	return strings.TrimSpace(c.AccessToken)
}

func (c senseNovaCredential) baseURL() (string, error) {
	if strings.TrimSpace(c.BaseURL) == "" {
		return getSenseNovaConfig().BaseURL, nil
	}
	return cleanSenseNovaBaseURL(c.BaseURL)
}

func validSenseNovaAPIKey(key string) bool {
	if len(key) < 4 || len(key) > 512 || !strings.HasPrefix(key, "sk-") {
		return false
	}
	for _, r := range key {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func readSenseNovaCredential(raw []byte) (senseNovaCredential, error) {
	var c senseNovaCredential
	if json.Unmarshal(raw, &c) != nil {
		return c, errors.New("invalid SenseNova credential")
	}
	if !validSenseNovaAPIKey(c.key()) {
		return c, errors.New("invalid SenseNova credential")
	}
	if _, err := c.baseURL(); err != nil {
		return c, errors.New("invalid SenseNova credential")
	}
	return c, nil
}

func senseNovaCredentialLabel(c senseNovaCredential) string {
	for _, candidate := range []string{c.Label, c.Name, c.Email} {
		if value := strings.TrimSpace(candidate); value != "" {
			return value
		}
	}
	key := c.key()
	if len(key) > 4 {
		return "SenseNova · …" + key[len(key)-4:]
	}
	return senseNovaDisplayName
}

// parseSenseNovaAuth recognizes an API-key credential file with type
// "sensenova" and republishes it under the SenseNova provider key.
func parseSenseNovaAuth(req pluginapi.AuthParseRequest) pluginapi.AuthParseResponse {
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider != "" && provider != senseNovaProvider && provider != pluginStoreID {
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
	if kind != senseNovaProvider && kind != pluginStoreID {
		return pluginapi.AuthParseResponse{}
	}
	c, err := readSenseNovaCredential(req.RawJSON)
	if err != nil {
		return pluginapi.AuthParseResponse{}
	}
	name := req.FileName
	if name == "" {
		name = req.Path
	}
	if name == "" {
		name = "sensenova-api-key.json"
	}
	label := strings.TrimSpace(persisted.Label)
	if label == "" {
		label = senseNovaCredentialLabel(c)
	}
	metadata := persistedMetadata(req.RawJSON, c)
	metadata["email"] = label
	metadata["type"] = senseNovaProvider
	metadata["oauth_provider"] = senseNovaProvider
	return pluginapi.AuthParseResponse{
		Handled: true,
		Auth: pluginapi.AuthData{
			Provider:    senseNovaProvider,
			ID:          name,
			FileName:    req.FileName,
			Label:       label,
			StorageJSON: append([]byte(nil), req.RawJSON...),
			Metadata:    metadata,
		},
	}
}

// refreshSenseNovaAuth answers the same API key. SenseNova keys do not rotate;
// the host preserves them across reloads and only re-parses when asked.
func refreshSenseNovaAuth(req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	c, err := readSenseNovaCredential(req.StorageJSON)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, pluginabi.NewError("reauth_required", "invalid SenseNova credential; update the API key", http.StatusUnauthorized)
	}
	metadata := refreshMetadata(req, c)
	label := senseNovaCredentialLabel(c)
	metadata["email"] = label
	metadata["type"] = senseNovaProvider
	metadata["oauth_provider"] = senseNovaProvider
	return pluginapi.AuthRefreshResponse{
		Auth: pluginapi.AuthData{
			Provider:    senseNovaProvider,
			ID:          req.AuthID,
			FileName:    req.AuthID,
			Label:       label,
			StorageJSON: append([]byte(nil), req.StorageJSON...),
			Metadata:    metadata,
		},
	}, nil
}

func senseNovaAuthTokenError() error {
	return fmt.Errorf("SenseNova uses API-key credentials and has no browser sign-in flow")
}

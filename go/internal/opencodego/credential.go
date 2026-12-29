package opencodego

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	credentialProvider = "opencode-go"
	oauthAlias         = "opencode-go-oauth"
	displayName        = "OpenCode Go"
	oauthClientID      = "opencode-cli"
	refreshLead        = 5 * time.Minute
)

type credential struct {
	Type         string `json:"type"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	APIKey       string `json:"api_key,omitempty"`
	ExpiresAtMs  int64  `json:"expires_at_ms,omitempty"`
	Expired      string `json:"expired,omitempty"`
	ConsoleURL   string `json:"console_url,omitempty"`
	AccountID    string `json:"account_id,omitempty"`
	Email        string `json:"email,omitempty"`
	OrgID        string `json:"org_id,omitempty"`
	OrgName      string `json:"org_name,omitempty"`
	Plan         string `json:"plan,omitempty"`
	Label        string `json:"label,omitempty"`
}

func normalizeProvider(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", credentialProvider, oauthAlias, "opencode_go", host.StoreID:
		return credentialProvider
	default:
		return ""
	}
}

func credentialTypeAccepted(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case credentialProvider, oauthAlias, "opencode_go":
		return true
	default:
		return false
	}
}

func readCredential(raw []byte) (credential, error) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return credential{}, errors.New("invalid OpenCode Go credential")
	}
	typeName := firstMapString(fields, "type", "provider")
	nativeCLI := false
	if !credentialTypeAccepted(typeName) {
		if metadata, ok := fields["metadata"].(map[string]any); ok {
			server := parseHTTPSURL(firstMapString(metadata, "server"))
			nativeCLI = firstMapString(fields, "access") != "" &&
				(sameHTTPSOrigin(server, parseHTTPSURL(defaultConsoleURL)) ||
					sameHTTPSOrigin(server, parseHTTPSURL(getConfig().ConsoleURL)))
		}
		if !nativeCLI {
			return credential{}, errors.New("invalid OpenCode Go credential")
		}
	}
	c := credential{
		Type:         credentialProvider,
		AccessToken:  firstMapString(fields, "access_token", "access"),
		RefreshToken: firstMapString(fields, "refresh_token", "refresh"),
		APIKey:       firstMapString(fields, "api_key", "key"),
		ConsoleURL:   firstMapString(fields, "console_url", "server"),
		AccountID:    firstMapString(fields, "account_id", "accountID"),
		Email:        firstMapString(fields, "email"),
		OrgID:        firstMapString(fields, "org_id", "orgID", "project_id"),
		OrgName:      firstMapString(fields, "org_name", "orgName"),
		Plan:         normalizePlanTier(firstMapString(fields, "plan", "plan_type")),
		Label:        firstMapString(fields, "label"),
	}
	if metadata, ok := fields["metadata"].(map[string]any); ok {
		c.ConsoleURL = firstNonEmpty(c.ConsoleURL, firstMapString(metadata, "server"))
		c.AccountID = firstNonEmpty(c.AccountID, firstMapString(metadata, "accountID", "account_id"))
		c.Email = firstNonEmpty(c.Email, firstMapString(metadata, "email"))
		c.OrgID = firstNonEmpty(c.OrgID, firstMapString(metadata, "orgID", "org_id"))
		c.OrgName = firstNonEmpty(c.OrgName, firstMapString(metadata, "orgName", "org_name"))
	}
	c.ExpiresAtMs = firstMapInt64(fields, "expires_at_ms", "expires")
	if c.ExpiresAtMs <= 0 {
		if value := firstMapString(fields, "expired", "expires_at"); value != "" {
			if at, err := time.Parse(time.RFC3339, value); err == nil {
				c.ExpiresAtMs = at.UnixMilli()
			}
		}
	}
	if c.Token() == "" {
		return credential{}, errors.New("invalid OpenCode Go credential")
	}
	return c, nil
}

func (c credential) Token() string {
	return firstNonEmpty(c.AccessToken, c.APIKey)
}

func (c credential) refreshable() bool {
	return strings.TrimSpace(c.RefreshToken) != ""
}

func (c credential) label() string {
	if label := strings.TrimSpace(c.Label); label != "" {
		return label
	}
	email := strings.TrimSpace(c.Email)
	org := strings.TrimSpace(c.OrgName)
	switch {
	case email != "" && org != "" && !strings.EqualFold(email, org):
		return email + " (" + org + ")"
	case email != "":
		return email
	case org != "":
		return org
	}
	if key := strings.TrimSpace(c.APIKey); key != "" && strings.TrimSpace(c.AccessToken) == "" && len(key) > 4 {
		return displayName + " · …" + key[len(key)-4:]
	}
	return displayName
}

func authForCredential(c credential, id, fileName string, now time.Time) pluginapi.AuthData {
	c.Type = credentialProvider
	if c.ExpiresAtMs > 0 {
		c.Expired = time.UnixMilli(c.ExpiresAtMs).UTC().Format(time.RFC3339)
	}
	if strings.TrimSpace(id) == "" {
		if strings.TrimSpace(fileName) == "" {
			identity := firstNonEmpty(c.AccountID, c.OrgID, c.Email, c.Label, "account")
			if c.Email != "" && c.OrgID != "" {
				identity = c.Email + "-" + c.OrgID
			}
			slug := sanitizeFileNamePart(identity)
			fileName = "opencode-go-" + slug + ".json"
		}
		id = fileName
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = id
	}
	raw, _ := json.Marshal(c)
	attributes := map[string]string{}
	if c.OrgID != "" {
		attributes["org_id"] = c.OrgID
	}
	if c.Plan != "" {
		attributes["plan_type"] = c.Plan
	}
	a := pluginapi.AuthData{
		Provider:    credentialProvider,
		ID:          id,
		FileName:    fileName,
		Label:       c.label(),
		StorageJSON: raw,
		Metadata: map[string]any{
			"email":          c.Email,
			"type":           credentialProvider,
			"oauth_provider": credentialProvider,
		},
	}
	if c.OrgID != "" {
		a.Metadata["project_id"] = c.OrgID
	}
	if c.OrgName != "" {
		a.Metadata["account"] = c.OrgName
	}
	if c.Plan != "" {
		a.Metadata["plan"] = c.Plan
	}
	scheduleRefresh(&a, c, now)
	if len(attributes) > 0 {
		a.Attributes = attributes
	}
	return a
}

func scheduleRefresh(a *pluginapi.AuthData, c credential, now time.Time) {
	if !c.refreshable() {
		a.NextRefreshAfter = now.Add(10 * 365 * 24 * time.Hour)
		return
	}
	next := now.Add(10 * time.Minute)
	if c.ExpiresAtMs > 0 {
		next = time.UnixMilli(c.ExpiresAtMs).UTC().Add(-refreshLead)
		if next.Before(now) {
			next = now.Add(10 * time.Second)
		}
	}
	a.NextRefreshAfter = next.UTC()
	if a.Attributes == nil {
		a.Attributes = map[string]string{}
	}
	interval := next.Sub(now)
	if interval < time.Second {
		interval = time.Second
	}
	a.Attributes["refresh_interval"] = interval.String()
}

func parseAuth(req pluginapi.AuthParseRequest) pluginapi.AuthParseResponse {
	if normalizeProvider(req.Provider) == "" {
		return pluginapi.AuthParseResponse{}
	}
	c, err := readCredential(req.RawJSON)
	if err != nil {
		return pluginapi.AuthParseResponse{}
	}
	name := strings.TrimSpace(req.FileName)
	if name == "" {
		name = strings.TrimSpace(req.Path)
	}
	metadata := persistedMetadata(req.RawJSON, c)
	a := authForCredential(c, name, req.FileName, time.Now())
	for key, value := range metadata {
		a.Metadata[key] = value
	}
	a.Metadata["email"] = c.Email
	a.Metadata["type"] = credentialProvider
	a.Metadata["oauth_provider"] = credentialProvider
	if c.OrgID != "" {
		a.Metadata["project_id"] = c.OrgID
	}
	if c.OrgName != "" {
		a.Metadata["account"] = c.OrgName
	}
	if c.Plan != "" {
		a.Metadata["plan"] = c.Plan
	}
	a.StorageJSON = append([]byte(nil), req.RawJSON...)
	return pluginapi.AuthParseResponse{Handled: true, Auth: a}
}

type refreshFlight struct {
	done   chan struct{}
	result credential
	err    error
}

var refreshMu sync.Mutex
var refreshFlights = map[string]*refreshFlight{}

func refreshCredential(req pluginapi.AuthRefreshRequest, sender httpSender) (pluginapi.AuthRefreshResponse, error) {
	c, err := readCredential(req.StorageJSON)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, pluginabi.NewError("reauth_required", "invalid OpenCode Go credential; sign in again", http.StatusUnauthorized)
	}
	if !c.refreshable() {
		a := authForCredential(c, req.AuthID, req.AuthID, time.Now())
		a.StorageJSON = mergeCredentialStorage(req.StorageJSON, c)
		a.Metadata = mergeRefreshMetadata(req, c, a.Metadata)
		return pluginapi.AuthRefreshResponse{Auth: a, NextRefreshAfter: a.NextRefreshAfter}, nil
	}
	refreshed, err := renewCredential(req.AuthID, c, getConfig(), sender)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, err
	}
	a := authForCredential(refreshed, req.AuthID, req.AuthID, time.Now())
	a.StorageJSON = mergeCredentialStorage(req.StorageJSON, refreshed)
	a.Metadata = mergeRefreshMetadata(req, refreshed, a.Metadata)
	return pluginapi.AuthRefreshResponse{Auth: a, NextRefreshAfter: a.NextRefreshAfter}, nil
}

func mergeCredentialStorage(original []byte, c credential) []byte {
	var fields map[string]any
	if json.Unmarshal(original, &fields) != nil || fields == nil {
		raw, _ := json.Marshal(c)
		return raw
	}
	fields["type"] = credentialProvider
	setMapString(fields, "access_token", c.AccessToken)
	setMapString(fields, "refresh_token", c.RefreshToken)
	setMapString(fields, "api_key", c.APIKey)
	setMapString(fields, "console_url", c.ConsoleURL)
	setMapString(fields, "account_id", c.AccountID)
	setMapString(fields, "email", c.Email)
	setMapString(fields, "org_id", c.OrgID)
	setMapString(fields, "org_name", c.OrgName)
	setMapString(fields, "plan", c.Plan)
	setMapString(fields, "label", c.Label)
	if c.ExpiresAtMs > 0 {
		fields["expires_at_ms"] = c.ExpiresAtMs
		fields["expired"] = time.UnixMilli(c.ExpiresAtMs).UTC().Format(time.RFC3339)
	} else {
		delete(fields, "expires_at_ms")
		delete(fields, "expired")
	}
	// Native OpenCode CLI aliases are replaced by the canonical fields above.
	delete(fields, "access")
	delete(fields, "refresh")
	delete(fields, "expires")
	delete(fields, "key")
	raw, _ := json.Marshal(fields)
	return raw
}

func setMapString(fields map[string]any, key, value string) {
	if strings.TrimSpace(value) == "" {
		delete(fields, key)
		return
	}
	fields[key] = value
}

func mergeRefreshMetadata(req pluginapi.AuthRefreshRequest, c credential, own map[string]any) map[string]any {
	metadata := make(map[string]any, len(req.Metadata)+len(own)+8)
	for key, value := range persistedMetadata(req.StorageJSON, c) {
		metadata[key] = value
	}
	for key, value := range req.Metadata {
		metadata[key] = value
	}
	for _, key := range credentialJSONKeys(c) {
		delete(metadata, key)
	}
	for key, value := range own {
		metadata[key] = value
	}
	return metadata
}

func renewCredential(authID string, c credential, cfg config, sender httpSender) (credential, error) {
	key := strings.TrimSpace(authID)
	if key == "" {
		sum := sha256.Sum256([]byte(c.RefreshToken))
		key = hex.EncodeToString(sum[:])
	}
	key = cfg.ConsoleURL + "\n" + key
	refreshMu.Lock()
	if flight := refreshFlights[key]; flight != nil {
		refreshMu.Unlock()
		<-flight.done
		return flight.result, flight.err
	}
	flight := &refreshFlight{done: make(chan struct{})}
	refreshFlights[key] = flight
	refreshMu.Unlock()

	flight.result, flight.err = renewOnce(c, cfg, sender)

	refreshMu.Lock()
	delete(refreshFlights, key)
	close(flight.done)
	refreshMu.Unlock()
	return flight.result, flight.err
}

func renewOnce(c credential, cfg config, sender httpSender) (credential, error) {
	if c.ConsoleURL != "" {
		issuer, configured := parseHTTPSURL(c.ConsoleURL), parseHTTPSURL(cfg.ConsoleURL)
		if !sameHTTPSOrigin(issuer, configured) || !cleanEndpointPath(issuer) ||
			issuer.ForceQuery || issuer.RawQuery != "" ||
			(strings.TrimRight(issuer.Path, "/") != "" && strings.TrimRight(issuer.Path, "/") != configured.Path) {
			return credential{}, pluginabi.NewError("reauth_required", "OpenCode Go credential belongs to a different console; sign in again", http.StatusUnauthorized)
		}
	}
	body, _ := json.Marshal(map[string]any{
		"grant_type":    "refresh_token",
		"refresh_token": c.RefreshToken,
		"client_id":     oauthClientID,
	})
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodPost,
		URL:    cfg.ConsoleURL + "/auth/device/token",
		Headers: http.Header{
			"Content-Type": {"application/json"},
			"Accept":       {"application/json"},
			"User-Agent":   {cfg.UserAgent},
		},
		Body: body,
	})
	if err != nil {
		return credential{}, pluginabi.NewError("refresh_error", "OpenCode Go token refresh is temporarily unavailable", http.StatusServiceUnavailable)
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return credential{}, pluginabi.NewError("reauth_required", "OpenCode Go sign-in has expired; sign in again", http.StatusUnauthorized)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return credential{}, pluginabi.NewError("refresh_error", "OpenCode Go token refresh is temporarily unavailable", http.StatusServiceUnavailable)
	}
	var token deviceTokenResponse
	if json.Unmarshal(resp.Body, &token) != nil || strings.TrimSpace(token.AccessToken) == "" {
		return credential{}, pluginabi.NewError("refresh_error", "OpenCode Go returned an invalid token refresh response", http.StatusBadGateway)
	}
	c.AccessToken = strings.TrimSpace(token.AccessToken)
	c.ConsoleURL = cfg.ConsoleURL
	if strings.TrimSpace(token.RefreshToken) != "" {
		c.RefreshToken = strings.TrimSpace(token.RefreshToken)
	}
	expiresIn := token.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 30 * 24 * 3600
	}
	c.ExpiresAtMs = time.Now().UTC().Add(time.Duration(expiresIn) * time.Second).UnixMilli()
	c.Expired = time.UnixMilli(c.ExpiresAtMs).UTC().Format(time.RFC3339)
	if token.OrgID != nil && strings.TrimSpace(*token.OrgID) != "" {
		org := strings.TrimSpace(*token.OrgID)
		if c.OrgID != org {
			c.OrgID = org
			c.OrgName = org
		}
	}
	return c, nil
}

func persistedMetadata(raw []byte, own any) map[string]any {
	var metadata map[string]any
	if json.Unmarshal(raw, &metadata) != nil || metadata == nil {
		return map[string]any{}
	}
	for _, key := range credentialJSONKeys(own) {
		delete(metadata, key)
	}
	return metadata
}

func credentialJSONKeys(own any) []string {
	t := reflect.TypeOf(own)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}
	keys := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

func sanitizeFileNamePart(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == '@' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if out == "" {
		return "account"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func firstMapString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if raw, ok := m[key]; ok {
			if value, ok := raw.(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func firstMapInt64(m map[string]any, keys ...string) int64 {
	for _, key := range keys {
		switch value := m[key].(type) {
		case float64:
			return int64(value)
		case int64:
			return value
		case int:
			return int64(value)
		case json.Number:
			if n, err := value.Int64(); err == nil {
				return n
			}
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func sortedOrgs(orgs []consoleOrg) []consoleOrg {
	out := append([]consoleOrg(nil), orgs...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	miniMaxCodeClientID        = "mcode-public"
	miniMaxCodeScope           = "agent.default"
	miniMaxCodeAudience        = "agent-backend"
	miniMaxCodeDeviceGrant     = "urn:ietf:params:oauth:grant-type:device_code"
	miniMaxCodeStatePrefix     = miniMaxCodeProvider + "."
	miniMaxCodeSignInTimeout   = 10 * time.Minute
	miniMaxCodeDefaultTokenTTL = time.Hour
)

// miniMaxCodeCredential is the persisted auth storage of a MiniMax Code OAuth
// account. Access/Refresh/Expires are canonical; the longer names are accepted
// as import aliases so credentials copied from other OAuth plugins keep working.
type miniMaxCodeCredential struct {
	Type          string `json:"type,omitempty"`
	Access        string `json:"access,omitempty"`
	AccessToken   string `json:"access_token,omitempty"`
	Refresh       string `json:"refresh,omitempty"`
	RefreshToken  string `json:"refresh_token,omitempty"`
	Expires       int64  `json:"expires,omitempty"`
	ExpiresAt     int64  `json:"expires_at,omitempty"`
	Region        string `json:"region,omitempty"`
	OAuthProvider string `json:"oauth_provider,omitempty"`
	AccountID     string `json:"account_id,omitempty"`
	Subject       string `json:"subject,omitempty"`
	GroupID       string `json:"group_id,omitempty"`
	Email         string `json:"email,omitempty"`
	Name          string `json:"name,omitempty"`
	Label         string `json:"label,omitempty"`
	BaseURL       string `json:"base_url,omitempty"`
}

func (c miniMaxCodeCredential) accessToken() string {
	return firstNonEmpty(strings.TrimSpace(c.Access), strings.TrimSpace(c.AccessToken))
}

func (c miniMaxCodeCredential) refreshToken() string {
	return firstNonEmpty(strings.TrimSpace(c.Refresh), strings.TrimSpace(c.RefreshToken))
}

func (c miniMaxCodeCredential) expiresAtMs() int64 {
	if c.Expires > 0 {
		return c.Expires
	}
	if c.ExpiresAt > 0 {
		return c.ExpiresAt
	}
	return 0
}

func (c miniMaxCodeCredential) normalized() miniMaxCodeCredential {
	c.Type = miniMaxCodeProvider
	c.Access = c.accessToken()
	c.AccessToken = ""
	c.Refresh = c.refreshToken()
	c.RefreshToken = ""
	if c.ExpiresAt > 0 && c.Expires <= 0 {
		c.Expires = c.ExpiresAt
	}
	c.ExpiresAt = 0
	c.Region = miniMaxCodeCredentialRegion(c.Region, c.OAuthProvider, "", c.Type)
	c.OAuthProvider = miniMaxCodeSiteForRegion(c.Region).Entry
	return c
}

// miniMaxCodeCredentialRegion resolves a persisted credential region from its
// explicit region, then from provider aliases such as minimax-code-global.
func miniMaxCodeCredentialRegion(region, oauthProvider, fallback, credentialType string) string {
	if strings.TrimSpace(region) != "" {
		if value, ok := normalizeMiniMaxCodeRegion(region); ok {
			return value
		}
	}
	for _, candidate := range []string{oauthProvider, fallback, credentialType} {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if site, ok := miniMaxCodeSiteForEntry(candidate); ok {
			return site.Region
		}
		if value, ok := normalizeMiniMaxCodeRegion(candidate); ok {
			return value
		}
	}
	if value, ok := normalizeMiniMaxCodeRegion(getMiniMaxCodeConfig().Region); ok {
		return value
	}
	return miniMaxCodeDefaultRegion
}

func miniMaxCodeFallbackRegion(provider string) string {
	if site, ok := miniMaxCodeSiteForEntry(provider); ok {
		return site.Region
	}
	return ""
}

func parseMiniMaxCodeCredential(raw []byte, fallbackRegion string) (miniMaxCodeCredential, error) {
	var c miniMaxCodeCredential
	if json.Unmarshal(raw, &c) != nil {
		return c, errors.New("invalid MiniMax Code credential")
	}
	switch strings.ToLower(strings.TrimSpace(c.Type)) {
	case "", miniMaxCodeProvider, miniMaxCodeGlobalEntry, "minimax-code-intl", "mcode", "minimax":
	default:
		return c, errors.New("invalid MiniMax Code credential")
	}
	if c.accessToken() == "" {
		return c, errors.New("invalid MiniMax Code credential")
	}
	regionRaw := strings.TrimSpace(c.Region)
	if regionRaw != "" {
		region, ok := normalizeMiniMaxCodeRegion(regionRaw)
		if !ok {
			return c, errors.New("invalid MiniMax Code credential")
		}
		c.Region = region
	} else {
		c.Region = miniMaxCodeCredentialRegion("", c.OAuthProvider, fallbackRegion, c.Type)
	}
	c.OAuthProvider = miniMaxCodeSiteForRegion(c.Region).Entry
	if value := strings.TrimSpace(c.BaseURL); value != "" {
		base, err := cleanMiniMaxCodeBaseURL(value)
		if err != nil {
			return c, errors.New("invalid MiniMax Code credential")
		}
		c.BaseURL = base
	}
	if c.expiresAtMs() == 0 {
		if claims := miniMaxCodeJWTClaims(c.accessToken()); claims != nil {
			if exp, ok := miniMaxCodeAsNumber(claims["exp"]); ok && exp > 0 {
				c.Expires = int64(exp) * 1000
			}
			if c.AccountID == "" {
				c.AccountID = miniMaxCodeFirstString(claims, "account_id", "sub")
			}
			if c.Subject == "" {
				c.Subject = miniMaxCodeFirstString(claims, "sub")
			}
		}
	}
	return c.normalized(), nil
}

func readMiniMaxCodeCredential(raw []byte) (miniMaxCodeCredential, error) {
	return parseMiniMaxCodeCredential(raw, "")
}

func (c miniMaxCodeCredential) label() string {
	siteName := miniMaxCodeSiteForRegion(c.Region).Name
	name := firstNonEmpty(strings.TrimSpace(c.Label), strings.TrimSpace(c.Name), strings.TrimSpace(c.Email))
	if name == "" || strings.EqualFold(name, siteName) {
		return siteName
	}
	return name + modelDisplaySeparator + siteName
}

func miniMaxCodeCredentialID(c miniMaxCodeCredential) string {
	c = c.normalized()
	identity := firstNonEmpty(c.AccountID, c.Subject, c.refreshToken(), c.accessToken())
	sum := sha256.Sum256([]byte(c.Region + "\x00" + identity))
	return "minimax-code-" + hex.EncodeToString(sum[:12]) + ".json"
}

func scheduleMiniMaxCodeRefresh(a *pluginapi.AuthData, c miniMaxCodeCredential, now time.Time) {
	if strings.TrimSpace(c.refreshToken()) == "" {
		return
	}
	next := now.Add(miniMaxCodeDefaultTokenTTL)
	if expires := c.expiresAtMs(); expires > 0 {
		next = time.UnixMilli(expires).UTC().Add(-refreshLead)
		if next.Before(now) {
			next = now
		}
	}
	a.NextRefreshAfter = next.UTC()
	interval := next.Sub(now)
	if interval < time.Second {
		interval = time.Second
	}
	a.Attributes = map[string]string{"refresh_interval": interval.String()}
}

func miniMaxCodeAuthFor(c miniMaxCodeCredential, id, fileName string) pluginapi.AuthData {
	c = c.normalized()
	raw, _ := json.Marshal(c)
	if strings.TrimSpace(id) == "" {
		id = miniMaxCodeCredentialID(c)
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = id
	}
	label := c.label()
	a := pluginapi.AuthData{
		Provider:    miniMaxCodeProvider,
		ID:          id,
		FileName:    fileName,
		Label:       label,
		StorageJSON: raw,
		Metadata: map[string]any{
			"email":          label,
			"type":           miniMaxCodeProvider,
			"oauth_provider": c.OAuthProvider,
			"region":         c.Region,
		},
	}
	scheduleMiniMaxCodeRefresh(&a, c, time.Now())
	return a
}

func parseMiniMaxCodeAuth(req pluginapi.AuthParseRequest) pluginapi.AuthParseResponse {
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	switch provider {
	case "", miniMaxCodeProvider, miniMaxCodeGlobalEntry, pluginStoreID, "mcode", "minimax":
	default:
		return pluginapi.AuthParseResponse{}
	}
	var persisted struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(req.RawJSON, &persisted) != nil {
		return pluginapi.AuthParseResponse{}
	}
	switch strings.ToLower(strings.TrimSpace(persisted.Type)) {
	case miniMaxCodeProvider, miniMaxCodeGlobalEntry, "minimax-code-intl", "mcode", "minimax":
	default:
		return pluginapi.AuthParseResponse{}
	}
	c, err := parseMiniMaxCodeCredential(req.RawJSON, miniMaxCodeFallbackRegion(provider))
	if err != nil {
		return pluginapi.AuthParseResponse{}
	}
	name := strings.TrimSpace(req.FileName)
	if name == "" {
		name = strings.TrimSpace(req.Path)
	}
	label := c.label()
	metadata := persistedMetadata(req.RawJSON, c)
	metadata["email"] = label
	metadata["type"] = miniMaxCodeProvider
	metadata["oauth_provider"] = c.OAuthProvider
	metadata["region"] = c.Region
	a := pluginapi.AuthData{
		Provider:    miniMaxCodeProvider,
		ID:          name,
		FileName:    req.FileName,
		Label:       label,
		StorageJSON: append([]byte(nil), req.RawJSON...),
		Metadata:    metadata,
	}
	scheduleMiniMaxCodeRefresh(&a, c, time.Now())
	return pluginapi.AuthParseResponse{Handled: true, Auth: a}
}

type miniMaxCodeLoginSession struct {
	Region          string
	Entry           string
	UserCode        string
	DeviceCode      string
	PollByUser      bool
	Verifier        string
	TokenURL        string
	VerificationURI string
	Expires         time.Time
	Interval        time.Duration
}

var miniMaxCodeLoginMu sync.Mutex
var miniMaxCodeLoginSessions = map[string]*miniMaxCodeLoginSession{}

func miniMaxCodeCleanupLoginSessions(now time.Time) {
	for state, session := range miniMaxCodeLoginSessions {
		if session == nil || !session.Expires.After(now) {
			delete(miniMaxCodeLoginSessions, state)
		}
	}
}

func miniMaxCodeResolveLoginSite(req pluginapi.AuthLoginStartRequest) (miniMaxCodeSite, error) {
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if site, ok := miniMaxCodeSiteForEntry(provider); ok {
		return site, nil
	}
	switch provider {
	case "", pluginStoreID:
	default:
		return miniMaxCodeSite{}, errors.New("unknown login entry: use minimax-code or minimax-code-global")
	}
	region := ""
	if req.Metadata != nil {
		if raw, ok := req.Metadata["region"]; ok {
			value, ok := raw.(string)
			if !ok {
				return miniMaxCodeSite{}, errors.New("invalid MiniMax Code login region")
			}
			region = value
		}
	}
	if strings.TrimSpace(region) == "" {
		region = getMiniMaxCodeConfig().Region
	}
	normalized, ok := normalizeMiniMaxCodeRegion(region)
	if !ok {
		return miniMaxCodeSite{}, errors.New("invalid MiniMax Code login region: use cn or global")
	}
	return miniMaxCodeSiteForRegion(normalized), nil
}

func miniMaxCodeExpiryAt(expiresIn, expiredIn float64, now time.Time) time.Time {
	if expiresIn > 0 {
		return now.Add(time.Duration(expiresIn * float64(time.Second)))
	}
	if expiredIn <= 0 {
		return time.Time{}
	}
	switch {
	case expiredIn > 1_000_000_000_000:
		return time.UnixMilli(int64(expiredIn)).UTC()
	case expiredIn > 1_000_000_000:
		return time.Unix(int64(expiredIn), 0).UTC()
	default:
		return now.Add(time.Duration(expiredIn * float64(time.Second)))
	}
}

func miniMaxCodeVerificationURL(raw, userCode string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return "", errors.New("MiniMax Code returned an invalid sign-in page")
	}
	query := parsed.Query()
	if query.Get("user_code") == "" && strings.TrimSpace(userCode) != "" {
		query.Set("user_code", strings.TrimSpace(userCode))
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func miniMaxCodeLoginURL(raw, userCode, region string) (string, error) {
	verificationURL, err := miniMaxCodeVerificationURL(raw, userCode)
	if err != nil {
		return "", err
	}
	if region != "cn" {
		return verificationURL, nil
	}
	parsed, err := url.Parse(verificationURL)
	if err != nil {
		return "", errors.New("MiniMax Code returned an invalid sign-in page")
	}
	redirectQuery := parsed.Query()
	redirectQuery.Set("client_id", miniMaxCodeClientID)
	parsed.RawQuery = redirectQuery.Encode()
	loginRedirect := parsed.EscapedPath()
	if parsed.RawQuery != "" {
		loginRedirect += "?" + parsed.RawQuery
	}
	if parsed.Fragment != "" {
		loginRedirect += "#" + parsed.Fragment
	}
	loginURL := *parsed
	loginURL.Path = "/unified-login"
	loginURL.Fragment = ""
	loginURL.RawQuery = url.Values{"login_redirect": {loginRedirect}}.Encode()
	return loginURL.String(), nil
}

func miniMaxCodeStartLogin(req pluginapi.AuthLoginStartRequest, sender httpSender) (pluginapi.AuthLoginStartResponse, error) {
	var out pluginapi.AuthLoginStartResponse
	site, err := miniMaxCodeResolveLoginSite(req)
	if err != nil {
		return out, err
	}
	var verifierRaw [32]byte
	if _, err := rand.Read(verifierRaw[:]); err != nil {
		return out, errors.New("cannot generate MiniMax Code login verifier")
	}
	verifier := base64.RawURLEncoding.EncodeToString(verifierRaw[:])
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])
	form := url.Values{
		"client_id":             {miniMaxCodeClientID},
		"scope":                 {miniMaxCodeScope},
		"audience":              {miniMaxCodeAudience},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	resp, err := miniMaxCodePostForm(sender, site.AccountBase+"/oauth2/device/code", form)
	if err != nil {
		return out, errors.New("MiniMax Code sign-in request failed")
	}
	body := resp.Body
	if resp.Status < 200 || resp.Status >= 300 || miniMaxCodeFirstString(body, "error") != "" {
		return out, fmt.Errorf("MiniMax Code sign-in could not start (HTTP %d)", resp.Status)
	}
	userCode := miniMaxCodeFirstString(body, "user_code", "userCode")
	deviceCode := miniMaxCodeFirstString(body, "device_code", "deviceCode")
	verification := miniMaxCodeFirstString(body, "verification_uri_complete", "verificationUriComplete", "verification_uri", "verificationUri", "verification_url")
	if userCode == "" || verification == "" || (deviceCode == "" && userCode == "") {
		return out, errors.New("MiniMax Code returned an incomplete sign-in response")
	}
	now := time.Now()
	expiresAt := time.Time{}
	if value, ok := miniMaxCodeFirstNumber(body, "expires_in", "expiresIn"); ok {
		expiresAt = miniMaxCodeExpiryAt(value, 0, now)
	}
	if expiresAt.IsZero() {
		if value, ok := miniMaxCodeFirstNumber(body, "expired_in", "expiredIn"); ok {
			expiresAt = miniMaxCodeExpiryAt(0, value, now)
		}
	}
	if expiresAt.IsZero() {
		expiresAt = now.Add(miniMaxCodeSignInTimeout)
	}
	if !expiresAt.After(now) {
		return out, errors.New("MiniMax Code returned an expired sign-in code")
	}
	if maxExpiry := now.Add(15 * time.Minute); expiresAt.After(maxExpiry) {
		expiresAt = maxExpiry
	}
	pollByUser := deviceCode == ""
	if deviceCode == "" {
		deviceCode = userCode
	}
	interval := 5 * time.Second
	if value, ok := miniMaxCodeFirstNumber(body, "interval"); ok && value > 0 {
		if pollByUser && value > 100 {
			value = value / 1000
		}
		if value < 1 {
			value = 1
		}
		if value > 60 {
			value = 60
		}
		interval = time.Duration(value * float64(time.Second))
	}
	loginURL, err := miniMaxCodeLoginURL(verification, userCode, site.Region)
	if err != nil {
		return out, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return out, errors.New("cannot generate MiniMax Code login state")
	}
	state := miniMaxCodeStatePrefix + hex.EncodeToString(nonce[:])
	miniMaxCodeLoginMu.Lock()
	miniMaxCodeCleanupLoginSessions(now)
	miniMaxCodeLoginSessions[state] = &miniMaxCodeLoginSession{
		Region:          site.Region,
		Entry:           site.Entry,
		UserCode:        userCode,
		DeviceCode:      deviceCode,
		PollByUser:      pollByUser,
		Verifier:        verifier,
		TokenURL:        site.AccountBase + "/oauth2/token",
		VerificationURI: verification,
		Expires:         expiresAt,
		Interval:        interval,
	}
	miniMaxCodeLoginMu.Unlock()
	return pluginapi.AuthLoginStartResponse{
		Provider:  miniMaxCodeProvider,
		URL:       loginURL,
		State:     state,
		ExpiresAt: expiresAt.UTC(),
		Metadata: map[string]any{
			"user_code":        userCode,
			"verification_uri": verification,
			"region":           site.Region,
			"oauth_provider":   site.Entry,
		},
	}, nil
}

func miniMaxCodeLoginSessionFor(state string) (miniMaxCodeLoginSession, bool) {
	state = strings.TrimSpace(state)
	if !strings.HasPrefix(state, miniMaxCodeStatePrefix) {
		return miniMaxCodeLoginSession{}, false
	}
	now := time.Now()
	miniMaxCodeLoginMu.Lock()
	defer miniMaxCodeLoginMu.Unlock()
	session := miniMaxCodeLoginSessions[state]
	if session == nil || !session.Expires.After(now) {
		delete(miniMaxCodeLoginSessions, state)
		return miniMaxCodeLoginSession{}, false
	}
	return *session, true
}

func miniMaxCodeDeleteLoginSession(state string) {
	miniMaxCodeLoginMu.Lock()
	delete(miniMaxCodeLoginSessions, strings.TrimSpace(state))
	miniMaxCodeLoginMu.Unlock()
}

func miniMaxCodeJWTExpiry(token string) (time.Time, bool) {
	claims := miniMaxCodeJWTClaims(token)
	if claims == nil {
		return time.Time{}, false
	}
	exp, ok := miniMaxCodeAsNumber(claims["exp"])
	if !ok || exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(int64(exp), 0).UTC(), true
}

func miniMaxCodeTokenGrant(body map[string]any, now time.Time, previousRefresh string) (string, string, int64, map[string]any, error) {
	access := miniMaxCodeFirstString(body, "access_token", "accessToken")
	if access == "" {
		return "", "", 0, nil, errors.New("MiniMax Code returned no access token")
	}
	refresh := miniMaxCodeFirstString(body, "refresh_token", "refreshToken", "refresh")
	if refresh == "" {
		refresh = strings.TrimSpace(previousRefresh)
	}
	expiresAt := time.Time{}
	if value, ok := miniMaxCodeFirstNumber(body, "expires_in", "expiresIn"); ok {
		expiresAt = miniMaxCodeExpiryAt(value, 0, now)
	}
	if expiresAt.IsZero() {
		if value, ok := miniMaxCodeFirstNumber(body, "expired_in", "expiredIn"); ok {
			expiresAt = miniMaxCodeExpiryAt(0, value, now)
		}
	}
	if expiresAt.IsZero() {
		if jwtExpiry, ok := miniMaxCodeJWTExpiry(access); ok {
			expiresAt = jwtExpiry
		}
	}
	if expiresAt.IsZero() {
		expiresAt = now.Add(miniMaxCodeDefaultTokenTTL)
	}
	claims := miniMaxCodeJWTClaims(access)
	return access, refresh, expiresAt.UnixMilli(), claims, nil
}

func miniMaxCodePollLogin(req pluginapi.AuthLoginPollRequest, sender httpSender) (pluginapi.AuthLoginPollResponse, error) {
	pending := pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending}
	session, ok := miniMaxCodeLoginSessionFor(req.State)
	if !ok {
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusError,
			Message: "MiniMax Code sign-in expired; start a new sign-in",
		}, nil
	}
	form := url.Values{
		"grant_type":    {miniMaxCodeDeviceGrant},
		"client_id":     {miniMaxCodeClientID},
		"code_verifier": {session.Verifier},
	}
	if session.PollByUser {
		form.Set("user_code", session.UserCode)
	} else {
		form.Set("device_code", session.DeviceCode)
	}
	resp, err := miniMaxCodePostForm(sender, session.TokenURL, form)
	if err != nil {
		return pending, nil
	}
	body := resp.Body
	status := strings.ToLower(miniMaxCodeFirstString(body, "status"))
	errorCode := strings.ToLower(miniMaxCodeFirstString(body, "error"))
	switch status {
	case "denied", "access_denied":
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code authorization was denied"}, nil
	case "expired", "expired_token":
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code sign-in expired; start a new sign-in"}, nil
	case "pending", "authorization_pending", "slow_down":
		return pending, nil
	case "error":
		if resp.Status == http.StatusRequestTimeout || resp.Status == http.StatusTooManyRequests || resp.Status >= 500 {
			return pending, nil
		}
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code sign-in was rejected"}, nil
	}
	switch errorCode {
	case "authorization_pending", "pending", "slow_down":
		return pending, nil
	case "access_denied":
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code authorization was denied"}, nil
	case "expired_token", "expired", "invalid_grant":
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code sign-in expired or was denied; start a new sign-in"}, nil
	case "":
	default:
		if resp.Status == http.StatusRequestTimeout || resp.Status == http.StatusTooManyRequests || resp.Status >= 500 {
			return pending, nil
		}
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code sign-in was rejected"}, nil
	}
	if resp.Status < 200 || resp.Status >= 300 {
		if resp.Status == http.StatusRequestTimeout || resp.Status == http.StatusTooManyRequests || resp.Status >= 500 {
			return pending, nil
		}
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code sign-in was rejected"}, nil
	}
	now := time.Now()
	access, refresh, expires, claims, tokenErr := miniMaxCodeTokenGrant(body, now, "")
	if tokenErr != nil {
		if resp.Status == http.StatusRequestTimeout || resp.Status == http.StatusTooManyRequests || resp.Status >= 500 {
			return pending, nil
		}
		miniMaxCodeDeleteLoginSession(req.State)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "MiniMax Code returned an incomplete token response"}, nil
	}
	site := miniMaxCodeSiteForRegion(session.Region)
	accountID := miniMaxCodeFirstString(body, "account_id", "accountId")
	subject := ""
	if claims != nil {
		accountID = firstNonEmpty(accountID, miniMaxCodeFirstString(claims, "account_id"))
		subject = miniMaxCodeFirstString(claims, "sub")
		accountID = firstNonEmpty(accountID, subject)
	}
	groupID := miniMaxCodeFirstString(body, "group_id", "op_group_id")
	if groupID == "" && claims != nil {
		groupID = miniMaxCodeFirstString(claims, "group_id", "op_group_id")
	}
	credential := miniMaxCodeCredential{
		Type:          miniMaxCodeProvider,
		Access:        access,
		Refresh:       refresh,
		Expires:       expires,
		Region:        site.Region,
		OAuthProvider: site.Entry,
		AccountID:     accountID,
		Subject:       subject,
		GroupID:       groupID,
		Email:         firstNonEmpty(miniMaxCodeFirstString(body, "email", "user_email"), miniMaxCodeFirstString(claims, "email")),
		Name:          firstNonEmpty(miniMaxCodeFirstString(body, "name", "user_name", "userName"), miniMaxCodeFirstString(claims, "name")),
		Label:         miniMaxCodeFirstString(body, "label"),
	}
	miniMaxCodeDeleteLoginSession(req.State)
	return pluginapi.AuthLoginPollResponse{
		Status: pluginapi.AuthLoginStatusSuccess,
		Auth:   miniMaxCodeAuthFor(credential, "", ""),
	}, nil
}

type miniMaxCodeRefreshFlight struct {
	from       string
	done       chan struct{}
	credential miniMaxCodeCredential
	err        error
}

var miniMaxCodeRefreshMu sync.Mutex
var miniMaxCodeRefreshFlights = map[string]*miniMaxCodeRefreshFlight{}
var miniMaxCodeSpentRefresh = map[string]map[string]miniMaxCodeCredential{}

func miniMaxCodeRefreshKey(authID string, c miniMaxCodeCredential) string {
	if key := strings.TrimSpace(authID); key != "" {
		return key
	}
	if c.AccountID != "" {
		return c.Region + "\x00" + c.AccountID
	}
	return c.Region + "\x00" + firstNonEmpty(c.Subject, c.refreshToken(), c.accessToken())
}

func miniMaxCodeRefreshGrant(sender httpSender, old miniMaxCodeCredential) (miniMaxCodeCredential, error) {
	site := miniMaxCodeSiteForRegion(old.Region)
	refreshToken := old.refreshToken()
	if refreshToken == "" {
		return miniMaxCodeCredential{}, pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {miniMaxCodeClientID},
		"scope":         {miniMaxCodeScope},
		"audience":      {miniMaxCodeAudience},
	}
	resp, err := miniMaxCodePostForm(sender, site.AccountBase+"/oauth2/token", form)
	if err != nil {
		return miniMaxCodeCredential{}, pluginabi.NewError("refresh_error", "MiniMax Code token refresh request failed", http.StatusServiceUnavailable)
	}
	body := resp.Body
	errorCode := strings.ToLower(miniMaxCodeFirstString(body, "error"))
	status := strings.ToLower(miniMaxCodeFirstString(body, "status"))
	if errorCode == "invalid_grant" || status == "expired" || status == "expired_token" || resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden {
		return miniMaxCodeCredential{}, pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
	}
	if resp.Status == http.StatusRequestTimeout || resp.Status == http.StatusTooManyRequests || resp.Status >= 500 {
		failure := pluginabi.NewError("refresh_error", "MiniMax Code token refresh is temporarily unavailable", http.StatusServiceUnavailable)
		failure.RetryAfterSeconds = retryHint(nil, "", time.Now())
		if failure.RetryAfterSeconds == 0 {
			failure.RetryAfterSeconds = 30
		}
		return miniMaxCodeCredential{}, failure
	}
	if resp.Status < 200 || resp.Status >= 300 || errorCode != "" || status == "error" {
		return miniMaxCodeCredential{}, pluginabi.NewError("refresh_error", "MiniMax Code token refresh was rejected", http.StatusBadGateway)
	}
	access, refresh, expires, claims, grantErr := miniMaxCodeTokenGrant(body, time.Now(), refreshToken)
	if grantErr != nil {
		return miniMaxCodeCredential{}, pluginabi.NewError("refresh_error", "MiniMax Code returned an incomplete token refresh", http.StatusBadGateway)
	}
	refreshed := old.normalized()
	refreshed.Access = access
	refreshed.Refresh = firstNonEmpty(refresh, old.refreshToken())
	refreshed.Expires = expires
	refreshed.AccountID = firstNonEmpty(miniMaxCodeFirstString(body, "account_id", "accountId"), miniMaxCodeFirstString(claims, "account_id"), refreshed.AccountID)
	refreshed.Subject = firstNonEmpty(miniMaxCodeFirstString(claims, "sub"), refreshed.Subject)
	refreshed.GroupID = firstNonEmpty(miniMaxCodeFirstString(body, "group_id", "op_group_id"), refreshed.GroupID)
	return refreshed.normalized(), nil
}

func refreshMiniMaxCodeAuth(req pluginapi.AuthRefreshRequest, sender httpSender) (pluginapi.AuthRefreshResponse, error) {
	var out pluginapi.AuthRefreshResponse
	original, err := readMiniMaxCodeCredential(req.StorageJSON)
	if err != nil || original.refreshToken() == "" {
		return out, pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
	}
	originalRefresh := original.refreshToken()
	key := miniMaxCodeRefreshKey(req.AuthID, original)
	adopted := original
	reuse := false
	miniMaxCodeRefreshMu.Lock()
	if cached := miniMaxCodeSpentRefresh[key]; cached != nil {
		if newer, ok := cached[originalRefresh]; ok && newer.Access != "" {
			adopted = newer.normalized()
			if adopted.refreshToken() != originalRefresh {
				if adopted.Expires <= 0 || time.Now().UnixMilli() < adopted.Expires-int64(2*time.Minute/time.Millisecond) {
					reuse = true
				}
			}
		}
	}
	if reuse {
		miniMaxCodeRefreshMu.Unlock()
		return miniMaxCodeRefreshResponse(req, original, adopted), nil
	}
	if flight := miniMaxCodeRefreshFlights[key]; flight != nil {
		miniMaxCodeRefreshMu.Unlock()
		<-flight.done
		if flight.err != nil {
			return out, flight.err
		}
		return miniMaxCodeRefreshResponse(req, original, flight.credential), nil
	}
	flight := &miniMaxCodeRefreshFlight{from: adopted.refreshToken(), done: make(chan struct{})}
	miniMaxCodeRefreshFlights[key] = flight
	miniMaxCodeRefreshMu.Unlock()

	refreshed, refreshErr := miniMaxCodeRefreshGrant(sender, adopted)
	miniMaxCodeRefreshMu.Lock()
	flight.credential = refreshed
	flight.err = refreshErr
	if refreshErr == nil {
		if miniMaxCodeSpentRefresh[key] == nil {
			miniMaxCodeSpentRefresh[key] = map[string]miniMaxCodeCredential{}
		}
		miniMaxCodeSpentRefresh[key][originalRefresh] = refreshed
		if flight.from != "" {
			miniMaxCodeSpentRefresh[key][flight.from] = refreshed
		}
	}
	if miniMaxCodeRefreshFlights[key] == flight {
		delete(miniMaxCodeRefreshFlights, key)
	}
	close(flight.done)
	miniMaxCodeRefreshMu.Unlock()
	if refreshErr != nil {
		return out, refreshErr
	}
	return miniMaxCodeRefreshResponse(req, original, refreshed), nil
}

func miniMaxCodeRefreshResponse(req pluginapi.AuthRefreshRequest, original, refreshed miniMaxCodeCredential) pluginapi.AuthRefreshResponse {
	refreshed = refreshed.normalized()
	raw, _ := json.Marshal(refreshed)
	label := refreshed.label()
	metadata := refreshMetadata(req, original)
	metadata["email"] = label
	metadata["type"] = miniMaxCodeProvider
	metadata["oauth_provider"] = refreshed.OAuthProvider
	metadata["region"] = refreshed.Region
	a := pluginapi.AuthData{
		Provider:    miniMaxCodeProvider,
		ID:          req.AuthID,
		FileName:    req.AuthID,
		Label:       label,
		StorageJSON: raw,
		Metadata:    metadata,
	}
	scheduleMiniMaxCodeRefresh(&a, refreshed, time.Now())
	return pluginapi.AuthRefreshResponse{Auth: a, NextRefreshAfter: a.NextRefreshAfter}
}

func miniMaxCodeAccess(credential miniMaxCodeCredential) string {
	return strings.TrimSpace(credential.accessToken())
}

func miniMaxCodeBearer(credential miniMaxCodeCredential) string {
	return "Bearer " + miniMaxCodeAccess(credential)
}

func miniMaxCodeSanitizeErrorText(c miniMaxCodeCredential, message string) string {
	message = strings.Join(strings.Fields(strings.TrimSpace(message)), " ")
	for _, secret := range []string{c.accessToken(), c.refreshToken()} {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	runes := []rune(message)
	if len(runes) > 500 {
		message = string(runes[:500]) + "…"
	}
	return message
}

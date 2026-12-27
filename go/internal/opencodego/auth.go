package opencodego

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	statePrefix      = credentialProvider + "."
	defaultSignInTTL = 10 * time.Minute
	defaultTokenTTL  = 30 * 24 * time.Hour
	maxSignInTTL     = 15 * time.Minute
)

type deviceCodeResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

type deviceTokenResponse struct {
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	ExpiresIn    int     `json:"expires_in"`
	OrgID        *string `json:"org_id"`
	Error        string  `json:"error"`
}

type consoleUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type consoleOrg struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type loginSession struct {
	ConsoleURL string
	DeviceCode string
	UserCode   string
	Expires    time.Time
}

var loginMu sync.Mutex
var loginSessions = map[string]*loginSession{}

func cleanupLoginSessions(now time.Time) {
	for state, session := range loginSessions {
		if session == nil || !session.Expires.After(now) {
			delete(loginSessions, state)
		}
	}
}

func startLogin(req pluginapi.AuthLoginStartRequest, sender httpSender) (pluginapi.AuthLoginStartResponse, error) {
	var out pluginapi.AuthLoginStartResponse
	if normalizeProvider(req.Provider) == "" {
		return out, errors.New("unknown login entry: use opencode-go")
	}
	cfg := getConfig()
	consoleURL := strings.TrimRight(cfg.ConsoleURL, "/")
	body, _ := json.Marshal(map[string]any{
		"client_id":          oauthClientID,
		"supports_org_scope": true,
	})
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodPost,
		URL:    consoleURL + "/auth/device/code",
		Headers: http.Header{
			"Content-Type": {"application/json"},
			"Accept":       {"application/json"},
			"User-Agent":   {cfg.UserAgent},
		},
		Body: body,
	})
	if err != nil {
		return out, errors.New("OpenCode Go sign-in could not start")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, fmt.Errorf("OpenCode Go sign-in could not start (HTTP %d)", resp.StatusCode)
	}
	var code deviceCodeResponse
	if json.Unmarshal(resp.Body, &code) != nil || strings.TrimSpace(code.DeviceCode) == "" {
		return out, errors.New("OpenCode Go returned an incomplete sign-in response")
	}
	verifyURL, err := verificationURL(consoleURL, code.VerificationURIComplete, code.VerificationURI, code.UserCode)
	if err != nil {
		return out, err
	}
	ttl := time.Duration(code.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = defaultSignInTTL
	}
	if ttl > maxSignInTTL {
		ttl = maxSignInTTL
	}
	now := time.Now().UTC()
	expires := now.Add(ttl)
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return out, errors.New("cannot generate OpenCode Go login state")
	}
	state := statePrefix + hex.EncodeToString(nonce)
	loginMu.Lock()
	cleanupLoginSessions(now)
	loginSessions[state] = &loginSession{
		ConsoleURL: consoleURL,
		DeviceCode: code.DeviceCode,
		UserCode:   code.UserCode,
		Expires:    expires,
	}
	loginMu.Unlock()
	return pluginapi.AuthLoginStartResponse{
		Provider:  credentialProvider,
		URL:       verifyURL,
		State:     state,
		ExpiresAt: expires,
		Metadata: map[string]any{
			"user_code":   code.UserCode,
			"console_url": consoleURL,
			"interval":    code.Interval,
		},
	}, nil
}

func verificationURL(consoleURL string, complete, fallback, userCode string) (string, error) {
	raw := firstNonEmpty(complete, fallback)
	if raw == "" {
		return "", errors.New("OpenCode Go returned no sign-in page")
	}
	console := parseHTTPSURL(strings.TrimRight(consoleURL, "/") + "/")
	ref, err := url.Parse(raw)
	if err != nil || console == nil {
		return "", errors.New("OpenCode Go sign-in page is invalid")
	}
	parsed := parseHTTPSURL(console.ResolveReference(ref).String())
	if !sameHTTPSOrigin(console, parsed) {
		return "", errors.New("OpenCode Go sign-in page is invalid")
	}
	if parsed.Query().Get("user_code") == "" && strings.TrimSpace(userCode) != "" {
		query := parsed.Query()
		query.Set("user_code", strings.TrimSpace(userCode))
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}

func pollLogin(req pluginapi.AuthLoginPollRequest, sender httpSender) (pluginapi.AuthLoginPollResponse, error) {
	state := strings.TrimSpace(req.State)
	if !strings.HasPrefix(state, statePrefix) {
		return loginError("invalid OpenCode Go login state; start a new sign-in"), nil
	}
	now := time.Now().UTC()
	loginMu.Lock()
	session := loginSessions[state]
	if session != nil && !session.Expires.After(now) {
		delete(loginSessions, state)
		session = nil
	}
	loginMu.Unlock()
	if session == nil {
		return loginError("OpenCode Go sign-in expired; start a new sign-in"), nil
	}
	cfg := getConfig()
	if session.ConsoleURL != cfg.ConsoleURL {
		loginMu.Lock()
		delete(loginSessions, state)
		loginMu.Unlock()
		return loginError("OpenCode Go console changed; start a new sign-in"), nil
	}
	body, _ := json.Marshal(map[string]any{
		"grant_type":  "urn:ietf:params:oauth:grant-type:device_code",
		"device_code": session.DeviceCode,
		"client_id":   oauthClientID,
	})
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodPost,
		URL:    strings.TrimRight(session.ConsoleURL, "/") + "/auth/device/token",
		Headers: http.Header{
			"Content-Type": {"application/json"},
			"Accept":       {"application/json"},
			"User-Agent":   {cfg.UserAgent},
		},
		Body: body,
	})
	if err != nil {
		return loginPending(session.UserCode), nil
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loginMu.Lock()
		delete(loginSessions, state)
		loginMu.Unlock()
		return loginError("OpenCode Go device token endpoint redirected; check the configured console"), nil
	}
	var token deviceTokenResponse
	if json.Unmarshal(resp.Body, &token) != nil {
		if resp.StatusCode >= 500 {
			return loginPending(session.UserCode), nil
		}
		loginMu.Lock()
		delete(loginSessions, state)
		loginMu.Unlock()
		return loginError("OpenCode Go returned an invalid sign-in response"), nil
	}
	if strings.TrimSpace(token.AccessToken) == "" {
		switch strings.ToLower(strings.TrimSpace(token.Error)) {
		case "", "authorization_pending", "slow_down":
			return loginPending(session.UserCode), nil
		case "access_denied":
			loginMu.Lock()
			delete(loginSessions, state)
			loginMu.Unlock()
			return loginError("OpenCode Go sign-in was declined"), nil
		case "expired_token":
			loginMu.Lock()
			delete(loginSessions, state)
			loginMu.Unlock()
			return loginError("OpenCode Go sign-in expired; start a new sign-in"), nil
		default:
			loginMu.Lock()
			delete(loginSessions, state)
			loginMu.Unlock()
			return loginError("OpenCode Go sign-in failed"), nil
		}
	}
	c, err := completeLogin(session.ConsoleURL, token, sender)
	if err != nil {
		return loginError("OpenCode Go sign-in could not finish"), nil
	}
	loginMu.Lock()
	delete(loginSessions, state)
	loginMu.Unlock()
	return pluginapi.AuthLoginPollResponse{
		Status:  pluginapi.AuthLoginStatusSuccess,
		Message: "OpenCode Go login complete",
		Auth:    authForCredential(c, "", "", time.Now()),
	}, nil
}

func loginPending(userCode string) pluginapi.AuthLoginPollResponse {
	message := "Waiting for browser approval"
	if strings.TrimSpace(userCode) != "" {
		message = "Waiting for approval (code: " + strings.TrimSpace(userCode) + ")"
	}
	return pluginapi.AuthLoginPollResponse{
		Status:  pluginapi.AuthLoginStatusPending,
		Message: message,
	}
}

func loginError(message string) pluginapi.AuthLoginPollResponse {
	return pluginapi.AuthLoginPollResponse{
		Status:  pluginapi.AuthLoginStatusError,
		Message: message,
	}
}

func completeLogin(consoleURL string, token deviceTokenResponse, sender httpSender) (credential, error) {
	cfg := getConfig()
	headers := http.Header{
		"Authorization": {"Bearer " + strings.TrimSpace(token.AccessToken)},
		"Accept":        {"application/json"},
		"User-Agent":    {cfg.UserAgent},
	}
	var user consoleUser
	if resp, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodGet, URL: strings.TrimRight(consoleURL, "/") + "/api/user", Headers: headers}); err == nil && resp.StatusCode == http.StatusOK {
		_ = json.Unmarshal(resp.Body, &user)
	}
	var orgs []consoleOrg
	if resp, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodGet, URL: strings.TrimRight(consoleURL, "/") + "/api/orgs", Headers: headers}); err == nil && resp.StatusCode == http.StatusOK {
		_ = json.Unmarshal(resp.Body, &orgs)
	}
	selected := consoleOrg{}
	orgs = sortedOrgs(orgs)
	if token.OrgID != nil && strings.TrimSpace(*token.OrgID) != "" {
		target := strings.TrimSpace(*token.OrgID)
		selected.ID = target
		for _, org := range orgs {
			if org.ID == target {
				selected = org
				break
			}
		}
	} else if len(orgs) > 0 {
		selected = orgs[0]
	}
	expiresIn := token.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = int(defaultTokenTTL / time.Second)
	}
	expires := time.Now().UTC().Add(time.Duration(expiresIn) * time.Second)
	return credential{
		Type:         credentialProvider,
		AccessToken:  strings.TrimSpace(token.AccessToken),
		RefreshToken: strings.TrimSpace(token.RefreshToken),
		ExpiresAtMs:  expires.UnixMilli(),
		Expired:      expires.Format(time.RFC3339),
		ConsoleURL:   strings.TrimRight(consoleURL, "/"),
		AccountID:    strings.TrimSpace(user.ID),
		Email:        strings.TrimSpace(user.Email),
		OrgID:        strings.TrimSpace(selected.ID),
		OrgName:      strings.TrimSpace(selected.Name),
	}, nil
}

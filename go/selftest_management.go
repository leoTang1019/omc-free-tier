package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/leoTang1019/omc-free-tier/automation"
	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
	"github.com/leoTang1019/omc-free-tier/internal/opencodezen"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// selfTestModelsPath is the authenticated management route that runs one
// buffered chat completion against a single model. Without an explicit
// credential it tries every usable credential of the provider in order until
// one succeeds, so a single rate-limited or plan-limited credential cannot
// mislabel a model as unavailable. It reuses every provider executor
// unchanged, so the answer a caller gets is the answer real traffic would get.
const selfTestModelsPath = consoleModelsPath + "/test"

// selfTestTimeout bounds one model test across all credential attempts. The
// underlying executor call has no deadline of its own, so the handler stops
// waiting after this and reports a failure while the executor finishes in the
// background. It is a variable so offline tests can shorten it.
var selfTestTimeout = 45 * time.Second

// selfTestPromptCap keeps a long custom prompt from turning a test into
// real traffic.
const selfTestPromptCap = 500

// selfTestReplyCap keeps the reply snippet small enough for a management UI.
const selfTestReplyCap = 200

type selfTestRequest struct {
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	AuthIndex string `json:"auth_index,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
}

type selfTestUsage struct {
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`
	TotalTokens      int `json:"total_tokens,omitempty"`
}

type selfTestResult struct {
	OK          bool           `json:"ok"`
	Provider    string         `json:"provider"`
	Model       string         `json:"model"`
	AuthIndex   string         `json:"auth_index,omitempty"`
	AuthLabel   string         `json:"auth_label,omitempty"`
	Tried       int            `json:"tried,omitempty"`
	LatencyMS   int64          `json:"latency_ms"`
	Reply       string         `json:"reply,omitempty"`
	Usage       *selfTestUsage `json:"usage,omitempty"`
	Error       string         `json:"error,omitempty"`
	Status      int            `json:"status,omitempty"`
	FailureKind string         `json:"failure_kind,omitempty"`
}

const (
	selfTestFailureModelUnavailable = "model_unavailable"
	selfTestFailureRateLimited      = "rate_limited"
	selfTestFailureAuth             = "auth"
	selfTestFailureTimeout          = "timeout"
	selfTestFailureNetwork          = "network"
	selfTestFailureServer           = "server"
	selfTestFailureInvalidResponse  = "invalid_response"
	selfTestFailureConfig           = "config"
	selfTestFailureNoCredential     = "no_credential"
	selfTestFailureUnknown          = "unknown"
)

func isConsoleSelfTestPath(path string) bool {
	return strings.TrimRight(strings.TrimSpace(path), "/") == selfTestModelsPath
}

// The seams below let offline tests inject a fake credential source and a fake
// executor without touching the host bridge.
var (
	selfTestCredentials    = listSelfTestCredentials
	selfTestLoadCredential = loadSelfTestCredential
	selfTestRun            = runSelfTestExecutor
)

func listSelfTestCredentials() ([]automation.Credential, error) {
	return hostCredentialSource{}.List(context.Background())
}

func loadSelfTestCredential(cred automation.Credential) (automation.Credential, error) {
	return hostCredentialSource{}.Load(context.Background(), cred)
}

// runSelfTestExecutor mirrors the executor.execute dispatch in dispatch.go so a
// test exercises the exact code path real traffic uses.
func runSelfTestExecutor(req pluginapi.ExecutorRequest, callbackID string) (pluginapi.ExecutorResponse, error) {
	sender := cpaSender{callbackID: callbackID}
	switch dispatchProviderKind(req.AuthProvider, req.StorageJSON) {
	case opencodezen.Provider():
		if err := openCodeZenDisabledModelError(req.Model); err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
		return opencodezen.Execute(req, sender)
	case opencodego.Provider():
		if err := openCodeGoDisabledModelError(req.Model); err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
		return opencodego.Execute(req, sender)
	case senseNovaProvider:
		return executeSenseNova(req, sender)
	case modelScopeProvider:
		return executeModelScope(req, sender)
	case miniMaxCodeProvider:
		return executeMiniMaxCode(req, sender)
	case aiStudioProvider:
		return executeAIStudio(req, callbackID)
	default:
		out, err := execute(req, sender)
		return out.ExecutorResponse, err
	}
}

// normalizeSelfTestProvider accepts the console provider IDs (plus the MiniMax
// global alias) and returns the canonical provider ID.
func normalizeSelfTestProvider(raw string) string {
	id := strings.ToLower(strings.TrimSpace(raw))
	switch id {
	case siteWorkBuddy, siteWorkBuddyAI, senseNovaProvider, modelScopeProvider, opencodezen.Provider(), opencodego.Provider(), "opencode-go-oauth", "opencode_go", miniMaxCodeProvider, miniMaxCodeGlobalEntry, aiStudioProvider:
		if id == miniMaxCodeGlobalEntry {
			return miniMaxCodeProvider
		}
		if id == "opencode-go-oauth" || id == "opencode_go" {
			return opencodego.Provider()
		}
		return id
	}
	return ""
}

func selfTestProviderMatches(provider string, cred automation.Credential) bool {
	keys := map[string]bool{}
	for _, key := range []string{strings.ToLower(strings.TrimSpace(cred.Provider)), strings.ToLower(strings.TrimSpace(cred.Type))} {
		if key != "" {
			keys[key] = true
		}
	}
	switch provider {
	case siteWorkBuddy, siteWorkBuddyAI:
		return keys["workbuddy"]
	case senseNovaProvider:
		return keys["sensenova"]
	case modelScopeProvider:
		return keys["modelscope"]
	case opencodezen.Provider():
		return keys["opencode-zen-free"]
	case opencodego.Provider():
		return keys["opencode-go"] || keys["opencode-go-oauth"] || keys["opencode_go"]
	case miniMaxCodeProvider:
		return keys["minimax-code"] || keys["minimax-code-global"]
	case aiStudioProvider:
		return keys["aistudio2api"] || keys["aistudio"] || keys["google-aistudio"]
	}
	return false
}

func workbuddySiteOf(raw []byte) string {
	var probe struct {
		Site string `json:"site"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(probe.Site))
}

// selfTestAuthProvider names the credential provider for the executor request.
// The credential's own key wins so global/regional variants keep their identity.
func selfTestAuthProvider(provider string, cred automation.Credential) string {
	for _, key := range []string{strings.TrimSpace(cred.Provider), strings.TrimSpace(cred.Type)} {
		if normalizeSelfTestProvider(key) != "" {
			return strings.ToLower(key)
		}
	}
	return provider
}

type selfTestCandidate struct {
	cred    automation.Credential
	storage []byte
}

// selectSelfTestCandidates returns every usable credential for one test
// request in host order. An explicit auth_index pins the test to that single
// credential; otherwise all enabled credentials of the provider family are
// returned with their storage JSON, skipping the other WorkBuddy site.
func selectSelfTestCandidates(provider, authIndex string) ([]selfTestCandidate, error) {
	index := strings.TrimSpace(authIndex)
	if index != "" {
		loaded, err := selfTestLoadCredential(automation.Credential{AuthIndex: index})
		if err != nil {
			return nil, err
		}
		if len(loaded.Raw) == 0 {
			return nil, fmt.Errorf("credential %s not found", index)
		}
		return []selfTestCandidate{{cred: loaded, storage: loaded.Raw}}, nil
	}
	candidates, err := selfTestCredentials()
	if err != nil {
		return nil, err
	}
	out := make([]selfTestCandidate, 0, len(candidates))
	seen := map[string]bool{}
	for _, cred := range candidates {
		if cred.Disabled || !selfTestProviderMatches(provider, cred) {
			continue
		}
		loaded, loadErr := selfTestLoadCredential(cred)
		if loadErr != nil || len(loaded.Raw) == 0 {
			continue
		}
		site := workbuddySiteOf(loaded.Raw)
		if provider == siteWorkBuddyAI && site != siteWorkBuddyAI {
			continue
		}
		if provider == siteWorkBuddy && site == siteWorkBuddyAI {
			continue
		}
		identity := strings.TrimSpace(loaded.AuthIndex)
		if identity == "" {
			identity = strings.TrimSpace(loaded.AuthID)
		}
		if identity != "" {
			if seen[identity] {
				continue
			}
			seen[identity] = true
		}
		out = append(out, selfTestCandidate{cred: loaded, storage: loaded.Raw})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no available credential for provider %s", provider)
	}
	return out, nil
}

// runSelfTestAttempt runs one buffered test request with one credential within
// the remaining overall budget.
func runSelfTestAttempt(provider, model string, payload []byte, candidate selfTestCandidate, callbackID string, budget time.Duration) selfTestResult {
	cred := candidate.cred
	base := selfTestResult{
		Provider:  provider,
		Model:     model,
		AuthIndex: cred.AuthIndex,
		AuthLabel: cred.Label,
	}
	if base.AuthLabel == "" {
		base.AuthLabel = cred.Name
	}
	executorReq := pluginapi.ExecutorRequest{
		AuthID:       cred.AuthID,
		AuthProvider: selfTestAuthProvider(provider, cred),
		Model:        model,
		Payload:      payload,
		StorageJSON:  candidate.storage,
		Stream:       false,
		Metadata:     map[string]any{"omc_self_test": true},
	}

	started := time.Now()
	type outcome struct {
		resp pluginapi.ExecutorResponse
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		resp, runErr := selfTestRun(executorReq, callbackID)
		done <- outcome{resp: resp, err: runErr}
	}()
	var result outcome
	timedOut := false
	if budget <= 0 {
		timedOut = true
	} else {
		timer := time.NewTimer(budget)
		select {
		case result = <-done:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
			timedOut = true
		}
	}
	base.LatencyMS = time.Since(started).Milliseconds()
	if timedOut {
		base.Error = fmt.Sprintf("test timed out after %s", selfTestTimeout.String())
		base.Status = http.StatusGatewayTimeout
		base.FailureKind = selfTestFailureTimeout
		return base
	}
	if result.err != nil {
		base.Error = strings.TrimSpace(result.err.Error())
		base.FailureKind = selfTestFailureForError(result.err)
		var detail *pluginabi.Error
		if errors.As(result.err, &detail) && detail.HTTPStatus != 0 {
			base.Status = detail.HTTPStatus
		}
		return base
	}
	reply, usage, errText, errKind := selfTestReplyOf(result.resp.Payload)
	if errText != "" {
		base.Error = errText
		base.FailureKind = errKind
		return base
	}
	base.OK = true
	base.Reply = reply
	base.Usage = usage
	return base
}

// selfTestCombinedFailure summarizes failed attempts. Model unavailability is
// reported only when every attempt explicitly said the model is unavailable;
// any credential-scoped failure (rate limit, auth, timeout, ...) stays visible
// as itself so the model is not marked unavailable from one credential's
// account-level refusal.
func selfTestCombinedFailure(provider, model string, tried int, failures []selfTestResult) selfTestResult {
	if len(failures) == 0 {
		return selfTestResult{
			Provider:    provider,
			Model:       model,
			Tried:       tried,
			Error:       fmt.Sprintf("no available credential for provider %s", provider),
			FailureKind: selfTestFailureNoCredential,
		}
	}
	representative := failures[0]
	allModelUnavailable := true
	for _, failure := range failures {
		if failure.FailureKind != selfTestFailureModelUnavailable {
			allModelUnavailable = false
			break
		}
	}
	if !allModelUnavailable {
		for _, failure := range failures {
			if failure.FailureKind != selfTestFailureModelUnavailable {
				representative = failure
				break
			}
		}
	}
	representative.Provider = provider
	representative.Model = model
	representative.Tried = tried
	return representative
}

func handleConsoleSelfTest(req pluginapi.ManagementRequest, callbackID string) (pluginapi.ManagementResponse, error) {
	if strings.TrimRight(strings.TrimSpace(req.Path), "/") != selfTestModelsPath {
		return pluginapi.ManagementResponse{StatusCode: http.StatusNotFound, Body: []byte("not found")}, nil
	}
	if req.Method != http.MethodPost {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    http.Header{"Allow": {http.MethodPost}},
			Body:       []byte("method not allowed"),
		}, nil
	}
	var body selfTestRequest
	if err := unmarshal(req.Body, &body); err != nil {
		return managementJSON(http.StatusBadRequest, map[string]any{"error": "invalid request body"}), nil
	}
	provider := normalizeSelfTestProvider(body.Provider)
	model := strings.TrimSpace(body.Model)
	switch {
	case provider == "":
		return managementJSON(http.StatusBadRequest, map[string]any{
			"error": "provider must be one of workbuddy, workbuddy-ai, sensenova, modelscope, opencode-zen-free, opencode-go, minimax-code, aistudio2api",
		}), nil
	case model == "":
		return managementJSON(http.StatusBadRequest, map[string]any{"error": "model is required"}), nil
	case providerDisabled(provider):
		return managementJSON(http.StatusOK, selfTestResult{Provider: provider, Model: model, Error: "provider is disabled by configuration", FailureKind: selfTestFailureConfig}), nil
	case modelConfigDisabled(provider, model):
		return managementJSON(http.StatusOK, selfTestResult{Provider: provider, Model: model, Error: "model is disabled by configuration", FailureKind: selfTestFailureConfig}), nil
	}

	candidates, err := selectSelfTestCandidates(provider, body.AuthIndex)
	if err != nil {
		return managementJSON(http.StatusOK, selfTestResult{Provider: provider, Model: model, Error: err.Error(), FailureKind: selfTestFailureNoCredential}), nil
	}

	prompt := strings.TrimSpace(body.Prompt)
	if prompt == "" {
		prompt = "Reply with OK."
	}
	if len(prompt) > selfTestPromptCap {
		prompt = prompt[:selfTestPromptCap]
	}
	payload, err := json.Marshal(map[string]any{
		"messages":   []map[string]string{{"role": "user", "content": prompt}},
		"max_tokens": 16,
		"stream":     false,
	})
	if err != nil {
		return managementJSON(http.StatusOK, selfTestResult{Provider: provider, Model: model, Error: "could not encode test request", FailureKind: selfTestFailureInvalidResponse}), nil
	}

	deadline := time.Now().Add(selfTestTimeout)
	tried := 0
	failures := make([]selfTestResult, 0, len(candidates))
	for _, candidate := range candidates {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			failures = append(failures, selfTestResult{
				Provider:    provider,
				Model:       model,
				Error:       fmt.Sprintf("test timed out after %s", selfTestTimeout.String()),
				Status:      http.StatusGatewayTimeout,
				FailureKind: selfTestFailureTimeout,
			})
			break
		}
		tried++
		result := runSelfTestAttempt(provider, model, payload, candidate, callbackID, remaining)
		result.Tried = tried
		if result.OK {
			return managementJSON(http.StatusOK, result), nil
		}
		failures = append(failures, result)
	}
	return managementJSON(http.StatusOK, selfTestCombinedFailure(provider, model, tried, failures)), nil
}

func selfTestFailureForError(err error) string {
	var detail *pluginabi.Error
	if !errors.As(err, &detail) || detail == nil {
		return selfTestFailureUnknown
	}
	switch strings.ToLower(strings.TrimSpace(detail.Code)) {
	case "unknown_model", pluginabi.ErrorCodeModelNotFound:
		return selfTestFailureModelUnavailable
	case "rate_limited", pluginabi.ErrorCodeTransientRateLimit, pluginabi.ErrorCodeCredentialQuota:
		return selfTestFailureRateLimited
	case "invalid_auth", "reauth_required", "auth_error", "auth_expired", "forbidden", "payment_required":
		return selfTestFailureAuth
	case "upstream_timeout":
		return selfTestFailureTimeout
	case "transport_error", pluginabi.ErrorCodeTransientTransport, pluginabi.ErrorCodeConnectionLifecycle, "client_closed":
		return selfTestFailureNetwork
	case "upstream_error", pluginabi.ErrorCodeStreamTruncated:
		return selfTestFailureServer
	case "invalid_request", pluginabi.ErrorCodeRequestScoped, "invalid_response", "not_supported":
		return selfTestFailureInvalidResponse
	}
	switch detail.HTTPStatus {
	case http.StatusUnauthorized, http.StatusForbidden:
		return selfTestFailureAuth
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return selfTestFailureTimeout
	case http.StatusTooManyRequests:
		return selfTestFailureRateLimited
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable:
		return selfTestFailureServer
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return selfTestFailureInvalidResponse
	}
	return selfTestFailureUnknown
}

// selfTestReplyOf reads an OpenAI-shaped chat completion body and returns the
// reply snippet, usage, or a failure message when the body carries no answer.
func selfTestReplyOf(payload []byte) (string, *selfTestUsage, string, string) {
	var chat struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *selfTestUsage `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &chat); err != nil {
		return "", nil, "upstream returned a body that is not a chat completion", selfTestFailureInvalidResponse
	}
	if chat.Error != nil && strings.TrimSpace(chat.Error.Message) != "" {
		return "", nil, strings.TrimSpace(chat.Error.Message), selfTestFailureServer
	}
	reply := ""
	for _, choice := range chat.Choices {
		if text := strings.TrimSpace(choice.Message.Content); text != "" {
			reply = text
			break
		}
	}
	if reply == "" {
		for _, choice := range chat.Choices {
			if text := strings.TrimSpace(choice.Message.ReasoningContent); text != "" {
				reply = text
				break
			}
		}
	}
	if reply == "" {
		return "", chat.Usage, "model returned an empty answer", selfTestFailureInvalidResponse
	}
	return truncateRunes(reply, selfTestReplyCap), chat.Usage, "", ""
}

func truncateRunes(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

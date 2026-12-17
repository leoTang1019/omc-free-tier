package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type miniMaxCodeGate struct {
	cond   *sync.Cond
	active int
}

var miniMaxCodeGateMu sync.Mutex
var miniMaxCodeGates = map[string]*miniMaxCodeGate{}

func miniMaxCodeAcquire(id string) func() {
	if strings.TrimSpace(id) == "" {
		id = miniMaxCodeProvider
	}
	miniMaxCodeGateMu.Lock()
	gate := miniMaxCodeGates[id]
	if gate == nil {
		gate = &miniMaxCodeGate{cond: sync.NewCond(&miniMaxCodeGateMu)}
		miniMaxCodeGates[id] = gate
	}
	limit := getMiniMaxCodeConfig().MaxConcurrency
	if limit < 1 {
		limit = 1
	}
	for gate.active >= limit {
		gate.cond.Wait()
	}
	gate.active++
	miniMaxCodeGateMu.Unlock()
	return func() {
		miniMaxCodeGateMu.Lock()
		gate.active--
		gate.cond.Broadcast()
		miniMaxCodeGateMu.Unlock()
	}
}

type miniMaxCodeRequestPlan struct {
	HTTP       pluginapi.HTTPRequest
	Model      miniMaxCodeModel
	Credential miniMaxCodeCredential
}

func miniMaxCodeSessionID(req pluginapi.ExecutorRequest) string {
	if session := miniMaxCodeHeaderSessionID(req.Headers); session != "" {
		return session
	}
	return miniMaxCodeUUID()
}

func prepareMiniMaxCodeRequest(req pluginapi.ExecutorRequest, sender httpSender, stream bool) (miniMaxCodeRequestPlan, error) {
	var plan miniMaxCodeRequestPlan
	credential, err := readMiniMaxCodeCredential(req.StorageJSON)
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	modelName := trimModelPrefix(strings.TrimSpace(req.Model))
	if modelName == "" {
		return plan, pluginabi.NewError("invalid_request", "model is required", http.StatusBadRequest)
	}
	if providerDisabled(miniMaxCodeProvider) || miniMaxCodeModelExcluded(modelName) || modelConfigDisabled(miniMaxCodeProvider, modelName) {
		return plan, pluginabi.NewError("unknown_model", "MiniMax Code model is disabled in plugin configuration", http.StatusBadRequest)
	}
	chat, err := parseChat(req.Payload)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), http.StatusBadRequest)
	}
	model, err := resolveMiniMaxCodeModel(sender, credential, modelName)
	if err != nil {
		return plan, err
	}
	bodyMap, err := miniMaxCodeRequestFromOpenAI(chat, model, stream)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), http.StatusBadRequest)
	}
	body, err := json.Marshal(bodyMap)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", "invalid chat completion request", http.StatusBadRequest)
	}
	site := miniMaxCodeSiteForRegion(credential.Region)
	target, err := miniMaxCodeChatURL(site, miniMaxCodeBaseOverride(credential))
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	accept := "application/json"
	if stream {
		accept = "text/event-stream"
	}
	headers := http.Header{
		"Accept":                  {accept},
		"Anthropic-Version":       {"2023-06-01"},
		"Authorization":           {miniMaxCodeBearer(credential)},
		"Content-Type":            {"application/json"},
		"User-Agent":              {"MiniMaxAgent"},
		"X-Api-Key":               {"sk-xxx"},
		"X-Mavis-Agent-Id":        {"main"},
		"X-Mavis-Session-Id":      {miniMaxCodeSessionID(req)},
		"X-Mavis-Timezone-Offset": {miniMaxCodeTimezoneOffset()},
	}
	plan = miniMaxCodeRequestPlan{
		HTTP: pluginapi.HTTPRequest{
			Method:  http.MethodPost,
			URL:     target,
			Headers: headers,
			Body:    body,
		},
		Model:      model,
		Credential: credential,
	}
	return plan, nil
}

func executeMiniMaxCode(req pluginapi.ExecutorRequest, sender httpSender) (pluginapi.ExecutorResponse, error) {
	plan, err := prepareMiniMaxCodeRequest(req, sender, false)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	release := miniMaxCodeAcquire(req.AuthID)
	defer release()
	resp, err := sender.Do(plan.HTTP)
	if err != nil {
		return pluginapi.ExecutorResponse{}, miniMaxCodeTransportFailure(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.ExecutorResponse{}, miniMaxCodeHTTPFailure(plan.Credential, resp.StatusCode, resp.Headers, resp.Body)
	}
	var payload []byte
	if bytes.Contains(resp.Body, []byte("data:")) || bytes.Contains(resp.Body, []byte("event:")) {
		payload, err = miniMaxCodeAggregateAnthropicSSE(resp.Body, plan.Model.Key, plan.Credential)
		if err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
	} else {
		if info := parseMiniMaxCodeFailure(resp.Body); miniMaxCodeFailurePresent(info) {
			return pluginapi.ExecutorResponse{}, miniMaxCodeClassifiedError(plan.Credential, resp.StatusCode, resp.Headers, info)
		}
		payload, err = miniMaxCodeOpenAIFromAnthropic(resp.Body, plan.Model.Key)
		if err != nil {
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("upstream_error", "MiniMax Code returned an invalid response", http.StatusBadGateway)
		}
	}
	return pluginapi.ExecutorResponse{
		Payload: payload,
		Headers: http.Header{"Content-Type": {"application/json"}},
		Metadata: map[string]any{
			"upstream_host":  miniMaxCodeProvider,
			"upstream_model": plan.Model.Key,
		},
	}, nil
}

var (
	mmReadStreamChunk     = readHostStream
	mmEmitStreamFrame     = emitStreamChunk
	mmCloseHostStreamWith = closeStreamWithError
	mmOpenHTTPStream      = miniMaxCodeOpenStream
	mmPumpFinished        func(source string)
	mmFirstFrameWindow    = 2 * time.Second
)

func miniMaxCodeOpenStream(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
	var response hostStreamResponse
	err := hostRPC("host.http.do_stream", map[string]any{"host_callback_id": callbackID, "request": req}, &response)
	return response, err
}

func readMiniMaxCodeWholeStream(id string) ([]byte, error) {
	defer closeHostStream(id)
	var out []byte
	for {
		chunk, err := mmReadStreamChunk(id)
		if err != nil {
			return nil, err
		}
		out = append(out, chunk.Payload...)
		if len(out) > 1<<20 {
			return nil, errors.New("upstream error body too large")
		}
		if chunk.Done {
			return out, nil
		}
	}
}

type miniMaxCodeStreamPump struct {
	source, target string
	credential     miniMaxCodeCredential
	buffer         sseBuffer
	converter      *miniMaxCodeStreamConverter
	done           bool
	seenEvent      bool
	jsonBody       []byte
}

func (p *miniMaxCodeStreamPump) read() ([]sseFrame, error) {
	chunk, err := mmReadStreamChunk(p.source)
	if err != nil {
		return nil, miniMaxCodeTransportFailure(err)
	}
	p.done = chunk.Done
	if !p.seenEvent && len(p.buffer.buf) == 0 {
		trimmed := bytes.TrimSpace(chunk.Payload)
		if len(trimmed) == 0 && !p.done && p.jsonBody == nil {
			return nil, nil
		}
		if p.jsonBody != nil || bytes.HasPrefix(trimmed, []byte("{")) {
			if len(p.jsonBody)+len(chunk.Payload) > 1<<20 {
				return nil, pluginabi.NewError("upstream_error", "MiniMax Code error body too large", http.StatusBadGateway)
			}
			p.jsonBody = append(p.jsonBody, chunk.Payload...)
			if p.done {
				return nil, miniMaxCodeHTTPFailure(p.credential, 0, nil, p.jsonBody)
			}
			return nil, nil
		}
	}
	frames := p.buffer.push(chunk.Payload)
	if p.done {
		frames = append(frames, p.buffer.flush()...)
	}
	p.seenEvent = p.seenEvent || len(frames) > 0
	if p.done && !p.seenEvent {
		return nil, pluginabi.NewError("upstream_error", "MiniMax Code ended without an answer", http.StatusBadGateway)
	}
	return frames, nil
}

func (p *miniMaxCodeStreamPump) process(frames []sseFrame) ([][]byte, error) {
	var chunks [][]byte
	for _, frame := range frames {
		next, err := p.converter.processJSON(frame.Data)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, next...)
	}
	return chunks, nil
}

func (p *miniMaxCodeStreamPump) first() ([][]byte, error) {
	for attempt := 0; !p.done && attempt < 8; attempt++ {
		frames, err := p.read()
		if err != nil {
			return nil, err
		}
		if len(frames) == 0 {
			continue
		}
		chunks, err := p.process(frames)
		if err != nil {
			return nil, err
		}
		if len(chunks) > 0 {
			return chunks, nil
		}
	}
	if p.done {
		tail, err := p.converter.finalChunks()
		if err != nil {
			return nil, err
		}
		if len(tail) > 0 {
			return tail, nil
		}
	}
	return nil, nil
}

func (p *miniMaxCodeStreamPump) deliver(chunks [][]byte) bool {
	for _, chunk := range chunks {
		if mmEmitStreamFrame(p.target, framedEvent(chunk), nil) != nil {
			closeStream(p.target, "client stream closed")
			return false
		}
	}
	return true
}

func (p *miniMaxCodeStreamPump) run() {
	for !p.done {
		frames, err := p.read()
		if err != nil {
			mmCloseHostStreamWith(p.target, err.Error(), err)
			return
		}
		chunks, err := p.process(frames)
		if err != nil {
			mmCloseHostStreamWith(p.target, err.Error(), err)
			return
		}
		if !p.deliver(chunks) {
			return
		}
	}
	tail, err := p.converter.finalChunks()
	if err != nil {
		mmCloseHostStreamWith(p.target, err.Error(), err)
		return
	}
	if !p.deliver(tail) {
		return
	}
	closeStream(p.target, "")
}

func executeMiniMaxCodeStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender httpSender) (map[string]any, error) {
	if streamID == "" {
		return nil, pluginabi.NewError("invalid_request", "stream ID required", http.StatusBadRequest)
	}
	plan, err := prepareMiniMaxCodeRequest(req, sender, true)
	if err != nil {
		return nil, err
	}
	release := miniMaxCodeAcquire(req.AuthID)
	response, err := mmOpenHTTPStream(plan.HTTP, callbackID)
	if err != nil {
		release()
		return nil, miniMaxCodeTransportFailure(err)
	}
	if response.StreamID == "" {
		release()
		return nil, pluginabi.NewError("transport_error", "MiniMax Code upstream stream unavailable", http.StatusServiceUnavailable)
	}
	contentType := strings.ToLower(response.Headers.Get("Content-Type"))
	if response.StatusCode < 200 || response.StatusCode >= 300 || strings.Contains(contentType, "application/json") {
		raw, readErr := readMiniMaxCodeWholeStream(response.StreamID)
		release()
		if readErr != nil {
			return nil, pluginabi.NewError("transport_error", "MiniMax Code upstream stream failed", http.StatusServiceUnavailable)
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, miniMaxCodeHTTPFailure(plan.Credential, response.StatusCode, response.Headers, raw)
		}
		if info := parseMiniMaxCodeFailure(raw); miniMaxCodeFailurePresent(info) {
			return nil, miniMaxCodeClassifiedError(plan.Credential, response.StatusCode, response.Headers, info)
		}
		return nil, pluginabi.NewError("upstream_error", "MiniMax Code returned JSON instead of a stream", http.StatusBadGateway)
	}
	pump := &miniMaxCodeStreamPump{
		source:     response.StreamID,
		target:     streamID,
		credential: plan.Credential,
		converter:  newMiniMaxCodeStreamConverter(plan.Model.Key, plan.Credential),
	}
	started := make(chan bool, 1)
	ready := make(chan struct {
		chunks [][]byte
		err    error
	}, 1)
	go func() {
		if mmPumpFinished != nil {
			defer mmPumpFinished(pump.source)
		}
		defer release()
		defer closeHostStream(pump.source)
		chunks, err := pump.first()
		ready <- struct {
			chunks [][]byte
			err    error
		}{chunks: chunks, err: err}
		answered := <-started
		if err != nil {
			if answered {
				mmCloseHostStreamWith(pump.target, err.Error(), err)
			}
			return
		}
		if !pump.deliver(chunks) {
			return
		}
		if pump.done {
			tail, finishErr := pump.converter.finalChunks()
			if finishErr != nil {
				mmCloseHostStreamWith(pump.target, finishErr.Error(), finishErr)
				return
			}
			if !pump.deliver(tail) {
				return
			}
			closeStream(pump.target, "")
			return
		}
		pump.run()
	}()
	select {
	case start := <-ready:
		if start.err != nil {
			started <- false
			return nil, start.err
		}
		started <- true
	case <-time.After(mmFirstFrameWindow):
		started <- true
	}
	return map[string]any{"headers": http.Header{"Content-Type": {"text/event-stream"}}}, nil
}

func countMiniMaxCodeTokens() (pluginapi.ExecutorResponse, error) {
	return pluginapi.ExecutorResponse{}, pluginabi.NewError("not_supported", "MiniMax Code does not expose a verified token-count endpoint", http.StatusNotImplemented)
}

type miniMaxCodeFailureInfo struct {
	Code      string
	Type      string
	Message   string
	RequestID string
}

func parseMiniMaxCodeFailure(body []byte) miniMaxCodeFailureInfo {
	var info miniMaxCodeFailureInfo
	var root map[string]any
	if json.Unmarshal(body, &root) != nil || root == nil {
		info.Message = strings.TrimSpace(string(body))
		return info
	}
	if nested := miniMaxCodeAsMap(root["error"]); nested != nil {
		info.Code = miniMaxCodeFirstScalarString(nested, "code", "status_code")
		info.Type = miniMaxCodeFirstString(nested, "type")
		info.Message = miniMaxCodeFirstString(nested, "message", "msg")
	} else if text := miniMaxCodeAsString(root["error"]); text != "" {
		info.Message = text
		info.Type = "error"
	}
	if base := miniMaxCodeAsMap(root["base_resp"]); base != nil {
		code := miniMaxCodeFirstScalarString(base, "status_code", "code")
		if code != "" && code != "0" {
			info.Code = code
			info.Message = firstNonEmpty(info.Message, miniMaxCodeFirstString(base, "status_msg", "message", "msg"))
		}
	}
	if status := miniMaxCodeAsMap(root["statusInfo"]); status != nil {
		code := miniMaxCodeFirstScalarString(status, "code")
		if code != "" && code != "0" {
			info.Code = firstNonEmpty(info.Code, code)
			info.Message = firstNonEmpty(info.Message, miniMaxCodeFirstString(status, "message", "msg"))
		}
	}
	info.Type = firstNonEmpty(info.Type, miniMaxCodeFirstString(root, "type"))
	info.Message = firstNonEmpty(info.Message, miniMaxCodeFirstString(root, "message", "msg", "error_description"))
	info.Code = firstNonEmpty(info.Code, miniMaxCodeFirstScalarString(root, "code", "error_code", "errorCode"))
	info.RequestID = firstNonEmpty(info.RequestID, miniMaxCodeFirstString(root, "request_id", "requestId", "trace_id"))
	return info
}

func miniMaxCodeFailurePresent(info miniMaxCodeFailureInfo) bool {
	if info.Code != "" && info.Code != "0" {
		return true
	}
	lowerType := strings.ToLower(strings.TrimSpace(info.Type))
	if lowerType == "message" {
		return false
	}
	return lowerType != "" || strings.TrimSpace(info.Message) != ""
}

func miniMaxCodeFailureCodeListed(code string, values ...string) bool {
	for _, candidate := range values {
		if code == candidate {
			return true
		}
	}
	return false
}

func miniMaxCodeRetryAfter(headers http.Header, code, message string, quota bool, now time.Time) int {
	if headers != nil {
		if value := strings.TrimSpace(headers.Get("Retry-After")); value != "" {
			if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
				if seconds > 300 {
					return 300
				}
				return seconds
			}
			if at, err := http.ParseTime(value); err == nil {
				if wait := int(at.Sub(now) / time.Second); wait > 0 {
					if wait > 300 {
						return 300
					}
					return wait
				}
			}
		}
	}
	lower := strings.ToLower(message)
	if quota || miniMaxCodeFailureCodeListed(code, "2053", "2056", "2067", "42212") || strings.Contains(lower, "quota") || strings.Contains(lower, "balance") || strings.Contains(lower, "credit") {
		return 60
	}
	if miniMaxCodeFailureCodeListed(code, "1000", "1001", "1024", "1033", "1039", "2064", "2066") || strings.Contains(lower, "overload") {
		return 15
	}
	return 30
}

func miniMaxCodeTransportFailure(err error) error {
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "context canceled"),
		strings.Contains(text, "client closed"),
		strings.Contains(text, "client disconnected"),
		strings.Contains(text, "broken pipe"),
		strings.Contains(text, "connection reset"):
		return pluginabi.NewError("client_closed", "the caller closed the request before MiniMax Code answered", 499)
	case strings.Contains(text, "deadline exceeded"),
		strings.Contains(text, "timeout"),
		strings.Contains(text, "timed out"):
		return pluginabi.NewError("upstream_timeout", "MiniMax Code did not answer within the host's time limit", http.StatusGatewayTimeout)
	default:
		return pluginabi.NewError("transport_error", "MiniMax Code upstream transport failed", http.StatusServiceUnavailable)
	}
}

func miniMaxCodeHTTPFailure(credential miniMaxCodeCredential, status int, headers http.Header, body []byte) error {
	return miniMaxCodeClassifiedError(credential, status, headers, parseMiniMaxCodeFailure(body))
}

func miniMaxCodeClassifiedError(credential miniMaxCodeCredential, status int, headers http.Header, info miniMaxCodeFailureInfo) error {
	message := miniMaxCodeSanitizeErrorText(credential, info.Message)
	if message == "" {
		message = http.StatusText(status)
		if message == "" {
			message = "request refused"
		}
	}
	code := strings.ToLower(strings.TrimSpace(info.Code))
	kind := strings.ToLower(strings.TrimSpace(info.Type))
	lower := strings.ToLower(message + " " + kind + " " + code)
	effective := status
	quotaExhausted := false
	modelDenied := false
	if miniMaxCodeFailureCodeListed(code, "2053", "2056", "2067", "42212") || strings.Contains(lower, "plan exhausted") || strings.Contains(lower, "usage limit") || strings.Contains(lower, "quota exhausted") {
		quotaExhausted = true
	}
	if (effective == http.StatusUnauthorized || effective == http.StatusForbidden) && (strings.Contains(lower, "invalid access token") || strings.Contains(lower, "not signed in") || strings.Contains(lower, "invalid token")) {
		effective = http.StatusUnauthorized
	}
	if effective == 529 {
		effective = http.StatusServiceUnavailable
	}
	if effective == 0 || (effective >= 200 && effective < 300) {
		switch {
		case miniMaxCodeFailureCodeListed(code, "1004", "2049", "1000048") || kind == "authentication_error" || strings.Contains(lower, "invalid access token") || strings.Contains(lower, "not signed in") || strings.Contains(lower, "unauthorized"):
			effective = http.StatusUnauthorized
		case code == "1008" || strings.Contains(lower, "insufficient balance") || strings.Contains(lower, "insufficient_balance") || strings.Contains(lower, "余额不足") || strings.Contains(lower, "insufficient credit"):
			effective = http.StatusPaymentRequired
		case miniMaxCodeFailureCodeListed(code, "2053", "2056", "2067", "42212") || strings.Contains(lower, "usage limit") || strings.Contains(lower, "plan exhausted") || strings.Contains(lower, "quota exhausted"):
			effective = http.StatusTooManyRequests
			quotaExhausted = true
		case miniMaxCodeFailureCodeListed(code, "1002", "1041", "1045", "2045", "2046", "2047", "2062") || kind == "rate_limit_error" || strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "throttl") || strings.Contains(lower, "slow down"):
			effective = http.StatusTooManyRequests
		case miniMaxCodeFailureCodeListed(code, "1000", "1001", "1024", "1033", "1039", "2064", "2066") || kind == "overloaded_error" || strings.Contains(lower, "overload") || status == 529:
			effective = http.StatusServiceUnavailable
		case code == "2013" || kind == "invalid_request_error" || strings.Contains(lower, "invalid parameter") || strings.Contains(lower, "invalid_request"):
			effective = http.StatusBadRequest
		case miniMaxCodeFailureCodeListed(code, "2022", "2069") || kind == "not_found_error" || strings.Contains(lower, "unknown model") || strings.Contains(lower, "model not found"):
			effective = http.StatusNotFound
		case miniMaxCodeFailureCodeListed(code, "2057", "2061", "2068") || (strings.Contains(lower, "model") && (strings.Contains(lower, "not available") || strings.Contains(lower, "not support") || strings.Contains(lower, "does not have access") || strings.Contains(lower, "token plan") || strings.Contains(lower, "not allowed"))):
			effective = http.StatusForbidden
			modelDenied = true
		case code == "50115" || strings.Contains(lower, "direct_route_not_configured"):
			effective = http.StatusBadGateway
		}
		if effective >= 200 && effective < 300 {
			effective = http.StatusBadGateway
		}
	}
	if effective >= 300 && effective < 400 {
		effective = http.StatusBadGateway
	}
	if effective == http.StatusForbidden && (miniMaxCodeFailureCodeListed(code, "2057", "2061", "2068") || strings.Contains(lower, "model")) {
		modelDenied = true
	}
	if effective == http.StatusNotFound && (miniMaxCodeFailureCodeListed(code, "2022", "2069") || strings.Contains(lower, "model") || kind == "not_found_error") {
		modelDenied = true
	}
	if code == "1008" || strings.Contains(lower, "insufficient balance") || strings.Contains(lower, "insufficient_balance") {
		effective = http.StatusPaymentRequired
	}
	if effective == 0 {
		effective = http.StatusBadGateway
	}
	switch {
	case effective == http.StatusUnauthorized:
		return pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
	case effective == http.StatusPaymentRequired:
		failure := pluginabi.NewError("payment_required", "MiniMax Code account balance is insufficient: "+message, effective)
		failure.CredentialScoped = true
		failure.RetryAfterSeconds = miniMaxCodeRetryAfter(headers, code, message, true, time.Now())
		return failure
	case modelDenied:
		invalidateMiniMaxCodeModels(credential)
		return pluginabi.NewError("unknown_model", "MiniMax Code: "+message, http.StatusBadRequest)
	case effective == http.StatusForbidden:
		return pluginabi.NewError("forbidden", "MiniMax Code: "+message, effective)
	case effective == http.StatusNotFound:
		invalidateMiniMaxCodeModels(credential)
		return pluginabi.NewError("unknown_model", "MiniMax Code: "+message, http.StatusBadRequest)
	case effective == http.StatusTooManyRequests:
		failure := pluginabi.NewError("rate_limited", "MiniMax Code is limiting this request: "+message, http.StatusTooManyRequests)
		failure.RetryAfterSeconds = miniMaxCodeRetryAfter(headers, code, message, quotaExhausted, time.Now())
		failure.CredentialScoped = true
		return failure
	case effective == http.StatusServiceUnavailable:
		failure := pluginabi.NewError("upstream_error", "MiniMax Code is temporarily unavailable: "+message, http.StatusServiceUnavailable)
		failure.RetryAfterSeconds = miniMaxCodeRetryAfter(headers, code, message, false, time.Now())
		return failure
	case effective >= 500:
		return pluginabi.NewError("upstream_error", "MiniMax Code upstream failed: "+message, http.StatusBadGateway)
	case effective >= 400:
		return pluginabi.NewError(pluginabi.ErrorCodeRequestScoped, "MiniMax Code: "+message, effective)
	default:
		return pluginabi.NewError("upstream_error", "MiniMax Code: "+message, http.StatusBadGateway)
	}
}

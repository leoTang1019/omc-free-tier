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

type modelScopeGate struct {
	cond   *sync.Cond
	active int
}

var modelScopeGateMu sync.Mutex
var modelScopeGates = map[string]*modelScopeGate{}

func modelScopeAcquire(id string) func() {
	if strings.TrimSpace(id) == "" {
		id = modelScopeProvider
	}
	modelScopeGateMu.Lock()
	g := modelScopeGates[id]
	if g == nil {
		g = &modelScopeGate{cond: sync.NewCond(&modelScopeGateMu)}
		modelScopeGates[id] = g
	}
	limit := getModelScopeConfig().MaxConcurrency
	if limit < 1 {
		limit = 1
	}
	for g.active >= limit {
		g.cond.Wait()
	}
	g.active++
	modelScopeGateMu.Unlock()
	return func() {
		modelScopeGateMu.Lock()
		g.active--
		g.cond.Broadcast()
		modelScopeGateMu.Unlock()
	}
}

type modelScopeRequestPlan struct {
	HTTP       pluginapi.HTTPRequest
	Model      modelScopeModel
	Credential modelScopeCredential
}

func prepareModelScopeRequest(req pluginapi.ExecutorRequest, sender httpSender) (modelScopeRequestPlan, error) {
	var plan modelScopeRequestPlan
	c, err := readModelScopeCredential(req.StorageJSON)
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid ModelScope credential", http.StatusUnauthorized)
	}
	model := modelScopeRequestedModel(req.Model)
	if model == "" {
		return plan, pluginabi.NewError("invalid_request", "model is required", http.StatusBadRequest)
	}
	if providerDisabled(modelScopeProvider) || modelScopeModelExcluded(model) || modelConfigDisabled(modelScopeProvider, model) {
		return plan, pluginabi.NewError("unknown_model", "ModelScope model is disabled in plugin configuration", http.StatusBadRequest)
	}
	chat, err := parseChat(req.Payload)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), http.StatusBadRequest)
	}
	resolved, err := resolveModelScopeModel(sender, c, model)
	if err != nil {
		return plan, err
	}
	normalizeModelScopeChat(chat, resolved)
	body, err := json.Marshal(chat)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", "invalid chat completion request", http.StatusBadRequest)
	}
	base, err := c.baseURL()
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid ModelScope credential", http.StatusUnauthorized)
	}
	headers := http.Header{
		"Authorization": {"Bearer " + c.key()},
		"Content-Type":  {"application/json"},
		"Accept":        {"text/event-stream"},
		"User-Agent":    {"omc-free-tier/" + pluginVersion},
	}
	plan.HTTP = pluginapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     base + modelScopeChatPath,
		Headers: headers,
		Body:    body,
	}
	plan.Model = resolved
	plan.Credential = c
	return plan, nil
}

func normalizeModelScopeChat(chat map[string]any, model modelScopeModel) {
	if messages, ok := chat["messages"].([]any); ok {
		for _, raw := range messages {
			message, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if role, _ := message["role"].(string); strings.EqualFold(strings.TrimSpace(role), "developer") {
				message["role"] = "system"
			}
		}
	}
	if _, ok := chat["max_tokens"]; !ok {
		if value, ok := chat["max_completion_tokens"]; ok {
			chat["max_tokens"] = value
		}
	}
	delete(chat, "max_completion_tokens")
	chat["model"] = model.Key
	chat["stream"] = true
	options, _ := chat["stream_options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
	}
	options["include_usage"] = true
	chat["stream_options"] = options
}

func executeModelScope(req pluginapi.ExecutorRequest, sender httpSender) (pluginapi.ExecutorResponse, error) {
	plan, err := prepareModelScopeRequest(req, sender)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	release := modelScopeAcquire(req.AuthID)
	defer release()
	resp, err := sender.Do(plan.HTTP)
	if err != nil {
		return pluginapi.ExecutorResponse{}, modelScopeTransportFailure(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.ExecutorResponse{}, modelScopeHTTPFailure(plan.Credential, resp.StatusCode, resp.Headers, resp.Body)
	}
	payload := resp.Body
	if bytes.Contains(resp.Body, []byte("data:")) {
		payload, err = modelScopeAggregateStream(plan, resp.Body)
		if err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
	} else {
		var direct map[string]any
		if json.Unmarshal(resp.Body, &direct) != nil {
			return pluginapi.ExecutorResponse{}, modelScopeHTTPFailure(plan.Credential, resp.StatusCode, resp.Headers, resp.Body)
		}
		if _, ok := direct["choices"]; !ok {
			return pluginapi.ExecutorResponse{}, modelScopeHTTPFailure(plan.Credential, resp.StatusCode, resp.Headers, resp.Body)
		}
	}
	return pluginapi.ExecutorResponse{
		Payload: payload,
		Headers: http.Header{"Content-Type": {"application/json"}},
		Metadata: map[string]any{
			"upstream_host":  modelScopeProvider,
			"upstream_model": plan.Model.Key,
		},
	}, nil
}

func modelScopeAggregateStream(plan modelScopeRequestPlan, body []byte) ([]byte, error) {
	var buffer sseBuffer
	frames := append(buffer.push(body), buffer.flush()...)
	if len(frames) == 0 {
		return nil, pluginabi.NewError("upstream_error", "ModelScope ended without an answer", http.StatusBadGateway)
	}
	builder := newCompletionBuilder(plan.Model.Key)
	builder.preserveReasoning = true
	for _, frame := range frames {
		if frame.refusal != nil {
			return nil, modelScopeFrameFailure(plan.Credential, frame.Data)
		}
		if info := parseModelScopeFailure(frame.Data); modelScopeFailurePresent(info) {
			return nil, modelScopeFrameFailure(plan.Credential, frame.Data)
		}
		builder.feed(frame.Data)
	}
	payload, err := builder.completion()
	if err != nil {
		return nil, pluginabi.NewError("upstream_error", "ModelScope ended without an answer", http.StatusBadGateway)
	}
	return payload, nil
}

var (
	msReadStreamChunk     = readHostStream
	msEmitStreamFrame     = emitStreamChunk
	msCloseHostStreamWith = closeStreamWithError
	msOpenHTTPStream      = modelScopeOpenStream
	msPumpFinished        func(source string)
)

func modelScopeOpenStream(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
	var response hostStreamResponse
	err := hostRPC("host.http.do_stream", map[string]any{"host_callback_id": callbackID, "request": req}, &response)
	return response, err
}

func readModelScopeWholeStream(id string) ([]byte, error) {
	defer closeHostStream(id)
	var out []byte
	for {
		r, err := msReadStreamChunk(id)
		if err != nil {
			return nil, err
		}
		out = append(out, r.Payload...)
		if len(out) > 1<<20 {
			return nil, errors.New("upstream error body too large")
		}
		if r.Done {
			return out, nil
		}
	}
}

type modelScopeStreamPump struct {
	source, target string
	credential     modelScopeCredential
	buffer         sseBuffer
	done           bool
	seenEvent      bool
	jsonBody       []byte
}

func (p *modelScopeStreamPump) read() ([]sseFrame, error) {
	chunk, err := msReadStreamChunk(p.source)
	if err != nil {
		return nil, modelScopeTransportFailure(err)
	}
	p.done = chunk.Done
	if !p.seenEvent && len(p.buffer.buf) == 0 {
		trimmed := bytes.TrimSpace(chunk.Payload)
		if len(trimmed) == 0 && !p.done && p.jsonBody == nil {
			return nil, nil
		}
		if p.jsonBody != nil || bytes.HasPrefix(trimmed, []byte("{")) {
			if len(p.jsonBody)+len(chunk.Payload) > 1<<20 {
				return nil, pluginabi.NewError("upstream_error", "ModelScope error body too large", http.StatusBadGateway)
			}
			p.jsonBody = append(p.jsonBody, chunk.Payload...)
			if p.done {
				return nil, modelScopeHTTPFailure(p.credential, 0, nil, p.jsonBody)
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
		return nil, pluginabi.NewError("upstream_error", "ModelScope ended without an answer", http.StatusBadGateway)
	}
	return frames, nil
}

func (p *modelScopeStreamPump) first() ([]sseFrame, error) {
	for attempt := 0; !p.done && (attempt < 8 || p.jsonBody != nil); attempt++ {
		frames, err := p.read()
		if err != nil {
			return nil, err
		}
		if len(frames) == 0 {
			continue
		}
		for _, frame := range frames {
			if frame.refusal != nil {
				return nil, modelScopeFrameFailure(p.credential, frame.Data)
			}
			if info := parseModelScopeFailure(frame.Data); modelScopeFailurePresent(info) {
				return nil, modelScopeFrameFailure(p.credential, frame.Data)
			}
		}
		return frames, nil
	}
	return nil, nil
}

func (p *modelScopeStreamPump) deliver(frames []sseFrame) bool {
	for _, frame := range frames {
		if frame.refusal != nil {
			err := modelScopeFrameFailure(p.credential, frame.Data)
			msCloseHostStreamWith(p.target, err.Error(), err)
			return false
		}
		if info := parseModelScopeFailure(frame.Data); modelScopeFailurePresent(info) {
			err := modelScopeFrameFailure(p.credential, frame.Data)
			msCloseHostStreamWith(p.target, err.Error(), err)
			return false
		}
		if msEmitStreamFrame(p.target, framedEvent(frame.Data), nil) != nil {
			closeStream(p.target, "client stream closed")
			return false
		}
	}
	return true
}

func (p *modelScopeStreamPump) run() {
	for !p.done {
		frames, err := p.read()
		if err != nil {
			msCloseHostStreamWith(p.target, err.Error(), err)
			return
		}
		if !p.deliver(frames) {
			return
		}
	}
	closeStream(p.target, "")
}

var modelScopeFirstFrameWindow = 2 * time.Second

func executeModelScopeStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender httpSender) (map[string]any, error) {
	if streamID == "" {
		return nil, pluginabi.NewError("invalid_request", "stream ID required", http.StatusBadRequest)
	}
	plan, err := prepareModelScopeRequest(req, sender)
	if err != nil {
		return nil, err
	}
	release := modelScopeAcquire(req.AuthID)
	response, err := msOpenHTTPStream(plan.HTTP, callbackID)
	if err != nil {
		release()
		return nil, modelScopeTransportFailure(err)
	}
	if response.StreamID == "" {
		release()
		return nil, pluginabi.NewError("transport_error", "ModelScope upstream stream unavailable", http.StatusServiceUnavailable)
	}
	contentType := strings.ToLower(response.Headers.Get("Content-Type"))
	if response.StatusCode < 200 || response.StatusCode >= 300 || strings.Contains(contentType, "application/json") {
		raw, readErr := readModelScopeWholeStream(response.StreamID)
		release()
		if readErr != nil {
			return nil, pluginabi.NewError("transport_error", "ModelScope upstream stream failed", http.StatusServiceUnavailable)
		}
		return nil, modelScopeHTTPFailure(plan.Credential, response.StatusCode, response.Headers, raw)
	}
	pump := &modelScopeStreamPump{source: response.StreamID, target: streamID, credential: plan.Credential}
	started := make(chan bool, 1)
	ready := make(chan error, 1)
	go func() {
		if msPumpFinished != nil {
			defer msPumpFinished(pump.source)
		}
		defer release()
		defer closeHostStream(pump.source)
		frames, err := pump.first()
		ready <- err
		answered := <-started
		if err != nil {
			if answered {
				msCloseHostStreamWith(pump.target, err.Error(), err)
			}
			return
		}
		if !pump.deliver(frames) {
			return
		}
		pump.run()
	}()
	select {
	case err := <-ready:
		if err != nil {
			started <- false
			return nil, err
		}
		started <- true
	case <-time.After(modelScopeFirstFrameWindow):
		started <- true
	}
	return map[string]any{"headers": http.Header{"Content-Type": {"text/event-stream"}}}, nil
}

func countModelScopeTokens() (pluginapi.ExecutorResponse, error) {
	return pluginapi.ExecutorResponse{}, pluginabi.NewError("not_supported", "ModelScope does not provide a verified token-count endpoint", http.StatusNotImplemented)
}

type modelScopeFailureInfo struct {
	Code    string
	Type    string
	Message string
}

func parseModelScopeFailure(body []byte) modelScopeFailureInfo {
	var payload struct {
		Error *struct {
			Message string          `json:"message"`
			Type    string          `json:"type"`
			Code    json.RawMessage `json:"code"`
		} `json:"error"`
		Type    string          `json:"type"`
		Code    json.RawMessage `json:"code"`
		Msg     *string         `json:"msg"`
		Message *string         `json:"message"`
	}
	if len(body) == 0 || json.Unmarshal(body, &payload) != nil {
		return modelScopeFailureInfo{}
	}
	info := modelScopeFailureInfo{Code: jsonStringValue(payload.Code)}
	if kind := strings.TrimSpace(payload.Type); strings.HasSuffix(strings.ToLower(kind), "error") {
		info.Type = kind
	}
	if payload.Msg != nil {
		info.Message = strings.TrimSpace(*payload.Msg)
	}
	if payload.Message != nil {
		info.Message = strings.TrimSpace(*payload.Message)
	}
	if payload.Error != nil {
		if code := jsonStringValue(payload.Error.Code); code != "" {
			info.Code = code
		}
		if kind := strings.TrimSpace(payload.Error.Type); kind != "" {
			info.Type = kind
		}
		if message := strings.TrimSpace(payload.Error.Message); message != "" {
			info.Message = message
		}
	}
	return info
}

func modelScopeFailurePresent(info modelScopeFailureInfo) bool {
	return info.Code != "" || info.Type != "" || info.Message != ""
}

func sanitizeModelScopeMessage(c modelScopeCredential, message string) string {
	message = strings.Join(strings.Fields(strings.TrimSpace(message)), " ")
	if key := c.key(); key != "" {
		message = strings.ReplaceAll(message, key, "[redacted]")
	}
	runes := []rune(message)
	if len(runes) > 500 {
		message = string(runes[:500]) + "…"
	}
	return message
}

func modelScopeFrameFailure(c modelScopeCredential, data []byte) error {
	return modelScopeClassifiedError(c, 0, nil, parseModelScopeFailure(data))
}

func modelScopeHTTPFailure(c modelScopeCredential, status int, headers http.Header, body []byte) error {
	info := parseModelScopeFailure(body)
	return modelScopeClassifiedError(c, status, headers, info)
}

func modelScopeClassifiedError(c modelScopeCredential, status int, headers http.Header, info modelScopeFailureInfo) error {
	message := sanitizeModelScopeMessage(c, info.Message)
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
	if effective == 0 || (effective >= 200 && effective < 300) {
		switch {
		case code == "429" || code == "rate_limit_exceeded" || kind == "rate_limit_error" || strings.Contains(lower, "rate limit") || strings.Contains(lower, "rate_limit") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "rpm") || strings.Contains(lower, "tpm") || strings.Contains(lower, "qps"):
			effective = http.StatusTooManyRequests
		case kind == "authentication_error" || code == "401" || strings.Contains(lower, "authentication failed") || strings.Contains(lower, "invalid token") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "valid modelscope token"):
			effective = http.StatusUnauthorized
		case kind == "permission_denied_error" || code == "403" || strings.Contains(lower, "forbidden"):
			effective = http.StatusForbidden
		case kind == "not_found_error" || code == "404" || code == "model_not_found":
			effective = http.StatusNotFound
		case kind == "invalid_request_error" || code == "400":
			effective = http.StatusBadRequest
		case kind == "internal_server_error" || code == "500":
			effective = http.StatusInternalServerError
		}
	}
	switch {
	case effective == http.StatusUnauthorized:
		return pluginabi.NewError("reauth_required", "ModelScope access token was rejected; update the credential", http.StatusUnauthorized)
	case effective == http.StatusPaymentRequired:
		return pluginabi.NewError("payment_required", "ModelScope: "+message, effective)
	case effective == http.StatusForbidden:
		modelRefusal := strings.Contains(lower, "model") && (strings.Contains(lower, "not available") || strings.Contains(lower, "not support") || strings.Contains(lower, "not allowed") || strings.Contains(lower, "does not have access") || strings.Contains(lower, "doesn't have access"))
		if modelRefusal {
			invalidateModelScopeModels(c)
			return pluginabi.NewError("unknown_model", "ModelScope: "+message, http.StatusBadRequest)
		}
		return pluginabi.NewError("forbidden", "ModelScope: "+message, effective)
	case effective == http.StatusNotFound:
		invalidateModelScopeModels(c)
		if strings.Contains(lower, "model") || kind == "not_found_error" {
			return pluginabi.NewError("unknown_model", "ModelScope: "+message, http.StatusBadRequest)
		}
		return pluginabi.NewError("not_found", "ModelScope: "+message, effective)
	case effective == http.StatusTooManyRequests:
		err := pluginabi.NewError("rate_limited", "ModelScope is limiting this request: "+message, http.StatusTooManyRequests)
		err.RetryAfterSeconds = modelScopeRetryAfter(headers, code, message, time.Now())
		err.CredentialScoped = true
		return err
	case effective == http.StatusRequestTimeout:
		return pluginabi.NewError("upstream_timeout", "ModelScope did not answer within the time limit", http.StatusGatewayTimeout)
	case effective >= 500:
		return pluginabi.NewError("upstream_error", "ModelScope upstream failed: "+message, http.StatusBadGateway)
	case effective >= 400:
		return pluginabi.NewError(pluginabi.ErrorCodeRequestScoped, "ModelScope: "+message, effective)
	default:
		return pluginabi.NewError("upstream_error", "ModelScope: "+message, http.StatusBadGateway)
	}
}

func modelScopeRetryAfter(headers http.Header, code, message string, now time.Time) int {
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
	lower := strings.ToLower(message + " " + code)
	switch {
	case strings.Contains(lower, "tpm") || strings.Contains(lower, "qps"):
		return 5
	case strings.Contains(lower, "rpm") || strings.Contains(lower, "rate limit") || strings.Contains(lower, "rate_limit") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "并发"):
		return 15
	case strings.Contains(lower, "quota") || strings.Contains(lower, "exhausted") || strings.Contains(lower, "insufficient") || strings.Contains(lower, "魔粒") || strings.Contains(lower, "balance"):
		return 30
	default:
		return 15
	}
}

func modelScopeTransportFailure(err error) error {
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "context canceled"),
		strings.Contains(text, "client closed"),
		strings.Contains(text, "client disconnected"),
		strings.Contains(text, "broken pipe"),
		strings.Contains(text, "connection reset"):
		return pluginabi.NewError("client_closed", "the caller closed the request before ModelScope answered", 499)
	case strings.Contains(text, "deadline exceeded"),
		strings.Contains(text, "timeout"),
		strings.Contains(text, "timed out"):
		return pluginabi.NewError("upstream_timeout", "ModelScope did not answer within the host's time limit", http.StatusGatewayTimeout)
	default:
		return pluginabi.NewError("transport_error", "ModelScope upstream transport failed", http.StatusServiceUnavailable)
	}
}

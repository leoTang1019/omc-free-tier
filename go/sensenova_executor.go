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

type senseNovaGate struct {
	cond   *sync.Cond
	active int
}

var senseNovaGateMu sync.Mutex
var senseNovaGates = map[string]*senseNovaGate{}

func senseNovaAcquire(id string) func() {
	if strings.TrimSpace(id) == "" {
		id = senseNovaProvider
	}
	senseNovaGateMu.Lock()
	g := senseNovaGates[id]
	if g == nil {
		g = &senseNovaGate{cond: sync.NewCond(&senseNovaGateMu)}
		senseNovaGates[id] = g
	}
	limit := getSenseNovaConfig().MaxConcurrency
	if limit < 1 {
		limit = 1
	}
	for g.active >= limit {
		g.cond.Wait()
	}
	g.active++
	senseNovaGateMu.Unlock()
	return func() {
		senseNovaGateMu.Lock()
		g.active--
		g.cond.Broadcast()
		senseNovaGateMu.Unlock()
	}
}

type senseNovaRequestPlan struct {
	HTTP       pluginapi.HTTPRequest
	Model      senseNovaModel
	Credential senseNovaCredential
}

func prepareSenseNovaRequest(req pluginapi.ExecutorRequest, sender httpSender) (senseNovaRequestPlan, error) {
	var plan senseNovaRequestPlan
	c, err := readSenseNovaCredential(req.StorageJSON)
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid SenseNova credential", http.StatusUnauthorized)
	}
	model := trimModelPrefix(strings.TrimSpace(req.Model))
	if model == "" {
		return plan, pluginabi.NewError("invalid_request", "model is required", http.StatusBadRequest)
	}
	if providerDisabled(senseNovaProvider) || modelDisabled(senseNovaProvider, model) {
		return plan, pluginabi.NewError("unknown_model", "SenseNova model is disabled in plugin configuration", http.StatusBadRequest)
	}
	chat, err := parseChat(req.Payload)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", err.Error(), http.StatusBadRequest)
	}
	resolved, err := resolveSenseNovaModel(sender, c, model)
	if err != nil {
		return plan, err
	}
	normalizeSenseNovaChat(chat, resolved)
	body, err := json.Marshal(chat)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", "invalid chat completion request", http.StatusBadRequest)
	}
	base, err := c.baseURL()
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid SenseNova credential", http.StatusUnauthorized)
	}
	headers := http.Header{
		"Authorization": {"Bearer " + c.key()},
		"Content-Type":  {"application/json"},
		"Accept":        {"text/event-stream"},
		"User-Agent":    {"omc-free-tier/" + pluginVersion},
	}
	plan.HTTP = pluginapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     base + senseNovaChatCompletions,
		Headers: headers,
		Body:    body,
	}
	plan.Model = resolved
	plan.Credential = c
	return plan, nil
}

func normalizeSenseNovaChat(chat map[string]any, model senseNovaModel) {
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

func executeSenseNova(req pluginapi.ExecutorRequest, sender httpSender) (pluginapi.ExecutorResponse, error) {
	plan, err := prepareSenseNovaRequest(req, sender)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	release := senseNovaAcquire(req.AuthID)
	defer release()
	resp, err := sender.Do(plan.HTTP)
	if err != nil {
		return pluginapi.ExecutorResponse{}, senseNovaTransportFailure(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.ExecutorResponse{}, senseNovaHTTPFailure(plan.Credential, resp.StatusCode, resp.Headers, resp.Body)
	}
	payload := resp.Body
	if bytes.Contains(resp.Body, []byte("data:")) {
		payload, err = senseNovaAggregateStream(plan, resp.Body)
		if err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
	} else {
		var direct map[string]any
		if json.Unmarshal(resp.Body, &direct) != nil {
			return pluginapi.ExecutorResponse{}, senseNovaHTTPFailure(plan.Credential, resp.StatusCode, resp.Headers, resp.Body)
		}
		if _, ok := direct["choices"]; !ok {
			return pluginapi.ExecutorResponse{}, senseNovaHTTPFailure(plan.Credential, resp.StatusCode, resp.Headers, resp.Body)
		}
	}
	return pluginapi.ExecutorResponse{
		Payload: payload,
		Headers: http.Header{"Content-Type": {"application/json"}},
		Metadata: map[string]any{
			"upstream_host":  senseNovaProvider,
			"upstream_model": plan.Model.Key,
		},
	}, nil
}

func senseNovaAggregateStream(plan senseNovaRequestPlan, body []byte) ([]byte, error) {
	var buffer sseBuffer
	frames := append(buffer.push(body), buffer.flush()...)
	if len(frames) == 0 {
		return nil, pluginabi.NewError("upstream_error", "SenseNova ended without an answer", http.StatusBadGateway)
	}
	builder := newCompletionBuilder(plan.Model.Key)
	builder.preserveReasoning = true
	for _, frame := range frames {
		if frame.refusal != nil {
			return nil, senseNovaFrameFailure(plan.Credential, frame.Data)
		}
		if info := parseSenseNovaFailure(frame.Data); senseNovaFailurePresent(info) {
			return nil, senseNovaFrameFailure(plan.Credential, frame.Data)
		}
		builder.feed(frame.Data)
	}
	payload, err := builder.completion()
	if err != nil {
		return nil, pluginabi.NewError("upstream_error", "SenseNova ended without an answer", http.StatusBadGateway)
	}
	return payload, nil
}

var (
	snReadStreamChunk     = readHostStream
	snEmitStreamFrame     = emitStreamChunk
	snCloseHostStreamWith = closeStreamWithError
	snOpenHTTPStream      = senseNovaOpenStream
	snPumpFinished        func(source string)
)

func senseNovaOpenStream(req pluginapi.HTTPRequest, callbackID string) (hostStreamResponse, error) {
	var response hostStreamResponse
	err := hostRPC("host.http.do_stream", map[string]any{"host_callback_id": callbackID, "request": req}, &response)
	return response, err
}

func readSenseNovaWholeStream(id string) ([]byte, error) {
	defer closeHostStream(id)
	var out []byte
	for {
		r, err := snReadStreamChunk(id)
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

type senseNovaStreamPump struct {
	source, target string
	credential     senseNovaCredential
	buffer         sseBuffer
	done           bool
	seenEvent      bool
	jsonBody       []byte
}

func (p *senseNovaStreamPump) read() ([]sseFrame, error) {
	chunk, err := snReadStreamChunk(p.source)
	if err != nil {
		return nil, senseNovaTransportFailure(err)
	}
	p.done = chunk.Done
	if !p.seenEvent && len(p.buffer.buf) == 0 {
		trimmed := bytes.TrimSpace(chunk.Payload)
		if len(trimmed) == 0 && !p.done && p.jsonBody == nil {
			return nil, nil
		}
		if p.jsonBody != nil || bytes.HasPrefix(trimmed, []byte("{")) {
			if len(p.jsonBody)+len(chunk.Payload) > 1<<20 {
				return nil, pluginabi.NewError("upstream_error", "SenseNova error body too large", http.StatusBadGateway)
			}
			p.jsonBody = append(p.jsonBody, chunk.Payload...)
			if p.done {
				return nil, senseNovaHTTPFailure(p.credential, 0, nil, p.jsonBody)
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
		return nil, pluginabi.NewError("upstream_error", "SenseNova ended without an answer", http.StatusBadGateway)
	}
	return frames, nil
}

func (p *senseNovaStreamPump) first() ([]sseFrame, error) {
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
				return nil, senseNovaFrameFailure(p.credential, frame.Data)
			}
			if info := parseSenseNovaFailure(frame.Data); senseNovaFailurePresent(info) {
				return nil, senseNovaFrameFailure(p.credential, frame.Data)
			}
		}
		return frames, nil
	}
	return nil, nil
}

func (p *senseNovaStreamPump) deliver(frames []sseFrame) bool {
	for _, frame := range frames {
		if frame.refusal != nil {
			err := senseNovaFrameFailure(p.credential, frame.Data)
			snCloseHostStreamWith(p.target, err.Error(), err)
			return false
		}
		if info := parseSenseNovaFailure(frame.Data); senseNovaFailurePresent(info) {
			err := senseNovaFrameFailure(p.credential, frame.Data)
			snCloseHostStreamWith(p.target, err.Error(), err)
			return false
		}
		if snEmitStreamFrame(p.target, framedEvent(frame.Data), nil) != nil {
			closeStream(p.target, "client stream closed")
			return false
		}
	}
	return true
}

func (p *senseNovaStreamPump) run() {
	for !p.done {
		frames, err := p.read()
		if err != nil {
			snCloseHostStreamWith(p.target, err.Error(), err)
			return
		}
		if !p.deliver(frames) {
			return
		}
	}
	closeStream(p.target, "")
}

var senseNovaFirstFrameWindow = 2 * time.Second

func executeSenseNovaStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender httpSender) (map[string]any, error) {
	if streamID == "" {
		return nil, pluginabi.NewError("invalid_request", "stream ID required", http.StatusBadRequest)
	}
	plan, err := prepareSenseNovaRequest(req, sender)
	if err != nil {
		return nil, err
	}
	release := senseNovaAcquire(req.AuthID)
	response, err := snOpenHTTPStream(plan.HTTP, callbackID)
	if err != nil {
		release()
		return nil, senseNovaTransportFailure(err)
	}
	if response.StreamID == "" {
		release()
		return nil, pluginabi.NewError("transport_error", "SenseNova upstream stream unavailable", http.StatusServiceUnavailable)
	}
	contentType := strings.ToLower(response.Headers.Get("Content-Type"))
	if response.StatusCode < 200 || response.StatusCode >= 300 || strings.Contains(contentType, "application/json") {
		raw, readErr := readSenseNovaWholeStream(response.StreamID)
		release()
		if readErr != nil {
			return nil, pluginabi.NewError("transport_error", "SenseNova upstream stream failed", http.StatusServiceUnavailable)
		}
		return nil, senseNovaHTTPFailure(plan.Credential, response.StatusCode, response.Headers, raw)
	}
	pump := &senseNovaStreamPump{source: response.StreamID, target: streamID, credential: plan.Credential}
	started := make(chan bool, 1)
	ready := make(chan error, 1)
	go func() {
		if snPumpFinished != nil {
			defer snPumpFinished(pump.source)
		}
		defer release()
		defer closeHostStream(pump.source)
		frames, err := pump.first()
		ready <- err
		answered := <-started
		if err != nil {
			if answered {
				snCloseHostStreamWith(pump.target, err.Error(), err)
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
	case <-time.After(senseNovaFirstFrameWindow):
		started <- true
	}
	return map[string]any{"headers": http.Header{"Content-Type": {"text/event-stream"}}}, nil
}

func countSenseNovaTokens() (pluginapi.ExecutorResponse, error) {
	return pluginapi.ExecutorResponse{}, pluginabi.NewError("not_supported", "SenseNova does not provide a verified token-count endpoint", http.StatusNotImplemented)
}

type senseNovaFailureInfo struct {
	Code    string
	Type    string
	Message string
}

func jsonStringValue(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	return ""
}

func parseSenseNovaFailure(body []byte) senseNovaFailureInfo {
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
		return senseNovaFailureInfo{}
	}
	info := senseNovaFailureInfo{
		Code: jsonStringValue(payload.Code),
	}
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

func senseNovaFailurePresent(info senseNovaFailureInfo) bool {
	return info.Code != "" || info.Type != "" || info.Message != ""
}

func sanitizeSenseNovaMessage(c senseNovaCredential, message string) string {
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

func senseNovaFrameFailure(c senseNovaCredential, data []byte) error {
	return senseNovaClassifiedError(c, 0, nil, parseSenseNovaFailure(data))
}

func senseNovaHTTPFailure(c senseNovaCredential, status int, headers http.Header, body []byte) error {
	info := parseSenseNovaFailure(body)
	return senseNovaClassifiedError(c, status, headers, info)
}

func senseNovaClassifiedError(c senseNovaCredential, status int, headers http.Header, info senseNovaFailureInfo) error {
	message := sanitizeSenseNovaMessage(c, info.Message)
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
		case kind == "quota_exceeded_error" || code == "8" || code == "429001" || code == "insufficient_quota" || code == "424" || strings.Contains(lower, "bili_throttle_terminal") || strings.Contains(lower, "rate limit") || strings.Contains(lower, "rate_limit") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "rps exhausted") || strings.Contains(lower, "rpm exhausted") || strings.Contains(lower, "tpm exhausted") || strings.Contains(lower, "quota") && (strings.Contains(lower, "exceeded") || strings.Contains(lower, "exhausted")):
			effective = http.StatusTooManyRequests
			if code == "424" || strings.Contains(lower, "bili_throttle_terminal") {
				effective = 424
			}
		case kind == "authentication_error" || code == "401" || strings.Contains(lower, "invalid api key") || strings.Contains(lower, "unauthorized"):
			effective = http.StatusUnauthorized
		case kind == "permission_denied_error" || code == "403" || strings.Contains(lower, "forbidden"):
			effective = http.StatusForbidden
		case kind == "not_found_error" || code == "404" || code == "model_not_found":
			effective = http.StatusNotFound
		case kind == "canceled_error" || code == "408":
			effective = http.StatusRequestTimeout
		case kind == "invalid_request_error" || kind == "failed_precondition_error" || code == "400":
			effective = http.StatusBadRequest
		case kind == "internal_server_error" || code == "500":
			effective = http.StatusInternalServerError
		}
	}
	switch {
	case effective == http.StatusUnauthorized:
		return pluginabi.NewError("reauth_required", "SenseNova API key was rejected; update the credential", http.StatusUnauthorized)
	case effective == http.StatusPaymentRequired:
		return pluginabi.NewError("payment_required", "SenseNova: "+message, effective)
	case effective == http.StatusForbidden:
		modelRefusal := strings.Contains(lower, "model") && (strings.Contains(lower, "not available") || strings.Contains(lower, "not support") || strings.Contains(lower, "token plan") || strings.Contains(lower, "does not have access") || strings.Contains(lower, "not allowed"))
		if modelRefusal {
			invalidateSenseNovaModels(c)
			return pluginabi.NewError("unknown_model", "SenseNova: "+message, http.StatusBadRequest)
		}
		return pluginabi.NewError("forbidden", "SenseNova: "+message, effective)
	case effective == http.StatusNotFound:
		invalidateSenseNovaModels(c)
		if strings.Contains(lower, "model") || kind == "not_found_error" {
			return pluginabi.NewError("unknown_model", "SenseNova: "+message, http.StatusBadRequest)
		}
		return pluginabi.NewError("not_found", "SenseNova: "+message, effective)
	case effective == http.StatusTooManyRequests || effective == 424:
		err := pluginabi.NewError("rate_limited", "SenseNova is limiting this request: "+message, http.StatusTooManyRequests)
		err.RetryAfterSeconds = senseNovaRetryAfter(headers, code, message, time.Now())
		err.CredentialScoped = true
		return err
	case effective == http.StatusRequestTimeout:
		return pluginabi.NewError("upstream_timeout", "SenseNova did not answer within the time limit", http.StatusGatewayTimeout)
	case effective >= 500:
		return pluginabi.NewError("upstream_error", "SenseNova upstream failed: "+message, http.StatusBadGateway)
	case effective >= 400:
		return pluginabi.NewError(pluginabi.ErrorCodeRequestScoped, "SenseNova: "+message, effective)
	default:
		return pluginabi.NewError("upstream_error", "SenseNova: "+message, http.StatusBadGateway)
	}
}

func senseNovaRetryAfter(headers http.Header, code, message string, now time.Time) int {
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
	switch {
	case code == "8" || strings.Contains(lower, "rpm exhausted") || strings.Contains(lower, "rps exhausted") || strings.Contains(lower, "insufficient_quota") || strings.Contains(lower, "quota"):
		return 15
	case code == "429001" || strings.Contains(lower, "tpm exhausted"):
		return 5
	case code == "424" || code == "bili_throttle_terminal" || strings.Contains(lower, "bili_throttle_terminal"):
		return 30
	default:
		return 0
	}
}

func senseNovaTransportFailure(err error) error {
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "context canceled"),
		strings.Contains(text, "client closed"),
		strings.Contains(text, "client disconnected"),
		strings.Contains(text, "broken pipe"),
		strings.Contains(text, "connection reset"):
		return pluginabi.NewError("client_closed", "the caller closed the request before SenseNova answered", 499)
	case strings.Contains(text, "deadline exceeded"),
		strings.Contains(text, "timeout"),
		strings.Contains(text, "timed out"):
		return pluginabi.NewError("upstream_timeout", "SenseNova did not answer within the host's time limit", http.StatusGatewayTimeout)
	default:
		return pluginabi.NewError("transport_error", "SenseNova upstream transport failed", http.StatusServiceUnavailable)
	}
}

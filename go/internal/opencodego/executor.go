package opencodego

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	_ "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator/builtin"
)

type credentialGate struct {
	cond   *sync.Cond
	active int
}

var gateMu sync.Mutex
var gates = map[string]*credentialGate{}

func acquireGate(id string) func() {
	gateMu.Lock()
	gate := gates[id]
	if gate == nil {
		gate = &credentialGate{cond: sync.NewCond(&gateMu)}
		gates[id] = gate
	}
	for gate.active >= getConfig().MaxConcurrency {
		gate.cond.Wait()
	}
	gate.active++
	gateMu.Unlock()
	return func() {
		gateMu.Lock()
		gate.active--
		gate.cond.Broadcast()
		gateMu.Unlock()
	}
}

type requestPlan struct {
	HTTP           pluginapi.HTTPRequest
	Model          goModel
	WireFormat     sdktranslator.Format
	OriginalOpenAI []byte
	WirePayload    []byte
	Stream         bool
}

func prepareRequest(req pluginapi.ExecutorRequest, sender httpSender, stream bool) (requestPlan, error) {
	var plan requestPlan
	c, err := readCredential(req.StorageJSON)
	if err != nil || c.Token() == "" {
		return plan, pluginabi.NewError("invalid_auth", "invalid OpenCode Go credential", http.StatusUnauthorized)
	}
	requested := trimModelPrefix(strings.TrimSpace(req.Model))
	baseModel, suffix, hasSuffix := splitThinkingSuffix(requested)
	if baseModel == "" {
		return plan, pluginabi.NewError("invalid_request", "model is required", http.StatusBadRequest)
	}
	cfg := getConfig()
	model, ok := cfg.findModel(sender, baseModel)
	if !ok {
		return plan, pluginabi.NewError("unknown_model", cfg.unknownModelMessage(baseModel), http.StatusBadRequest)
	}
	inputFormat := formatFromName(req.Format)
	if inputFormat == "" {
		inputFormat = formatFromName(req.SourceFormat)
	}
	if inputFormat == "" {
		inputFormat = sdktranslator.FormatOpenAI
	}
	payload := req.Payload
	if len(payload) == 0 {
		payload = req.OriginalRequest
	}
	if len(payload) == 0 {
		return plan, pluginabi.NewError("invalid_request", "request payload is required", http.StatusBadRequest)
	}
	originalOpenAI := append([]byte(nil), payload...)
	if inputFormat != sdktranslator.FormatOpenAI {
		translated := sdktranslator.TranslateRequestEnvelope(context.Background(), inputFormat, sdktranslator.FormatOpenAI, sdktranslator.RequestEnvelope{
			Format: inputFormat,
			Model:  model.Key,
			Stream: stream,
			Body:   payload,
		})
		if translated.Err != nil {
			return plan, pluginabi.NewError("invalid_request", "OpenCode Go could not translate the request", http.StatusBadRequest)
		}
		originalOpenAI = append([]byte(nil), translated.Body...)
	}
	normalized, err := normalizeOpenAIRequest(originalOpenAI, model.Key, stream, suffix, hasSuffix)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", "invalid chat completion request", http.StatusBadRequest)
	}
	wireFormat := wireFormatForProtocol(model.Protocol)
	if wireFormat == "" {
		return plan, pluginabi.NewError("unknown_model", cfg.unknownModelMessage(baseModel), http.StatusBadRequest)
	}
	wirePayload := normalized
	if model.Protocol == protocolResponses {
		wirePayload, err = translateChatToResponses(normalized, model.Key, stream)
		if err != nil {
			return plan, pluginabi.NewError("invalid_request", "OpenCode Go could not translate the request", http.StatusBadRequest)
		}
	} else if wireFormat != sdktranslator.FormatOpenAI {
		translated := sdktranslator.TranslateRequestEnvelope(context.Background(), sdktranslator.FormatOpenAI, wireFormat, sdktranslator.RequestEnvelope{
			Format: sdktranslator.FormatOpenAI,
			Model:  model.Key,
			Stream: stream,
			Body:   normalized,
		})
		if translated.Err != nil {
			return plan, pluginabi.NewError("invalid_request", "OpenCode Go could not translate the request", http.StatusBadRequest)
		}
		wirePayload = translated.Body
	}
	wirePayload, err = finalizeWirePayload(wirePayload, model, stream)
	if err != nil {
		return plan, pluginabi.NewError("invalid_request", "OpenCode Go could not build the request", http.StatusBadRequest)
	}
	orgID := firstNonEmpty(c.OrgID, req.AuthAttributes["org_id"], req.AuthAttributes["header:x-opencode-org-id"])
	headers := http.Header{
		"Authorization": {"Bearer " + c.Token()},
		"Content-Type":  {"application/json"},
		"User-Agent":    {cfg.UserAgent},
	}
	headers.Set("X-Opencode-Session", resolveSession(req, cfg.SessionID))
	if orgID != "" {
		headers.Set("X-Opencode-Org-Id", orgID)
	}
	if stream {
		headers.Set("Accept", "text/event-stream")
	} else {
		headers.Set("Accept", "application/json")
	}
	if model.Protocol == protocolAnthropic {
		headers.Set("anthropic-version", "2023-06-01")
		headers.Set("anthropic-beta", "interleaved-thinking-2025-05-14")
	}
	return requestPlan{
		HTTP: pluginapi.HTTPRequest{
			Method:  http.MethodPost,
			URL:     upstreamURL(cfg.BaseURL, model),
			Headers: headers,
			Body:    wirePayload,
		},
		Model:          model,
		WireFormat:     wireFormat,
		OriginalOpenAI: normalized,
		WirePayload:    wirePayload,
		Stream:         stream,
	}, nil
}

func (cfg config) unknownModelMessage(model string) string {
	available := make([]string, 0, 16)
	for key, item := range cfg.models.current() {
		if !cfg.modelExcluded(item.Key) {
			available = append(available, strings.ToLower(key))
		}
	}
	sortStrings(available)
	message := "model " + `"` + model + `"` + " is not available in the OpenCode Go subscription"
	if len(available) > 0 {
		message += "; available models: " + strings.Join(available, ", ")
	}
	return message
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func normalizeOpenAIRequest(payload []byte, model string, stream bool, suffix string, hasSuffix bool) ([]byte, error) {
	var body map[string]any
	if json.Unmarshal(payload, &body) != nil || body == nil {
		return nil, errors.New("invalid JSON body")
	}
	body["model"] = model
	body["stream"] = stream
	if stream {
		options, _ := body["stream_options"].(map[string]any)
		if options == nil {
			options = map[string]any{}
		}
		options["include_usage"] = true
		body["stream_options"] = options
	} else {
		delete(body, "stream_options")
	}
	if hasSuffix {
		if suffix == "" || strings.EqualFold(suffix, "off") || strings.EqualFold(suffix, "none") {
			body["reasoning_effort"] = "none"
		} else {
			body["reasoning_effort"] = suffix
		}
	}
	return json.Marshal(body)
}

func wireFormatForProtocol(protocol string) sdktranslator.Format {
	switch protocol {
	case protocolChat:
		return sdktranslator.FormatOpenAI
	case protocolResponses:
		return sdktranslator.FormatOpenAIResponse
	case protocolAnthropic:
		return sdktranslator.FormatClaude
	case protocolGemini:
		return sdktranslator.FormatGemini
	default:
		return ""
	}
}

func formatFromName(name string) sdktranslator.Format {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "openai", "openai-chat", "chat-completions", "chat_completions":
		return sdktranslator.FormatOpenAI
	case "openai-response", "openai-responses", "responses", "response":
		return sdktranslator.FormatOpenAIResponse
	case "claude", "anthropic", "anthropic-messages":
		return sdktranslator.FormatClaude
	case "gemini", "google":
		return sdktranslator.FormatGemini
	default:
		return ""
	}
}

func finalizeWirePayload(payload []byte, model goModel, stream bool) ([]byte, error) {
	var body map[string]any
	if json.Unmarshal(payload, &body) != nil || body == nil {
		return nil, errors.New("invalid translated request")
	}
	switch model.Protocol {
	case protocolChat:
		body["model"] = model.Key
		body["stream"] = stream
		if stream {
			options, _ := body["stream_options"].(map[string]any)
			if options == nil {
				options = map[string]any{}
			}
			options["include_usage"] = true
			body["stream_options"] = options
		} else {
			delete(body, "stream_options")
		}
	case protocolResponses:
		body["model"] = model.Key
		body["stream"] = stream
		delete(body, "previous_response_id")
		delete(body, "prompt_cache_retention")
	case protocolAnthropic:
		body["model"] = model.Key
		body["stream"] = stream
		existing, _ := numberValue(body["max_tokens"])
		if existing <= 0 {
			maxTokens := model.Output
			if maxTokens <= 0 || maxTokens > 64000 {
				maxTokens = 32000
			}
			body["max_tokens"] = maxTokens
		}
	case protocolGemini:
		delete(body, "model")
	}
	return json.Marshal(body)
}

func numberValue(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		v, err := number.Float64()
		return v, err == nil
	default:
		return 0, false
	}
}

func upstreamURL(baseURL string, model goModel) string {
	base := strings.TrimRight(baseURL, "/")
	switch model.Protocol {
	case protocolResponses:
		return base + "/openai/v1/responses"
	case protocolAnthropic:
		return base + "/anthropic/v1/messages"
	case protocolGemini:
		return base + "/google/v1beta/models/" + url.PathEscape(model.Key) + ":generateContent"
	default:
		return base + "/openai/v1/chat/completions"
	}
}

func execute(req pluginapi.ExecutorRequest, sender httpSender) (pluginapi.ExecutorResponse, error) {
	plan, err := prepareRequest(req, sender, false)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	release := acquireGate(req.AuthID)
	defer release()
	resp, err := sender.Do(plan.HTTP)
	if err != nil {
		return pluginapi.ExecutorResponse{}, transportFailure(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return pluginapi.ExecutorResponse{}, classifyUpstream(resp.StatusCode, resp.Headers, resp.Body)
	}
	observeBillingSource(req.AuthID, plan.Model.Protocol, resp.Body)
	out := append([]byte(nil), resp.Body...)
	if plan.Model.Protocol == protocolResponses {
		translated, translateErr := translateResponsesNonStream(resp.Body, plan.Model.Key)
		if translateErr != nil {
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("upstream_error", translateErr.Error(), http.StatusBadGateway)
		}
		out = translated
	} else if plan.WireFormat != sdktranslator.FormatOpenAI {
		var param any
		out = sdktranslator.TranslateNonStream(context.Background(), plan.WireFormat, sdktranslator.FormatOpenAI, plan.Model.Key, plan.OriginalOpenAI, plan.WirePayload, resp.Body, &param)
		if len(bytes.TrimSpace(out)) == 0 {
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("upstream_error", "OpenCode Go returned an invalid response", http.StatusBadGateway)
		}
	}
	return pluginapi.ExecutorResponse{
		Payload: out,
		Headers: http.Header{"Content-Type": {"application/json"}},
		Metadata: map[string]any{
			"upstream_host":  credentialProvider,
			"upstream_model": plan.Model.Key,
			"wire_protocol":  plan.Model.Protocol,
		},
	}, nil
}

func executeStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender httpSender) (map[string]any, error) {
	if strings.TrimSpace(streamID) == "" {
		return nil, pluginabi.NewError("invalid_request", "stream ID required", http.StatusBadRequest)
	}
	plan, err := prepareRequest(req, sender, true)
	if err != nil {
		return nil, err
	}
	if plan.Model.Protocol == protocolGemini {
		plan.HTTP.URL = strings.TrimSuffix(plan.HTTP.URL, ":generateContent") + ":streamGenerateContent?alt=sse"
	}
	release := acquireGate(req.AuthID)
	response, err := openHTTPStream(callbackID, plan.HTTP)
	if err != nil {
		release()
		return nil, transportFailure(err)
	}
	if response.StreamID == "" {
		release()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, classifyUpstream(response.StatusCode, response.Headers, nil)
		}
		return nil, pluginabi.NewError("transport_error", "OpenCode Go upstream stream unavailable", http.StatusServiceUnavailable)
	}
	contentType := strings.ToLower(response.Headers.Get("Content-Type"))
	if response.StatusCode < 200 || response.StatusCode >= 300 || strings.Contains(contentType, "application/json") {
		raw, readErr := readWholeStream(response.StreamID)
		release()
		if readErr != nil {
			return nil, pluginabi.NewError("transport_error", "OpenCode Go upstream stream failed", http.StatusServiceUnavailable)
		}
		return nil, classifyUpstream(response.StatusCode, response.Headers, raw)
	}
	pump := &streamPump{
		source:         response.StreamID,
		target:         streamID,
		authID:         req.AuthID,
		wireFormat:     plan.WireFormat,
		model:          plan.Model.Key,
		protocol:       plan.Model.Protocol,
		originalOpenAI: plan.OriginalOpenAI,
		wireRequest:    plan.WirePayload,
	}
	go func() {
		defer release()
		defer closeHTTPStream(response.StreamID)
		defer func() {
			if pumpFinished != nil {
				pumpFinished(response.StreamID)
			}
		}()
		pump.run()
	}()
	return map[string]any{"headers": http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}}, nil
}

type sseFrame struct {
	Name string
	Data []byte
}

type sseBuffer struct {
	buf []byte
}

func (b *sseBuffer) push(chunk []byte) []sseFrame {
	b.buf = append(b.buf, chunk...)
	var out []sseFrame
	for {
		end, sep := 0, 0
		if index := bytes.Index(b.buf, []byte("\r\n\r\n")); index >= 0 {
			end, sep = index, 4
		}
		if index := bytes.Index(b.buf, []byte("\n\n")); index >= 0 && (sep == 0 || index < end) {
			end, sep = index, 2
		}
		if sep == 0 {
			return out
		}
		raw := b.buf[:end+sep]
		if frame, ok := parseSSEFrame(raw); ok {
			out = append(out, frame)
		}
		b.buf = b.buf[end+sep:]
	}
}

func (b *sseBuffer) flush() []sseFrame {
	if len(bytes.TrimSpace(b.buf)) == 0 {
		b.buf = nil
		return nil
	}
	raw := b.buf
	b.buf = nil
	if frame, ok := parseSSEFrame(raw); ok {
		return []sseFrame{frame}
	}
	return nil
}

func parseSSEFrame(raw []byte) (sseFrame, bool) {
	var data [][]byte
	name := ""
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimRight(line, "\r")
		if bytes.HasPrefix(line, []byte("event:")) {
			name = string(bytes.TrimSpace(bytes.TrimPrefix(line, []byte("event:"))))
			continue
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		value := bytes.TrimPrefix(line, []byte("data:"))
		value = bytes.TrimPrefix(value, []byte(" "))
		data = append(data, value)
	}
	if len(data) == 0 {
		return sseFrame{}, false
	}
	return sseFrame{Name: name, Data: bytes.Join(data, []byte("\n"))}, true
}

type streamPump struct {
	source         string
	target         string
	authID         string
	wireFormat     sdktranslator.Format
	model          string
	protocol       string
	originalOpenAI []byte
	wireRequest    []byte
	buffer         sseBuffer
	finished       bool
	param          any
	responses      responsesStreamTranslator
}

var errClientStreamClosed = errors.New("client stream closed")

func (p *streamPump) run() {
	for {
		chunk, err := readStreamChunk(p.source)
		if err != nil {
			detail := transportFailure(err)
			closeHostStreamWith(p.target, detail.Error(), detail)
			return
		}
		if err := p.handleEvents(p.buffer.push(chunk.Payload)); err != nil {
			if errors.Is(err, errClientStreamClosed) {
				return
			}
			closeHostStreamWith(p.target, err.Error(), err)
			return
		}
		if chunk.Done {
			if err := p.handleEvents(p.buffer.flush()); err != nil {
				if errors.Is(err, errClientStreamClosed) {
					return
				}
				closeHostStreamWith(p.target, err.Error(), err)
				return
			}
			if !p.finished {
				err := pluginabi.NewError(pluginabi.ErrorCodeStreamTruncated, "OpenCode Go stream ended before its completion marker", http.StatusBadGateway)
				closeHostStreamWith(p.target, err.Error(), err)
				return
			}
			closeStream(p.target, "")
			return
		}
	}
}

func (p *streamPump) handleEvents(events []sseFrame) error {
	for _, event := range events {
		frames, err := p.translateEvent(event)
		if err != nil {
			return err
		}
		for _, frame := range frames {
			if len(frame) == 0 {
				continue
			}
			framed := make([]byte, 0, len("data: \n\n")+len(frame))
			framed = append(framed, "data: "...)
			framed = append(framed, frame...)
			framed = append(framed, '\n', '\n')
			if err := emitStreamFrame(p.target, framed); err != nil {
				closeStream(p.target, "client stream closed")
				return errClientStreamClosed
			}
		}
	}
	return nil
}

func (p *streamPump) translateEvent(event sseFrame) ([][]byte, error) {
	data := bytes.TrimSpace(event.Data)
	if len(data) == 0 {
		return nil, nil
	}
	if event.Name == "error" || streamErrorPayload(data) {
		return nil, classifyUpstream(0, nil, data)
	}
	if bytes.Equal(data, []byte("[DONE]")) {
		p.finished = p.finished || p.protocol == protocolChat
		return nil, nil
	}
	observeBillingSource(p.authID, p.protocol, data)
	if p.wireFormat == sdktranslator.FormatOpenAI {
		if !json.Valid(data) {
			return nil, nil
		}
		p.finished = p.finished || chatStreamFinished(data)
		return [][]byte{append([]byte(nil), data...)}, nil
	}
	if p.protocol == protocolResponses {
		frames, err := p.responses.translate(data, p.model)
		p.finished = p.responses.finished
		return frames, err
	}
	p.finished = p.finished || nativeStreamFinished(p.protocol, data)
	rawLine := append([]byte("data: "), data...)
	translated := sdktranslator.TranslateStream(context.Background(), p.wireFormat, sdktranslator.FormatOpenAI, p.model, p.originalOpenAI, p.wireRequest, rawLine, &p.param)
	out := make([][]byte, 0, len(translated))
	for _, frame := range translated {
		frame = bytes.TrimSpace(frame)
		if bytes.HasPrefix(frame, []byte("data:")) {
			frame = bytes.TrimSpace(bytes.TrimPrefix(frame, []byte("data:")))
		}
		if len(frame) == 0 || bytes.Equal(frame, []byte("[DONE]")) || !json.Valid(frame) {
			continue
		}
		p.finished = p.finished || chatStreamFinished(frame)
		out = append(out, append([]byte(nil), frame...))
	}
	return out, nil
}

func chatStreamFinished(data []byte) bool {
	var chunk struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &chunk) != nil {
		return false
	}
	for _, choice := range chunk.Choices {
		if choice.FinishReason != "" {
			return true
		}
	}
	return false
}

func nativeStreamFinished(protocol string, data []byte) bool {
	var chunk struct {
		Type  string `json:"type"`
		Delta struct {
			StopReason string `json:"stop_reason"`
		} `json:"delta"`
		Candidates []struct {
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
	}
	if json.Unmarshal(data, &chunk) != nil {
		return false
	}
	if protocol == protocolAnthropic {
		return chunk.Type == "message_stop" || (chunk.Type == "message_delta" && chunk.Delta.StopReason != "")
	}
	for _, candidate := range chunk.Candidates {
		if candidate.FinishReason != "" && candidate.FinishReason != "FINISH_REASON_UNSPECIFIED" {
			return true
		}
	}
	return false
}

func streamErrorPayload(data []byte) bool {
	var payload struct {
		Type  string          `json:"type"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return false
	}
	if strings.EqualFold(payload.Type, "error") {
		return true
	}
	trimmed := bytes.TrimSpace(payload.Error)
	return len(trimmed) > 0 && string(trimmed) != "null"
}

func resolveSession(req pluginapi.ExecutorRequest, defaultSession string) string {
	if req.Headers != nil {
		for _, key := range []string{"x-opencode-session", "X-Session-Affinity", "X-Session-Id", "X-Claude-Code-Session-Id", "Session_id"} {
			if value := strings.TrimSpace(req.Headers.Get(key)); validHeaderValue(value, 256) {
				return value
			}
		}
	}
	for _, key := range []string{"execution_session_id", "session_id"} {
		if value, ok := req.Metadata[key].(string); ok && validHeaderValue(strings.TrimSpace(value), 256) {
			return strings.TrimSpace(value)
		}
	}
	return defaultSession
}

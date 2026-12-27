package opencodego

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type httpSender interface {
	Do(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
}

type cpaSender struct {
	callbackID string
}

func (s cpaSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	var out pluginapi.HTTPResponse
	err := hostRPC("host.http.do", map[string]any{"host_callback_id": s.callbackID, "request": req}, &out)
	if err != nil {
		return out, &transportError{cause: err.Error()}
	}
	return out, nil
}

type transportError struct {
	cause string
}

func (e *transportError) Error() string { return e.cause }

type hostStreamResponse struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	StreamID   string      `json:"stream_id"`
}

type hostReadResponse struct {
	Payload []byte `json:"payload"`
	Error   string `json:"error"`
	Done    bool   `json:"done"`
}

func transportFailure(err error) error {
	if err == nil {
		return pluginabi.NewError("transport_error", "OpenCode Go upstream transport failed", http.StatusServiceUnavailable)
	}
	var detail *pluginabi.Error
	if errors.As(err, &detail) {
		return detail
	}
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "context canceled"),
		strings.Contains(text, "client closed"),
		strings.Contains(text, "client disconnected"),
		strings.Contains(text, "broken pipe"):
		return pluginabi.NewError("client_closed", "the caller closed the request before OpenCode Go answered", 499)
	case strings.Contains(text, "deadline exceeded"),
		strings.Contains(text, "timeout"),
		strings.Contains(text, "timed out"):
		return pluginabi.NewError("upstream_timeout", "OpenCode Go did not answer within the host time limit", http.StatusGatewayTimeout)
	case strings.Contains(text, "connection reset"),
		strings.Contains(text, "connection refused"),
		strings.Contains(text, "no such host"),
		strings.Contains(text, "temporary failure in name resolution"),
		strings.Contains(text, "network is unreachable"):
		return pluginabi.NewError(pluginabi.ErrorCodeTransientTransport, "OpenCode Go transport failed before an HTTP answer; another credential may retry the request", http.StatusBadGateway)
	default:
		return pluginabi.NewError("transport_error", "OpenCode Go upstream transport failed", http.StatusServiceUnavailable)
	}
}

func readHostStream(id string) (hostReadResponse, error) {
	var response hostReadResponse
	if err := hostRPC("host.http.stream_read", map[string]any{"stream_id": id}, &response); err != nil {
		return response, &transportError{cause: err.Error()}
	}
	if response.Error != "" {
		return response, &transportError{cause: response.Error}
	}
	return response, nil
}

func closeHostStream(id string) {
	_ = hostRPC("host.http.stream_close", map[string]any{"stream_id": id}, nil)
}

func emitStreamChunk(id string, payload []byte) error {
	return hostRPC("host.stream.emit", map[string]any{"stream_id": id, "payload": payload}, nil)
}

func closeStream(id, message string) {
	_ = hostRPC("host.stream.close", map[string]any{"stream_id": id, "error": message}, nil)
}

func closeStreamWithError(id, message string, err error) {
	var detail *pluginabi.Error
	if errors.As(err, &detail) {
		_ = hostRPC("host.stream.close", map[string]any{"stream_id": id, "error": message, "error_detail": detail}, nil)
		return
	}
	closeStream(id, message)
}

var openHTTPStream = func(callbackID string, request pluginapi.HTTPRequest) (hostStreamResponse, error) {
	var response hostStreamResponse
	err := hostRPC("host.http.do_stream", map[string]any{
		"host_callback_id": callbackID,
		"request":          request,
	}, &response)
	return response, err
}

var (
	readStreamChunk     = readHostStream
	emitStreamFrame     = emitStreamChunk
	closeHostStreamWith = closeStreamWithError
	closeHTTPStream     = closeHostStream
	pumpFinished        func(source string)
)

func readWholeStream(id string) ([]byte, error) {
	defer closeHostStream(id)
	var out []byte
	for {
		chunk, err := readStreamChunk(id)
		if err != nil {
			return nil, err
		}
		out = append(out, chunk.Payload...)
		if len(out) > 1<<20 {
			return nil, errors.New("OpenCode Go error body too large")
		}
		if chunk.Done {
			return out, nil
		}
	}
}

func upstreamMessage(body []byte) (code, message, kind string) {
	var payload struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    any    `json:"code"`
		} `json:"error"`
		Type    string          `json:"type"`
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		message = strings.TrimSpace(payload.Message)
		if len(payload.Code) > 0 {
			var s string
			if json.Unmarshal(payload.Code, &s) == nil {
				code = strings.TrimSpace(s)
			} else {
				var n json.Number
				if json.Unmarshal(payload.Code, &n) == nil {
					code = n.String()
				}
			}
		}
		if payload.Error != nil {
			kind = strings.TrimSpace(payload.Error.Type)
			if strings.TrimSpace(payload.Error.Message) != "" {
				message = strings.TrimSpace(payload.Error.Message)
			}
			switch value := payload.Error.Code.(type) {
			case string:
				if value != "" {
					code = value
				}
			case float64:
				code = fmt.Sprintf("%.0f", value)
			}
		}
		if kind == "" {
			kind = strings.TrimSpace(payload.Type)
		}
	}
	if len(message) > 240 {
		message = message[:240]
	}
	return code, message, kind
}

func classifyUpstream(status int, headers http.Header, body []byte) error {
	code, message, kind := upstreamMessage(body)
	lower := strings.ToLower(message + " " + kind + " " + code)
	effective := status
	if effective == 0 {
		switch {
		case strings.Contains(lower, "rate_limit"), strings.Contains(lower, "too many requests"), code == "429":
			effective = http.StatusTooManyRequests
		case strings.Contains(lower, "unauthorized"), strings.Contains(lower, "authentication"), code == "401":
			effective = http.StatusUnauthorized
		case strings.Contains(lower, "entitlement"), strings.Contains(lower, "subscription required"), code == "403":
			effective = http.StatusForbidden
		case strings.Contains(lower, "not found"), code == "404":
			effective = http.StatusNotFound
		}
	}
	suffix := ""
	if message != "" {
		suffix = ": " + message
	}
	switch {
	case effective == http.StatusUnauthorized:
		return pluginabi.NewError("reauth_required", "OpenCode Go sign-in is no longer accepted; sign in again", http.StatusUnauthorized)
	case effective == http.StatusPaymentRequired:
		return pluginabi.NewError("payment_required", "OpenCode Go requires an active subscription", effective)
	case effective == http.StatusForbidden:
		if strings.Contains(lower, "subscription") || strings.Contains(lower, "entitlement") {
			return pluginabi.NewError("subscription_required", "OpenCode Go subscription is required or unavailable"+suffix, effective)
		}
		return pluginabi.NewError("forbidden", "OpenCode Go refused this request"+suffix, effective)
	case effective == http.StatusTooManyRequests:
		err := pluginabi.NewError("rate_limited", "OpenCode Go is limiting this request"+suffix, effective)
		err.RetryAfterSeconds = retryAfterSeconds(headers, time.Now())
		err.CredentialScoped = strings.Contains(lower, "allowance") || strings.Contains(lower, "usage limit") || strings.Contains(lower, "subscription")
		return err
	case effective == http.StatusNotFound:
		return pluginabi.NewError("not_found", "OpenCode Go model or endpoint was not found"+suffix, effective)
	case effective >= 500:
		return pluginabi.NewError("upstream_error", "OpenCode Go upstream is temporarily unavailable", http.StatusBadGateway)
	case effective >= 400:
		return pluginabi.NewError("invalid_request", "OpenCode Go refused the request"+suffix, effective)
	default:
		return pluginabi.NewError("upstream_error", "OpenCode Go returned an unexpected response", http.StatusBadGateway)
	}
}

func retryAfterSeconds(headers http.Header, now time.Time) int {
	if headers == nil {
		return 0
	}
	value := strings.TrimSpace(headers.Get("Retry-After"))
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return seconds
	}
	if at, err := http.ParseTime(value); err == nil {
		wait := at.Sub(now)
		if wait <= 0 {
			return 0
		}
		if seconds := int(wait / time.Second); seconds > 0 {
			return seconds
		}
		return 1
	}
	return 0
}

func countTokens() (pluginapi.ExecutorResponse, error) {
	return pluginapi.ExecutorResponse{}, pluginabi.NewError("not_supported", "OpenCode Go exposes no verified token-count endpoint", http.StatusNotImplemented)
}

func httpRequest(req pluginapi.ExecutorHTTPRequest, sender httpSender) (pluginapi.ExecutorHTTPResponse, error) {
	if normalizeProvider(req.AuthProvider) == "" && req.AuthProvider != "" {
		return pluginapi.ExecutorHTTPResponse{}, pluginabi.NewError("invalid_auth", "invalid OpenCode Go credential", http.StatusUnauthorized)
	}
	c, err := readCredential(req.StorageJSON)
	if err != nil || c.Token() == "" {
		return pluginapi.ExecutorHTTPResponse{}, pluginabi.NewError("invalid_auth", "invalid OpenCode Go credential", http.StatusUnauthorized)
	}
	headers := req.Headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	cfg := getConfig()
	base, target := parseHTTPSURL(cfg.BaseURL), parseHTTPSURL(req.URL)
	if !sameHTTPSOrigin(base, target) || !cleanEndpointPath(target) ||
		(target.Path != base.Path && !strings.HasPrefix(target.Path, base.Path+"/")) {
		return pluginapi.ExecutorHTTPResponse{}, pluginabi.NewError(pluginabi.ErrorCodeRequestScoped, "OpenCode Go HTTP requests must stay within the configured inference HTTPS endpoint", http.StatusBadRequest)
	}
	if headers.Get("Authorization") == "" {
		headers.Set("Authorization", "Bearer "+c.Token())
	}
	if c.OrgID != "" && headers.Get("x-opencode-org-id") == "" {
		headers.Set("x-opencode-org-id", c.OrgID)
	}
	if headers.Get("x-opencode-session") == "" {
		headers.Set("x-opencode-session", cfg.SessionID)
	}
	headers.Set("User-Agent", cfg.UserAgent)
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  req.Method,
		URL:     target.String(),
		Headers: headers,
		Body:    req.Body,
	})
	if err != nil {
		return pluginapi.ExecutorHTTPResponse{}, transportFailure(err)
	}
	return pluginapi.ExecutorHTTPResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Headers,
		Body:       resp.Body,
	}, nil
}

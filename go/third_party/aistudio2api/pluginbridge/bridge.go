// Package pluginbridge exposes the vendored AI Studio CPA plugin through a
// JSON-only API so the combined OMC Free Tier plugin can embed it without
// importing its internal packages.
package pluginbridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Mag1cFall/AIStudio2API/internal/cpa"
	"github.com/Mag1cFall/AIStudio2API/internal/pluginabi"
	"github.com/Mag1cFall/AIStudio2API/internal/pluginapi"
)

// HostCall executes one host RPC method and returns the raw CPA response
// envelope expected by the embedded plugin.
type HostCall func(method string, payload []byte) ([]byte, error)

// RPCError is the transport-neutral form of an AI Studio plugin error.
type RPCError struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	Retryable         bool   `json:"retryable,omitempty"`
	HTTPStatus        int    `json:"http_status,omitempty"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// Bridge wraps a single AI Studio plugin instance.
type Bridge struct {
	plugin *cpa.Plugin
}

// New creates a bridge whose host callbacks return raw CPA envelopes.
func New(hostCall HostCall) *Bridge {
	var fn cpa.HostCallFunc
	if hostCall != nil {
		fn = func(method string, payload []byte) ([]byte, error) {
			return hostCall(method, payload)
		}
	}
	return &Bridge{plugin: cpa.NewPlugin(fn)}
}

func rpcError(err error) error {
	var detail *pluginabi.Error
	if errors.As(err, &detail) && detail != nil {
		return &RPCError{
			Code:              detail.Code,
			Message:           detail.Message,
			Retryable:         detail.Retryable,
			HTTPStatus:        detail.HTTPStatus,
			RetryAfterSeconds: detail.RetryAfterSeconds,
		}
	}
	return &RPCError{Code: "plugin_error", Message: err.Error()}
}

// Handle calls one plugin RPC method and returns its JSON-encoded result.
func (b *Bridge) Handle(method string, raw []byte) (result json.RawMessage, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = nil
			err = &RPCError{
				Code:       "plugin_panic",
				Message:    fmt.Sprintf("panic in AI Studio %s", method),
				HTTPStatus: http.StatusInternalServerError,
			}
		}
	}()
	value, err := b.plugin.HandleMethod(method, raw)
	if err != nil {
		return nil, rpcError(err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, &RPCError{
			Code:       "serialization_error",
			Message:    "could not encode AI Studio result",
			HTTPStatus: http.StatusInternalServerError,
		}
	}
	return encoded, nil
}

// StaticModels returns the shipped bootstrap catalogue without starting the
// runtime or touching account state.
func StaticModels(enableAssistant, searchAliases bool, hideModels string) (json.RawMessage, error) {
	response := pluginapi.ModelResponse{
		Provider: cpa.ProviderID,
		Models:   cpa.StaticFallbackModels(enableAssistant, searchAliases, hideModels),
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return nil, &RPCError{
			Code:       "serialization_error",
			Message:    "could not encode AI Studio models",
			HTTPStatus: http.StatusInternalServerError,
		}
	}
	return encoded, nil
}

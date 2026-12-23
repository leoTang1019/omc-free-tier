package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

func TestAggregateStreamRequiresCompletionMarker(t *testing.T) {
	reply := upstreamResponse{model: "glm-5.3"}
	// Partial content followed by EOF without finish_reason or [DONE] is not a complete answer.
	payload, _, err := reply.aggregateStream([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n"))
	var detail *pluginabi.Error
	if payload != nil || !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeStreamTruncated || detail.HTTPStatus != 502 {
		t.Fatalf("cut aggregate: payload=%s err=%#v", payload, err)
	}

	// finish_reason alone is a valid completion marker.
	payload, _, err = reply.aggregateStream([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n"))
	if err != nil || !strings.Contains(string(payload), `"finish_reason":"stop"`) {
		t.Fatalf("finish-only aggregate: %s %v", payload, err)
	}
	// [DONE] alone also marks completion for a non-zero answer.
	payload, _, err = reply.aggregateStream([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	if err != nil || !strings.Contains(string(payload), "ok") {
		t.Fatalf("[DONE] aggregate: %s %v", payload, err)
	}

	// finish_reason=length with no visible/reasoning/tool output is request-scoped, not account-penalizing.
	_, _, err = reply.aggregateStream([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n"))
	if !errors.As(err, &detail) || detail.Code != pluginabi.ErrorCodeRequestScoped || detail.HTTPStatus != 502 || !strings.Contains(detail.Message, "max_tokens") {
		t.Fatalf("zero-output length aggregate: %#v", err)
	}
}

func TestStreamPumpClosesCutStreamsWithStreamTruncated(t *testing.T) {
	oldRead, oldEmit, oldClose := readStreamChunk, emitStreamFrame, closeHostStreamWith
	defer func() {
		readStreamChunk, emitStreamFrame, closeHostStreamWith = oldRead, oldEmit, oldClose
	}()
	for _, tc := range []struct {
		name    string
		payload string
		wantErr string
	}{
		{"cut after content", `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n", pluginabi.ErrorCodeStreamTruncated},
		{"role frame then eof is not terminal", `data: {"choices":[{"delta":{"role":"assistant"}}]}` + "\n\n", pluginabi.ErrorCodeStreamTruncated},
		{"clean finish reason", `data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}` + "\n\n", ""},
		{"clean DONE marker", `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\ndata: [DONE]\n\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := tc.payload
			readStreamChunk = func(string) (hostReadResponse, error) {
				if pending != "" {
					part := pending
					pending = ""
					return hostReadResponse{Payload: []byte(part), Done: false}, nil
				}
				return hostReadResponse{Done: true}, nil
			}
			emitted := 0
			emitStreamFrame = func(string, []byte, []usageMeasurement) error { emitted++; return nil }
			var closedErr error
			closeCalls := 0
			closeHostStreamWith = func(_, _ string, err error) { closeCalls++; closedErr = err }
			p := streamPump{source: "src", target: "dst", reply: upstreamResponse{status: 200}}
			frames, err := p.first()
			if err != nil {
				t.Fatalf("first(): %v", err)
			}
			if p.deliver(frames) {
				p.run()
			}
			if tc.wantErr == "" {
				if closeCalls != 0 || emitted == 0 {
					t.Fatalf("clean stream closed with error: calls=%d emitted=%d err=%v", closeCalls, emitted, closedErr)
				}
				return
			}
			var detail *pluginabi.Error
			if closeCalls != 1 || !errors.As(closedErr, &detail) || detail.Code != tc.wantErr || emitted == 0 {
				t.Fatalf("cut stream close: calls=%d emitted=%d err=%#v", closeCalls, emitted, closedErr)
			}
		})
	}
}

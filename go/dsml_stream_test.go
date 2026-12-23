package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func testDSMLParam(name, val string, isString bool) string {
	open := "<" + markupPipe + "DSML" + markupPipe + ` parameter name="` + name + `"`
	if isString {
		open += ` string="true"`
	}
	return open + ">" + val + markupParamClose
}

func testDSMLBlock(toolName, paramBody string) string {
	invokeOpen := "<" + markupPipe + "DSML" + markupPipe + ` invoke name="` + toolName + `">`
	return markupOpen + "\n" + invokeOpen + "\n" + paramBody + "\n" + markupInvokeClose + "\n" + markupClose
}

type pumpCollectResult struct {
	content      string
	reasoning    string
	finishReason []string
	toolFrames   int
	lastCallPos  int
	finishPos    []int
	calls        map[int]map[string]string
	creditValues []float64
	closedErr    error
}

func runSyncPump(t *testing.T, sse string, sliceSize int, reply upstreamResponse) pumpCollectResult {
	t.Helper()
	oldRead, oldEmit, oldClose := readStreamChunk, emitStreamFrame, closeHostStreamWith
	defer func() {
		readStreamChunk, emitStreamFrame, closeHostStreamWith = oldRead, oldEmit, oldClose
	}()
	left := sse
	readStreamChunk = func(string) (hostReadResponse, error) {
		if left == "" {
			return hostReadResponse{Done: true}, nil
		}
		n := sliceSize
		if n > len(left) {
			n = len(left)
		}
		part := left[:n]
		left = left[n:]
		return hostReadResponse{Payload: []byte(part), Done: left == ""}, nil
	}
	res := pumpCollectResult{lastCallPos: -1, calls: map[int]map[string]string{}}
	var frames [][]byte
	emitStreamFrame = func(_ string, payload []byte, m []usageMeasurement) error {
		if len(m) > 0 && m[0].Value != nil {
			res.creditValues = append(res.creditValues, *m[0].Value)
		}
		if len(payload) == 0 {
			return nil
		}
		frames = append(frames, payload)
		return nil
	}
	closeHostStreamWith = func(_, _ string, err error) { res.closedErr = err }

	p := &streamPump{source: "src", target: "dst", reply: reply}
	initial, err := p.first()
	if err != nil {
		t.Fatalf("pump first: %v", err)
	}
	if p.deliver(initial) {
		p.run()
	}
	if res.closedErr != nil {
		t.Fatalf("pump closed with error: %v", res.closedErr)
	}
	for pos, raw := range frames {
		trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "data:"))
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    *int `json:"index"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(trimmed), &chunk); err != nil {
			t.Fatalf("emitted frame not JSON: %q (%v)", raw, err)
		}
		for _, ch := range chunk.Choices {
			res.content += ch.Delta.Content
			res.reasoning += ch.Delta.ReasoningContent
			if len(ch.Delta.ToolCalls) > 0 {
				res.toolFrames++
				res.lastCallPos = pos
			}
			for _, tc := range ch.Delta.ToolCalls {
				idx := 0
				if tc.Index != nil {
					idx = *tc.Index
				}
				entry := res.calls[idx]
				if entry == nil {
					entry = map[string]string{}
					res.calls[idx] = entry
				}
				if tc.Function.Name != "" {
					entry["name"] = tc.Function.Name
				}
				entry["args"] += tc.Function.Arguments
			}
			if ch.FinishReason != "" {
				res.finishReason = append(res.finishReason, ch.FinishReason)
				res.finishPos = append(res.finishPos, pos)
			}
		}
	}
	return res
}

func sseDataLines(payloads ...string) string {
	var b strings.Builder
	for _, p := range payloads {
		b.WriteString("data: ")
		b.WriteString(p)
		b.WriteString("\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func TestStreamAndBufferedThinkTagLeakMatch(t *testing.T) {
	// hy4-style inline <think:SUF> split across hostile chunk boundaries.
	chunks := []string{
		`{"id":"c1","model":"hy4","choices":[{"index":0,"delta":{"content":"<think:612"}}]}`,
		`{"id":"c1","model":"hy4","choices":[{"index":0,"delta":{"content":"4abc>secret "}}]}`,
		`{"id":"c1","model":"hy4","choices":[{"index":0,"delta":{"content":"thought</think:6124abc>Visible "}}]}`,
		`{"id":"c1","model":"hy4","choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}]}`,
	}
	sse := sseDataLines(chunks...)
	got := runSyncPump(t, sse, 7, upstreamResponse{model: "hy4", status: 200})
	if got.content != "Visible answer" || got.reasoning != "secret thought" {
		t.Fatalf("stream think split: content=%q reasoning=%q", got.content, got.reasoning)
	}
	if len(got.finishReason) != 1 || got.finishReason[0] != "stop" {
		t.Fatalf("finish reasons = %v", got.finishReason)
	}

	buffered, _, err := (upstreamResponse{model: "hy4", status: 200}).aggregateStream([]byte(sse))
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	var msg struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(buffered, &msg) != nil || len(msg.Choices) != 1 {
		t.Fatalf("buffered JSON: %s", buffered)
	}
	if msg.Choices[0].Message.Content != got.content || msg.Choices[0].Message.ReasoningContent != got.reasoning {
		t.Fatalf("buffered vs stream mismatch: %+v vs %q/%q", msg.Choices[0].Message, got.content, got.reasoning)
	}

	// Prose mentioning tags mid-sentence must remain untouched.
	plain := "We discuss <think:abc> inline as text"
	think, body := splitThinkTags(plain)
	if think != "" || body != plain {
		t.Fatalf("mid-prose tag rewritten: think=%q body=%q", think, body)
	}
}

func TestStreamingDSMLOptInConversion(t *testing.T) {
	block := testDSMLBlock("exec_command", testDSMLParam("cmd", "ls -la", true))
	sse := sseDataLines(
		`{"id":"c1","model":"deepseek","choices":[{"index":0,"delta":{"content":"Let me check. "}}]}`,
		fmt.Sprintf(`{"id":"c1","model":"deepseek","choices":[{"index":0,"delta":{"content":%s}}]}`, mustJSONString(block[:len(block)/3])),
		fmt.Sprintf(`{"id":"c1","model":"deepseek","choices":[{"index":0,"delta":{"content":%s}}]}`, mustJSONString(block[len(block)/3:len(block)*2/3])),
		fmt.Sprintf(`{"id":"c1","model":"deepseek","choices":[{"index":0,"delta":{"content":%s}}]}`, mustJSONString(block[len(block)*2/3:])),
		`{"id":"c1","model":"deepseek","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13,"credit":0.25}}`,
	)
	got := runSyncPump(t, sse, 37, upstreamResponse{model: "deepseek", status: 200, markupRepair: true, toolAllowlist: map[string]bool{"exec_command": true}})
	if got.content != "Let me check. " || strings.Contains(got.content, "DSML") {
		t.Fatalf("content after repair = %q", got.content)
	}
	if len(got.calls) != 1 {
		t.Fatalf("repaired calls = %#v", got.calls)
	}
	call := got.calls[0]
	if call["name"] != "exec_command" {
		t.Fatalf("call name = %q", call["name"])
	}
	var args map[string]any
	if json.Unmarshal([]byte(call["args"]), &args) != nil || args["cmd"] != "ls -la" {
		t.Fatalf("call args = %q", call["args"])
	}
	if len(got.finishReason) != 1 || got.finishReason[0] != "tool_calls" {
		t.Fatalf("finish reasons = %v, want single tool_calls", got.finishReason)
	}
	if len(got.finishPos) != 1 || got.finishPos[0] <= got.lastCallPos {
		t.Fatalf("finish frame emitted before tool call: finishPos=%v lastCallPos=%d", got.finishPos, got.lastCallPos)
	}
	if len(got.creditValues) != 1 || got.creditValues[0] != 0.25 {
		t.Fatalf("credit measurements emitted %v times/values, want once 0.25", got.creditValues)
	}

	// Default off: markup stays plain content.
	off := runSyncPump(t, sse, 41, upstreamResponse{model: "deepseek", status: 200})
	if !strings.Contains(off.content, "DSML") || len(off.calls) != 0 {
		t.Fatalf("markup converted while feature disabled: %+v", off)
	}
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestDSMLHardRulesAndNegativeShapes(t *testing.T) {
	block := testDSMLBlock("exec_command", testDSMLParam("cmd", "pwd", true))
	allowed := map[string]bool{"exec_command": true}

	runAgg := func(finish, content string, extraMessageTool bool, allow map[string]bool) map[string]any {
		chunkMap := map[string]any{
			"id": "x", "model": "deepseek",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": content}, "finish_reason": finish}},
		}
		chunkBytes := mustJSONBytes(chunkMap)
		reply := upstreamResponse{model: "deepseek", status: 200, markupRepair: true, toolAllowlist: allow}
		payload, _, err := reply.aggregateStream([]byte("data: " + string(chunkBytes) + "\n\ndata: [DONE]\n\n"))
		if err != nil {
			t.Fatalf("aggregateStream: %v", err)
		}
		if extraMessageTool {
			// Rebuild via real structured tool delta path to test non-overwrite rule.
			toolChunk := mustJSONBytes(map[string]any{
				"id": "x", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"tool_calls": []any{map[string]any{"index": 0, "id": "real1", "type": "function", "function": map[string]any{"name": "exec_command", "arguments": "{}"}}},
				}}},
			})
			finChunk := mustJSONBytes(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}}})
			full := "data: " + string(toolChunk) + "\n\ndata: " + string(chunkBytes) + "\n\ndata: " + string(finChunk) + "\n\n"
			payload, _, err = reply.aggregateStream([]byte(full))
			if err != nil {
				t.Fatalf("aggregateStream with real tool: %v", err)
			}
		}
		var parsed map[string]any
		if json.Unmarshal(payload, &parsed) != nil {
			t.Fatalf("bad output JSON: %s", payload)
		}
		return parsed
	}

	// Non-stream normal stop converts (allowlist nil exercises weak identifier mode).
	out := runAgg("stop", block, false, nil)
	choice := out["choices"].([]any)[0].(map[string]any)
	if choice["finish_reason"] != "tool_calls" {
		t.Fatalf("weak mode stop not converted: %#v", out)
	}
	// length is never interpreted as tool markup.
	out = runAgg("length", block, false, allowed)
	choice = out["choices"].([]any)[0].(map[string]any)
	if choice["finish_reason"] != "length" || choice["message"].(map[string]any)["tool_calls"] != nil {
		t.Fatalf("length output was converted: %#v", choice)
	}
	// Disallowed tool name is returned verbatim.
	badName := testDSMLBlock("unlisted_tool", testDSMLParam("cmd", "id", true))
	out = runAgg("stop", badName, false, allowed)
	choice = out["choices"].([]any)[0].(map[string]any)
	m := choice["message"].(map[string]any)
	if m["tool_calls"] != nil || m["content"] != badName {
		t.Fatalf("disallowed tool block was altered: %#v", m)
	}
	// Weak mode rejects placeholder names with non-identifier characters.
	badPlaceholder := testDSMLBlock("<tool_name>", testDSMLParam("x", "1", false))
	out = runAgg("stop", badPlaceholder, false, nil)
	choice = out["choices"].([]any)[0].(map[string]any)
	if choice["message"].(map[string]any)["tool_calls"] != nil {
		t.Fatal("placeholder tool name converted under weak rules")
	}
	// Structured tool calls win over markup text in the same response.
	out = runAgg("stop", block, true, allowed)
	choice = out["choices"].([]any)[0].(map[string]any)
	m = choice["message"].(map[string]any)
	if m["content"] != block || len(m["tool_calls"].([]any)) != 1 || m["tool_calls"].([]any)[0].(map[string]any)["id"] != "real1" {
		t.Fatalf("structured tool_calls were overwritten: %#v", m)
	}
	// Unclosed block never swallows bytes.
	unclosed := markupOpen + "\npartial invoke"
	out = runAgg("stop", unclosed, false, allowed)
	m = out["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if m["content"] != unclosed || m["tool_calls"] != nil {
		t.Fatalf("unclosed block lost bytes: %#v", m)
	}
}

func mustJSONBytes(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestStreamingRealToolCallsDisableMarkupConversion(t *testing.T) {
	realTool := `{"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"real1","type":"function","function":{"name":"exec_command","arguments":"{}"}}]}}]}`
	block := testDSMLBlock("exec_command", testDSMLParam("cmd", "whoami", true))
	laterMarkup := fmt.Sprintf(`{"id":"c1","choices":[{"index":0,"delta":{"content":%s},"finish_reason":"stop"}]}`, mustJSONString(block))
	sse := sseDataLines(realTool, laterMarkup)
	got := runSyncPump(t, sse, 23, upstreamResponse{model: "deepseek", status: 200, markupRepair: true, toolAllowlist: map[string]bool{"exec_command": true}})
	if len(got.calls) != 1 || got.calls[0]["name"] != "exec_command" || got.calls[0]["args"] != "{}" {
		t.Fatalf("real tool calls corrupted: %#v", got.calls)
	}
	if !strings.Contains(got.content, "DSML") {
		t.Fatalf("markup text was not passed through after real tool calls: %q", got.content)
	}
	if got.finishReason[len(got.finishReason)-1] != "stop" && got.finishReason[len(got.finishReason)-1] != "tool_calls" {
		t.Fatalf("unexpected finish reasons: %v", got.finishReason)
	}
}

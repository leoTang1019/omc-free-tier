package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

const miniMaxCodeDefaultMaxTokens int64 = 8192

func miniMaxCodeTextFromContent(raw any) string {
	switch value := raw.(type) {
	case string:
		return value
	case []any:
		var builder strings.Builder
		for _, item := range value {
			if text, ok := item.(string); ok {
				builder.WriteString(text)
				continue
			}
			part := miniMaxCodeAsMap(item)
			if part == nil {
				continue
			}
			kind := strings.ToLower(miniMaxCodeAsString(part["type"]))
			if kind == "" || kind == "text" || kind == "input_text" {
				builder.WriteString(miniMaxCodeRawString(part["text"]))
			}
		}
		return builder.String()
	case map[string]any:
		return miniMaxCodeRawString(value["text"])
	}
	return ""
}

func miniMaxCodeImageBlockFromURL(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(raw), "data:") {
		rest := raw[len("data:"):]
		comma := strings.Index(rest, ",")
		if comma < 0 {
			return nil
		}
		meta := rest[:comma]
		data := rest[comma+1:]
		if !strings.Contains(strings.ToLower(meta), ";base64") || data == "" {
			return nil
		}
		mediaType := meta
		if semi := strings.Index(mediaType, ";"); semi >= 0 {
			mediaType = mediaType[:semi]
		}
		if mediaType == "" {
			mediaType = "image/png"
		}
		return map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": mediaType,
				"data":       data,
			},
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return nil
	}
	return map[string]any{
		"type": "image",
		"source": map[string]any{
			"type": "url",
			"url":  parsed.String(),
		},
	}
}

func miniMaxCodeContentBlocks(raw any) []any {
	blocks := make([]any, 0)
	appendPart := func(part map[string]any) {
		if part == nil {
			return
		}
		kind := strings.ToLower(miniMaxCodeAsString(part["type"]))
		switch kind {
		case "text", "input_text":
			blocks = append(blocks, map[string]any{"type": "text", "text": miniMaxCodeRawString(part["text"])})
		case "image_url", "input_image":
			var imageURL string
			switch value := part["image_url"].(type) {
			case string:
				imageURL = value
			case map[string]any:
				imageURL = miniMaxCodeAsString(value["url"])
			}
			if imageURL == "" {
				imageURL = miniMaxCodeFirstString(part, "url", "image")
			}
			if image := miniMaxCodeImageBlockFromURL(imageURL); image != nil {
				blocks = append(blocks, image)
			}
		case "image":
			if source := miniMaxCodeNestedMap(part, "source"); source != nil {
				blocks = append(blocks, map[string]any{"type": "image", "source": source})
				return
			}
			if image := miniMaxCodeImageBlockFromURL(miniMaxCodeFirstString(part, "url", "image_url")); image != nil {
				blocks = append(blocks, image)
				return
			}
			if data := miniMaxCodeFirstString(part, "data"); data != "" {
				mediaType := firstNonEmpty(miniMaxCodeFirstString(part, "media_type", "mime_type"), "image/png")
				blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": mediaType, "data": data}})
			}
		default:
			if text, ok := part["text"].(string); ok {
				blocks = append(blocks, map[string]any{"type": "text", "text": text})
			}
		}
	}
	switch value := raw.(type) {
	case string:
		blocks = append(blocks, map[string]any{"type": "text", "text": value})
	case []any:
		for _, item := range value {
			if text, ok := item.(string); ok {
				blocks = append(blocks, map[string]any{"type": "text", "text": text})
				continue
			}
			appendPart(miniMaxCodeAsMap(item))
		}
	case map[string]any:
		appendPart(value)
	}
	return blocks
}

func miniMaxCodeAppendBlocks(messages []any, role string, blocks []any) []any {
	if len(blocks) == 0 {
		return messages
	}
	if len(messages) > 0 {
		if last, ok := messages[len(messages)-1].(map[string]any); ok && miniMaxCodeAsString(last["role"]) == role {
			existing, _ := last["content"].([]any)
			last["content"] = append(existing, blocks...)
			return messages
		}
	}
	return append(messages, map[string]any{"role": role, "content": blocks})
}

func miniMaxCodeToolInput(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]any{}
	}
	var input any
	if json.Unmarshal([]byte(raw), &input) != nil {
		return map[string]any{"_raw": raw}
	}
	if obj, ok := input.(map[string]any); ok && obj != nil {
		return obj
	}
	return map[string]any{"_value": input}
}

func miniMaxCodeToolsFromOpenAI(raw any) []any {
	tools, ok := raw.([]any)
	if !ok || len(tools) == 0 {
		return nil
	}
	out := make([]any, 0, len(tools))
	seen := make(map[string]struct{}, len(tools))
	for _, item := range tools {
		tool := miniMaxCodeAsMap(item)
		if tool == nil {
			continue
		}
		kind := strings.ToLower(miniMaxCodeAsString(tool["type"]))
		var (
			name        string
			description string
			schema      any
		)
		if fn := miniMaxCodeAsMap(tool["function"]); fn != nil {
			name = miniMaxCodeFirstString(fn, "name")
			description = miniMaxCodeFirstString(fn, "description")
			schema = fn["parameters"]
		} else if kind == "" || kind == "function" || kind == "custom" {
			name = miniMaxCodeFirstString(tool, "name")
			description = miniMaxCodeFirstString(tool, "description")
			schema = tool["input_schema"]
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if _, ok := schema.(map[string]any); !ok {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		entry := map[string]any{"name": name, "input_schema": schema}
		if description != "" {
			entry["description"] = description
		}
		out = append(out, entry)
	}
	return out
}

func miniMaxCodeToolChoiceFromOpenAI(raw any, hasTools bool) map[string]any {
	if !hasTools {
		return nil
	}
	if raw == nil {
		return map[string]any{"type": "auto"}
	}
	if choice, ok := raw.(string); ok {
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "", "auto":
			return map[string]any{"type": "auto"}
		case "none":
			return map[string]any{"type": "none"}
		case "required", "any":
			return map[string]any{"type": "any"}
		}
		return nil
	}
	obj := miniMaxCodeAsMap(raw)
	if obj == nil {
		return nil
	}
	kind := strings.ToLower(miniMaxCodeAsString(obj["type"]))
	switch kind {
	case "auto", "any", "none":
		return map[string]any{"type": kind}
	case "tool":
		name := miniMaxCodeFirstString(obj, "name")
		if name != "" {
			return map[string]any{"type": "tool", "name": name}
		}
	case "function":
		if fn := miniMaxCodeAsMap(obj["function"]); fn != nil {
			if name := miniMaxCodeFirstString(fn, "name"); name != "" {
				return map[string]any{"type": "tool", "name": name}
			}
		}
	}
	return nil
}

func miniMaxCodeMaxTokens(chat map[string]any) int64 {
	for _, key := range []string{"max_tokens", "max_completion_tokens"} {
		if value, ok := miniMaxCodeAsNumber(chat[key]); ok && value > 0 {
			if value > 1_000_000 {
				value = 1_000_000
			}
			return int64(value)
		}
	}
	return miniMaxCodeDefaultMaxTokens
}

func miniMaxCodeStopSequences(raw any) []string {
	switch value := raw.(type) {
	case string:
		if strings.TrimSpace(value) != "" {
			return []string{value}
		}
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok && text != "" {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}

func miniMaxCodeEffortMode(raw string) (string, string) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "":
		return "", ""
	case "none", "off", "disabled", "false":
		return "off", ""
	case "on", "enabled", "true", "adaptive":
		return "on", ""
	case "default":
		return "", ""
	case "minimal", "min":
		return "effort", "low"
	case "low", "medium", "high", "xhigh", "max":
		return "effort", value
	case "x-high":
		return "effort", "xhigh"
	case "very-high", "very_high":
		return "effort", "max"
	default:
		return "effort", value
	}
}

func miniMaxCodeReasoningChoice(chat map[string]any) (string, string) {
	if raw, ok := chat["reasoning_effort"].(string); ok {
		if mode, effort := miniMaxCodeEffortMode(raw); mode != "" {
			return mode, effort
		}
	}
	switch value := chat["reasoning"].(type) {
	case string:
		if mode, effort := miniMaxCodeEffortMode(value); mode != "" {
			return mode, effort
		}
	case bool:
		if value {
			return "on", ""
		}
		return "off", ""
	case map[string]any:
		if enabled, ok := miniMaxCodeAsBool(value["enabled"]); ok && !enabled {
			return "off", ""
		}
		if effort := miniMaxCodeFirstString(value, "effort"); effort != "" {
			return miniMaxCodeEffortMode(effort)
		}
		if enabled, ok := miniMaxCodeAsBool(value["enabled"]); ok && enabled {
			return "on", ""
		}
	}
	if thinking := miniMaxCodeAsMap(chat["thinking"]); thinking != nil {
		kind := strings.ToLower(miniMaxCodeFirstString(thinking, "type"))
		switch kind {
		case "disabled", "off", "none":
			return "off", ""
		case "enabled", "adaptive", "on":
			if effort := miniMaxCodeFirstString(thinking, "effort"); effort != "" {
				return miniMaxCodeEffortMode(effort)
			}
			return "on", ""
		}
	}
	if output := miniMaxCodeAsMap(chat["output_config"]); output != nil {
		if effort := miniMaxCodeFirstString(output, "effort"); effort != "" {
			return miniMaxCodeEffortMode(effort)
		}
	}
	return "", ""
}

func miniMaxCodeFirstEffort(efforts []string) string {
	for _, effort := range efforts {
		lower := strings.ToLower(strings.TrimSpace(effort))
		if lower != "" && lower != "none" && lower != "off" && lower != "disabled" && lower != "default" {
			return effort
		}
	}
	return ""
}

func miniMaxCodeAllowedEffort(model miniMaxCodeModel, effort string) string {
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "" || effort == "none" || effort == "off" || effort == "disabled" || effort == "default" {
		return ""
	}
	if len(model.Efforts) > 0 {
		for _, candidate := range model.Efforts {
			if strings.ToLower(strings.TrimSpace(candidate)) == effort {
				return candidate
			}
		}
		return ""
	}
	key := strings.ToLower(model.Key)
	if strings.HasPrefix(key, "minimax-m3") || strings.HasPrefix(key, "minimax-m4") {
		return effort
	}
	return ""
}

func applyMiniMaxCodeReasoning(out map[string]any, chat map[string]any, model miniMaxCodeModel) {
	if !model.Reasoning && len(model.Efforts) == 0 {
		return
	}
	mode, effort := miniMaxCodeReasoningChoice(chat)
	switch mode {
	case "off":
		switch {
		case model.ZeroAllowed:
			out["thinking"] = map[string]any{"type": "disabled"}
		case len(model.Efforts) > 0:
			out["thinking"] = map[string]any{"type": "adaptive"}
			if lowest := miniMaxCodeFirstEffort(model.Efforts); lowest != "" {
				out["output_config"] = map[string]any{"effort": lowest}
			}
		case model.Reasoning:
			out["thinking"] = map[string]any{"type": "adaptive"}
		}
	case "on":
		out["thinking"] = map[string]any{"type": "adaptive"}
	case "effort":
		out["thinking"] = map[string]any{"type": "adaptive"}
		if allowed := miniMaxCodeAllowedEffort(model, effort); allowed != "" {
			out["output_config"] = map[string]any{"effort": allowed}
		}
	}
}

func miniMaxCodeRequestFromOpenAI(chat map[string]any, model miniMaxCodeModel, stream bool) (map[string]any, error) {
	rawMessages, ok := chat["messages"].([]any)
	if !ok || len(rawMessages) == 0 {
		return nil, errors.New("messages is required")
	}
	messages := make([]any, 0, len(rawMessages))
	var systemParts []string
	for _, raw := range rawMessages {
		message := miniMaxCodeAsMap(raw)
		if message == nil {
			continue
		}
		role := strings.ToLower(miniMaxCodeAsString(message["role"]))
		switch role {
		case "system", "developer":
			if text := miniMaxCodeTextFromContent(message["content"]); text != "" {
				systemParts = append(systemParts, text)
			}
		case "assistant":
			blocks := make([]any, 0, 4)
			if text := miniMaxCodeTextFromContent(message["content"]); text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": text})
			}
			if calls, ok := message["tool_calls"].([]any); ok {
				for _, rawCall := range calls {
					call := miniMaxCodeAsMap(rawCall)
					if call == nil {
						continue
					}
					fn := miniMaxCodeAsMap(call["function"])
					name := miniMaxCodeFirstString(fn, "name")
					if name == "" {
						continue
					}
					id := miniMaxCodeFirstString(call, "id")
					if id == "" {
						id = "toolu_" + randomID()[:12]
					}
					arguments := miniMaxCodeRawString(fn["arguments"])
					blocks = append(blocks, map[string]any{
						"type":  "tool_use",
						"id":    id,
						"name":  name,
						"input": miniMaxCodeToolInput(arguments),
					})
				}
			}
			if len(blocks) > 0 {
				messages = miniMaxCodeAppendBlocks(messages, "assistant", blocks)
			}
		case "tool", "function":
			id := firstNonEmpty(miniMaxCodeFirstString(message, "tool_call_id"), miniMaxCodeFirstString(message, "name"), "tool")
			result := map[string]any{
				"type":        "tool_result",
				"tool_use_id": id,
				"content":     miniMaxCodeTextFromContent(message["content"]),
			}
			if isError, ok := miniMaxCodeAsBool(message["is_error"]); ok && isError {
				result["is_error"] = true
			}
			messages = miniMaxCodeAppendBlocks(messages, "user", []any{result})
		default:
			blocks := miniMaxCodeContentBlocks(message["content"])
			if len(blocks) == 0 {
				blocks = []any{map[string]any{"type": "text", "text": ""}}
			}
			messages = miniMaxCodeAppendBlocks(messages, "user", blocks)
		}
	}
	if len(messages) == 0 {
		return nil, errors.New("messages is required")
	}
	out := map[string]any{
		"model":      model.Key,
		"max_tokens": miniMaxCodeMaxTokens(chat),
		"messages":   messages,
	}
	if len(systemParts) > 0 {
		out["system"] = strings.Join(systemParts, "\n\n")
	}
	if value, ok := miniMaxCodeAsNumber(chat["temperature"]); ok {
		out["temperature"] = value
	}
	if value, ok := miniMaxCodeAsNumber(chat["top_p"]); ok {
		out["top_p"] = value
	}
	if value, ok := miniMaxCodeAsNumber(chat["top_k"]); ok {
		out["top_k"] = value
	}
	if stops := miniMaxCodeStopSequences(chat["stop"]); len(stops) > 0 {
		out["stop_sequences"] = stops
	}
	if stream {
		out["stream"] = true
	}
	if tools := miniMaxCodeToolsFromOpenAI(chat["tools"]); len(tools) > 0 {
		out["tools"] = tools
		if choice := miniMaxCodeToolChoiceFromOpenAI(chat["tool_choice"], true); choice != nil {
			out["tool_choice"] = choice
		}
		if parallel, ok := miniMaxCodeAsBool(chat["parallel_tool_calls"]); ok && !parallel {
			if choice, ok := out["tool_choice"].(map[string]any); ok {
				choice["disable_parallel_tool_use"] = true
			}
		}
	}
	applyMiniMaxCodeReasoning(out, chat, model)
	return out, nil
}

func miniMaxCodeStopReason(reason string, hasTools bool) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "end_turn", "stop_sequence", "pause_turn":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	case "":
		if hasTools {
			return "tool_calls"
		}
		return "stop"
	default:
		return "stop"
	}
}

func miniMaxCodeUsageFromMap(usage map[string]any) map[string]any {
	input, _ := miniMaxCodeFirstNumber(usage, "input_tokens", "prompt_tokens")
	output, _ := miniMaxCodeFirstNumber(usage, "output_tokens", "completion_tokens")
	in := int64(input)
	out := int64(output)
	return map[string]any{
		"prompt_tokens":     in,
		"completion_tokens": out,
		"total_tokens":      in + out,
	}
}

func miniMaxCodeOpenAIFromAnthropic(body []byte, model string) ([]byte, error) {
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return nil, errors.New("MiniMax Code returned an invalid response")
	}
	if strings.EqualFold(miniMaxCodeFirstString(doc, "type"), "error") || miniMaxCodeAsMap(doc["error"]) != nil {
		return nil, errors.New("MiniMax Code returned an error response")
	}
	id := firstNonEmpty(miniMaxCodeFirstString(doc, "id"), "chatcmpl-"+randomID()[:24])
	if model == "" {
		model = miniMaxCodeFirstString(doc, "model")
	}
	var textParts, reasoningParts []string
	var toolCalls []any
	if content, ok := doc["content"].([]any); ok {
		for _, rawBlock := range content {
			block := miniMaxCodeAsMap(rawBlock)
			if block == nil {
				continue
			}
			switch strings.ToLower(miniMaxCodeFirstString(block, "type")) {
			case "text":
				if text := miniMaxCodeRawString(block["text"]); text != "" {
					textParts = append(textParts, text)
				}
			case "thinking":
				if text := miniMaxCodeRawString(block["thinking"]); text != "" {
					reasoningParts = append(reasoningParts, text)
				}
			case "tool_use":
				id := firstNonEmpty(miniMaxCodeFirstString(block, "id"), "call_"+randomID()[:12])
				name := miniMaxCodeFirstString(block, "name")
				if name == "" {
					name = "tool"
				}
				arguments, _ := json.Marshal(block["input"])
				if len(arguments) == 0 || string(arguments) == "null" {
					arguments = []byte("{}")
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   id,
					"type": "function",
					"function": map[string]any{
						"name":      name,
						"arguments": string(arguments),
					},
				})
			}
		}
	}
	message := map[string]any{"role": "assistant"}
	text := strings.Join(textParts, "")
	if text != "" {
		message["content"] = text
	} else if len(toolCalls) > 0 {
		message["content"] = nil
	} else {
		message["content"] = ""
	}
	if reasoning := strings.Join(reasoningParts, ""); reasoning != "" {
		message["reasoning_content"] = reasoning
	}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
	}
	finish := miniMaxCodeStopReason(miniMaxCodeFirstString(doc, "stop_reason"), len(toolCalls) > 0)
	out := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}},
	}
	if usage := miniMaxCodeAsMap(doc["usage"]); usage != nil {
		out["usage"] = miniMaxCodeUsageFromMap(usage)
	}
	return json.Marshal(out)
}

type miniMaxCodeStreamBlock struct {
	kind      string
	toolIndex int
}

type miniMaxCodeStreamConverter struct {
	credential   miniMaxCodeCredential
	id           string
	model        string
	created      int64
	roleSent     bool
	blocks       map[int]miniMaxCodeStreamBlock
	nextTool     int
	stopReason   string
	inputTokens  int64
	outputTokens int64
	usageSeen    bool
	answered     bool
	final        bool
}

func newMiniMaxCodeStreamConverter(model string, credential miniMaxCodeCredential) *miniMaxCodeStreamConverter {
	return &miniMaxCodeStreamConverter{
		credential: credential,
		id:         "chatcmpl-" + randomID()[:24],
		model:      model,
		created:    time.Now().Unix(),
		blocks:     map[int]miniMaxCodeStreamBlock{},
	}
}

func (c *miniMaxCodeStreamConverter) chunk(delta map[string]any, finish any, includeUsage bool) ([]byte, error) {
	out := map[string]any{
		"id":      c.id,
		"object":  "chat.completion.chunk",
		"created": c.created,
		"model":   c.model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
	}
	if includeUsage {
		out["usage"] = map[string]any{
			"prompt_tokens":     c.inputTokens,
			"completion_tokens": c.outputTokens,
			"total_tokens":      c.inputTokens + c.outputTokens,
		}
	}
	return json.Marshal(out)
}

func (c *miniMaxCodeStreamConverter) ensureRole() ([][]byte, error) {
	if c.roleSent {
		return nil, nil
	}
	c.roleSent = true
	raw, err := c.chunk(map[string]any{"role": "assistant", "content": ""}, nil, false)
	if err != nil {
		return nil, err
	}
	return [][]byte{raw}, nil
}

func (c *miniMaxCodeStreamConverter) captureUsage(usage map[string]any) {
	if usage == nil {
		return
	}
	if value, ok := miniMaxCodeFirstNumber(usage, "input_tokens", "prompt_tokens"); ok {
		c.inputTokens = int64(value)
		c.usageSeen = true
	}
	if value, ok := miniMaxCodeFirstNumber(usage, "output_tokens", "completion_tokens"); ok {
		c.outputTokens = int64(value)
		c.usageSeen = true
	}
}

func (c *miniMaxCodeStreamConverter) finalChunks() ([][]byte, error) {
	if c.final {
		return nil, nil
	}
	if !c.answered {
		return nil, pluginabi.NewError("upstream_error", "MiniMax Code ended without an answer", http.StatusBadGateway)
	}
	var out [][]byte
	if !c.roleSent {
		role, err := c.ensureRole()
		if err != nil {
			return nil, err
		}
		out = append(out, role...)
	}
	finish := miniMaxCodeStopReason(c.stopReason, c.nextTool > 0 && c.stopReason == "")
	raw, err := c.chunk(map[string]any{}, finish, c.usageSeen)
	if err != nil {
		return nil, err
	}
	c.final = true
	out = append(out, raw)
	return out, nil
}

func (c *miniMaxCodeStreamConverter) streamError(data []byte) error {
	info := parseMiniMaxCodeFailure(data)
	if !miniMaxCodeFailurePresent(info) {
		info = miniMaxCodeFailureInfo{Type: "upstream_error", Message: "MiniMax Code stream error"}
	}
	return miniMaxCodeClassifiedError(c.credential, 0, nil, info)
}

func (c *miniMaxCodeStreamConverter) appendDelta(delta map[string]any, finish any) ([][]byte, error) {
	role, err := c.ensureRole()
	if err != nil {
		return nil, err
	}
	raw, err := c.chunk(delta, finish, false)
	if err != nil {
		return nil, err
	}
	return append(role, raw), nil
}

func miniMaxCodeToolArguments(value any) string {
	if value == nil {
		return ""
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) == 0 || string(raw) == "null" || string(raw) == "{}" {
		return ""
	}
	return string(raw)
}

func (c *miniMaxCodeStreamConverter) processBlock(index int, block map[string]any, initial bool) ([][]byte, error) {
	if block == nil {
		return nil, nil
	}
	kind := strings.ToLower(miniMaxCodeFirstString(block, "type"))
	if initial {
		state := miniMaxCodeStreamBlock{kind: kind, toolIndex: -1}
		switch kind {
		case "tool_use":
			state.toolIndex = c.nextTool
			c.nextTool++
			c.blocks[index] = state
			toolID := firstNonEmpty(miniMaxCodeFirstString(block, "id"), fmt.Sprintf("toolu_%d", state.toolIndex))
			name := firstNonEmpty(miniMaxCodeFirstString(block, "name"), "tool")
			c.answered = true
			chunks, err := c.appendDelta(map[string]any{
				"tool_calls": []any{map[string]any{
					"index":    state.toolIndex,
					"id":       toolID,
					"type":     "function",
					"function": map[string]any{"name": name, "arguments": ""},
				}},
			}, nil)
			if err != nil {
				return nil, err
			}
			if arguments := miniMaxCodeToolArguments(block["input"]); arguments != "" {
				more, err := c.appendDelta(map[string]any{
					"tool_calls": []any{map[string]any{
						"index":    state.toolIndex,
						"function": map[string]any{"arguments": arguments},
					}},
				}, nil)
				if err != nil {
					return nil, err
				}
				chunks = append(chunks, more...)
			}
			return chunks, nil
		case "text":
			c.blocks[index] = state
			if text := miniMaxCodeRawString(block["text"]); text != "" {
				c.answered = true
				return c.appendDelta(map[string]any{"content": text}, nil)
			}
		case "thinking":
			c.blocks[index] = state
			if text := miniMaxCodeRawString(block["thinking"]); text != "" {
				c.answered = true
				return c.appendDelta(map[string]any{"reasoning_content": text}, nil)
			}
		}
		return nil, nil
	}
	deltaKind := kind
	if deltaKind == "text_delta" {
		if text := miniMaxCodeRawString(block["text"]); text != "" {
			c.answered = true
			return c.appendDelta(map[string]any{"content": text}, nil)
		}
		return nil, nil
	}
	if deltaKind == "thinking_delta" {
		if text := miniMaxCodeRawString(block["thinking"]); text != "" {
			c.answered = true
			return c.appendDelta(map[string]any{"reasoning_content": text}, nil)
		}
		return nil, nil
	}
	if deltaKind == "input_json_delta" {
		partial := miniMaxCodeFirstRawString(block, "partial_json", "partialJson")
		if partial == "" {
			return nil, nil
		}
		state := c.blocks[index]
		if state.toolIndex < 0 {
			state = miniMaxCodeStreamBlock{kind: "tool_use", toolIndex: c.nextTool}
			c.nextTool++
			c.blocks[index] = state
		}
		c.answered = true
		return c.appendDelta(map[string]any{
			"tool_calls": []any{map[string]any{
				"index":    state.toolIndex,
				"function": map[string]any{"arguments": partial},
			}},
		}, nil)
	}
	return nil, nil
}

func (c *miniMaxCodeStreamConverter) processJSON(data []byte) ([][]byte, error) {
	data = []byte(strings.TrimSpace(string(data)))
	if len(data) == 0 {
		return nil, nil
	}
	if string(data) == "[DONE]" {
		return c.finalChunks()
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil || doc == nil {
		return nil, pluginabi.NewError("upstream_error", "MiniMax Code stream event was invalid", http.StatusBadGateway)
	}
	eventType := strings.ToLower(miniMaxCodeFirstString(doc, "type"))
	if eventType == "error" || miniMaxCodeAsMap(doc["error"]) != nil {
		return nil, c.streamError(data)
	}
	switch eventType {
	case "message_start":
		message := miniMaxCodeAsMap(doc["message"])
		if message != nil {
			if id := miniMaxCodeFirstString(message, "id"); id != "" {
				c.id = id
			}
			if model := miniMaxCodeFirstString(message, "model"); model != "" {
				c.model = model
			}
			c.captureUsage(miniMaxCodeAsMap(message["usage"]))
		}
		return c.ensureRole()
	case "message":
		if id := miniMaxCodeFirstString(doc, "id"); id != "" {
			c.id = id
		}
		if model := miniMaxCodeFirstString(doc, "model"); model != "" {
			c.model = model
		}
		c.captureUsage(miniMaxCodeAsMap(doc["usage"]))
		var out [][]byte
		if content, ok := doc["content"].([]any); ok {
			for index, rawBlock := range content {
				block := miniMaxCodeAsMap(rawBlock)
				if block == nil {
					continue
				}
				kind := strings.ToLower(miniMaxCodeFirstString(block, "type"))
				switch kind {
				case "text":
					if text := miniMaxCodeRawString(block["text"]); text != "" {
						c.answered = true
						chunks, err := c.appendDelta(map[string]any{"content": text}, nil)
						if err != nil {
							return nil, err
						}
						out = append(out, chunks...)
					}
				case "thinking":
					if text := miniMaxCodeRawString(block["thinking"]); text != "" {
						c.answered = true
						chunks, err := c.appendDelta(map[string]any{"reasoning_content": text}, nil)
						if err != nil {
							return nil, err
						}
						out = append(out, chunks...)
					}
				case "tool_use":
					state := miniMaxCodeStreamBlock{kind: "tool_use", toolIndex: c.nextTool}
					c.nextTool++
					c.blocks[index] = state
					c.answered = true
					id := firstNonEmpty(miniMaxCodeFirstString(block, "id"), fmt.Sprintf("toolu_%d", state.toolIndex))
					name := firstNonEmpty(miniMaxCodeFirstString(block, "name"), "tool")
					chunks, err := c.appendDelta(map[string]any{
						"tool_calls": []any{map[string]any{
							"index":    state.toolIndex,
							"id":       id,
							"type":     "function",
							"function": map[string]any{"name": name, "arguments": ""},
						}},
					}, nil)
					if err != nil {
						return nil, err
					}
					out = append(out, chunks...)
					arguments, _ := json.Marshal(block["input"])
					if len(arguments) > 0 && string(arguments) != "null" {
						chunks, err := c.appendDelta(map[string]any{
							"tool_calls": []any{map[string]any{
								"index":    state.toolIndex,
								"function": map[string]any{"arguments": string(arguments)},
							}},
						}, nil)
						if err != nil {
							return nil, err
						}
						out = append(out, chunks...)
					}
				}
			}
		}
		c.stopReason = miniMaxCodeFirstString(doc, "stop_reason")
		c.answered = true
		tail, err := c.finalChunks()
		if err != nil {
			return nil, err
		}
		return append(out, tail...), nil
	case "content_block_start":
		index, _ := miniMaxCodeFirstNumber(doc, "index")
		return c.processBlock(int(index), miniMaxCodeAsMap(doc["content_block"]), true)
	case "content_block_delta":
		index, _ := miniMaxCodeFirstNumber(doc, "index")
		return c.processBlock(int(index), miniMaxCodeAsMap(doc["delta"]), false)
	case "message_delta":
		delta := miniMaxCodeAsMap(doc["delta"])
		if delta != nil {
			if reason := miniMaxCodeFirstString(delta, "stop_reason"); reason != "" {
				c.stopReason = reason
			}
		}
		c.captureUsage(miniMaxCodeAsMap(doc["usage"]))
		return nil, nil
	case "message_stop":
		c.answered = true
		return c.finalChunks()
	case "ping", "content_block_stop":
		return nil, nil
	}
	if content, ok := doc["content"].([]any); ok && len(content) > 0 {
		doc["type"] = "message"
		raw, _ := json.Marshal(doc)
		return c.processJSON(raw)
	}
	return nil, nil
}

func miniMaxCodeAggregateAnthropicSSE(body []byte, model string, credential miniMaxCodeCredential) ([]byte, error) {
	var buffer sseBuffer
	frames := append(buffer.push(body), buffer.flush()...)
	if len(frames) == 0 {
		return nil, pluginabi.NewError("upstream_error", "MiniMax Code returned no stream events", http.StatusBadGateway)
	}
	converter := newMiniMaxCodeStreamConverter(model, credential)
	builder := newCompletionBuilder(model)
	builder.preserveReasoning = true
	for _, frame := range frames {
		chunks, err := converter.processJSON(frame.Data)
		if err != nil {
			return nil, err
		}
		for _, chunk := range chunks {
			builder.feed(chunk)
		}
	}
	tail, err := converter.finalChunks()
	if err != nil {
		return nil, err
	}
	for _, chunk := range tail {
		builder.feed(chunk)
	}
	payload, err := builder.completion()
	if err != nil {
		return nil, pluginabi.NewError("upstream_error", "MiniMax Code ended without an answer", http.StatusBadGateway)
	}
	return payload, nil
}

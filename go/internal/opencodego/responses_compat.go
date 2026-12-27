package opencodego

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

type responseOutputItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Role      string `json:"role"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Input     string `json:"input"`
	Content   []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
	Summary []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary"`
}

type responseUsage struct {
	InputTokens        int64 `json:"input_tokens"`
	OutputTokens       int64 `json:"output_tokens"`
	TotalTokens        int64 `json:"total_tokens"`
	InputTokensDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	OutputTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

type responseObject struct {
	ID                string               `json:"id"`
	Object            string               `json:"object"`
	Status            string               `json:"status"`
	Model             string               `json:"model"`
	CreatedAt         int64                `json:"created_at"`
	Output            []responseOutputItem `json:"output"`
	OutputText        string               `json:"output_text"`
	Usage             responseUsage        `json:"usage"`
	Error             *responseOutputError `json:"error"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
}

type responsesEvent struct {
	Type     string               `json:"type"`
	Delta    string               `json:"delta"`
	ItemID   string               `json:"item_id"`
	Text     string               `json:"text"`
	Item     *responseOutputItem  `json:"item"`
	Response *responseObject      `json:"response"`
	Error    *responseOutputError `json:"error"`
}

type responseOutputError struct {
	Type    string `json:"type"`
	Code    any    `json:"code"`
	Message string `json:"message"`
}

func translateResponsesNonStream(body []byte, fallbackModel string) ([]byte, error) {
	var response responseObject
	if json.Unmarshal(body, &response) != nil {
		return nil, errors.New("OpenCode Go returned an invalid Responses API response")
	}
	if response.Error != nil || strings.EqualFold(response.Status, "failed") {
		return nil, errors.New("OpenCode Go returned a failed Responses API response")
	}
	chat := responsesToChat(&response, fallbackModel)
	return json.Marshal(chat)
}

func translateChatToResponses(body []byte, model string, stream bool) ([]byte, error) {
	var chat map[string]any
	if json.Unmarshal(body, &chat) != nil || chat == nil {
		return nil, errors.New("invalid OpenAI chat request")
	}
	out := map[string]any{
		"model":  model,
		"stream": stream,
	}
	var instructions []string
	var input []any
	if messages, ok := chat["messages"].([]any); ok {
		for _, rawMessage := range messages {
			message, ok := rawMessage.(map[string]any)
			if !ok {
				continue
			}
			role := strings.ToLower(strings.TrimSpace(stringValue(message["role"])))
			switch role {
			case "system", "developer":
				if text := chatContentText(message["content"]); text != "" {
					instructions = append(instructions, text)
				}
			case "assistant":
				if content, exists := message["content"]; exists && content != nil && chatContentText(content) != "" {
					input = append(input, map[string]any{
						"type":    "message",
						"role":    "assistant",
						"content": chatContentToResponses(content, true),
					})
				}
				if calls, ok := message["tool_calls"].([]any); ok {
					for _, rawCall := range calls {
						call, ok := rawCall.(map[string]any)
						if !ok {
							continue
						}
						function, _ := call["function"].(map[string]any)
						arguments := stringValue(function["arguments"])
						if arguments == "" {
							arguments = "{}"
						}
						input = append(input, map[string]any{
							"type":      "function_call",
							"call_id":   firstNonEmpty(stringValue(call["id"]), stringValue(call["call_id"])),
							"name":      stringValue(function["name"]),
							"arguments": arguments,
						})
					}
				}
			case "tool", "function":
				output := chatContentText(message["content"])
				if output == "" && message["content"] != nil {
					raw, _ := json.Marshal(message["content"])
					output = string(raw)
				}
				input = append(input, map[string]any{
					"type":    "function_call_output",
					"call_id": firstNonEmpty(stringValue(message["tool_call_id"]), stringValue(message["call_id"]), stringValue(message["name"])),
					"output":  output,
				})
			default:
				if role == "" {
					role = "user"
				}
				if content, exists := message["content"]; exists {
					input = append(input, map[string]any{
						"type":    "message",
						"role":    role,
						"content": chatContentToResponses(content, false),
					})
				}
			}
		}
	}
	if len(instructions) > 0 {
		out["instructions"] = strings.Join(instructions, "\n\n")
	}
	if len(input) > 0 {
		out["input"] = input
	}
	if value, ok := firstNumber(chat, "max_completion_tokens", "max_tokens"); ok {
		out["max_output_tokens"] = value
	}
	for _, key := range []string{"temperature", "top_p", "presence_penalty", "frequency_penalty", "seed", "user", "metadata", "service_tier", "parallel_tool_calls", "store"} {
		if value, ok := chat[key]; ok && value != nil {
			out[key] = value
		}
	}
	if effort := strings.TrimSpace(stringValue(chat["reasoning_effort"])); effort != "" {
		out["reasoning"] = map[string]any{"effort": effort}
	} else if reasoning, ok := chat["reasoning"].(map[string]any); ok && len(reasoning) > 0 {
		out["reasoning"] = reasoning
	}
	if format, ok := chat["response_format"].(map[string]any); ok {
		if mapped := chatResponseFormatToResponses(format); mapped != nil {
			out["text"] = map[string]any{"format": mapped}
		}
	}
	if tools, ok := chat["tools"].([]any); ok {
		mapped := make([]any, 0, len(tools))
		for _, rawTool := range tools {
			tool, ok := rawTool.(map[string]any)
			if !ok {
				continue
			}
			if strings.EqualFold(stringValue(tool["type"]), "function") {
				if function, ok := tool["function"].(map[string]any); ok {
					next := map[string]any{
						"type":        "function",
						"name":        stringValue(function["name"]),
						"description": stringValue(function["description"]),
						"parameters":  function["parameters"],
					}
					if strict, ok := function["strict"]; ok {
						next["strict"] = strict
					}
					mapped = append(mapped, next)
					continue
				}
				if _, hasName := tool["name"]; hasName {
					mapped = append(mapped, tool)
					continue
				}
			}
			mapped = append(mapped, tool)
		}
		if len(mapped) > 0 {
			out["tools"] = mapped
		}
	}
	if choice, ok := chat["tool_choice"]; ok && choice != nil {
		if object, ok := choice.(map[string]any); ok && strings.EqualFold(stringValue(object["type"]), "function") {
			if function, ok := object["function"].(map[string]any); ok {
				choice = map[string]any{
					"type": "function",
					"name": stringValue(function["name"]),
				}
			}
		}
		out["tool_choice"] = choice
	}
	return json.Marshal(out)
}

func chatContentToResponses(raw any, assistant bool) []any {
	textType := "input_text"
	if assistant {
		textType = "output_text"
	}
	if text, ok := raw.(string); ok {
		return []any{map[string]any{"type": textType, "text": text}}
	}
	items, ok := raw.([]any)
	if !ok {
		return []any{map[string]any{"type": textType, "text": stringValue(raw)}}
	}
	out := make([]any, 0, len(items))
	for _, rawPart := range items {
		part, ok := rawPart.(map[string]any)
		if !ok {
			if text := stringValue(rawPart); text != "" {
				out = append(out, map[string]any{"type": textType, "text": text})
			}
			continue
		}
		switch strings.ToLower(stringValue(part["type"])) {
		case "text", "input_text", "output_text":
			out = append(out, map[string]any{
				"type": textType,
				"text": stringValue(part["text"]),
			})
		case "image_url":
			next := map[string]any{"type": "input_image"}
			switch image := part["image_url"].(type) {
			case string:
				next["image_url"] = image
			case map[string]any:
				next["image_url"] = stringValue(image["url"])
				if detail := stringValue(image["detail"]); detail != "" {
					next["detail"] = detail
				}
			}
			if stringValue(next["image_url"]) != "" {
				out = append(out, next)
			}
		default:
			out = append(out, part)
		}
	}
	return out
}

func chatContentText(raw any) string {
	switch value := raw.(type) {
	case string:
		return value
	case []any:
		var parts []string
		for _, rawPart := range value {
			if text := chatContentText(rawPart); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "")
	case map[string]any:
		return firstNonEmpty(stringValue(value["text"]), stringValue(value["content"]))
	default:
		return ""
	}
}

func chatResponseFormatToResponses(format map[string]any) map[string]any {
	switch strings.ToLower(stringValue(format["type"])) {
	case "json_schema":
		schema, _ := format["json_schema"].(map[string]any)
		if schema == nil {
			return nil
		}
		out := map[string]any{
			"type":   "json_schema",
			"name":   stringValue(schema["name"]),
			"schema": schema["schema"],
		}
		if strict, ok := schema["strict"]; ok {
			out["strict"] = strict
		}
		return out
	case "json_object":
		return map[string]any{"type": "json_object"}
	case "text":
		return map[string]any{"type": "text"}
	default:
		return nil
	}
}

func firstNumber(source map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		if value, ok := source[key]; ok {
			if number, ok := numberValue(value); ok {
				return number, true
			}
		}
	}
	return 0, false
}

func stringValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

func responsesToChat(response *responseObject, fallbackModel string) map[string]any {
	model := firstNonEmpty(response.Model, fallbackModel)
	var text strings.Builder
	var reasoning strings.Builder
	var refusal strings.Builder
	var toolCalls []map[string]any
	for _, item := range response.Output {
		switch strings.ToLower(strings.TrimSpace(item.Type)) {
		case "message":
			for _, part := range item.Content {
				switch strings.ToLower(strings.TrimSpace(part.Type)) {
				case "output_text", "text":
					text.WriteString(part.Text)
				case "refusal":
					refusal.WriteString(firstNonEmpty(part.Refusal, part.Text))
				}
			}
		case "reasoning":
			for _, part := range item.Summary {
				reasoning.WriteString(part.Text)
			}
			for _, part := range item.Content {
				reasoning.WriteString(firstNonEmpty(part.Text, part.Refusal))
			}
		case "function_call", "custom_tool_call":
			arguments := firstNonEmpty(item.Arguments, item.Input)
			if arguments == "" {
				arguments = "{}"
			}
			toolCalls = append(toolCalls, map[string]any{
				"id":   firstNonEmpty(item.CallID, item.ID),
				"type": "function",
				"function": map[string]any{
					"name":      item.Name,
					"arguments": arguments,
				},
			})
		}
	}
	if text.Len() == 0 && response.OutputText != "" {
		text.WriteString(response.OutputText)
	}
	finish := "stop"
	if len(toolCalls) > 0 {
		finish = "tool_calls"
	}
	if reason := incompleteFinishReason(response); strings.EqualFold(response.Status, "incomplete") && reason != "" {
		finish = reason
	}
	message := map[string]any{"role": "assistant"}
	if text.Len() > 0 {
		message["content"] = text.String()
	} else if len(toolCalls) == 0 {
		message["content"] = ""
	} else {
		message["content"] = nil
	}
	if reasoning.Len() > 0 {
		message["reasoning_content"] = reasoning.String()
	}
	if refusal.Len() > 0 {
		message["refusal"] = refusal.String()
	}
	if len(toolCalls) > 0 {
		for index, call := range toolCalls {
			call["index"] = index
		}
		message["tool_calls"] = toolCalls
	}
	created := response.CreatedAt
	if created <= 0 {
		created = time.Now().Unix()
	}
	out := map[string]any{
		"id":      firstNonEmpty(response.ID, "chatcmpl-"+sanitizeFileNamePart(fallbackModel)),
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       message,
				"finish_reason": finish,
			},
		},
	}
	if usage := chatUsage(response.Usage); len(usage) > 0 {
		out["usage"] = usage
	}
	return out
}

func incompleteFinishReason(response *responseObject) string {
	if response == nil || response.IncompleteDetails == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(response.IncompleteDetails.Reason)) {
	case "max_output_tokens":
		return "length"
	case "content_filter":
		return "content_filter"
	default:
		return ""
	}
}

func chatUsage(usage responseUsage) map[string]any {
	if usage.InputTokens == 0 && usage.OutputTokens == 0 && usage.TotalTokens == 0 {
		return nil
	}
	total := usage.TotalTokens
	if total == 0 {
		total = usage.InputTokens + usage.OutputTokens
	}
	out := map[string]any{
		"prompt_tokens":     usage.InputTokens,
		"completion_tokens": usage.OutputTokens,
		"total_tokens":      total,
	}
	if usage.InputTokensDetails.CachedTokens > 0 {
		out["prompt_tokens_details"] = map[string]any{"cached_tokens": usage.InputTokensDetails.CachedTokens}
	}
	if usage.OutputTokensDetails.ReasoningTokens > 0 {
		out["completion_tokens_details"] = map[string]any{"reasoning_tokens": usage.OutputTokensDetails.ReasoningTokens}
	}
	return out
}

type responsesStreamTranslator struct {
	id           string
	model        string
	created      int64
	started      bool
	finished     bool
	sawContent   bool
	sawReasoning bool
	sawRefusal   bool
	toolsUsed    bool
	toolByItem   map[string]int
	toolStarted  map[string]bool
	toolArgsSeen map[string]bool
	nextTool     int
	usage        responseUsage
	lastResponse *responseObject
}

func (s *responsesStreamTranslator) translate(data []byte, fallbackModel string) ([][]byte, error) {
	var event responsesEvent
	if json.Unmarshal(data, &event) != nil {
		return nil, nil
	}
	if event.Error != nil || strings.EqualFold(event.Type, "error") || strings.EqualFold(event.Type, "response.failed") {
		return nil, classifyUpstream(0, nil, data)
	}
	if event.Response != nil {
		s.captureResponse(event.Response, fallbackModel)
	}
	switch strings.ToLower(strings.TrimSpace(event.Type)) {
	case "response.created", "response.in_progress":
		return s.startChunk(fallbackModel), nil
	case "response.output_text.delta":
		if event.Delta == "" {
			return nil, nil
		}
		s.sawContent = true
		out := s.startChunk(fallbackModel)
		return append(out, s.deltaChunk(map[string]any{"content": event.Delta}, nil)), nil
	case "response.output_text.done":
		if s.sawContent || event.Text == "" {
			return nil, nil
		}
		s.sawContent = true
		out := s.startChunk(fallbackModel)
		return append(out, s.deltaChunk(map[string]any{"content": event.Text}, nil)), nil
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		if event.Delta == "" {
			return nil, nil
		}
		s.sawReasoning = true
		out := s.startChunk(fallbackModel)
		return append(out, s.deltaChunk(map[string]any{"reasoning_content": event.Delta}, nil)), nil
	case "response.refusal.delta":
		if event.Delta == "" {
			return nil, nil
		}
		s.sawRefusal = true
		out := s.startChunk(fallbackModel)
		return append(out, s.deltaChunk(map[string]any{"refusal": event.Delta}, nil)), nil
	case "response.output_item.added":
		if event.Item == nil || !isFunctionCallItem(*event.Item) {
			return nil, nil
		}
		out := s.startChunk(fallbackModel)
		itemKey := responseItemKey(*event.Item)
		index := s.ensureTool(itemKey)
		if !s.toolStarted[itemKey] {
			s.toolStarted[itemKey] = true
			s.toolsUsed = true
			call := map[string]any{
				"index": index,
				"id":    firstNonEmpty(event.Item.CallID, event.Item.ID),
				"type":  "function",
				"function": map[string]any{
					"name":      event.Item.Name,
					"arguments": "",
				},
			}
			out = append(out, s.deltaChunk(map[string]any{"tool_calls": []any{call}}, nil))
		}
		return out, nil
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		if event.Delta == "" {
			return nil, nil
		}
		out := s.startChunk(fallbackModel)
		index := s.ensureTool(event.ItemID)
		s.toolsUsed = true
		s.toolArgsSeen[event.ItemID] = true
		call := map[string]any{
			"index": index,
			"function": map[string]any{
				"arguments": event.Delta,
			},
		}
		return append(out, s.deltaChunk(map[string]any{"tool_calls": []any{call}}, nil)), nil
	case "response.output_item.done":
		if event.Item == nil || !isFunctionCallItem(*event.Item) {
			return nil, nil
		}
		key := responseItemKey(*event.Item)
		arguments := firstNonEmpty(event.Item.Arguments, event.Item.Input)
		if arguments == "" || s.toolArgsSeen[key] {
			return nil, nil
		}
		out := s.startChunk(fallbackModel)
		index := s.ensureTool(key)
		s.toolArgsSeen[key] = true
		s.toolsUsed = true
		call := map[string]any{
			"index": index,
			"function": map[string]any{
				"arguments": arguments,
			},
		}
		return append(out, s.deltaChunk(map[string]any{"tool_calls": []any{call}}, nil)), nil
	case "response.completed", "response.incomplete":
		if s.finished {
			return nil, nil
		}
		finish := "stop"
		if s.toolsUsed {
			finish = "tool_calls"
		}
		incomplete := strings.EqualFold(event.Type, "response.incomplete")
		if incomplete {
			finish = incompleteFinishReason(event.Response)
			if finish == "" {
				return nil, pluginabi.NewError(pluginabi.ErrorCodeStreamTruncated, "OpenCode Go returned an incomplete response", http.StatusBadGateway)
			}
		}
		s.finished = true
		out := s.startChunk(fallbackModel)
		if !s.sawContent && !s.sawReasoning && !s.sawRefusal && !s.toolsUsed && event.Response != nil {
			chat := responsesToChat(event.Response, fallbackModel)
			if delta := chatMessageDelta(chat); len(delta) > 0 {
				out = append(out, s.chunk(delta, nil, nil))
			}
			if reason := chatFinishReason(chat); !incomplete && reason != "" {
				finish = reason
			}
		}
		out = append(out, s.deltaChunk(map[string]any{}, finish))
		return out, nil
	default:
		return nil, nil
	}
}

func (s *responsesStreamTranslator) captureResponse(response *responseObject, fallbackModel string) {
	s.lastResponse = response
	if response.ID != "" {
		s.id = response.ID
	}
	if response.Model != "" {
		s.model = response.Model
	} else if s.model == "" {
		s.model = fallbackModel
	}
	if response.CreatedAt > 0 {
		s.created = response.CreatedAt
	}
	if response.Usage.InputTokens != 0 || response.Usage.OutputTokens != 0 || response.Usage.TotalTokens != 0 {
		s.usage = response.Usage
	}
}

func (s *responsesStreamTranslator) startChunk(fallbackModel string) [][]byte {
	if s.started {
		return nil
	}
	s.started = true
	if s.model == "" {
		s.model = fallbackModel
	}
	return [][]byte{s.chunk(map[string]any{"role": "assistant"}, nil, nil)}
}

func (s *responsesStreamTranslator) deltaChunk(delta map[string]any, finish any) []byte {
	usage := map[string]any(nil)
	if s.finished {
		usage = chatUsage(s.usage)
	}
	return s.chunk(delta, finish, usage)
}

func (s *responsesStreamTranslator) chunk(delta map[string]any, finish any, usage map[string]any) []byte {
	if s.id == "" {
		s.id = "chatcmpl-" + sanitizeFileNamePart(s.model)
	}
	if s.created <= 0 {
		s.created = time.Now().Unix()
	}
	chunk := map[string]any{
		"id":      s.id,
		"object":  "chat.completion.chunk",
		"created": s.created,
		"model":   firstNonEmpty(s.model, "opencode-go"),
		"choices": []map[string]any{
			{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			},
		},
	}
	if len(usage) > 0 {
		chunk["usage"] = usage
	}
	raw, _ := json.Marshal(chunk)
	return raw
}

func (s *responsesStreamTranslator) ensureTool(itemKey string) int {
	if s.toolByItem == nil {
		s.toolByItem = map[string]int{}
		s.toolStarted = map[string]bool{}
		s.toolArgsSeen = map[string]bool{}
	}
	if index, ok := s.toolByItem[itemKey]; ok {
		return index
	}
	index := s.nextTool
	s.nextTool++
	s.toolByItem[itemKey] = index
	return index
}

func isFunctionCallItem(item responseOutputItem) bool {
	switch strings.ToLower(strings.TrimSpace(item.Type)) {
	case "function_call", "custom_tool_call":
		return true
	default:
		return false
	}
}

func responseItemKey(item responseOutputItem) string {
	return firstNonEmpty(item.ID, item.CallID, item.Name)
}

func chatMessageDelta(chat map[string]any) map[string]any {
	choices, _ := chat["choices"].([]map[string]any)
	if len(choices) == 0 {
		return nil
	}
	message, _ := choices[0]["message"].(map[string]any)
	if len(message) == 0 {
		return nil
	}
	out := map[string]any{}
	for key, value := range message {
		if key == "role" {
			continue
		}
		out[key] = value
	}
	return out
}

func chatFinishReason(chat map[string]any) string {
	choices, _ := chat["choices"].([]map[string]any)
	if len(choices) == 0 {
		return ""
	}
	value, _ := choices[0]["finish_reason"].(string)
	return value
}

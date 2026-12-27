package opencodego

import (
	"encoding/json"
	"strings"
	"testing"

	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestResponsesNonStreamMapsTextReasoningToolsAndUsage(t *testing.T) {
	body := []byte(`{
	  "id":"resp_123","object":"response","status":"completed","model":"gpt-6-luna","created_at":1798209061,
	  "output":[
	    {"type":"reasoning","summary":[{"type":"summary_text","text":"plan"}]},
	    {"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]},
	    {"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"x\"}"}
	  ],
	  "usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15,"output_tokens_details":{"reasoning_tokens":2}}
	}`)
	raw, err := translateResponsesNonStream(body, "gpt-6-luna")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens            int `json:"prompt_tokens"`
			CompletionTokens        int `json:"completion_tokens"`
			TotalTokens             int `json:"total_tokens"`
			CompletionTokensDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &out) != nil || len(out.Choices) != 1 {
		t.Fatalf("chat response = %s", raw)
	}
	choice := out.Choices[0]
	if choice.FinishReason != "tool_calls" || choice.Message.Content != "hello" || choice.Message.ReasoningContent != "plan" {
		t.Fatalf("choice = %+v", choice)
	}
	if len(choice.Message.ToolCalls) != 1 || choice.Message.ToolCalls[0].ID != "call_1" || choice.Message.ToolCalls[0].Function.Name != "lookup" {
		t.Fatalf("tool calls = %+v", choice.Message.ToolCalls)
	}
	if out.Usage.PromptTokens != 10 || out.Usage.CompletionTokens != 5 || out.Usage.TotalTokens != 15 || out.Usage.CompletionTokensDetails.ReasoningTokens != 2 {
		t.Fatalf("usage = %+v", out.Usage)
	}
}

func TestChatToResponsesMapsInstructionsToolsAndToolHistory(t *testing.T) {
	body := []byte(`{
	  "model":"gpt-6-luna",
	  "messages":[
	    {"role":"developer","content":"be concise"},
	    {"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"https://example.test/a.png","detail":"high"}}]},
	    {"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"x\"}"}}]},
	    {"role":"tool","tool_call_id":"call_1","content":"result"}
	  ],
	  "max_tokens":64,
	  "reasoning_effort":"high",
	  "tools":[{"type":"function","function":{"name":"lookup","description":"find","parameters":{"type":"object"}}}],
	  "tool_choice":{"type":"function","function":{"name":"lookup"}}
	}`)
	raw, err := translateChatToResponses(body, "gpt-6-luna", true)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Model        string `json:"model"`
		Stream       bool   `json:"stream"`
		Instructions string `json:"instructions"`
		MaxOutput    int    `json:"max_output_tokens"`
		Input        []any  `json:"input"`
		Reasoning    struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
		Tools []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"tools"`
		ToolChoice struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"tool_choice"`
	}
	if json.Unmarshal(raw, &out) != nil {
		t.Fatalf("responses body = %s", raw)
	}
	if out.Model != "gpt-6-luna" || !out.Stream || out.Instructions != "be concise" || out.MaxOutput != 64 || out.Reasoning.Effort != "high" {
		t.Fatalf("responses header fields = %+v raw=%s", out, raw)
	}
	if len(out.Input) != 3 || !strings.Contains(string(raw), `"type":"input_image"`) || !strings.Contains(string(raw), `"type":"function_call"`) || !strings.Contains(string(raw), `"type":"function_call_output"`) {
		t.Fatalf("responses input = %s", raw)
	}
	if len(out.Tools) != 1 || out.Tools[0].Type != "function" || out.Tools[0].Name != "lookup" || out.ToolChoice.Name != "lookup" {
		t.Fatalf("responses tools = %+v choice=%+v", out.Tools, out.ToolChoice)
	}
}

func TestResponsesStreamTranslatorEmitsOpenAIChunks(t *testing.T) {
	var translator responsesStreamTranslator
	events := []string{
		`{"type":"response.created","response":{"id":"resp_1","model":"gpt-6-luna","created_at":1798209061}}`,
		`{"type":"response.output_text.delta","delta":"hel"}`,
		`{"type":"response.output_text.delta","delta":"lo"}`,
		`{"type":"response.completed","response":{"id":"resp_1","model":"gpt-6-luna","status":"completed","usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}`,
	}
	var text strings.Builder
	var finish string
	var total int
	for _, event := range events {
		frames, err := translator.translate([]byte(event), "gpt-6-luna")
		if err != nil {
			t.Fatal(err)
		}
		for _, frame := range frames {
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
					FinishReason *string `json:"finish_reason"`
				} `json:"choices"`
				Usage struct {
					TotalTokens int `json:"total_tokens"`
				} `json:"usage"`
			}
			if json.Unmarshal(frame, &chunk) != nil || len(chunk.Choices) == 0 {
				t.Fatalf("frame = %s", frame)
			}
			text.WriteString(chunk.Choices[0].Delta.Content)
			if chunk.Choices[0].FinishReason != nil {
				finish = *chunk.Choices[0].FinishReason
			}
			if chunk.Usage.TotalTokens > 0 {
				total = chunk.Usage.TotalTokens
			}
		}
	}
	if text.String() != "hello" || finish != "stop" || total != 6 {
		t.Fatalf("text=%q finish=%q total=%d", text.String(), finish, total)
	}
}

func TestGeminiStreamEventTranslatesToOpenAIChunk(t *testing.T) {
	pump := streamPump{
		wireFormat:     sdktranslator.FormatGemini,
		protocol:       protocolGemini,
		model:          "gemini-4-argon",
		originalOpenAI: []byte(`{"model":"gemini-4-argon","messages":[{"role":"user","content":"hi"}]}`),
		wireRequest:    []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
	}
	frames, err := pump.translateEvent(sseFrame{Data: []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":1,"totalTokenCount":3}}`)})
	if err != nil {
		t.Fatal(err)
	}
	var sawContent bool
	for _, frame := range frames {
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal(frame, &chunk) == nil {
			for _, choice := range chunk.Choices {
				if choice.Delta.Content == "hello" {
					sawContent = true
				}
			}
		}
	}
	if !sawContent {
		t.Fatalf("gemini frames = %s", bytesJoinForTest(frames))
	}
}

package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestNormalizeChatMessageShapesAndIdempotence(t *testing.T) {
	raw := `{
		"model": "glm-5.3",
		"stop": "  END\n",
		"messages": [
			{"role":"user","content":[{"type":"image_url","image_url":"https://example.test/a.png"},{"type":"text","text":"look"}]},
			{"role":"assistant","content":[{"type":"reasoning_text","text":"hidden"},{"type":"reasoning","text":"more"}]},
			{"role":"assistant","content":[{"type":"reasoning","text":"plan"},{"type":"text","text":"calling"}],"tool_calls":[{"id":"c1","type":"function","function":{"name":"exec","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"c1","content":"ok"},
			{"role":"assistant","content":[],"tool_calls":[{"id":"c2","type":"function","function":{"name":"exec","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"c2","content":"ok2"},
			{"role":"user","content":[]}
		]
	}`
	chat := chatOf(t, raw)
	if !normalizeChat(chat, workbuddyModel{}) {
		t.Fatal("expected normalization")
	}
	if got := chat["stop"]; !reflect.DeepEqual(got, []any{"  END\n"}) {
		t.Fatalf("stop whitespace changed: %#v", got)
	}
	msgs := chat["messages"].([]any)
	imageConverted := false
	foundCalling := false
	emptyContentCount := 0
	for _, rawMsg := range msgs {
		m := rawMsg.(map[string]any)
		if parts, ok := m["content"].([]any); ok {
			if len(parts) == 0 {
				emptyContentCount++
			}
			if len(parts) == 2 {
				if part, ok := parts[0].(map[string]any); ok {
					if u, isMap := part["image_url"].(map[string]any); isMap && u["url"] == "https://example.test/a.png" {
						imageConverted = true
					}
				}
			}
			for _, p := range parts {
				if typ := p.(map[string]any)["type"]; typ == "reasoning" || typ == "reasoning_text" {
					t.Fatalf("reasoning part survived: %#v", m)
				}
			}
		}
		if tcs, ok := m["tool_calls"].([]any); ok {
			for _, tc := range tcs {
				if tc.(map[string]any)["id"] == "c1" {
					foundCalling = true
				}
			}
		}
	}
	if !imageConverted {
		t.Fatalf("image_url string not converted: %#v", msgs)
	}
	if !foundCalling {
		t.Fatalf("tool-calling assistant was dropped: %#v", msgs)
	}
	if emptyContentCount != 2 {
		t.Fatalf("empty content arrays count = %d, want 2: %#v", emptyContentCount, msgs)
	}
	snapshot, _ := json.Marshal(chat)
	if normalizeChat(chat, workbuddyModel{}) {
		t.Fatal("normalizeChat is not idempotent")
	}
	after, _ := json.Marshal(chat)
	if string(snapshot) != string(after) {
		t.Fatal("second normalizeChat mutated chat")
	}
}

func TestToolPairingPipelineRepairsCodexInterleavingAndOrphans(t *testing.T) {
	chat := chatOf(t, `{"messages":[
		{"role":"user","content":"start"},
		{"role":"assistant","tool_calls":[
			{"id":"c0","type":"function","function":{"name":"a","arguments":"{}"}},
			{"id":"c1","type":"function","function":{"name":"b","arguments":"{}"}}
		]},
		{"role":"tool","tool_call_id":"c0","content":"r0"},
		{"role":"developer","content":"image_resize_notice"},
		{"role":"tool","tool_call_id":"c1","content":"r1"},
		{"role":"user","content":"next"}
	]}`)
	normalizeChat(chat, workbuddyModel{})
	msgs := chat["messages"].([]any)
	var roles []string
	for _, m := range msgs {
		roles = append(roles, m.(map[string]any)["role"].(string))
	}
	wantRoles := []string{"system", "user", "assistant", "tool", "tool", "system", "user"}
	if !reflect.DeepEqual(roles, wantRoles) {
		t.Fatalf("roles = %v, want %v", roles, wantRoles)
	}
	if msgs[5].(map[string]any)["content"] != "image_resize_notice" {
		t.Fatalf("moved notice = %#v", msgs[5])
	}

	orphans := []any{
		map[string]any{"role": "assistant", "tool_calls": []any{
			map[string]any{"id": "k1", "type": "function", "function": map[string]any{"name": "ok", "arguments": "{}"}},
			map[string]any{"id": "k2", "type": "function", "function": map[string]any{"name": "noResult", "arguments": "{}"}},
			map[string]any{"id": "k3", "type": "function", "function": map[string]any{"name": " ", "arguments": "{}"}},
		}},
		map[string]any{"role": "tool", "tool_call_id": "k1", "content": "a"},
		map[string]any{"role": "tool", "tool_call_id": "k1", "content": "dup"},
		map[string]any{"role": "tool", "tool_call_id": "k3", "content": "badName"},
		map[string]any{"role": "tool", "tool_call_id": "stray", "content": "stray"},
	}
	cleaned, changed := cleanupOrphanToolCalls(orphans)
	if !changed {
		t.Fatal("expected orphan cleanup")
	}
	tcs := cleaned[0].(map[string]any)["tool_calls"].([]any)
	if len(tcs) != 1 || tcs[0].(map[string]any)["id"] != "k1" {
		t.Fatalf("kept calls = %#v, want only k1", tcs)
	}
	if len(cleaned) != 2 || cleaned[1].(map[string]any)["tool_call_id"] != "k1" {
		t.Fatalf("kept messages = %#v, want assistant + one k1 result", cleaned)
	}

	adj := []any{
		map[string]any{"role": "assistant", "content": "a", "tool_calls": []any{map[string]any{"id": "x1", "type": "function", "function": map[string]any{"name": "f"}}}},
		map[string]any{"role": "assistant", "content": "b", "tool_calls": []any{map[string]any{"id": "x2", "type": "function", "function": map[string]any{"name": "g"}}}},
		map[string]any{"role": "tool", "tool_call_id": "x1", "content": "r1"},
		map[string]any{"role": "tool", "tool_call_id": "x2", "content": "r2"},
	}
	merged, changed := repairToolPairing(adj)
	if !changed || len(merged) != 3 {
		t.Fatalf("adjacent merge = %#v", merged)
	}
	early := []any{
		map[string]any{"role": "tool", "tool_call_id": "e1", "content": "early"},
		map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "e1", "type": "function", "function": map[string]any{"name": "f"}}}},
	}
	reordered, changed := repairToolPairing(early)
	if !changed || len(reordered) != 2 || reordered[0].(map[string]any)["role"] != "assistant" {
		t.Fatalf("early reorder = %#v", reordered)
	}
}

func TestToolSchemaNormalizationCovers11129Shapes(t *testing.T) {
	chat := chatOf(t, `{"tools":[
		{"type":"function","function":{"name":"t1","parameters":{
			"$ref":"#/$defs/Params",
			"$defs":{"Params":{"type":"dict","properties":{
				"path":{"type":"str","pattern":"^agent\\_run\\u0041$","description":123,"title":null},
				"limit":{"type":"int","minimum":"1","maximum":"100","uniqueItems":"false"},
				"mode":{"enum":"x"},
				"kind":{"enum":["a","b"]},
				"nilDefault":{"type":"str","default":null},
				"shapeDefault":{"type":"object","default":{"type":"str","required":["a","a"]}}
			},"required":["path","path","",null]}}}
		}},
		{"type":"function","function":{"name":"t2","parameters":{
			"type":"object",
			"properties":{
				"badPattern":{"type":"string","pattern":"a\\u0000b"},
				"tuple":{"type":"list","items":[{"type":"int"},{"type":"string"}]},
				"required":{"type":"string"}
			}
		}}},
		{"type":"function","function":{"name":"emptyTool"}}
	]}`)
	if !normalizeToolSchemas(chat) {
		t.Fatal("expected schema changes")
	}
	afterFirst, _ := json.Marshal(chat["tools"])
	if normalizeToolSchemas(chat) {
		t.Fatal("schema normalization not idempotent")
	}
	afterSecond, _ := json.Marshal(chat["tools"])
	if string(afterFirst) != string(afterSecond) {
		t.Fatal("second schema pass changed output")
	}

	tools := chat["tools"].([]any)
	fn1 := tools[0].(map[string]any)["function"].(map[string]any)
	p1 := fn1["parameters"].(map[string]any)
	if _, hasRef := p1["$ref"]; hasRef {
		t.Fatal("top-level $ref not removed")
	}
	if p1["type"] != "object" || p1["properties"] == nil {
		t.Fatalf("top-level params shape = %#v", p1)
	}
	props := p1["properties"].(map[string]any)
	path := props["path"].(map[string]any)
	if path["type"] != "string" || path["pattern"] != `^agent_run\x{0041}$` {
		t.Fatalf("path schema = %#v", path)
	}
	if _, hasDesc := path["description"]; hasDesc {
		t.Fatal("numeric description not removed")
	}
	if _, hasTitle := path["title"]; hasTitle {
		t.Fatal("null title not removed")
	}
	limit := props["limit"].(map[string]any)
	if limit["type"] != "integer" || limit["minimum"] != float64(1) || limit["maximum"] != float64(100) {
		t.Fatalf("limit schema = %#v", limit)
	}
	if b, ok := limit["uniqueItems"].(bool); !ok || b {
		t.Fatalf("uniqueItems not coerced to false: %#v", limit)
	}
	mode := props["mode"].(map[string]any)
	if _, hasEnum := mode["enum"]; hasEnum {
		t.Fatal("scalar enum should be dropped like reference")
	}
	if props["kind"].(map[string]any)["type"] != "string" {
		t.Fatalf("enum type inference failed: %#v", props["kind"])
	}
	if props["nilDefault"].(map[string]any)["default"] != nil {
		t.Fatalf("default null was removed: %#v", props["nilDefault"])
	}
	if props["nilDefault"].(map[string]any)["type"] != "string" {
		t.Fatalf("type str not aliased: %#v", props["nilDefault"])
	}
	if props["shapeDefault"].(map[string]any)["default"].(map[string]any)["type"] != "str" {
		t.Fatalf("data keyword default was mutated as schema: %#v", props["shapeDefault"])
	}
	req := p1["required"].([]any)
	if !reflect.DeepEqual(req, []any{"path"}) {
		t.Fatalf("required dedupe/clean = %#v", req)
	}

	p2 := tools[1].(map[string]any)["function"].(map[string]any)["parameters"].(map[string]any)
	props2 := p2["properties"].(map[string]any)
	if _, hasPat := props2["badPattern"].(map[string]any)["pattern"]; hasPat {
		t.Fatalf("NUL pattern not dropped: %#v", props2["badPattern"])
	}
	if props2["tuple"].(map[string]any)["type"] != "array" {
		t.Fatalf("list alias failed: %#v", props2["tuple"])
	}
	if _, ok := props2["required"].(map[string]any); !ok {
		t.Fatal("property named 'required' in properties map was mangled")
	}
	p3 := tools[2].(map[string]any)["function"].(map[string]any)["parameters"].(map[string]any)
	if p3["type"] != "object" || p3["properties"] == nil {
		t.Fatalf("nil parameters fallback = %#v", p3)
	}
}

func TestAlignNamedEffortNearestAndOffRules(t *testing.T) {
	model := workbuddyModel{Key: "m", Default: "high", Efforts: []string{"none", "low", "high", "max"}}
	chat := chatOf(t, `{"reasoning_effort":"medium"}`)
	if !alignNamedEffort(chat, model) || chat["reasoning_effort"] != "high" {
		t.Fatalf("medium tie should pick model default high: %v", chat["reasoning_effort"])
	}
	highModel := workbuddyModel{Key: "m", Efforts: []string{"none", "high", "xhigh"}}
	chat = chatOf(t, `{"reasoning":{"effort":"low"}}`)
	if !alignNamedEffort(chat, highModel) || chat["reasoning"].(map[string]any)["effort"] != "high" {
		t.Fatalf("low on [none,high,xhigh] should map to high, not none: %#v", chat)
	}
	chat = chatOf(t, `{"reasoning_effort":"off"}`)
	if !alignNamedEffort(chat, model) || chat["reasoning_effort"] != "none" {
		t.Fatalf("explicit off should map to supported none: %v", chat["reasoning_effort"])
	}
	noOff := workbuddyModel{Key: "m", Efforts: []string{"high", "xhigh"}}
	chat = chatOf(t, `{"reasoning_effort":"none"}`)
	if alignNamedEffort(chat, noOff) || chat["reasoning_effort"] != "none" {
		t.Fatalf("unsupported off was silently turned into a positive level: %v", chat["reasoning_effort"])
	}
	camel := chatOf(t, `{"reasoningEffort":"medium","messages":[{"role":"user","content":"hi"}]}`)
	if !namedEffort(camel) || !normalizeChat(camel, workbuddyModel{Default: "high", Efforts: model.Efforts}) {
		t.Fatal("camelCase reasoningEffort was not handled")
	}

	info := modelInfo(workbuddyModel{Key: "glm-x", Efforts: []string{"none", "high"}})
	if info.Thinking == nil || !info.Thinking.ZeroAllowed {
		t.Fatalf("ZeroAllowed not set on disable-capable model: %#v", info.Thinking)
	}
	info = modelInfo(workbuddyModel{Key: "glm-y", Efforts: []string{"high"}})
	if info.Thinking == nil || info.Thinking.ZeroAllowed {
		t.Fatalf("ZeroAllowed wrongly true on reasoning-only model: %#v", info.Thinking)
	}
}

func TestParseConfigFiltersNonChatModels(t *testing.T) {
	body := `{"agents":[{"name":"cli","models":["glm-5.3","nes-bge","completion-code","codewise-x","tiny-model","img-model","vid-model","unknown-out"]}],
		"models":[
			{"id":"glm-5.3","name":"GLM-5.3","maxOutputTokens":8192},
			{"id":"nes-bge","name":"Embed","maxOutputTokens":1024},
			{"id":"completion-code","name":"Code","maxOutputTokens":1024},
			{"id":"codewise-x","name":"CW","maxOutputTokens":1024},
			{"id":"tiny-model","name":"Tiny","maxOutputTokens":256},
			{"id":"img-model","name":"Img","maxOutputTokens":4096,"tags":["text-to-image"]},
			{"id":"vid-model","name":"Vid","maxOutputTokens":4096,"tags":["text-to-video"]},
			{"id":"unknown-out","name":"UnknownOut"}
		]}`
	models, err := parseConfig([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range models {
		keys = append(keys, m.Key)
	}
	if !reflect.DeepEqual(keys, []string{"glm-5.3", "unknown-out"}) {
		t.Fatalf("filtered keys = %v", keys)
	}
}

func TestNormalizeStopPreservesArrayAndImageURLSkipsNormalized(t *testing.T) {
	chat := map[string]any{
		"stop": []any{"\n\nHuman:"},
		"messages": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "image_url", "image_url": ""},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://x", "detail": "high"}},
		}}},
	}
	if normalizeStop(chat) || normalizeImageURL(chat) {
		t.Fatal("already-normalized shapes were rewritten")
	}
}

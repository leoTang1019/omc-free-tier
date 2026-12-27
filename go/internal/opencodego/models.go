package opencodego

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	protocolChat      = "chat"
	protocolResponses = "responses"
	protocolAnthropic = "anthropic"
	protocolGemini    = "gemini"

	listingTTL          = 5 * time.Minute
	relistAfter         = time.Minute
	listingFailureDelay = 15 * time.Second
	catalogURL          = "https://models.opencode.ai/api.json"
)

type goModel struct {
	Key         string
	Name        string
	Protocol    string
	Context     int64
	InputLimit  int64
	Output      int64
	Inputs      []string
	Outputs     []string
	Reasoning   bool
	ToggleThink bool
	ToolCall    bool
	Efforts     []string
	Status      string
	ReleaseDate string
}

type goModelSeed struct {
	Key         string
	Name        string
	Protocol    string
	Context     int64
	InputLimit  int64
	Output      int64
	Inputs      []string
	Reasoning   bool
	ToggleThink bool
	ToolCall    bool
	Efforts     []string
}

var bootstrapCatalogue = []goModelSeed{
	{Key: "beam-contributor", Name: "Beam Contributor", Protocol: protocolChat, Context: 1048576, Output: 131072, Inputs: []string{"text"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
	{Key: "claude-haiku-5-5", Name: "Claude Haiku 5.5", Protocol: protocolAnthropic, Context: 1000000, Output: 128000, Inputs: []string{"text", "image", "pdf"}, Reasoning: true, ToggleThink: true, ToolCall: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
	{Key: "deepseek-v4-pro", Name: "DeepSeek V4 Pro", Protocol: protocolChat, Context: 1000000, Output: 384000, Inputs: []string{"text"}, Reasoning: true, ToolCall: true, Efforts: []string{"high", "max"}},
	{Key: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", Protocol: protocolChat, Context: 1000000, Output: 384000, Inputs: []string{"text", "image"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "deepseek-v4.1-flash-fast", Name: "DeepSeek V4.1 Flash Fast", Protocol: protocolChat, Context: 1000000, Output: 384000, Inputs: []string{"text", "image"}, Reasoning: true, ToggleThink: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "gemini-4-argon", Name: "Gemini 4 Argon", Protocol: protocolGemini, Context: 1048576, Output: 65536, Inputs: []string{"text", "image", "audio", "video", "pdf"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "medium", "high"}},
	{Key: "glm-5.3", Name: "GLM-5.3", Protocol: protocolChat, Context: 1000000, Output: 131072, Inputs: []string{"text"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "glm-5.3-fast", Name: "GLM-5.3 Fast", Protocol: protocolChat, Context: 1000000, Output: 131072, Inputs: []string{"text"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "glm-5.3-flash", Name: "GLM-5.3-Flash", Protocol: protocolChat, Context: 1000000, Output: 131072, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "glm-5.4", Name: "GLM-5.4", Protocol: protocolChat, Context: 1000000, Output: 131072, Inputs: []string{"text", "image", "pdf"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "gpt-5.6-luna", Name: "GPT-5.6 Luna", Protocol: protocolResponses, Context: 1050000, InputLimit: 922000, Output: 128000, Inputs: []string{"text", "image", "pdf"}, Reasoning: true, ToolCall: true, Efforts: []string{"none", "low", "medium", "high", "xhigh", "max"}},
	{Key: "gpt-6-luna", Name: "GPT-6 Luna", Protocol: protocolResponses, Context: 1050000, InputLimit: 922000, Output: 128000, Inputs: []string{"text", "image", "pdf"}, Reasoning: true, ToolCall: true, Efforts: []string{"none", "low", "medium", "high", "xhigh", "max"}},
	{Key: "grok-4.7", Name: "Grok 4.7", Protocol: protocolResponses, Context: 500000, Output: 500000, Inputs: []string{"text", "image"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "medium", "high", "xhigh"}},
	{Key: "hy4", Name: "Hy4", Protocol: protocolChat, Context: 1048576, InputLimit: 983040, Output: 65536, Inputs: []string{"text", "image"}, Reasoning: true, ToolCall: true, Efforts: []string{"none", "high"}},
	{Key: "hy4-flash", Name: "Hy4.1 Flash", Protocol: protocolChat, Context: 1048576, InputLimit: 983040, Output: 65536, Inputs: []string{"text", "image"}, Reasoning: true, ToolCall: true, Efforts: []string{"none", "high"}},
	{Key: "iceman-contributor-free", Name: "Iceman Contributor Free", Protocol: protocolChat, Context: 1048576, InputLimit: 917504, Output: 131072, Inputs: []string{"text"}, Reasoning: true, ToolCall: true},
	{Key: "kimi-k3", Name: "Kimi K3", Protocol: protocolChat, Context: 1048576, Output: 1048576, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"max"}},
	{Key: "kimi-k3.1-pro", Name: "Kimi K3.1 Pro", Protocol: protocolChat, Context: 1048576, Output: 1048576, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "kimi-k3.1-pro-fast", Name: "Kimi K3.1 Pro Fast", Protocol: protocolChat, Context: 1048576, Output: 1048576, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "kimi-k3.2-flash", Name: "Kimi K3.2 Flash", Protocol: protocolChat, Context: 1048576, Output: 1048576, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "longcat-2.5", Name: "LongCat-2.5", Protocol: protocolChat, Context: 1000000, Output: 262144, Inputs: []string{"text", "image"}, Reasoning: true, ToggleThink: true, ToolCall: true},
	{Key: "mimo-v2.6-flash", Name: "MiMo-V2.6-Flash", Protocol: protocolChat, Context: 1048576, Output: 131072, Inputs: []string{"text", "image", "audio", "video"}, Reasoning: true, ToolCall: true},
	{Key: "mimo-v2.6-pro", Name: "MiMo-V2.6-Pro", Protocol: protocolChat, Context: 1048576, Output: 131072, Inputs: []string{"text", "image", "audio", "video"}, Reasoning: true, ToolCall: true},
	{Key: "minimax-m3", Name: "MiniMax-M3", Protocol: protocolAnthropic, Context: 1000000, Output: 131072, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToggleThink: true, ToolCall: true},
	{Key: "minimax-m3.1-flash", Name: "MiniMax M3.1 Flash", Protocol: protocolChat, Context: 1000000, Output: 524288, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
	{Key: "minimax-m4", Name: "MiniMax M4", Protocol: protocolChat, Context: 1000000, Output: 262144, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
	{Key: "muse-ember-1.1", Name: "Muse Ember 1.1", Protocol: protocolResponses, Context: 1048576, Output: 270000, Inputs: []string{"text", "image", "video", "pdf"}, Reasoning: true, ToolCall: true, Efforts: []string{"minimal", "low", "medium", "high", "xhigh", "max"}},
	{Key: "qwen3.7-plus", Name: "Qwen3.7 Plus", Protocol: protocolAnthropic, Context: 1000000, Output: 65536, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToggleThink: true, ToolCall: true},
	{Key: "qwen3.8-flash", Name: "Qwen3.8 Flash", Protocol: protocolAnthropic, Context: 1000000, Output: 131072, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToggleThink: true, ToolCall: true, Efforts: []string{"low", "medium", "xhigh"}},
	{Key: "qwen3.8-max", Name: "Qwen3.8 Max", Protocol: protocolAnthropic, Context: 1000000, Output: 131072, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToggleThink: true, ToolCall: true, Efforts: []string{"low", "medium", "xhigh"}},
	{Key: "qwen4-max", Name: "Qwen4 Max", Protocol: protocolAnthropic, Context: 1000000, Output: 262144, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToggleThink: true, ToolCall: true, Efforts: []string{"low", "high", "xhigh"}},
	{Key: "step-5", Name: "Step 5", Protocol: protocolChat, Context: 1000000, InputLimit: 1000000, Output: 65536, Inputs: []string{"text", "image", "video"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
	{Key: "subq-savant-1.4", Name: "SubQ Savant 1.4", Protocol: protocolResponses, Context: 4194304, Output: 4194304, Inputs: []string{"text", "image", "pdf"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
	{Key: "subq-savant-1.5", Name: "SubQ Savant 1.5", Protocol: protocolResponses, Context: 4194304, Output: 4194304, Inputs: []string{"text", "image", "pdf"}, Reasoning: true, ToolCall: true, Efforts: []string{"low", "high", "max"}},
}

type listedLimit struct {
	Context float64 `json:"context"`
	Input   float64 `json:"input"`
	Output  float64 `json:"output"`
}

type listedModalities struct {
	Input  []string `json:"input"`
	Output []string `json:"output"`
}

type listedCaps struct {
	Tools struct {
		Supported *bool `json:"supported"`
	} `json:"tools"`
	Reasoning struct {
		Supported bool     `json:"supported"`
		Toggle    bool     `json:"toggle"`
		Effort    []string `json:"effort"`
	} `json:"reasoning"`
}

type listedModel struct {
	ID             string                     `json:"id"`
	Name           string                     `json:"name"`
	Type           string                     `json:"type"`
	Status         string                     `json:"status"`
	Lifecycle      string                     `json:"lifecycle"`
	Deprecated     bool                       `json:"deprecated"`
	DeprecatedAt   any                        `json:"deprecated_at"`
	RetirementDate any                        `json:"retirement_date"`
	ReleaseDate    string                     `json:"release_date"`
	Limit          listedLimit                `json:"limit"`
	Modalities     listedModalities           `json:"modalities"`
	Capabilities   listedCaps                 `json:"capabilities"`
	API            map[string]json.RawMessage `json:"api"`
	RecommendedAPI string                     `json:"recommended_api"`
}

type catalogModel struct {
	Name     string `json:"name"`
	Provider struct {
		NPM string `json:"npm"`
		API string `json:"api"`
	} `json:"provider"`
	Limit struct {
		Context float64 `json:"context"`
		Input   float64 `json:"input"`
		Output  float64 `json:"output"`
	} `json:"limit"`
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Reasoning        bool   `json:"reasoning"`
	ToolCall         *bool  `json:"tool_call"`
	Status           string `json:"status"`
	Lifecycle        string `json:"lifecycle"`
	Deprecated       bool   `json:"deprecated"`
	DeprecatedAt     any    `json:"deprecated_at"`
	RetirementDate   any    `json:"retirement_date"`
	ReleaseDate      string `json:"release_date"`
	ReasoningOptions []struct {
		Type   string   `json:"type"`
		Values []string `json:"values"`
	} `json:"reasoning_options"`
}

type discoveryState struct {
	mu        sync.Mutex
	known     map[string]goModel
	listedAt  time.Time
	attempted time.Time
	retryAt   time.Time
	refresh   chan struct{}
}

var bootstrapModelIndex = bootstrapModels()

func bootstrapModels() map[string]goModel {
	out := make(map[string]goModel, len(bootstrapCatalogue))
	for _, seed := range bootstrapCatalogue {
		inputs := append([]string(nil), seed.Inputs...)
		if len(inputs) == 0 {
			inputs = []string{"text"}
		}
		output := seed.Output
		if output <= 0 {
			output = 65536
		}
		out[strings.ToLower(seed.Key)] = goModel{
			Key:         seed.Key,
			Name:        seed.Name,
			Protocol:    seed.Protocol,
			Context:     seed.Context,
			InputLimit:  seed.InputLimit,
			Output:      output,
			Inputs:      inputs,
			Outputs:     []string{"text"},
			Reasoning:   seed.Reasoning,
			ToggleThink: seed.ToggleThink,
			ToolCall:    seed.ToolCall,
			Efforts:     append([]string(nil), seed.Efforts...),
			Status:      "active",
		}
	}
	return out
}

func (d *discoveryState) current() map[string]goModel {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.known != nil {
		return d.known
	}
	return bootstrapModelIndex
}

func parseListing(body []byte) ([]listedModel, error) {
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &envelope) == nil && len(envelope.Data) > 0 && string(envelope.Data) != "null" {
		var items []listedModel
		if json.Unmarshal(envelope.Data, &items) == nil {
			return items, nil
		}
	}
	if strings.HasPrefix(strings.TrimSpace(string(body)), "[") {
		var items []listedModel
		if json.Unmarshal(body, &items) == nil {
			return items, nil
		}
	}
	return nil, errors.New("OpenCode Go returned no model list")
}

func parseCatalog(body []byte) map[string]catalogModel {
	var root map[string]struct {
		Models map[string]catalogModel `json:"models"`
	}
	if json.Unmarshal(body, &root) != nil {
		return nil
	}
	if provider, ok := root["opencode-go"]; ok && len(provider.Models) > 0 {
		return provider.Models
	}
	if provider, ok := root["opencode"]; ok {
		return provider.Models
	}
	return nil
}

func (m listedModel) retired() bool {
	if m.Deprecated || m.DeprecatedAt != nil || m.RetirementDate != nil {
		return true
	}
	for _, value := range []string{m.Status, m.Lifecycle} {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "deprecated", "retired", "disabled":
			return true
		}
	}
	return false
}

func (m listedModel) isChat() bool {
	value := strings.ToLower(strings.TrimSpace(m.Type))
	return value == "" || value == "chat"
}

func (m listedModel) protocol() string {
	for _, pair := range []struct {
		key      string
		protocol string
	}{
		{"chat-completions", protocolChat},
		{"responses", protocolResponses},
		{"messages", protocolAnthropic},
		{"generate-content", protocolGemini},
	} {
		if _, ok := m.API[pair.key]; ok {
			return pair.protocol
		}
	}
	return ""
}

func sdkProtocol(npm, api string) string {
	lowerNPM := strings.ToLower(strings.TrimSpace(npm))
	lowerAPI := strings.ToLower(strings.TrimSpace(api))
	switch {
	case strings.Contains(lowerNPM, "anthropic"), strings.Contains(lowerAPI, "/anthropic"):
		return protocolAnthropic
	case strings.Contains(lowerNPM, "google"), strings.Contains(lowerAPI, "/google"):
		return protocolGemini
	case lowerNPM == "@ai-sdk/openai", lowerAPI == "responses":
		return protocolResponses
	case strings.Contains(lowerNPM, "openai"), strings.Contains(lowerAPI, "/openai"):
		return protocolChat
	default:
		return ""
	}
}

func catalogRetired(m catalogModel) bool {
	if m.Deprecated || m.DeprecatedAt != nil || m.RetirementDate != nil {
		return true
	}
	for _, value := range []string{m.Status, m.Lifecycle} {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "deprecated", "retired", "disabled":
			return true
		}
	}
	return false
}

func buildModels(items []listedModel, catalog map[string]catalogModel) map[string]goModel {
	out := make(map[string]goModel, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" || !item.isChat() || item.retired() {
			continue
		}
		rawCatalog, inCatalog := catalog[id]
		if inCatalog && catalogRetired(rawCatalog) {
			continue
		}
		protocol := item.protocol()
		if protocol == "" && inCatalog {
			protocol = sdkProtocol(rawCatalog.Provider.NPM, rawCatalog.Provider.API)
		}
		if protocol == "" {
			protocol = inferProtocol(id)
		}
		if protocol == "" {
			continue
		}
		out[strings.ToLower(id)] = modelFromListing(item, rawCatalog, inCatalog, protocol)
	}
	return out
}

func inferProtocol(id string) string {
	lower := strings.ToLower(strings.TrimSpace(id))
	switch {
	case strings.HasPrefix(lower, "gpt-"), strings.HasPrefix(lower, "grok-"), strings.HasPrefix(lower, "muse-"), strings.HasPrefix(lower, "subq-"):
		return protocolResponses
	case strings.HasPrefix(lower, "claude-"), strings.HasPrefix(lower, "qwen"), lower == "minimax-m3", lower == "minimax-m2.7":
		return protocolAnthropic
	case strings.HasPrefix(lower, "gemini-"):
		return protocolGemini
	case strings.Contains(lower, "embedding"), strings.HasPrefix(lower, "gemini-decision"), strings.HasPrefix(lower, "gpt-6-luna-decision"), strings.HasPrefix(lower, "jev-"):
		return ""
	default:
		return protocolChat
	}
}

func modelFromListing(item listedModel, catalog catalogModel, inCatalog bool, protocol string) goModel {
	context := int64(item.Limit.Context)
	if context <= 0 && inCatalog {
		context = int64(catalog.Limit.Context)
	}
	if context <= 0 {
		context = 262144
	}
	inputLimit := int64(item.Limit.Input)
	if inputLimit <= 0 && inCatalog {
		inputLimit = int64(catalog.Limit.Input)
	}
	output := int64(item.Limit.Output)
	if output <= 0 && inCatalog {
		output = int64(catalog.Limit.Output)
	}
	if output <= 0 {
		output = 65536
	}
	inputs := normalizeModalities(item.Modalities.Input)
	if len(inputs) == 0 && inCatalog {
		inputs = normalizeModalities(catalog.Modalities.Input)
	}
	if len(inputs) == 0 {
		inputs = []string{"text"}
	}
	outputs := normalizeModalities(item.Modalities.Output)
	if len(outputs) == 0 {
		outputs = []string{"text"}
	}
	reasoning := item.Capabilities.Reasoning.Supported
	if !reasoning && inCatalog {
		reasoning = catalog.Reasoning
	}
	toggleThinking := item.Capabilities.Reasoning.Toggle
	efforts := append([]string(nil), item.Capabilities.Reasoning.Effort...)
	if inCatalog {
		for _, option := range catalog.ReasoningOptions {
			if option.Type == "effort" && len(efforts) == 0 {
				efforts = append(efforts, option.Values...)
			} else if option.Type == "toggle" {
				toggleThinking = true
			}
		}
	}
	toolCall := true
	if item.Capabilities.Tools.Supported != nil {
		toolCall = *item.Capabilities.Tools.Supported
	} else if inCatalog && catalog.ToolCall != nil {
		toolCall = *catalog.ToolCall
	}
	return goModel{
		Key:         strings.TrimSpace(item.ID),
		Name:        firstNonEmpty(item.Name, catalog.Name, item.ID),
		Protocol:    protocol,
		Context:     context,
		InputLimit:  inputLimit,
		Output:      output,
		Inputs:      inputs,
		Outputs:     outputs,
		Reasoning:   reasoning,
		ToggleThink: toggleThinking,
		ToolCall:    toolCall,
		Efforts:     dedupeStrings(efforts),
		Status:      firstNonEmpty(item.Status, catalog.Status, "active"),
		ReleaseDate: firstNonEmpty(item.ReleaseDate, catalog.ReleaseDate),
	}
}

func normalizeModalities(values []string) []string {
	order := []string{"text", "image", "audio", "video", "pdf"}
	seen := map[string]bool{}
	for _, raw := range values {
		value := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case value == "text":
			seen["text"] = true
		case strings.HasPrefix(value, "image"):
			seen["image"] = true
		case strings.HasPrefix(value, "audio"):
			seen["audio"] = true
		case strings.HasPrefix(value, "video"):
			seen["video"] = true
		case value == "pdf" || strings.HasPrefix(value, "application/pdf"):
			seen["pdf"] = true
		}
	}
	var out []string
	for _, value := range order {
		if seen[value] {
			out = append(out, value)
		}
	}
	return out
}

func dedupeStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func fetchListing(sender httpSender, cfg config) ([]listedModel, error) {
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodGet,
		URL:    strings.TrimRight(cfg.BaseURL, "/") + "/v1/models",
		Headers: http.Header{
			"Accept":     {"application/json"},
			"User-Agent": {cfg.UserAgent},
		},
	})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("OpenCode Go model list is unavailable")
	}
	return parseListing(resp.Body)
}

func fetchCatalog(sender httpSender, cfg config) map[string]catalogModel {
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodGet,
		URL:    catalogURL,
		Headers: http.Header{
			"Accept":     {"application/json"},
			"User-Agent": {cfg.UserAgent},
		},
	})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	return parseCatalog(resp.Body)
}

func (cfg config) discover(sender httpSender, force bool) map[string]goModel {
	d := cfg.models
	d.mu.Lock()
	if active := d.refresh; active != nil {
		d.mu.Unlock()
		<-active
		return d.current()
	}
	now := time.Now()
	if now.Before(d.retryAt) ||
		(!force && now.Sub(d.listedAt) < listingTTL) ||
		(force && now.Sub(d.attempted) < relistAfter) {
		d.mu.Unlock()
		return d.current()
	}
	done := make(chan struct{})
	d.refresh = done
	d.mu.Unlock()

	var built map[string]goModel
	func() {
		defer func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.attempted = time.Now()
			if len(built) > 0 {
				d.known, d.listedAt = built, d.attempted
				d.retryAt = time.Time{}
			} else {
				d.retryAt = d.attempted.Add(listingFailureDelay)
			}
			d.refresh = nil
			close(done)
		}()
		built = cfg.fetchModelIndex(sender)
	}()
	return d.current()
}

func (cfg config) fetchModelIndex(sender httpSender) map[string]goModel {
	listed, err := fetchListing(sender, cfg)
	if err != nil {
		return nil
	}
	needCatalog := false
	for _, item := range listed {
		if item.isChat() && !item.retired() && item.protocol() == "" {
			needCatalog = true
			break
		}
	}
	var catalog map[string]catalogModel
	if needCatalog {
		catalog = fetchCatalog(sender, cfg)
	}
	return buildModels(listed, catalog)
}

func allModelInfos(models map[string]goModel) []pluginapi.ModelInfo {
	keys := make([]string, 0, len(models))
	for key := range models {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]pluginapi.ModelInfo, 0, len(keys))
	for _, key := range keys {
		model := models[key]
		lower := strings.ToLower(strings.TrimSpace(model.Key))
		if lower == "" {
			continue
		}
		inputLimit := model.InputLimit
		if inputLimit <= 0 {
			inputLimit = model.Context
		}
		info := pluginapi.ModelInfo{
			ID:                         lower,
			Object:                     "model",
			OwnedBy:                    credentialProvider,
			Type:                       credentialProvider,
			Name:                       model.Name,
			DisplayName:                model.Name,
			ContextLength:              model.Context,
			InputTokenLimit:            inputLimit,
			OutputTokenLimit:           model.Output,
			MaxCompletionTokens:        model.Output,
			SupportedGenerationMethods: []string{"chat.completions"},
			SupportedInputModalities:   append([]string(nil), model.Inputs...),
			SupportedOutputModalities:  append([]string(nil), model.Outputs...),
		}
		if len(info.SupportedInputModalities) == 0 {
			info.SupportedInputModalities = []string{"text"}
		}
		if len(info.SupportedOutputModalities) == 0 {
			info.SupportedOutputModalities = []string{"text"}
		}
		if model.Reasoning || model.ToggleThink || len(model.Efforts) > 0 {
			levels := append([]string(nil), model.Efforts...)
			if len(levels) == 0 && model.Reasoning {
				levels = []string{"low", "medium", "high"}
			}
			info.Thinking = &pluginapi.ThinkingSupport{
				Levels:      levels,
				ZeroAllowed: model.ToggleThink || containsFold(levels, "none"),
			}
		}
		out = append(out, info)
	}
	return out
}

func catalogModels() []pluginapi.ModelInfo {
	return allModelInfos(getConfig().models.current())
}

func staticModels() pluginapi.ModelResponse {
	cfg := getConfig()
	return cfg.modelResponse(cfg.models.current())
}

func modelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	if _, err := readCredential(req.StorageJSON); err != nil {
		return pluginapi.ModelResponse{}, pluginabi.NewError("invalid_auth", "invalid OpenCode Go credential", http.StatusUnauthorized)
	}
	cfg := getConfig()
	return cfg.modelResponse(cfg.discover(sender, false)), nil
}

func (cfg config) modelResponse(models map[string]goModel) pluginapi.ModelResponse {
	all := allModelInfos(models)
	kept := all[:0]
	for _, info := range all {
		if !cfg.modelExcluded(info.ID) {
			kept = append(kept, info)
		}
	}
	return pluginapi.ModelResponse{Provider: credentialProvider, Models: kept}
}

func (cfg config) findModel(sender httpSender, requested string) (goModel, bool) {
	want := strings.ToLower(strings.TrimSpace(trimModelPrefix(requested)))
	if want == "" || cfg.modelExcluded(want) {
		return goModel{}, false
	}
	if model, ok := cfg.discover(sender, false)[want]; ok {
		return model, true
	}
	model, ok := cfg.discover(sender, true)[want]
	return model, ok
}

func trimModelPrefix(model string) string {
	value := strings.TrimSpace(model)
	for {
		first, rest, ok := strings.Cut(value, "/")
		if !ok || rest == "" {
			return value
		}
		switch strings.ToLower(first) {
		case credentialProvider, oauthAlias, "opencode_go", "auth":
			value = rest
		default:
			return rest
		}
	}
}

func splitThinkingSuffix(model string) (base, suffix string, ok bool) {
	index := strings.LastIndex(model, "(")
	if index < 0 || !strings.HasSuffix(model, ")") {
		return model, "", false
	}
	return strings.TrimSpace(model[:index]), strings.TrimSpace(model[index+1 : len(model)-1]), true
}

func containsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}

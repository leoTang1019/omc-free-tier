package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	senseNovaModelsTTL       = time.Minute
	senseNovaDefaultContext  = int64(131_072)
	senseNovaChatCompletions = "/chat/completions"
	senseNovaModelsPath      = "/models"
)

var senseNovaUnroutable = map[string]struct{}{
	"sensenova-6.7-flash-lite": {},
	"deepseek-v4.1-flash":      {},
	"sensenova-u1.6-lite":      {}, // image generation model, not chat completions
}

type senseNovaModel struct {
	Key           string
	Name          string
	Description   string
	Context       int64
	Output        int64
	Created       int64
	Inputs        []string
	Outputs       []string
	Reasoning     bool
	Efforts       []string
	DefaultEffort string
	ZeroAllowed   bool
}

var senseNovaFallbackCatalogue = []senseNovaModel{
	{
		Key: "sensenova-6.9-flash", Name: "SenseNova 6.9 Flash",
		Description: "Latest high-performance multimodal agent model for complex real-world tasks.",
		Context:     1_048_576, Output: 393_216, Inputs: []string{"text", "image"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: []string{"none", "low", "high", "max"}, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "sensenova-6.8-flash-lite", Name: "SenseNova 6.8 Flash Lite",
		Description: "Lightweight multimodal agent model optimized for data analysis and complex information presentation.",
		Context:     262_144, Output: 65_536, Inputs: []string{"text", "image"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: []string{"none", "low", "medium", "high", "max"}, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "deepseek-flash", Name: "DeepSeek V4.1 Flash",
		Description: "DeepSeek's efficient model for complex reasoning, coding and agentic workflows.",
		Context:     1_048_576, Output: 393_216, Inputs: []string{"text", "image"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: []string{"none", "low", "high", "max"}, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "glm-5.3", Name: "GLM-5.3",
		Description: "Z.ai's flagship model for software engineering and long-horizon agent tasks.",
		Context:     1_048_576, Output: 131_072, Inputs: []string{"text"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: []string{"low", "high", "max"}, DefaultEffort: "max", ZeroAllowed: false,
	},
	{
		Key: "kimi-k3", Name: "Kimi K3",
		Description: "Moonshot AI's multimodal model for long-horizon coding, reasoning and research.",
		Context:     1_048_576, Output: 131_072, Inputs: []string{"text", "image"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: []string{"none", "low", "medium", "high", "max"}, DefaultEffort: "max", ZeroAllowed: true,
	},
}

func knownSenseNovaModel(id string) (senseNovaModel, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, m := range senseNovaFallbackCatalogue {
		if strings.ToLower(m.Key) == id {
			return m, true
		}
	}
	return senseNovaModel{}, false
}

type senseNovaListedModel struct {
	ID               string   `json:"id"`
	Created          int64    `json:"created"`
	ContextLength    int64    `json:"context_length"`
	MaxOutputLength  int64    `json:"max_output_length"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Businesses       []string `json:"businesses"`
}

func parseSenseNovaListing(body []byte) ([]senseNovaListedModel, error) {
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &envelope) == nil && len(envelope.Data) > 0 && string(envelope.Data) != "null" {
		var items []senseNovaListedModel
		if json.Unmarshal(envelope.Data, &items) == nil {
			return items, nil
		}
	}
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		var items []senseNovaListedModel
		if json.Unmarshal(body, &items) == nil {
			return items, nil
		}
	}
	return nil, errors.New("SenseNova returned an invalid model list")
}

func normalizeSenseNovaListing(items []senseNovaListedModel) []senseNovaModel {
	seen := make(map[string]struct{}, len(items))
	out := make([]senseNovaModel, 0, len(items))
	for _, item := range items {
		key := strings.TrimSpace(item.ID)
		lower := strings.ToLower(key)
		if key == "" || lower == "" {
			continue
		}
		if _, skip := senseNovaUnroutable[lower]; skip {
			continue
		}
		if len(item.OutputModalities) > 0 && !containsFold(item.OutputModalities, "text") {
			continue
		}
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		known, ok := knownSenseNovaModel(lower)
		m := senseNovaModel{Key: key, Name: key, Created: item.Created, Outputs: []string{"text"}}
		if ok {
			m = known
			m.Key = key
			m.Created = item.Created
		}
		if item.ContextLength > 0 {
			m.Context = item.ContextLength
		}
		if item.MaxOutputLength > 0 {
			m.Output = item.MaxOutputLength
		}
		if m.Context <= 0 {
			m.Context = senseNovaDefaultContext
		}
		if len(item.InputModalities) > 0 {
			m.Inputs = normalizeModalities(item.InputModalities)
		}
		if len(m.Inputs) == 0 {
			m.Inputs = []string{"text"}
		}
		m.Outputs = []string{"text"}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Key) < strings.ToLower(out[j].Key) })
	return out
}

func containsFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), want) {
			return true
		}
	}
	return false
}

func normalizeModalities(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		v := strings.ToLower(strings.TrimSpace(value))
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

type senseNovaModelCacheEntry struct {
	models  []senseNovaModel
	fetched time.Time
}

var senseNovaModelsMu sync.Mutex
var senseNovaModelsCache = map[string]senseNovaModelCacheEntry{}

func senseNovaCacheKey(c senseNovaCredential) (string, error) {
	base, err := c.baseURL()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(c.key()))
	return base + "|" + hex.EncodeToString(sum[:8]), nil
}

func invalidateSenseNovaModels(c senseNovaCredential) {
	key, err := senseNovaCacheKey(c)
	if err != nil {
		return
	}
	senseNovaModelsMu.Lock()
	delete(senseNovaModelsCache, key)
	senseNovaModelsMu.Unlock()
}

func fetchSenseNovaModels(sender httpSender, c senseNovaCredential, force bool) ([]senseNovaModel, bool, error) {
	cacheKey, err := senseNovaCacheKey(c)
	if err != nil {
		return nil, false, err
	}
	if !force {
		senseNovaModelsMu.Lock()
		entry, ok := senseNovaModelsCache[cacheKey]
		senseNovaModelsMu.Unlock()
		if ok && time.Since(entry.fetched) < senseNovaModelsTTL {
			return append([]senseNovaModel(nil), entry.models...), true, nil
		}
	}
	base, err := c.baseURL()
	if err != nil {
		return nil, false, err
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodGet,
		URL:    base + senseNovaModelsPath,
		Headers: http.Header{
			"Authorization": {"Bearer " + c.key()},
			"Accept":        {"application/json"},
			"User-Agent":    {"omc-free-tier/" + pluginVersion},
		},
	})
	if err != nil {
		return nil, false, senseNovaTransportFailure(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, senseNovaHTTPFailure(c, resp.StatusCode, resp.Headers, resp.Body)
	}
	items, err := parseSenseNovaListing(resp.Body)
	if err != nil {
		return nil, false, pluginabi.NewError("upstream_error", "SenseNova returned an invalid model list", http.StatusBadGateway)
	}
	models := normalizeSenseNovaListing(items)
	senseNovaModelsMu.Lock()
	senseNovaModelsCache[cacheKey] = senseNovaModelCacheEntry{models: append([]senseNovaModel(nil), models...), fetched: time.Now()}
	senseNovaModelsMu.Unlock()
	return models, false, nil
}

func filterSenseNovaModels(models []senseNovaModel) []senseNovaModel {
	out := make([]senseNovaModel, 0, len(models))
	for _, m := range models {
		if senseNovaModelExcluded(m.Key) || modelDisabled(senseNovaProvider, m.Key) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func resolveSenseNovaModel(sender httpSender, c senseNovaCredential, requested string) (senseNovaModel, error) {
	want := strings.ToLower(strings.TrimSpace(requested))
	if want == "" || providerDisabled(senseNovaProvider) || senseNovaModelExcluded(want) || modelConfigDisabled(senseNovaProvider, want) {
		return senseNovaModel{}, senseNovaUnknownModel(want, nil)
	}
	models, cached, err := fetchSenseNovaModels(sender, c, false)
	if err != nil {
		return senseNovaModel{}, err
	}
	if m, ok := matchSenseNovaModel(models, want); ok && !senseNovaModelExcluded(m.Key) {
		return m, nil
	}
	if cached {
		models, _, err = fetchSenseNovaModels(sender, c, true)
		if err != nil {
			return senseNovaModel{}, err
		}
		if m, ok := matchSenseNovaModel(models, want); ok && !senseNovaModelExcluded(m.Key) {
			return m, nil
		}
	}
	return senseNovaModel{}, senseNovaUnknownModel(want, filterSenseNovaModels(models))
}

func matchSenseNovaModel(models []senseNovaModel, want string) (senseNovaModel, bool) {
	for _, m := range models {
		if strings.ToLower(m.Key) == want {
			return m, true
		}
	}
	return senseNovaModel{}, false
}

func senseNovaUnknownModel(model string, models []senseNovaModel) error {
	names := make([]string, 0, len(models))
	for _, m := range models {
		names = append(names, strings.ToLower(m.Key))
	}
	sort.Strings(names)
	message := fmt.Sprintf("model %q is not available on SenseNova now", model)
	if len(names) > 0 {
		message += "; available models: " + strings.Join(names, ", ")
	}
	return pluginabi.NewError("unknown_model", message, http.StatusBadRequest)
}

func senseNovaModelInfo(m senseNovaModel) pluginapi.ModelInfo {
	id := strings.ToLower(strings.TrimSpace(m.Key))
	inputs := normalizeModalities(m.Inputs)
	if len(inputs) == 0 {
		inputs = []string{"text"}
	}
	info := pluginapi.ModelInfo{
		ID:                         id,
		Name:                       firstNonEmpty(m.Name, id),
		DisplayName:                firstNonEmpty(m.Name, id),
		Description:                strings.TrimSpace(m.Description),
		Object:                     "model",
		Created:                    m.Created,
		OwnedBy:                    senseNovaProvider,
		Type:                       senseNovaProvider,
		ContextLength:              m.Context,
		InputTokenLimit:            m.Context,
		OutputTokenLimit:           m.Output,
		MaxCompletionTokens:        m.Output,
		SupportedInputModalities:   inputs,
		SupportedOutputModalities:  []string{"text"},
		SupportedGenerationMethods: []string{"chat.completions"},
	}
	if m.Reasoning || len(m.Efforts) > 0 {
		thinking := &pluginapi.ThinkingSupport{ZeroAllowed: m.ZeroAllowed}
		if len(m.Efforts) > 0 {
			thinking.Levels = append([]string(nil), m.Efforts...)
			thinking.ZeroAllowed = containsFold(m.Efforts, "none")
		}
		info.Thinking = thinking
	}
	return info
}

func senseNovaModelResponse(models []senseNovaModel) pluginapi.ModelResponse {
	sort.Slice(models, func(i, j int) bool { return strings.ToLower(models[i].Key) < strings.ToLower(models[j].Key) })
	out := pluginapi.ModelResponse{Provider: senseNovaProvider, Models: make([]pluginapi.ModelInfo, 0, len(models))}
	for _, m := range models {
		if strings.TrimSpace(m.Key) == "" {
			continue
		}
		out.Models = append(out.Models, qualifyModelInfo(senseNovaProvider, senseNovaModelInfo(m)))
	}
	return out
}

func senseNovaStaticModels() pluginapi.ModelResponse {
	if providerDisabled(senseNovaProvider) {
		return pluginapi.ModelResponse{Provider: senseNovaProvider, Models: []pluginapi.ModelInfo{}}
	}
	return senseNovaModelResponse(filterSenseNovaModels(senseNovaFallbackCatalogue))
}

func senseNovaModelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	c, err := readSenseNovaCredential(req.StorageJSON)
	if err != nil {
		return pluginapi.ModelResponse{}, pluginabi.NewError("invalid_auth", "invalid SenseNova credential", http.StatusUnauthorized)
	}
	if providerDisabled(senseNovaProvider) {
		return pluginapi.ModelResponse{Provider: senseNovaProvider, Models: []pluginapi.ModelInfo{}}, nil
	}
	models, _, err := fetchSenseNovaModels(sender, c, false)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	return senseNovaModelResponse(filterSenseNovaModels(models)), nil
}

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
	miniMaxCodeModelsTTL    = time.Minute
	miniMaxCodeModelsMinTTL = time.Second
	miniMaxCodeModelsMaxTTL = time.Hour
)

type miniMaxCodeModel struct {
	Key           string
	Name          string
	Description   string
	Context       int64
	Output        int64
	Inputs        []string
	Reasoning     bool
	Efforts       []string
	DefaultEffort string
	ZeroAllowed   bool
}

var miniMaxCodeEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// miniMaxCodeFallbackCatalogue is used until the account's own live model
// config is available. Model limits and effort ladders follow MiniMax Code's
// published model config.
var miniMaxCodeFallbackCatalogue = []miniMaxCodeModel{
	{
		Key: "MiniMax-M4", Name: "M4",
		Description: "MiniMax M4; latest coding and agentic model.",
		Context:     400_000, Output: 128_000,
		Inputs: []string{"text", "image", "video"}, Reasoning: true,
		Efforts: append([]string(nil), miniMaxCodeEfforts...), ZeroAllowed: false,
	},
	{
		Key: "MiniMax-M3.1-Flash", Name: "M3.1-Flash",
		Description: "MiniMax M3.1 Flash; thinking is always on.",
		Context:     512_000, Output: 128_000,
		Inputs: []string{"text", "image", "video"}, Reasoning: true,
		Efforts: append([]string(nil), miniMaxCodeEfforts...), ZeroAllowed: false,
	},
	{
		Key: "MiniMax-M3", Name: "M3",
		Description: "MiniMax M3; adaptive thinking that can be disabled.",
		Context:     512_000, Output: 128_000,
		Inputs: []string{"text", "image", "video"}, Reasoning: true,
		ZeroAllowed: true,
	},
}

func knownMiniMaxCodeModel(id string) (miniMaxCodeModel, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, model := range miniMaxCodeFallbackCatalogue {
		if strings.ToLower(model.Key) == want {
			return model, true
		}
	}
	return miniMaxCodeModel{}, false
}

func miniMaxCodeMediaModelID(id string) bool {
	lower := strings.ToLower(strings.TrimSpace(id))
	for _, token := range []string{"image", "video", "hailuo", "audio", "speech", "music", "tts", "embed", "rerank"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func miniMaxCodeStringSlice(value any) []string {
	items, ok := value.([]any)
	if !ok {
		if single, ok := value.(string); ok && strings.TrimSpace(single) != "" {
			return []string{strings.TrimSpace(single)}
		}
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		text := miniMaxCodeAsString(item)
		if text == "" {
			continue
		}
		key := strings.ToLower(text)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, text)
	}
	return out
}

func parseMiniMaxCodeModelObject(key string, raw json.RawMessage) (miniMaxCodeModel, bool) {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return miniMaxCodeModel{}, false
	}
	id := firstNonEmpty(strings.TrimSpace(key), miniMaxCodeFirstString(doc, "id", "model", "model_name", "name"))
	if id == "" || miniMaxCodeMediaModelID(id) {
		return miniMaxCodeModel{}, false
	}
	model := miniMaxCodeModel{
		Key:         id,
		Name:        firstNonEmpty(miniMaxCodeFirstString(doc, "display_name", "name"), id),
		Description: miniMaxCodeFirstString(doc, "description", "desc"),
		Inputs:      []string{"text"},
	}
	if modalities := miniMaxCodeNestedMap(doc, "modalities"); modalities != nil {
		if inputs := miniMaxCodeStringSlice(modalities["input"]); len(inputs) > 0 {
			model.Inputs = inputs
		}
		if outputs := miniMaxCodeStringSlice(modalities["output"]); len(outputs) > 0 && !containsFold(outputs, "text") {
			return miniMaxCodeModel{}, false
		}
	}
	if len(model.Inputs) == 0 {
		model.Inputs = []string{"text"}
	}
	if !containsFold(model.Inputs, "text") {
		model.Inputs = append([]string{"text"}, model.Inputs...)
	}
	if attachment, ok := miniMaxCodeAsBool(doc["attachment"]); ok && attachment && !containsFold(model.Inputs, "image") {
		model.Inputs = append(model.Inputs, "image")
	}
	if limit := miniMaxCodeNestedMap(doc, "limit"); limit != nil {
		if value, ok := miniMaxCodeFirstNumber(limit, "context", "context_length", "max_input_tokens"); ok && value > 0 {
			model.Context = int64(value)
		}
		if value, ok := miniMaxCodeFirstNumber(limit, "output", "max_output_tokens", "max_tokens"); ok && value > 0 {
			model.Output = int64(value)
		}
	}
	if model.Context <= 0 {
		if value, ok := miniMaxCodeFirstNumber(doc, "context_length", "context", "max_input_tokens", "maxInputTokens"); ok && value > 0 {
			model.Context = int64(value)
		}
	}
	if model.Output <= 0 {
		if value, ok := miniMaxCodeFirstNumber(doc, "max_output_length", "max_output_tokens", "output", "maxOutputTokens"); ok && value > 0 {
			model.Output = int64(value)
		}
	}
	if reasoning, ok := miniMaxCodeAsBool(doc["reasoning"]); ok {
		model.Reasoning = reasoning
	}
	rawEfforts := []string(nil)
	if thinking := miniMaxCodeNestedMap(doc, "thinking"); thinking != nil {
		rawEfforts = miniMaxCodeStringSlice(thinking["effortOptions"])
		if len(rawEfforts) == 0 {
			rawEfforts = miniMaxCodeStringSlice(thinking["effort_options"])
		}
		model.DefaultEffort = miniMaxCodeFirstString(thinking, "defaultEffort", "default_effort")
		if len(rawEfforts) > 0 {
			model.Reasoning = true
		}
	}
	if len(rawEfforts) == 0 {
		rawEfforts = miniMaxCodeStringSlice(doc["effort_options"])
	}
	if config := miniMaxCodeNestedMap(doc, "thinking_config"); config != nil {
		switch strings.ToLower(miniMaxCodeFirstString(config, "mode")) {
		case "switchable":
			model.Reasoning = true
			model.ZeroAllowed = true
		case "forced_on":
			model.Reasoning = true
			model.ZeroAllowed = false
		case "forced_off":
			model.Reasoning = false
			model.ZeroAllowed = false
		}
	}
	for _, effort := range rawEfforts {
		lower := strings.ToLower(strings.TrimSpace(effort))
		if lower == "" || lower == "default" {
			continue
		}
		if lower == "none" || lower == "off" || lower == "disabled" {
			model.ZeroAllowed = true
			continue
		}
		model.Efforts = append(model.Efforts, effort)
	}
	if model.ZeroAllowed {
		model.Reasoning = true
	}
	if !model.Reasoning && len(model.Efforts) > 0 {
		model.Reasoning = true
	}
	return model, true
}

func parseMiniMaxCodeModelArray(raw json.RawMessage) ([]miniMaxCodeModel, bool) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, false
	}
	out := make([]miniMaxCodeModel, 0, len(items))
	for _, item := range items {
		if model, ok := parseMiniMaxCodeModelObject("", item); ok {
			out = append(out, model)
		}
	}
	return miniMaxCodeDedupeModels(out), true
}

func miniMaxCodeDedupeModels(models []miniMaxCodeModel) []miniMaxCodeModel {
	seen := make(map[string]struct{}, len(models))
	out := make([]miniMaxCodeModel, 0, len(models))
	for _, model := range models {
		key := strings.ToLower(strings.TrimSpace(model.Key))
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, model)
	}
	return out
}

func parseMiniMaxCodeModelCollection(raw json.RawMessage, order []string, whitelist map[string]struct{}) ([]miniMaxCodeModel, bool) {
	var byID map[string]json.RawMessage
	if json.Unmarshal(raw, &byID) == nil && byID != nil {
		keys := make([]string, 0, len(byID))
		seen := make(map[string]struct{}, len(byID))
		for _, id := range order {
			if _, ok := byID[id]; !ok {
				continue
			}
			keys = append(keys, id)
			seen[id] = struct{}{}
		}
		rest := make([]string, 0, len(byID)-len(keys))
		for id := range byID {
			if _, ok := seen[id]; !ok {
				rest = append(rest, id)
			}
		}
		sort.Strings(rest)
		keys = append(keys, rest...)
		out := make([]miniMaxCodeModel, 0, len(keys))
		for _, id := range keys {
			if len(whitelist) > 0 {
				if _, ok := whitelist[strings.ToLower(strings.TrimSpace(id))]; !ok {
					continue
				}
			}
			if model, ok := parseMiniMaxCodeModelObject(id, byID[id]); ok {
				out = append(out, model)
			}
		}
		return miniMaxCodeDedupeModels(out), true
	}
	if models, ok := parseMiniMaxCodeModelArray(raw); ok {
		if len(whitelist) == 0 {
			return models, true
		}
		out := make([]miniMaxCodeModel, 0, len(models))
		for _, model := range models {
			if _, ok := whitelist[strings.ToLower(model.Key)]; ok {
				out = append(out, model)
			}
		}
		return out, true
	}
	return nil, false
}

func parseMiniMaxCodeProviders(raw json.RawMessage) ([]miniMaxCodeModel, bool) {
	var providers []struct {
		ProviderID string          `json:"providerId"`
		ID         string          `json:"id"`
		Config     json.RawMessage `json:"config"`
	}
	if json.Unmarshal(raw, &providers) != nil {
		return nil, false
	}
	out := make([]miniMaxCodeModel, 0)
	for _, provider := range providers {
		providerID := strings.ToLower(firstNonEmpty(provider.ProviderID, provider.ID))
		if providerID != "" && providerID != "minimax" {
			continue
		}
		var config map[string]json.RawMessage
		if json.Unmarshal(provider.Config, &config) != nil || config == nil {
			continue
		}
		var order []string
		if rawOrder, ok := config["model_order"]; ok {
			_ = json.Unmarshal(rawOrder, &order)
		}
		whitelist := map[string]struct{}{}
		if rawWhitelist, ok := config["whitelist"]; ok {
			var values []string
			if json.Unmarshal(rawWhitelist, &values) == nil {
				for _, value := range values {
					if id := strings.ToLower(strings.TrimSpace(value)); id != "" {
						whitelist[id] = struct{}{}
					}
				}
			}
		}
		collection, ok := config["models"]
		if !ok {
			continue
		}
		if models, ok := parseMiniMaxCodeModelCollection(collection, order, whitelist); ok {
			out = append(out, models...)
		}
	}
	return miniMaxCodeDedupeModels(out), true
}

func parseMiniMaxCodeModelsBody(body []byte) ([]miniMaxCodeModel, error) {
	var root map[string]json.RawMessage
	if json.Unmarshal(body, &root) != nil {
		if models, ok := parseMiniMaxCodeModelArray(body); ok {
			return models, nil
		}
		return nil, errors.New("MiniMax Code returned an invalid model list")
	}
	if raw, ok := root["providers"]; ok {
		if models, ok := parseMiniMaxCodeProviders(raw); ok {
			return models, nil
		}
	}
	if raw, ok := root["data"]; ok {
		var data map[string]json.RawMessage
		if json.Unmarshal(raw, &data) == nil {
			if providers, ok := data["providers"]; ok {
				if models, ok := parseMiniMaxCodeProviders(providers); ok {
					return models, nil
				}
			}
			if modelsRaw, ok := data["models"]; ok {
				if models, ok := parseMiniMaxCodeModelCollection(modelsRaw, nil, nil); ok {
					return models, nil
				}
			}
		}
		if models, ok := parseMiniMaxCodeModelArray(raw); ok {
			return models, nil
		}
	}
	if raw, ok := root["models"]; ok {
		if models, ok := parseMiniMaxCodeModelCollection(raw, nil, nil); ok {
			return models, nil
		}
	}
	return nil, errors.New("MiniMax Code returned an invalid model list")
}

func parseMiniMaxCodeModelsSnapshot(body []byte) ([]miniMaxCodeModel, time.Duration, error) {
	models, err := parseMiniMaxCodeModelsBody(body)
	if err != nil {
		return nil, 0, err
	}
	ttl := miniMaxCodeModelsTTL
	var meta struct {
		TTLSeconds float64 `json:"ttlSeconds"`
	}
	if json.Unmarshal(body, &meta) == nil && meta.TTLSeconds > 0 {
		ttl = time.Duration(meta.TTLSeconds * float64(time.Second))
		if ttl < miniMaxCodeModelsMinTTL {
			ttl = miniMaxCodeModelsMinTTL
		}
		if ttl > miniMaxCodeModelsMaxTTL {
			ttl = miniMaxCodeModelsMaxTTL
		}
	}
	return models, ttl, nil
}

func miniMaxCodeFilterModels(models []miniMaxCodeModel, c miniMaxCodeCredential) []miniMaxCodeModel {
	out := make([]miniMaxCodeModel, 0, len(models))
	for _, model := range models {
		if strings.TrimSpace(model.Key) == "" {
			continue
		}
		if miniMaxCodeModelExcluded(model.Key) || modelDisabled(miniMaxCodeProvider, model.Key) {
			continue
		}
		out = append(out, model)
	}
	return out
}

func miniMaxCodeModelInfo(model miniMaxCodeModel) pluginapi.ModelInfo {
	id := strings.ToLower(strings.TrimSpace(model.Key))
	inputs := normalizeModalities(model.Inputs)
	if len(inputs) == 0 {
		inputs = []string{"text"}
	}
	name := firstNonEmpty(strings.TrimSpace(model.Name), id)
	info := pluginapi.ModelInfo{
		ID:                         id,
		Name:                       name,
		DisplayName:                name,
		Description:                strings.TrimSpace(model.Description),
		Object:                     "model",
		OwnedBy:                    miniMaxCodeProvider,
		Type:                       miniMaxCodeProvider,
		ContextLength:              model.Context,
		InputTokenLimit:            model.Context,
		OutputTokenLimit:           model.Output,
		MaxCompletionTokens:        model.Output,
		SupportedInputModalities:   inputs,
		SupportedOutputModalities:  []string{"text"},
		SupportedGenerationMethods: []string{"chat.completions"},
	}
	if model.Reasoning || len(model.Efforts) > 0 {
		thinking := &pluginapi.ThinkingSupport{ZeroAllowed: model.ZeroAllowed}
		if len(model.Efforts) > 0 {
			thinking.Levels = append([]string(nil), model.Efforts...)
			if containsFold(model.Efforts, "none") {
				thinking.ZeroAllowed = true
			}
		}
		info.Thinking = thinking
	}
	return info
}

func miniMaxCodeModelResponse(models []miniMaxCodeModel) pluginapi.ModelResponse {
	out := pluginapi.ModelResponse{Provider: miniMaxCodeProvider, Models: make([]pluginapi.ModelInfo, 0, len(models))}
	for _, model := range models {
		if strings.TrimSpace(model.Key) == "" {
			continue
		}
		out.Models = append(out.Models, qualifyModelInfo(miniMaxCodeProvider, miniMaxCodeModelInfo(model)))
	}
	return out
}

func miniMaxCodeStaticModels() pluginapi.ModelResponse {
	if providerDisabled(miniMaxCodeProvider) {
		return pluginapi.ModelResponse{Provider: miniMaxCodeProvider, Models: []pluginapi.ModelInfo{}}
	}
	return miniMaxCodeModelResponse(miniMaxCodeFilterModels(miniMaxCodeFallbackCatalogue, miniMaxCodeCredential{}))
}

type miniMaxCodeModelCacheEntry struct {
	models  []miniMaxCodeModel
	fetched time.Time
	ttl     time.Duration
}

var miniMaxCodeModelsMu sync.Mutex
var miniMaxCodeModelsCache = map[string]miniMaxCodeModelCacheEntry{}

func miniMaxCodeModelCacheKey(c miniMaxCodeCredential) string {
	sum := sha256.Sum256([]byte(c.accessToken()))
	return c.Region + "|" + miniMaxCodeBaseOverride(c) + "|" + hex.EncodeToString(sum[:8])
}

func invalidateMiniMaxCodeModels(c miniMaxCodeCredential) {
	key := miniMaxCodeModelCacheKey(c)
	miniMaxCodeModelsMu.Lock()
	delete(miniMaxCodeModelsCache, key)
	miniMaxCodeModelsMu.Unlock()
}

func cachedMiniMaxCodeModels(c miniMaxCodeCredential) ([]miniMaxCodeModel, bool) {
	key := miniMaxCodeModelCacheKey(c)
	miniMaxCodeModelsMu.Lock()
	entry, ok := miniMaxCodeModelsCache[key]
	miniMaxCodeModelsMu.Unlock()
	if !ok {
		return nil, false
	}
	ttl := entry.ttl
	if ttl <= 0 {
		ttl = miniMaxCodeModelsTTL
	}
	if time.Since(entry.fetched) >= ttl {
		return nil, false
	}
	return append([]miniMaxCodeModel(nil), entry.models...), true
}

func fetchMiniMaxCodeModels(sender httpSender, c miniMaxCodeCredential, force bool) ([]miniMaxCodeModel, bool, error) {
	key := miniMaxCodeModelCacheKey(c)
	if !force {
		miniMaxCodeModelsMu.Lock()
		entry, ok := miniMaxCodeModelsCache[key]
		miniMaxCodeModelsMu.Unlock()
		if ok {
			ttl := entry.ttl
			if ttl <= 0 {
				ttl = miniMaxCodeModelsTTL
			}
			if time.Since(entry.fetched) < ttl {
				return append([]miniMaxCodeModel(nil), entry.models...), true, nil
			}
		}
	}
	site := miniMaxCodeSiteForRegion(c.Region)
	target, err := miniMaxCodeModelsURL(site, miniMaxCodeBaseOverride(c))
	if err != nil {
		return nil, false, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodGet,
		URL:    target,
		Headers: http.Header{
			"Accept":           {"application/json"},
			"Authorization":    {miniMaxCodeBearer(c)},
			"User-Agent":       {"MiniMaxAgent"},
			"X-Mavis-Agent-Id": {"main"},
		},
	})
	if err != nil {
		return nil, false, pluginabi.NewError("transport_error", "MiniMax Code model list request failed", http.StatusServiceUnavailable)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, false, pluginabi.NewError("reauth_required", "MiniMax Code sign-in has expired; sign in again", http.StatusUnauthorized)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, pluginabi.NewError("model_error", fmt.Sprintf("MiniMax Code model list failed (HTTP %d)", resp.StatusCode), http.StatusBadGateway)
	}
	models, ttl, err := parseMiniMaxCodeModelsSnapshot(resp.Body)
	if err != nil {
		return nil, false, pluginabi.NewError("model_error", "MiniMax Code returned an invalid model list", http.StatusBadGateway)
	}
	miniMaxCodeModelsMu.Lock()
	miniMaxCodeModelsCache[key] = miniMaxCodeModelCacheEntry{
		models:  append([]miniMaxCodeModel(nil), models...),
		fetched: time.Now(),
		ttl:     ttl,
	}
	miniMaxCodeModelsMu.Unlock()
	return models, false, nil
}

func miniMaxCodeModelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	c, err := readMiniMaxCodeCredential(req.StorageJSON)
	if err != nil {
		return pluginapi.ModelResponse{}, pluginabi.NewError("invalid_auth", "invalid MiniMax Code credential", http.StatusUnauthorized)
	}
	if providerDisabled(miniMaxCodeProvider) {
		return pluginapi.ModelResponse{Provider: miniMaxCodeProvider, Models: []pluginapi.ModelInfo{}}, nil
	}
	models, _, err := fetchMiniMaxCodeModels(sender, c, false)
	if err != nil {
		var detail *pluginabi.Error
		if errors.As(err, &detail) && detail.Code == "reauth_required" {
			return pluginapi.ModelResponse{}, err
		}
		models = miniMaxCodeFallbackCatalogue
	}
	if len(models) == 0 {
		models = miniMaxCodeFallbackCatalogue
	}
	return miniMaxCodeModelResponse(miniMaxCodeFilterModels(models, c)), nil
}

func matchMiniMaxCodeModel(models []miniMaxCodeModel, want string) (miniMaxCodeModel, bool) {
	want = strings.ToLower(strings.TrimSpace(want))
	for _, model := range models {
		if strings.ToLower(strings.TrimSpace(model.Key)) == want {
			return model, true
		}
	}
	return miniMaxCodeModel{}, false
}

func miniMaxCodeUnknownModel(model string, models []miniMaxCodeModel) error {
	names := make([]string, 0, len(models))
	for _, item := range models {
		names = append(names, strings.ToLower(item.Key))
	}
	sort.Strings(names)
	message := fmt.Sprintf("model %q is not available on MiniMax Code now", model)
	if len(names) > 0 {
		message += "; available models: " + strings.Join(names, ", ")
	}
	return pluginabi.NewError("unknown_model", message, http.StatusBadRequest)
}

func resolveMiniMaxCodeModel(sender httpSender, c miniMaxCodeCredential, requested string) (miniMaxCodeModel, error) {
	want := strings.ToLower(strings.TrimSpace(requested))
	if want == "" || providerDisabled(miniMaxCodeProvider) || miniMaxCodeModelExcluded(want) || modelConfigDisabled(miniMaxCodeProvider, want) {
		return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, nil)
	}
	if models, ok := cachedMiniMaxCodeModels(c); ok {
		if model, ok := matchMiniMaxCodeModel(models, want); ok {
			if miniMaxCodeModelExcluded(model.Key) || modelConfigDisabled(miniMaxCodeProvider, model.Key) {
				return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, nil)
			}
			return model, nil
		}
		if refreshed, _, err := fetchMiniMaxCodeModels(sender, c, true); err == nil {
			if model, ok := matchMiniMaxCodeModel(refreshed, want); ok {
				if miniMaxCodeModelExcluded(model.Key) || modelConfigDisabled(miniMaxCodeProvider, model.Key) {
					return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, nil)
				}
				return model, nil
			}
			models = refreshed
		}
		return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, miniMaxCodeFilterModels(models, c))
	}
	if model, ok := knownMiniMaxCodeModel(want); ok {
		if miniMaxCodeModelExcluded(model.Key) || modelConfigDisabled(miniMaxCodeProvider, model.Key) {
			return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, nil)
		}
		return model, nil
	}
	models, _, err := fetchMiniMaxCodeModels(sender, c, false)
	if err != nil {
		var detail *pluginabi.Error
		if errors.As(err, &detail) && detail.Code == "reauth_required" {
			return miniMaxCodeModel{}, err
		}
		return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, miniMaxCodeFilterModels(miniMaxCodeFallbackCatalogue, c))
	}
	if model, ok := matchMiniMaxCodeModel(models, want); ok {
		if miniMaxCodeModelExcluded(model.Key) || modelConfigDisabled(miniMaxCodeProvider, model.Key) {
			return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, nil)
		}
		return model, nil
	}
	return miniMaxCodeModel{}, miniMaxCodeUnknownModel(want, miniMaxCodeFilterModels(models, c))
}

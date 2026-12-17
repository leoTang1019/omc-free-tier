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
	modelScopeModelsTTL      = time.Minute
	modelScopeDefaultContext = int64(131_072)
	modelScopeChatPath       = "/chat/completions"
	modelScopeModelsPath     = "/models"
)

// modelScopeNonChat lists ModelScope IDs that exist in the API-Inference
// listing but do not serve chat completions. The gateway publishes no modality
// metadata, so both an explicit set and conservative name markers are used.
var modelScopeNonChatIDs = map[string]struct{}{
	"qwen/qwen-image-edit":       {},
	"musepublic/qwen-image-edit": {},
}

var modelScopeNonChatMarkers = []string{
	"image-edit",
	"text-to-image",
	"text-to-video",
	"embedding",
	"rerank",
	"whisper",
	"-tts",
}

func modelScopeChatSupported(id string) bool {
	lower := strings.ToLower(strings.TrimSpace(id))
	if lower == "" {
		return false
	}
	if _, skip := modelScopeNonChatIDs[lower]; skip {
		return false
	}
	for _, marker := range modelScopeNonChatMarkers {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}

type modelScopeModel struct {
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

var modelScopeDeepSeekV41Efforts = []string{"none", "low", "high", "max"}
var modelScopeDeepSeekV4ProEfforts = []string{"none", "high", "xhigh"}

// modelScopeFallbackCatalogue is used when the live /v1/models listing cannot be
// read and supplies curated limits and reasoning metadata for known IDs. Limits
// follow DeepSeek's published specification for its V4 family; models without
// published figures keep the conservative plugin default context.
var modelScopeFallbackCatalogue = []modelScopeModel{
	{
		Key: "deepseek-ai/DeepSeek-V4.1-Flash-1214", Name: "DeepSeek V4.1 Flash 1214",
		Description: "DeepSeek V4.1 Flash (1214) for complex reasoning, coding and agentic workflows.",
		Context: 1_048_576, Output: 393_216, Inputs: []string{"text", "image"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: modelScopeDeepSeekV41Efforts, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "deepseek-ai/DeepSeek-V4.1-Flash-1017", Name: "DeepSeek V4.1 Flash 1017",
		Description: "DeepSeek V4.1 Flash (1017) for complex reasoning, coding and agentic workflows.",
		Context: 1_048_576, Output: 393_216, Inputs: []string{"text", "image"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: modelScopeDeepSeekV41Efforts, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "deepseek-ai/DeepSeek-V4.1-Flash", Name: "DeepSeek V4.1 Flash",
		Description: "DeepSeek V4.1 Flash for complex reasoning, coding and agentic workflows.",
		Context: 1_048_576, Output: 393_216, Inputs: []string{"text", "image"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: modelScopeDeepSeekV41Efforts, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "deepseek-ai/DeepSeek-V4-Pro", Name: "DeepSeek V4 Pro",
		Description: "DeepSeek V4 Pro for long-horizon coding and research tasks.",
		Context: 1_048_576, Output: 393_216, Inputs: []string{"text"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: modelScopeDeepSeekV4ProEfforts, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "deepseek-ai/DeepSeek-V4-Pro-0813", Name: "DeepSeek V4 Pro 0813",
		Description: "DeepSeek V4 Pro (0813) for long-horizon coding and research tasks.",
		Context: 1_048_576, Output: 393_216, Inputs: []string{"text"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: modelScopeDeepSeekV4ProEfforts, DefaultEffort: "high", ZeroAllowed: true,
	},
	{
		Key: "deepseek-ai/DeepSeek-V4-Flash-0731", Name: "DeepSeek V4 Flash 0731",
		Description: "DeepSeek V4 Flash (0731).",
		Context: 1_048_576, Output: 393_216, Inputs: []string{"text"}, Outputs: []string{"text"},
		Reasoning: true, Efforts: modelScopeDeepSeekV41Efforts, DefaultEffort: "high", ZeroAllowed: true,
	},
	{Key: "Qwen/Qwen3.5-397B-A17B", Name: "Qwen3.5 397B A17B"},
	{Key: "Qwen/Qwen3.5-122B-A10B", Name: "Qwen3.5 122B A10B"},
	{Key: "Qwen/Qwen3.5-35B-A3B", Name: "Qwen3.5 35B A3B"},
	{Key: "Qwen/Qwen3.5-27B", Name: "Qwen3.5 27B"},
	{Key: "Qwen/Qwen3.8-27B", Name: "Qwen3.8 27B"},
	{Key: "Qwen/Qwen3.8-Flash-Next", Name: "Qwen3.8 Flash Next"},
	{Key: "Qwen/Qwen4-35B-A3B", Name: "Qwen4 35B A3B"},
	{Key: "ZhipuAI/GLM-5.2", Name: "GLM-5.2"},
	{Key: "ZhipuAI/GLM-4.7-Flash", Name: "GLM-4.7-Flash"},
	{Key: "MiniMax/MiniMax-M3", Name: "MiniMax-M3"},
	{Key: "MiniMax/MiniMax-M1-80k", Name: "MiniMax-M1 80k"},
	{Key: "moonshotai/Kimi-K3.1-Pro", Name: "Kimi-K3.1-Pro"},
	{Key: "stepfun-ai/Step-5-Preview", Name: "Step-5-Preview"},
	{Key: "stepfun-ai/Step-3.7-Flash", Name: "Step-3.7-Flash"},
	{Key: "stepfun-ai/Step-3.5-Flash", Name: "Step-3.5-Flash"},
	{Key: "Shanghai_AI_Laboratory/Intern-S2-Preview", Name: "Intern-S2-Preview"},
	{Key: "Shanghai_AI_Laboratory/Intern-S1", Name: "Intern-S1"},
	{Key: "Shanghai_AI_Laboratory/Intern-S1-mini", Name: "Intern-S1-mini"},
	{Key: "mistralai/Mistral-Large-Instruct-2407", Name: "Mistral-Large-Instruct-2407"},
	{Key: "OpenGVLab/InternVL3_5-241B-A28B", Name: "InternVL3_5-241B-A28B"},
	{Key: "PaddlePaddle/ERNIE-4.5-300B-A47B-PT", Name: "ERNIE-4.5-300B-A47B-PT"},
	{Key: "PaddlePaddle/ERNIE-4.5-21B-A3B-PT", Name: "ERNIE-4.5-21B-A3B-PT"},
	{Key: "PaddlePaddle/ERNIE-4.5-0.3B-PT", Name: "ERNIE-4.5-0.3B-PT"},
	{Key: "PaddlePaddle/ERNIE-4.5-VL-28B-A3B-PT", Name: "ERNIE-4.5-VL-28B-A3B-PT"},
	{Key: "XGenerationLab/XiYanSQL-QwenCoder-32B-2504", Name: "XiYanSQL-QwenCoder-32B-2504"},
	{Key: "XGenerationLab/XiYanSQL-QwenCoder-32B-2412", Name: "XiYanSQL-QwenCoder-32B-2412"},
	{Key: "XingChen-AGI/Xing4.1-Preview", Name: "Xing4.1-Preview"},
	{Key: "XingChen-AGI/Xing4.0-29B-A4B", Name: "Xing4.0-29B-A4B"},
	{Key: "XingChen-AGI/Xing4.0-29B-Intent", Name: "Xing4.0-29B-Intent"},
	{Key: "meituan-longcat/LongCat-Flash-Lite", Name: "LongCat-Flash-Lite"},
	{Key: "nex-agi/Nex-N2.5-Pro", Name: "Nex-N2.5-Pro"},
	{Key: "nex-agi/Nex-N2.5-mini", Name: "Nex-N2.5-mini"},
	{Key: "opencompass/CompassJudger-1-32B-Instruct", Name: "CompassJudger-1-32B-Instruct"},
	{Key: "MedAIBase/AntAngelMed", Name: "AntAngelMed"},
	{Key: "early-access/EA-29B-A4B", Name: "EA-29B-A4B"},
}

func modelScopeShortName(key string) string {
	key = strings.TrimSpace(key)
	if _, base, ok := strings.Cut(key, "/"); ok && base != "" {
		return base
	}
	return key
}

func modelScopeDefaults(m modelScopeModel) modelScopeModel {
	if m.Context <= 0 {
		m.Context = modelScopeDefaultContext
	}
	if len(m.Inputs) == 0 {
		m.Inputs = []string{"text"}
	}
	m.Outputs = []string{"text"}
	return m
}

func knownModelScopeModel(id string) (modelScopeModel, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, m := range modelScopeFallbackCatalogue {
		if strings.ToLower(strings.TrimSpace(m.Key)) == id {
			return m, true
		}
	}
	return modelScopeModel{}, false
}

type modelScopeListedModel struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

func parseModelScopeListing(body []byte) ([]modelScopeListedModel, error) {
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &envelope) == nil && len(envelope.Data) > 0 && string(envelope.Data) != "null" {
		var items []modelScopeListedModel
		if json.Unmarshal(envelope.Data, &items) == nil {
			return items, nil
		}
	}
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		var items []modelScopeListedModel
		if json.Unmarshal(body, &items) == nil {
			return items, nil
		}
	}
	return nil, errors.New("ModelScope returned an invalid model list")
}

func normalizeModelScopeListing(items []modelScopeListedModel) []modelScopeModel {
	seen := make(map[string]struct{}, len(items))
	out := make([]modelScopeModel, 0, len(items))
	for _, item := range items {
		key := strings.TrimSpace(item.ID)
		lower := strings.ToLower(key)
		if lower == "" || !modelScopeChatSupported(lower) {
			continue
		}
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		m := modelScopeModel{Key: key, Name: modelScopeShortName(key), Created: item.Created}
		if known, ok := knownModelScopeModel(lower); ok {
			m = known
			m.Key = key
			m.Created = item.Created
		}
		out = append(out, modelScopeDefaults(m))
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Key) < strings.ToLower(out[j].Key) })
	return out
}

type modelScopeModelCacheEntry struct {
	models  []modelScopeModel
	fetched time.Time
}

var modelScopeModelsMu sync.Mutex
var modelScopeModelsCache = map[string]modelScopeModelCacheEntry{}

func modelScopeCacheKey(c modelScopeCredential) (string, error) {
	base, err := c.baseURL()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(c.key()))
	return base + "|" + hex.EncodeToString(sum[:8]), nil
}

func invalidateModelScopeModels(c modelScopeCredential) {
	key, err := modelScopeCacheKey(c)
	if err != nil {
		return
	}
	modelScopeModelsMu.Lock()
	delete(modelScopeModelsCache, key)
	modelScopeModelsMu.Unlock()
}

func fetchModelScopeModels(sender httpSender, c modelScopeCredential, force bool) ([]modelScopeModel, bool, error) {
	cacheKey, err := modelScopeCacheKey(c)
	if err != nil {
		return nil, false, err
	}
	if !force {
		modelScopeModelsMu.Lock()
		entry, ok := modelScopeModelsCache[cacheKey]
		modelScopeModelsMu.Unlock()
		if ok && time.Since(entry.fetched) < modelScopeModelsTTL {
			return append([]modelScopeModel(nil), entry.models...), true, nil
		}
	}
	base, err := c.baseURL()
	if err != nil {
		return nil, false, err
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodGet,
		URL:    base + modelScopeModelsPath,
		Headers: http.Header{
			"Authorization": {"Bearer " + c.key()},
			"Accept":        {"application/json"},
			"User-Agent":    {"omc-free-tier/" + pluginVersion},
		},
	})
	if err != nil {
		return nil, false, modelScopeTransportFailure(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, modelScopeHTTPFailure(c, resp.StatusCode, resp.Headers, resp.Body)
	}
	items, err := parseModelScopeListing(resp.Body)
	if err != nil {
		return nil, false, pluginabi.NewError("upstream_error", "ModelScope returned an invalid model list", http.StatusBadGateway)
	}
	models := normalizeModelScopeListing(items)
	modelScopeModelsMu.Lock()
	modelScopeModelsCache[cacheKey] = modelScopeModelCacheEntry{models: append([]modelScopeModel(nil), models...), fetched: time.Now()}
	modelScopeModelsMu.Unlock()
	return models, false, nil
}

func filterModelScopeModels(models []modelScopeModel) []modelScopeModel {
	out := make([]modelScopeModel, 0, len(models))
	for _, m := range models {
		if modelScopeModelExcluded(m.Key) || modelDisabled(modelScopeProvider, m.Key) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// modelScopeRequestedModel strips an outer CPA auth prefix and this plugin's
// provider tags while preserving a ModelScope catalogue key's vendor segment.
func modelScopeRequestedModel(model string) string {
	model = strings.TrimSpace(model)
	for {
		first, rest, ok := strings.Cut(model, "/")
		if !ok || rest == "" {
			break
		}
		lowerFirst := strings.ToLower(strings.TrimSpace(first))
		if lowerFirst == "auth" {
			model = rest
			continue
		}
		if _, known := pluginModelPrefixes[lowerFirst]; known {
			model = rest
			continue
		}
		break
	}
	return strings.TrimSpace(model)
}

func modelScopeModelAvailable(m modelScopeModel) bool {
	return !providerDisabled(modelScopeProvider) && !modelScopeModelExcluded(m.Key) && !modelConfigDisabled(modelScopeProvider, m.Key)
}

func resolveModelScopeModel(sender httpSender, c modelScopeCredential, requested string) (modelScopeModel, error) {
	want := strings.ToLower(strings.TrimSpace(requested))
	if want == "" || providerDisabled(modelScopeProvider) || modelScopeModelExcluded(want) || modelConfigDisabled(modelScopeProvider, want) {
		return modelScopeModel{}, modelScopeUnknownModel(want, nil)
	}
	models, cached, err := fetchModelScopeModels(sender, c, false)
	if err != nil {
		return modelScopeModel{}, err
	}
	if m, ok := matchModelScopeModel(models, want); ok && modelScopeModelAvailable(m) {
		return m, nil
	}
	if cached {
		models, _, err = fetchModelScopeModels(sender, c, true)
		if err != nil {
			return modelScopeModel{}, err
		}
		if m, ok := matchModelScopeModel(models, want); ok && modelScopeModelAvailable(m) {
			return m, nil
		}
	}
	return modelScopeModel{}, modelScopeUnknownModel(want, filterModelScopeModels(models))
}

func matchModelScopeModel(models []modelScopeModel, want string) (modelScopeModel, bool) {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return modelScopeModel{}, false
	}
	for _, m := range models {
		if strings.ToLower(strings.TrimSpace(m.Key)) == want {
			return m, true
		}
	}
	if strings.Contains(want, "/") {
		return modelScopeModel{}, false
	}
	var matched modelScopeModel
	count := 0
	for _, m := range models {
		if strings.ToLower(modelScopeShortName(m.Key)) == want {
			matched = m
			count++
		}
	}
	if count == 1 {
		return matched, true
	}
	return modelScopeModel{}, false
}

func modelScopeUnknownModel(model string, models []modelScopeModel) error {
	names := make([]string, 0, len(models))
	for _, m := range models {
		names = append(names, strings.ToLower(m.Key))
	}
	sort.Strings(names)
	message := fmt.Sprintf("model %q is not available on ModelScope now", model)
	if len(names) > 0 {
		message += "; available models: " + strings.Join(names, ", ")
	}
	return pluginabi.NewError("unknown_model", message, http.StatusBadRequest)
}

func modelScopeModelInfo(m modelScopeModel) pluginapi.ModelInfo {
	m = modelScopeDefaults(m)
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
		OwnedBy:                    modelScopeProvider,
		Type:                       modelScopeProvider,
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

func modelScopeModelResponse(models []modelScopeModel) pluginapi.ModelResponse {
	sort.Slice(models, func(i, j int) bool { return strings.ToLower(models[i].Key) < strings.ToLower(models[j].Key) })
	out := pluginapi.ModelResponse{Provider: modelScopeProvider, Models: make([]pluginapi.ModelInfo, 0, len(models))}
	for _, m := range models {
		if strings.TrimSpace(m.Key) == "" {
			continue
		}
		out.Models = append(out.Models, qualifyModelInfo(modelScopeProvider, modelScopeModelInfo(m)))
	}
	return out
}

func modelScopeStaticModels() pluginapi.ModelResponse {
	if providerDisabled(modelScopeProvider) {
		return pluginapi.ModelResponse{Provider: modelScopeProvider, Models: []pluginapi.ModelInfo{}}
	}
	return modelScopeModelResponse(filterModelScopeModels(modelScopeFallbackCatalogue))
}

func modelScopeModelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	c, err := readModelScopeCredential(req.StorageJSON)
	if err != nil {
		return pluginapi.ModelResponse{}, pluginabi.NewError("invalid_auth", "invalid ModelScope credential", http.StatusUnauthorized)
	}
	if providerDisabled(modelScopeProvider) {
		return pluginapi.ModelResponse{Provider: modelScopeProvider, Models: []pluginapi.ModelInfo{}}, nil
	}
	models, _, err := fetchModelScopeModels(sender, c, false)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	return modelScopeModelResponse(filterModelScopeModels(models)), nil
}

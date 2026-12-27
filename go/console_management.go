package main

import (
	"net/http"
	"sort"
	"strings"

	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
	"github.com/leoTang1019/omc-free-tier/internal/opencodezen"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const consoleModelsPath = "/v0/management/plugins/" + pluginStoreID + "/models"

func isConsoleManagementPath(path string) bool {
	return strings.TrimRight(strings.TrimSpace(path), "/") == consoleModelsPath
}

// consoleModelEntry is the secret-free model view used by the management
// console. DisabledBy names the configuration lists that currently block it.
type consoleModelEntry struct {
	ID             string   `json:"id"`
	Name           string   `json:"name,omitempty"`
	PaidVariantOf  string   `json:"paid_variant_of,omitempty"`
	Disabled       bool     `json:"disabled"`
	DisabledBy     []string `json:"disabled_by,omitempty"`
	ContextLength  int64    `json:"context_length,omitempty"`
	SupportsImages bool     `json:"supports_images,omitempty"`
	Reasoning      bool     `json:"reasoning,omitempty"`
	Efforts        []string `json:"efforts,omitempty"`
}

type consoleProviderModels struct {
	ID      string              `json:"id"`
	Name    string              `json:"name"`
	Enabled bool                `json:"enabled"`
	Models  []consoleModelEntry `json:"models"`
}

func handleConsoleManagement(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	if strings.TrimRight(strings.TrimSpace(req.Path), "/") != consoleModelsPath {
		return pluginapi.ManagementResponse{StatusCode: http.StatusNotFound, Body: []byte("not found")}, nil
	}
	if req.Method != http.MethodGet {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    http.Header{"Allow": {http.MethodGet}},
			Body:       []byte("method not allowed"),
		}, nil
	}
	return managementJSON(http.StatusOK, map[string]any{
		"providers": []consoleProviderModels{
			consoleWorkBuddyProvider(siteWorkBuddy, "WorkBuddy"),
			consoleWorkBuddyProvider(siteWorkBuddyAI, "WorkBuddy AI"),
			consoleSenseNovaProvider(),
			consoleModelScopeProvider(),
			consoleOpenCodeZenProvider(),
			consoleOpenCodeGoProvider(),
			consoleMiniMaxCodeProvider(),
			consoleAIStudioProvider(),
		},
	}), nil
}

func consoleWorkBuddyProvider(site, name string) consoleProviderModels {
	spec, _ := siteFor(site)
	byID := make(map[string]workbuddyModel)
	for _, model := range fallbackModels(spec) {
		byID[strings.ToLower(strings.TrimSpace(model.Key))] = model
	}
	listingCache.Lock()
	for _, entry := range listingCache.entries {
		if entry.site != site {
			continue
		}
		for _, model := range entry.models {
			byID[strings.ToLower(strings.TrimSpace(model.Key))] = model
		}
	}
	listingCache.Unlock()
	for _, raw := range getConfig().ExcludeModels {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := byID[id]; !ok {
			byID[id] = workbuddyModel{Key: id, Name: id}
		}
	}
	for _, raw := range getConfig().DisabledModels {
		provider, model, ok := strings.Cut(raw, ":")
		if !ok || provider != site || model == "" {
			continue
		}
		if _, exists := byID[model]; !exists {
			byID[model] = workbuddyModel{Key: model, Name: model}
		}
	}

	models := make([]consoleModelEntry, 0, len(byID))
	for id, model := range byID {
		disabledBy := make([]string, 0, 2)
		if modelExcluded(id) {
			disabledBy = append(disabledBy, "exclude_models")
		}
		if modelConfigDisabled(site, id) {
			disabledBy = append(disabledBy, "disabled_models")
		}
		models = append(models, consoleModelEntry{
			ID:             id,
			Name:           firstNonEmpty(model.Name, id),
			PaidVariantOf:  model.PaidVariantOf,
			Disabled:       len(disabledBy) > 0,
			DisabledBy:     disabledBy,
			ContextLength:  model.Context,
			SupportsImages: model.Images,
			Reasoning:      len(model.Efforts) > 0,
			Efforts:        append([]string(nil), model.Efforts...),
		})
	}
	sortConsoleModels(models)
	return consoleProviderModels{
		ID:      site,
		Name:    name,
		Enabled: providerEnabled(site),
		Models:  models,
	}
}

func consoleSenseNovaProvider() consoleProviderModels {
	byID := make(map[string]senseNovaModel)
	for _, model := range senseNovaFallbackCatalogue {
		byID[strings.ToLower(strings.TrimSpace(model.Key))] = model
	}
	senseNovaModelsMu.Lock()
	for _, entry := range senseNovaModelsCache {
		for _, model := range entry.models {
			byID[strings.ToLower(strings.TrimSpace(model.Key))] = model
		}
	}
	senseNovaModelsMu.Unlock()
	for _, raw := range getSenseNovaConfig().ExcludeModels {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := byID[id]; !ok {
			byID[id] = senseNovaModel{Key: id, Name: id}
		}
	}
	for _, raw := range getConfig().DisabledModels {
		provider, model, ok := strings.Cut(raw, ":")
		if !ok || provider != senseNovaProvider || model == "" {
			continue
		}
		if _, exists := byID[model]; !exists {
			byID[model] = senseNovaModel{Key: model, Name: model}
		}
	}

	models := make([]consoleModelEntry, 0, len(byID))
	for id, model := range byID {
		disabledBy := make([]string, 0, 2)
		if senseNovaModelExcluded(id) {
			disabledBy = append(disabledBy, "exclude_models")
		}
		if modelConfigDisabled(senseNovaProvider, id) {
			disabledBy = append(disabledBy, "disabled_models")
		}
		models = append(models, consoleModelEntry{
			ID:             id,
			Name:           firstNonEmpty(model.Name, id),
			Disabled:       len(disabledBy) > 0,
			DisabledBy:     disabledBy,
			ContextLength:  model.Context,
			SupportsImages: containsFold(model.Inputs, "image"),
			Reasoning:      model.Reasoning || len(model.Efforts) > 0,
			Efforts:        append([]string(nil), model.Efforts...),
		})
	}
	sortConsoleModels(models)
	return consoleProviderModels{
		ID:      senseNovaProvider,
		Name:    senseNovaDisplayName,
		Enabled: providerEnabled(senseNovaProvider),
		Models:  models,
	}
}

func consoleModelScopeProvider() consoleProviderModels {
	byID := make(map[string]modelScopeModel)
	for _, model := range modelScopeFallbackCatalogue {
		id := strings.ToLower(strings.TrimSpace(model.Key))
		if id != "" {
			byID[id] = model
		}
	}
	modelScopeModelsMu.Lock()
	for _, entry := range modelScopeModelsCache {
		for _, model := range entry.models {
			id := strings.ToLower(strings.TrimSpace(model.Key))
			if id != "" {
				byID[id] = model
			}
		}
	}
	modelScopeModelsMu.Unlock()
	for _, raw := range getModelScopeConfig().ExcludeModels {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := byID[id]; !ok {
			byID[id] = modelScopeModel{Key: id, Name: modelScopeShortName(id)}
		}
	}
	for _, raw := range getConfig().DisabledModels {
		provider, model, ok := strings.Cut(raw, ":")
		if !ok || provider != modelScopeProvider || model == "" {
			continue
		}
		if _, exists := byID[model]; !exists {
			byID[model] = modelScopeModel{Key: model, Name: modelScopeShortName(model)}
		}
	}

	models := make([]consoleModelEntry, 0, len(byID))
	for id, model := range byID {
		disabledBy := make([]string, 0, 2)
		if modelScopeModelExcluded(id) {
			disabledBy = append(disabledBy, "exclude_models")
		}
		if modelConfigDisabled(modelScopeProvider, id) {
			disabledBy = append(disabledBy, "disabled_models")
		}
		models = append(models, consoleModelEntry{
			ID:             id,
			Name:           firstNonEmpty(model.Name, modelScopeShortName(id), id),
			Disabled:       len(disabledBy) > 0,
			DisabledBy:     disabledBy,
			ContextLength:  model.Context,
			SupportsImages: containsFold(model.Inputs, "image"),
			Reasoning:      model.Reasoning || len(model.Efforts) > 0,
			Efforts:        append([]string(nil), model.Efforts...),
		})
	}
	sortConsoleModels(models)
	return consoleProviderModels{
		ID:      modelScopeProvider,
		Name:    modelScopeDisplayName,
		Enabled: providerEnabled(modelScopeProvider),
		Models:  models,
	}
}

func consoleOpenCodeZenProvider() consoleProviderModels {
	byID := make(map[string]consoleModelEntry)
	for _, info := range opencodezen.CatalogModels() {
		id := strings.ToLower(strings.TrimSpace(info.ID))
		if id == "" {
			continue
		}
		efforts := []string(nil)
		if info.Thinking != nil {
			efforts = append(efforts, info.Thinking.Levels...)
		}
		byID[id] = consoleModelEntry{
			ID:             id,
			Name:           firstNonEmpty(info.DisplayName, info.Name, id),
			ContextLength:  info.ContextLength,
			SupportsImages: containsFold(info.SupportedInputModalities, "image"),
			Reasoning:      info.Thinking != nil || len(efforts) > 0,
			Efforts:        efforts,
		}
	}
	for _, raw := range opencodezen.ExcludedModels() {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := byID[id]; !ok {
			byID[id] = consoleModelEntry{ID: id, Name: id}
		}
	}
	for _, raw := range getConfig().DisabledModels {
		provider, model, ok := strings.Cut(raw, ":")
		if !ok || provider != opencodezen.Provider() || model == "" {
			continue
		}
		if _, exists := byID[model]; !exists {
			byID[model] = consoleModelEntry{ID: model, Name: model}
		}
	}

	models := make([]consoleModelEntry, 0, len(byID))
	for id, entry := range byID {
		disabledBy := make([]string, 0, 2)
		if opencodezen.ModelExcluded(id) {
			disabledBy = append(disabledBy, "exclude_models")
		}
		if modelConfigDisabled(opencodezen.Provider(), id) {
			disabledBy = append(disabledBy, "disabled_models")
		}
		entry.Disabled = len(disabledBy) > 0
		entry.DisabledBy = disabledBy
		models = append(models, entry)
	}
	sortConsoleModels(models)
	return consoleProviderModels{
		ID:      opencodezen.Provider(),
		Name:    "OpenCode Zen Free",
		Enabled: providerEnabled(opencodezen.Provider()),
		Models:  models,
	}
}

func consoleOpenCodeGoProvider() consoleProviderModels {
	byID := make(map[string]consoleModelEntry)
	for _, info := range opencodego.CatalogModels() {
		id := strings.ToLower(strings.TrimSpace(info.ID))
		if id == "" {
			continue
		}
		efforts := []string(nil)
		if info.Thinking != nil {
			efforts = append(efforts, info.Thinking.Levels...)
		}
		byID[id] = consoleModelEntry{
			ID:             id,
			Name:           firstNonEmpty(info.DisplayName, info.Name, id),
			ContextLength:  info.ContextLength,
			SupportsImages: containsFold(info.SupportedInputModalities, "image"),
			Reasoning:      info.Thinking != nil || len(efforts) > 0,
			Efforts:        efforts,
		}
	}
	for _, raw := range opencodego.ExcludedModels() {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := byID[id]; !ok {
			byID[id] = consoleModelEntry{ID: id, Name: id}
		}
	}
	for _, raw := range getConfig().DisabledModels {
		provider, model, ok := strings.Cut(raw, ":")
		if !ok || provider != opencodego.Provider() || model == "" {
			continue
		}
		if _, exists := byID[model]; !exists {
			byID[model] = consoleModelEntry{ID: model, Name: model}
		}
	}
	models := make([]consoleModelEntry, 0, len(byID))
	for id, entry := range byID {
		disabledBy := make([]string, 0, 2)
		if opencodego.ModelExcluded(id) {
			disabledBy = append(disabledBy, "exclude_models")
		}
		if modelConfigDisabled(opencodego.Provider(), id) {
			disabledBy = append(disabledBy, "disabled_models")
		}
		entry.Disabled = len(disabledBy) > 0
		entry.DisabledBy = disabledBy
		models = append(models, entry)
	}
	sortConsoleModels(models)
	return consoleProviderModels{
		ID:      opencodego.Provider(),
		Name:    "OpenCode Go",
		Enabled: providerEnabled(opencodego.Provider()),
		Models:  models,
	}
}

func consoleMiniMaxCodeProvider() consoleProviderModels {
	byID := make(map[string]miniMaxCodeModel)
	for _, model := range miniMaxCodeFallbackCatalogue {
		id := strings.ToLower(strings.TrimSpace(model.Key))
		if id != "" {
			byID[id] = model
		}
	}
	miniMaxCodeModelsMu.Lock()
	for _, entry := range miniMaxCodeModelsCache {
		for _, model := range entry.models {
			id := strings.ToLower(strings.TrimSpace(model.Key))
			if id != "" {
				byID[id] = model
			}
		}
	}
	miniMaxCodeModelsMu.Unlock()
	for _, raw := range getMiniMaxCodeConfig().ExcludeModels {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := byID[id]; !ok {
			byID[id] = miniMaxCodeModel{Key: id, Name: id}
		}
	}
	for _, raw := range getConfig().DisabledModels {
		provider, model, ok := strings.Cut(raw, ":")
		if !ok || provider != miniMaxCodeProvider || model == "" {
			continue
		}
		if _, exists := byID[model]; !exists {
			byID[model] = miniMaxCodeModel{Key: model, Name: model}
		}
	}
	models := make([]consoleModelEntry, 0, len(byID))
	for id, model := range byID {
		disabledBy := make([]string, 0, 2)
		if miniMaxCodeModelExcluded(id) {
			disabledBy = append(disabledBy, "exclude_models")
		}
		if modelConfigDisabled(miniMaxCodeProvider, id) {
			disabledBy = append(disabledBy, "disabled_models")
		}
		models = append(models, consoleModelEntry{
			ID:             id,
			Name:           firstNonEmpty(model.Name, model.Key, id),
			Disabled:       len(disabledBy) > 0,
			DisabledBy:     disabledBy,
			ContextLength:  model.Context,
			SupportsImages: containsFold(model.Inputs, "image"),
			Reasoning:      model.Reasoning || len(model.Efforts) > 0,
			Efforts:        append([]string(nil), model.Efforts...),
		})
	}
	sortConsoleModels(models)
	return consoleProviderModels{
		ID:      miniMaxCodeProvider,
		Name:    miniMaxCodeDisplayName,
		Enabled: providerEnabled(miniMaxCodeProvider),
		Models:  models,
	}
}

func sortConsoleModels(models []consoleModelEntry) {
	sort.Slice(models, func(i, j int) bool {
		return strings.ToLower(models[i].ID) < strings.ToLower(models[j].ID)
	})
}

func consoleAIStudioProvider() consoleProviderModels {
	byID := make(map[string]consoleModelEntry)
	addInfo := func(info pluginapi.ModelInfo) {
		id := aiStudioModelBaseID(info.ID)
		if id == "" {
			return
		}
		efforts := []string(nil)
		if info.Thinking != nil {
			efforts = append(efforts, info.Thinking.Levels...)
		}
		byID[id] = consoleModelEntry{
			ID:             id,
			Name:           firstNonEmpty(info.DisplayName, info.Name, id),
			ContextLength:  info.ContextLength,
			SupportsImages: containsFold(info.SupportedInputModalities, "image"),
			Reasoning:      info.Thinking != nil || len(efforts) > 0,
			Efforts:        efforts,
		}
	}
	if catalog, err := aiStudioStaticCatalog(); err == nil {
		for _, info := range catalog.Models {
			addInfo(info)
		}
	}
	for _, info := range aiStudioObservedCatalog() {
		addInfo(info)
	}
	for _, raw := range getAIStudioConfig().ExcludeModels {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := byID[id]; !ok {
			byID[id] = consoleModelEntry{ID: id, Name: id}
		}
	}
	for _, raw := range getConfig().DisabledModels {
		provider, model, ok := strings.Cut(raw, ":")
		if !ok || provider != aiStudioProvider || model == "" {
			continue
		}
		if _, exists := byID[model]; !exists {
			byID[model] = consoleModelEntry{ID: model, Name: model}
		}
	}

	models := make([]consoleModelEntry, 0, len(byID))
	for id, entry := range byID {
		disabledBy := make([]string, 0, 2)
		if aiStudioModelExcluded(id) {
			disabledBy = append(disabledBy, "exclude_models")
		}
		if modelConfigDisabled(aiStudioProvider, id) {
			disabledBy = append(disabledBy, "disabled_models")
		}
		entry.Disabled = len(disabledBy) > 0
		entry.DisabledBy = disabledBy
		models = append(models, entry)
	}
	sortConsoleModels(models)
	return consoleProviderModels{
		ID:      aiStudioProvider,
		Name:    aiStudioDisplayName,
		Enabled: providerEnabled(aiStudioProvider),
		Models:  models,
	}
}

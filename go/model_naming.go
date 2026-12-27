package main

import (
	"strings"

	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
	"github.com/leoTang1019/omc-free-tier/internal/opencodezen"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const modelDisplaySeparator = " · "

// pluginModelPrefixes are the provider instances this plugin may put in front
// of an advertised model id. Requests may carry one of these tags directly, or
// behind an outer CPA auth prefix (auth/provider/model).
var pluginModelPrefixes = map[string]struct{}{
	siteWorkBuddy:          {},
	siteWorkBuddyAI:        {},
	senseNovaProvider:      {},
	modelScopeProvider:     {},
	opencodezen.Provider(): {},
	opencodego.Provider():  {},
	"opencode-go-oauth":    {},
	"opencode_go":          {},
	miniMaxCodeProvider:    {},
	aiStudioProvider:       {},
	"aistudio":             {},
	"google-aistudio":      {},
}

// providerModelTag returns the routing prefix and human label for one provider
// instance. WorkBuddy China and WorkBuddy AI share one CPA credential provider
// key, so they are tagged separately to keep the two builds distinguishable in
// model pickers and routable to their own credentials.
func providerModelTag(instance string) (prefix, label string) {
	id, ok := normalizePluginProviderID(instance)
	if !ok {
		return "", ""
	}
	switch id {
	case siteWorkBuddy:
		return siteWorkBuddy, "WorkBuddy"
	case siteWorkBuddyAI:
		return siteWorkBuddyAI, "WorkBuddy AI"
	case senseNovaProvider:
		return senseNovaProvider, senseNovaDisplayName
	case modelScopeProvider:
		return modelScopeProvider, modelScopeDisplayName
	case opencodezen.Provider():
		return opencodezen.Provider(), "OpenCode Zen"
	case opencodego.Provider():
		return opencodego.Provider(), "OpenCode Go"
	case miniMaxCodeProvider:
		return miniMaxCodeProvider, miniMaxCodeDisplayName
	case aiStudioProvider:
		return aiStudioProvider, aiStudioDisplayName
	default:
		return "", ""
	}
}

func providerModelPrefixEnabled() bool {
	return getConfig().ProviderModelPrefix
}

func qualifyModelID(instance, id string) string {
	id = strings.TrimSpace(id)
	if id == "" || !providerModelPrefixEnabled() {
		return id
	}
	prefix, _ := providerModelTag(instance)
	if prefix == "" {
		return id
	}
	lower := strings.ToLower(id)
	if strings.HasPrefix(lower, prefix+"/") {
		return lower
	}
	return prefix + "/" + lower
}

func qualifyModelDisplayName(instance, displayName, fallback string) string {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = strings.TrimSpace(fallback)
	}
	if name == "" || !providerModelPrefixEnabled() {
		return name
	}
	_, label := providerModelTag(instance)
	if label == "" || displayNameHasProvider(name, label) {
		return name
	}
	return label + modelDisplaySeparator + name
}

func displayNameHasProvider(name, label string) bool {
	lowerName := strings.ToLower(strings.TrimSpace(name))
	lowerLabel := strings.ToLower(strings.TrimSpace(label))
	if lowerLabel == "" || !strings.HasPrefix(lowerName, lowerLabel) {
		return false
	}
	rest := lowerName[len(lowerLabel):]
	if rest == "" {
		return true
	}
	switch rest[0] {
	case ' ', '-', '_', ':', '·':
		return true
	default:
		return false
	}
}

func qualifyModelInfo(instance string, info pluginapi.ModelInfo) pluginapi.ModelInfo {
	if !providerModelPrefixEnabled() {
		return info
	}
	baseID := info.ID
	info.ID = qualifyModelID(instance, baseID)
	info.DisplayName = qualifyModelDisplayName(instance, info.DisplayName, firstNonEmpty(info.Name, baseID))
	return info
}

func qualifyModelResponse(instance string, resp pluginapi.ModelResponse) pluginapi.ModelResponse {
	if !providerModelPrefixEnabled() || len(resp.Models) == 0 {
		return resp
	}
	out := resp
	out.Models = make([]pluginapi.ModelInfo, len(resp.Models))
	for i, model := range resp.Models {
		out.Models[i] = qualifyModelInfo(instance, model)
	}
	return out
}

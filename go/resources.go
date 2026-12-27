package main

import (
	_ "embed"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const pluginStoreID = "omc-free-tier"
const resourcePrefix = "/v0/resource/plugins/" + pluginStoreID
const automationPageName = "automation"
const automationPagePath = resourcePrefix + "/" + automationPageName
const automationCSSPath = resourcePrefix + "/automation.css"
const automationJSPath = resourcePrefix + "/automation.js"

// publicAssetBaseURL is the published location of the same artwork the resource
// routes serve. OAuth entry logos use it because a panel reads a plugin logo as a
// document, and the store manifests are URLs too.
const publicAssetBaseURL = "https://raw.githubusercontent.com/leoTang1019/omc-free-tier/refs/heads/main/assets/"

// pluginLogo is the plugin's own face in a store: the OMC sticker that pairs the
// WorkBuddy mark with the plugin badge. It is not a provider mark, so it never stands
// in for a sign-in card; the two cards below keep their builds' own artwork.
const pluginLogo = "logo.png"

// workbuddyMark is the China build's own mark, carried by its sign-in card.
const workbuddyMark = "workbuddy.svg"

// zenMark is OpenCode Zen's own mark, carried by its keyless sign-in card.
const zenMark = "zen.png"

// openCodeGoMark is the OpenCode Go sign-in card mark.
const openCodeGoMark = "opencode-go.png"

// senseNovaMark is SenseNova's mark, published for diagnostics and future
// account-management surfaces. SenseNova uses API-key auth files, not OAuth.
const senseNovaMark = "sensenova.png"

// modelScopeMark is ModelScope's provider mark, published for diagnostics and
// the management console. ModelScope uses API-key auth files, not OAuth.
const modelScopeMark = "modelscope.svg"

// minimaxMark is MiniMax's official square mark, used by both MiniMax Code
// OAuth sign-in cards.
const minimaxMark = "minimax.png"

// aiStudioMark is Google AI Studio's provider mark. Its OAuth card and the
// management console use the same embedded artwork.
const aiStudioMark = "aistudio.svg"

// aiLogo is the international build's card. It carries CodeBuddy's mark, because
// that build's own assets are served from CodeBuddy's hosts.
const aiLogo = "codebuddy-color.svg"

//go:embed assets/logo.png
var pluginLogoPNG []byte

//go:embed assets/workbuddy.svg
var workbuddyLogo []byte

//go:embed assets/codebuddy-color.svg
var codebuddyLogo []byte

//go:embed assets/zen.png
var zenLogoPNG []byte

//go:embed assets/opencode-go.png
var openCodeGoLogoPNG []byte

//go:embed assets/sensenova.png
var senseNovaLogoPNG []byte

//go:embed assets/modelscope.svg
var modelScopeLogo []byte

//go:embed assets/minimax.png
var minimaxLogoPNG []byte

//go:embed assets/aistudio.svg
var aiStudioLogo []byte

//go:embed assets/automation-ui.html
var automationPageHTML []byte

//go:embed assets/automation-ui.css
var automationPageCSS []byte

//go:embed assets/automation-ui.js
var automationPageJS []byte

// resourceAssetURL is the public address of one embedded mark. Only the names
// registered below are addressable, so the set of URLs the plugin can publish stays
// equal to the set of bytes it ships.
func resourceAssetURL(name string) string {
	switch name {
	case pluginLogo, workbuddyMark, aiLogo:
		return publicAssetBaseURL + name
	case zenMark, openCodeGoMark, senseNovaMark, modelScopeMark, minimaxMark, aiStudioMark:
		return publicAssetBaseURL + name
	default:
		return ""
	}
}

// handleManagementResource serves only deployed public bytes. It deliberately has
// no host callback, auth directory, configuration or OAuth-state dependency.
func handleManagementResource(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	var body []byte
	contentType := "image/svg+xml"
	cacheControl := "public, max-age=86400"
	csp := "default-src 'none'; style-src 'unsafe-inline'"
	switch req.Path {
	case resourcePrefix + "/" + pluginLogo:
		body = pluginLogoPNG
		contentType = "image/png"
	case resourcePrefix + "/" + workbuddyMark:
		body = workbuddyLogo
	case resourcePrefix + "/" + aiLogo:
		body = codebuddyLogo
	case resourcePrefix + "/" + zenMark:
		body = zenLogoPNG
		contentType = "image/png"
	case resourcePrefix + "/" + openCodeGoMark:
		body = openCodeGoLogoPNG
		contentType = "image/png"
	case resourcePrefix + "/" + senseNovaMark:
		body = senseNovaLogoPNG
		contentType = "image/png"
	case resourcePrefix + "/" + modelScopeMark:
		body = modelScopeLogo
	case resourcePrefix + "/" + minimaxMark:
		body = minimaxLogoPNG
		contentType = "image/png"
	case resourcePrefix + "/" + aiStudioMark:
		body = aiStudioLogo
	case resourcePrefix + "/" + aiStudioLoginResourceName:
		body = []byte(aiStudioLoginInstructions)
		contentType = "text/plain; charset=utf-8"
		cacheControl = "no-store"
	case omcResourcePath:
		body = []byte(omcDescriptorJSON)
		contentType = "application/json; charset=utf-8"
		cacheControl = "no-cache"
	case automationPagePath:
		body = automationPageHTML
		contentType = "text/html; charset=utf-8"
		cacheControl = "no-cache"
		csp = "default-src 'none'; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'"
	case automationCSSPath:
		body = automationPageCSS
		contentType = "text/css; charset=utf-8"
		cacheControl = "no-cache"
	case automationJSPath:
		body = automationPageJS
		contentType = "application/javascript; charset=utf-8"
		cacheControl = "no-cache"
	default:
		return pluginapi.ManagementResponse{StatusCode: http.StatusNotFound, Body: []byte("not found")}, nil
	}
	if req.Method != http.MethodGet {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    http.Header{"Allow": {http.MethodGet}},
			Body:       []byte("method not allowed"),
		}, nil
	}
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers: http.Header{
			"Content-Type":            {contentType},
			"Cache-Control":           {cacheControl},
			"X-Content-Type-Options":  {"nosniff"},
			"Content-Security-Policy": {csp},
		},
		Body: append([]byte(nil), body...),
	}, nil
}

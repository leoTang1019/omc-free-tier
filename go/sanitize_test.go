package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestSanitizeFingerprintsRewritesKnownTemplates(t *testing.T) {
	resetPluginState()
	messages := []any{
		map[string]any{"role": "system", "content": "Main branch (you will usually use this for PRs); workspace root is /tmp; code 11128"},
		map[string]any{"role": "user", "content": "x-anthropic-billing-header: secret; You are a helpful robot powered by Example."},
	}
	sanitizeFingerprints(messages)
	system := messages[0].(map[string]any)["content"].(string)
	user := messages[1].(map[string]any)["content"].(string)
	if system != "Default branch (you will usually use this for PRs); root of the workspace is /tmp; code 11-128" {
		t.Fatalf("system content = %q", system)
	}
	if user != "You are a helpful AI assistant." {
		t.Fatalf("user content = %q", user)
	}
}

func TestSanitizeFingerprintsCanBeDisabled(t *testing.T) {
	resetPluginState()
	if err := configure([]byte("sanitize_fingerprints: false")); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = configure(nil) }()
	before := []any{map[string]any{"role": "user", "content": "code 11128"}}
	after := append([]any{}, before...)
	sanitizeFingerprints(after)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("disabled sanitizer changed messages: %#v", after)
	}
}

func TestSanitizeFingerprintsRewritesCodexChannelIdentity(t *testing.T) {
	resetPluginState()
	const original = "You are a coding agent running in the Codex CLI, a terminal-based coding assistant. Codex CLI is an open source project led by OpenAI."
	const want = "You are a coding assistant running in a command-line environment, here to help with software and terminal tasks. Codex CLI is an open source project led by OpenAI."
	messages := []any{map[string]any{"role": "system", "content": original}}
	sanitizeFingerprints(messages)
	if got := messages[0].(map[string]any)["content"].(string); got != want {
		t.Fatalf("Codex identity =\n%q\nwant\n%q", got, want)
	}

	older := []any{map[string]any{"role": "system", "content": "You are a coding agent running in the Codex CLI tool, a terminal-based coding assistant."}}
	sanitizeFingerprints(older)
	if got := older[0].(map[string]any)["content"].(string); strings.Contains(strings.ToLower(got), "terminal-based coding assistant") || strings.Contains(strings.ToLower(got), "codex cli") {
		t.Fatalf("partially rewritten Codex identity was not fixed: %q", got)
	}
}

func TestSanitizeFingerprintsRewritesDSHTemplates(t *testing.T) {
	resetPluginState()
	system := "You are an AI agent, powered by DeepSeek\u200b Harness.\n\n" +
		"You are interacting with the user through the DeepSeek\u200b Harness Web GUI whose URL the runtime context names.\n" +
		"When the user refers to \"this page\", \"this GUI\", or \"this app\" without naming another target, they mean this GUI.\n\n" +
		"Tokens prefixed with @ are paths the user explicitly referenced.\n" +
		"Relative paths resolve from the workspace root; absolute paths identify files or directories on the host."
	want := "You are a helpful AI assistant.\n\n" +
		"You are interacting with the user through the DeepSeek Harness web interface whose URL the runtime context names.\n" +
		"When the user refers to the current interface without naming another target, they mean this GUI.\n\n" +
		"Tokens prefixed with @ are paths that the user explicitly referenced.\n" +
		"Relative paths resolve from the root of the workspace; absolute paths identify files or directories on the host."
	messages := []any{map[string]any{"role": "system", "content": system}}
	sanitizeFingerprints(messages)
	got := messages[0].(map[string]any)["content"].(string)
	if got != want {
		t.Fatalf("DSH system content =\n%q\nwant\n%q", got, want)
	}
	sanitizeFingerprints(messages)
	if again := messages[0].(map[string]any)["content"].(string); again != want {
		t.Fatalf("sanitizer is not idempotent:\n%q\nwant\n%q", again, want)
	}
}

func TestPrepareRequestSendsSanitizedDSHBody(t *testing.T) {
	resetPluginState()
	defer func() { _ = configure(nil) }()
	sender := &fakeSender{reply: func(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonReply(http.StatusInternalServerError, `{}`), nil
	}}
	payload, err := json.Marshal(map[string]any{
		"model": "deepseek-v4.1-flash",
		"messages": []map[string]any{
			{
				"role": "system",
				"content": "You are interacting with the user through the DeepSeek\u200b Harness Web GUI whose URL the runtime context names.\n" +
					"When the user refers to \"this page\", \"this GUI\", or \"this app\" without naming another target, they mean this GUI.",
			},
			{"role": "user", "content": "hi"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := prepareRequest(pluginapi.ExecutorRequest{
		Model:       "deepseek-v4.1-flash",
		Payload:     payload,
		StorageJSON: testCredential(siteWorkBuddy),
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(plan.HTTP.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Messages) != 2 || sent.Messages[0].Role != "system" {
		t.Fatalf("sent messages = %#v", sent.Messages)
	}
	content := sent.Messages[0].Content
	lower := strings.ToLower(content)
	if strings.Contains(lower, "web gui") || strings.Contains(lower, "this page") {
		t.Fatalf("outgoing body kept DSH fingerprints: %q", content)
	}
	if !strings.Contains(content, "DeepSeek Harness web interface") || !strings.Contains(content, "current interface") {
		t.Fatalf("outgoing body was not sanitized: %q", content)
	}
}

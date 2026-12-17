package main

import (
	"reflect"
	"testing"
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

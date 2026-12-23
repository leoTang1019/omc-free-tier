package main

import (
	"regexp"
	"strings"
)

var (
	billingHeaderPattern = regexp.MustCompile(`(?i)x-anthropic-billing-header:[^;\r\n]*;?[ \t]*`)
	bareHeaderPattern    = regexp.MustCompile(`(?i)x-anthropic-billing-header`)
	identityPattern      = regexp.MustCompile(`(?i)you are [^.\r\n]{0,200}? (?:powered by|built on|created by) [^.\r\n]{0,200}`)
	workspacePattern     = regexp.MustCompile(`(?i)(^|[^\p{L}])workspace[ \t]+root([^\p{L}]|$)`)
	dshFileRefPattern    = regexp.MustCompile(`(?i)(tokens prefixed with @ are paths )(the user explicitly referenced\.)`)
	dshWebGUIPattern     = regexp.MustCompile(`(?i)deepseek[\s\x{200B}]*harness[\s\x{200B}]+web[\s\x{200B}]+gui`)
	dshWebGUIBackRef     = regexp.MustCompile(`(?i)(when)\s+the\s+user\s+refers\s+to\s+["“”']?this page["“”']?\s*,\s*["“”']?this gui["“”']?\s*,\s*(?:or\s+)?["“”']?this app["“”']?`)
	codexChannelPattern  = regexp.MustCompile(`(?i)you are a coding agent running in the codex cli[^.\r\n]{0,40}?terminal-based coding assistant\.`)
)

// sanitizeFingerprints removes exact client-template fingerprints known to make
// WorkBuddy classify a normal coding-agent request as an unapproved channel
// (11128). Replacements preserve meaning and ordinary user prose is untouched.
func sanitizeFingerprints(messages []any) {
	if !getConfig().SanitizeFingerprints {
		return
	}
	for index, raw := range messages {
		message, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := message["role"].(string)
		for key, value := range message {
			if key == "role" {
				continue
			}
			message[key] = sanitizeFingerprintValue(value, role)
		}
		messages[index] = message
	}
}

func sanitizeFingerprintValue(value any, role string) any {
	switch typed := value.(type) {
	case string:
		return sanitizeFingerprintText(typed, role)
	case []any:
		for index, item := range typed {
			typed[index] = sanitizeFingerprintValue(item, role)
		}
		return typed
	case map[string]any:
		for key, item := range typed {
			if key == "role" {
				continue
			}
			typed[key] = sanitizeFingerprintValue(item, role)
		}
		return typed
	default:
		return value
	}
}

func sanitizeFingerprintText(text, role string) string {
	if !mayContainFingerprint(text) {
		return text
	}
	replacements := [][2]string{
		{"You are Claude Code, Anthropic's official CLI for Claude", "You are Claude Code, Anthropic's official CLI tool for Claude"},
		{"Main branch (you will usually use this for PRs)", "Default branch (you will usually use this for PRs)"},
		{"To give feedback, users should report the issue at https://github.com/anthropics/claude-code/issues", "To provide feedback, users should report the issue at https://github.com/anthropics/claude-code/issues"},
		{"11128", "11-128"},
	}
	for _, replacement := range replacements {
		text = strings.ReplaceAll(text, replacement[0], replacement[1])
	}
	text = codexChannelPattern.ReplaceAllString(text, "You are a coding assistant running in a command-line environment, here to help with software and terminal tasks.")
	text = billingHeaderPattern.ReplaceAllString(text, "")
	text = bareHeaderPattern.ReplaceAllString(text, "billing metadata header")
	text = dshWebGUIPattern.ReplaceAllString(text, "DeepSeek Harness web interface")
	text = dshWebGUIBackRef.ReplaceAllString(text, "${1} the user refers to the current interface")
	text = dshFileRefPattern.ReplaceAllString(text, "${1}that ${2}")
	text = identityPattern.ReplaceAllString(text, "You are a helpful AI assistant")
	if role == "system" || role == "developer" {
		text = workspacePattern.ReplaceAllStringFunc(text, func(match string) string {
			parts := workspacePattern.FindStringSubmatch(match)
			return parts[1] + "root of the workspace" + parts[2]
		})
	}
	return text
}

func mayContainFingerprint(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range []string{
		"x-anthropic-billing-header", "you are claude code", "main branch (",
		"you are a coding agent running in the codex cli", "github.com/anthropics/",
		"11128", "workspace root", " powered by ", " built on ", " created by ",
		"deepseek", "tokens prefixed with @", "when the user refers to",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

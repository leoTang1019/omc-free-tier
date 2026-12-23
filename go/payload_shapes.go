package main

import "strings"

// normalizeImageURL converts string-form image_url parts into the object form
// WorkBuddy's Go image content struct requires (prevents 11101).
func normalizeImageURL(chat map[string]any) bool {
	msgs, ok := chat["messages"].([]any)
	if !ok {
		return false
	}
	changed := false
	for _, rawMsg := range msgs {
		msg, ok := rawMsg.(map[string]any)
		if !ok {
			continue
		}
		parts, ok := msg["content"].([]any)
		if !ok {
			continue
		}
		for _, rawPart := range parts {
			part, ok := rawPart.(map[string]any)
			if !ok || part["type"] != "image_url" {
				continue
			}
			imageURL, ok := part["image_url"].(string)
			if !ok || imageURL == "" {
				continue
			}
			part["image_url"] = map[string]any{"url": imageURL}
			changed = true
		}
	}
	return changed
}

// normalizeStop converts a string stop sequence into a one-element array without
// trimming whitespace, which is part of the stop sequence's matching semantics.
func normalizeStop(chat map[string]any) bool {
	s, ok := chat["stop"].(string)
	if !ok {
		return false
	}
	chat["stop"] = []any{s}
	return true
}

// dropReasoningContentParts removes reasoning_text / reasoning items inside a
// content array (produced by chained Responses-to-chat converters that upstream
// rejects with 11101). Message-level reasoning fields are handled by asReasoning.
func dropReasoningContentParts(chat map[string]any) bool {
	msgs, ok := chat["messages"].([]any)
	if !ok {
		return false
	}
	changed := false
	out := make([]any, 0, len(msgs))
	for _, rawMsg := range msgs {
		msg, ok := rawMsg.(map[string]any)
		if !ok {
			out = append(out, rawMsg)
			continue
		}
		parts, ok := msg["content"].([]any)
		if !ok {
			out = append(out, rawMsg)
			continue
		}
		kept := make([]any, 0, len(parts))
		removed := false
		for _, rawPart := range parts {
			part, ok := rawPart.(map[string]any)
			if !ok {
				kept = append(kept, rawPart)
				continue
			}
			ptype, _ := part["type"].(string)
			switch strings.TrimSpace(ptype) {
			case "reasoning_text", "reasoning":
				removed = true
				continue
			}
			kept = append(kept, rawPart)
		}
		if removed {
			changed = true
			if len(kept) == 0 {
				if _, hasToolCalls := msg["tool_calls"]; !hasToolCalls {
					continue
				}
			}
			msg["content"] = kept
		}
		out = append(out, msg)
	}
	if !changed {
		return false
	}
	chat["messages"] = out
	return changed
}

var chatEffortRanks = map[string]int{
	"minimal": 1, "low": 2, "medium": 3, "high": 4, "xhigh": 5, "max": 6,
}

func namedEffortValue(chat map[string]any) (string, bool) {
	if v, ok := chat["reasoning_effort"].(string); ok {
		return v, true
	}
	if v, ok := chat["reasoningEffort"].(string); ok {
		return v, true
	}
	if reasoning, ok := chat["reasoning"].(map[string]any); ok {
		if v, ok := reasoning["effort"].(string); ok {
			return v, true
		}
	}
	return "", false
}

func writeNamedEffort(chat map[string]any, value string) bool {
	changed := false
	for _, key := range []string{"reasoning_effort", "reasoningEffort"} {
		if old, ok := chat[key].(string); ok {
			if old != value {
				chat[key] = value
				changed = true
			}
		}
	}
	if reasoning, ok := chat["reasoning"].(map[string]any); ok {
		if old, ok := reasoning["effort"].(string); ok && old != value {
			reasoning["effort"] = value
			changed = true
		}
	}
	return changed
}

// alignNamedEffort maps an explicit reasoning level the model does not support
// to the nearest supported positive level (ties prefer model.Default, then the
// higher level). Explicit off is only mapped to a supported off token and is
// never used as a fallback for a positive request.
func alignNamedEffort(chat map[string]any, model workbuddyModel) bool {
	if len(model.Efforts) == 0 {
		return false
	}
	raw, ok := namedEffortValue(chat)
	if !ok {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(raw))
	switch want {
	case "off", "none", "disabled":
		if contains(model.Efforts, "none") {
			return writeNamedEffort(chat, "none")
		}
		if contains(model.Efforts, "off") {
			return writeNamedEffort(chat, "off")
		}
		return false
	}
	wantRank, known := chatEffortRanks[want]
	if !known {
		return false
	}
	def := strings.ToLower(strings.TrimSpace(model.Default))
	best, bestIdx, bestDist := "", -1, 1<<30
	for _, s := range model.Efforts {
		idx, k := chatEffortRanks[strings.ToLower(strings.TrimSpace(s))]
		if !k {
			continue
		}
		dist := idx - wantRank
		if dist < 0 {
			dist = -dist
		}
		if dist > bestDist {
			continue
		}
		if dist == bestDist {
			curDef := def != "" && strings.EqualFold(strings.TrimSpace(s), def)
			bestDef := def != "" && strings.EqualFold(best, def)
			switch {
			case curDef && !bestDef:
			case curDef == bestDef && idx > bestIdx:
			default:
				continue
			}
		}
		best, bestIdx, bestDist = s, idx, dist
	}
	if best == "" {
		return false
	}
	return writeNamedEffort(chat, best)
}

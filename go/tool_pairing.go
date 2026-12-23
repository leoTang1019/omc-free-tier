package main

import "strings"

// Adapted from the MIT-licensed workbuddy2api-panel project
// (https://github.com/misakano7545/workbuddy2api-panel). See NOTICE.md.

// Pairing repair is a four-step pipeline applied to outgoing messages before
// any identity rewriting, so adjacent tool batches, early results, interleaved
// notices and orphan results cannot make upstream reject every later turn with
// 11148 (tool_call_sequence_broken).

func repairToolPairing(messages []any) ([]any, bool) {
	changed := false
	var did bool
	messages, did = mergeAdjacentToolCalls(messages)
	changed = changed || did
	messages, did = reorderEarlyToolResults(messages)
	changed = changed || did
	messages, did = repackToolResultBlocks(messages)
	changed = changed || did
	messages, did = cleanupOrphanToolCalls(messages)
	changed = changed || did
	return messages, changed
}

// repackToolResultBlocks moves non-tool messages inserted between parallel tool
// results (for example Codex's image_resize_notice developer message) after the
// whole contiguous tool-result block, preserving relative result order.
func repackToolResultBlocks(messages []any) ([]any, bool) {
	if len(messages) < 3 {
		return messages, false
	}
	out := make([]any, 0, len(messages))
	changed := false
	i := 0
	for i < len(messages) {
		m, ok := messages[i].(map[string]any)
		if !ok || m["role"] != "assistant" {
			out = append(out, messages[i])
			i++
			continue
		}
		tcs, hasCalls := m["tool_calls"].([]any)
		if !hasCalls || len(tcs) == 0 {
			out = append(out, messages[i])
			i++
			continue
		}
		want := map[string]bool{}
		for _, tci := range tcs {
			if tc, ok := tci.(map[string]any); ok {
				if id, _ := tc["id"].(string); id != "" {
					want[id] = true
				}
			}
		}
		out = append(out, messages[i])
		i++
		var results []any
		var between []any
		sawNonTool := false
		for i < len(messages) {
			mm, ok := messages[i].(map[string]any)
			if !ok {
				break
			}
			role, _ := mm["role"].(string)
			if role == "tool" {
				id, _ := mm["tool_call_id"].(string)
				if !want[id] {
					between = append(between, messages[i])
					sawNonTool = true
					i++
					continue
				}
				results = append(results, messages[i])
				if sawNonTool {
					changed = true
				}
				i++
				continue
			}
			if role == "assistant" {
				if next, _ := mm["tool_calls"].([]any); len(next) > 0 {
					break
				}
			}
			if len(results) == 0 && role == "user" {
				break
			}
			between = append(between, messages[i])
			sawNonTool = true
			i++
		}
		out = append(out, results...)
		out = append(out, between...)
	}
	if !changed {
		return messages, false
	}
	return out, true
}

// reorderEarlyToolResults moves role:tool messages that arrived before their
// matching assistant(tool_calls) declaration to just after that declaration's
// result block. Positional matching handles ids reused across turns.
func reorderEarlyToolResults(messages []any) ([]any, bool) {
	if len(messages) < 2 {
		return messages, false
	}
	decls := map[string][]int{}
	for i, raw := range messages {
		for _, id := range declaredToolCallIDs(raw) {
			decls[id] = append(decls[id], i)
		}
	}
	if len(decls) == 0 {
		return messages, false
	}
	open := map[string]int{}
	group := map[int][]any{}
	early := make([]bool, len(messages))
	anyEarly := false
	for i, raw := range messages {
		for _, id := range declaredToolCallIDs(raw) {
			open[id]++
		}
		m, ok := raw.(map[string]any)
		if !ok || m["role"] != "tool" {
			continue
		}
		id, _ := m["tool_call_id"].(string)
		if open[id] > 0 {
			open[id]--
			continue
		}
		for _, j := range decls[id] {
			if j > i {
				early[i] = true
				anyEarly = true
				group[j] = append(group[j], raw)
				open[id]--
				break
			}
		}
	}
	if !anyEarly {
		return messages, false
	}
	out := make([]any, 0, len(messages))
	var pending []any
	flush := func() {
		if len(pending) == 0 {
			return
		}
		out = append(out, pending...)
		pending = nil
	}
	for i, raw := range messages {
		if early[i] {
			continue
		}
		role := ""
		if m, ok := raw.(map[string]any); ok {
			role, _ = m["role"].(string)
		}
		if len(pending) > 0 && role != "tool" {
			flush()
		}
		out = append(out, raw)
		if g, ok := group[i]; ok {
			pending = g
		}
	}
	flush()
	return out, true
}

// mergeAdjacentToolCalls merges an assistant(tool_calls) message with an
// immediately following assistant message (no tool results in between) so the
// first batch is not left without results.
func mergeAdjacentToolCalls(messages []any) ([]any, bool) {
	if len(messages) < 2 {
		return messages, false
	}
	out := make([]any, 0, len(messages))
	changed := false
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok || m["role"] != "assistant" || len(out) == 0 {
			out = append(out, raw)
			continue
		}
		prev, ok := out[len(out)-1].(map[string]any)
		if !ok {
			out = append(out, raw)
			continue
		}
		ptc, _ := prev["tool_calls"].([]any)
		tc, _ := m["tool_calls"].([]any)
		if len(ptc) == 0 {
			out = append(out, raw)
			continue
		}
		pc, pOK := prev["content"].(string)
		cc, cOK := m["content"].(string)
		if (!pOK && prev["content"] != nil) || (!cOK && m["content"] != nil) {
			out = append(out, raw)
			continue
		}
		merged := map[string]any{}
		for k, v := range prev {
			merged[k] = v
		}
		if pc != "" || cc != "" {
			merged["content"] = pc + cc
		} else {
			delete(merged, "content")
		}
		merged["tool_calls"] = append(append([]any{}, ptc...), tc...)
		var rcs []string
		if pr, ok := prev["reasoning_content"].(string); ok && pr != "" {
			rcs = append(rcs, pr)
		}
		if cr, ok := m["reasoning_content"].(string); ok && cr != "" {
			rcs = append(rcs, cr)
		}
		if len(rcs) > 0 {
			merged["reasoning_content"] = strings.Join(rcs, "\n")
		} else {
			delete(merged, "reasoning_content")
		}
		out[len(out)-1] = merged
		changed = true
	}
	if !changed {
		return messages, false
	}
	return out, true
}

func declaredToolCallIDs(raw any) []string {
	m, ok := raw.(map[string]any)
	if !ok || m["role"] != "assistant" {
		return nil
	}
	tcs, _ := m["tool_calls"].([]any)
	var ids []string
	for _, tci := range tcs {
		if tc, ok := tci.(map[string]any); ok {
			if id, _ := tc["id"].(string); id != "" {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// cleanupOrphanToolCalls keeps only tool_call ids that have both a valid
// function name and exactly one matching tool result, pruning both sides with
// the same keep set so no half-pair remains.
func cleanupOrphanToolCalls(messages []any) ([]any, bool) {
	if len(messages) == 0 {
		return messages, false
	}
	callIDs := map[string]bool{}
	resultIDs := map[string]bool{}
	nameBadIDs := map[string]bool{}
	hasTraffic := false
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		switch msg["role"] {
		case "tool":
			if id, ok := msg["tool_call_id"].(string); ok && id != "" {
				resultIDs[id] = true
				hasTraffic = true
			}
		case "assistant":
			if tcs, ok := msg["tool_calls"].([]any); ok {
				for _, tci := range tcs {
					tc, ok := tci.(map[string]any)
					if !ok {
						continue
					}
					if id, ok := tc["id"].(string); ok && id != "" {
						callIDs[id] = true
						if toolCallNameMissing(tc) {
							nameBadIDs[id] = true
						}
						hasTraffic = true
					}
				}
			}
		}
	}
	if !hasTraffic {
		return messages, false
	}
	keepCalls := map[string]bool{}
	for id := range callIDs {
		if nameBadIDs[id] {
			continue
		}
		if resultIDs[id] {
			keepCalls[id] = true
		}
	}
	changed := false
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role != "assistant" {
			continue
		}
		tcs, ok := msg["tool_calls"].([]any)
		if !ok || len(tcs) == 0 {
			continue
		}
		keptCalls := make([]any, 0, len(tcs))
		for _, tci := range tcs {
			tc, ok := tci.(map[string]any)
			if !ok {
				continue
			}
			if id, _ := tc["id"].(string); keepCalls[id] {
				keptCalls = append(keptCalls, tc)
			}
		}
		if len(keptCalls) == len(tcs) {
			continue
		}
		changed = true
		if len(keptCalls) == 0 {
			delete(msg, "tool_calls")
			continue
		}
		msg["tool_calls"] = keptCalls
	}
	kept := make([]any, 0, len(messages))
	seenResult := map[string]bool{}
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			kept = append(kept, m)
			continue
		}
		if role, _ := msg["role"].(string); role == "tool" {
			id, _ := msg["tool_call_id"].(string)
			if !keepCalls[id] || seenResult[id] {
				changed = true
				continue
			}
			seenResult[id] = true
		}
		kept = append(kept, m)
	}
	if !changed {
		return messages, false
	}
	return kept, true
}

func toolCallNameMissing(tc map[string]any) bool {
	fn, ok := tc["function"].(map[string]any)
	if !ok {
		return true
	}
	name, ok := fn["name"].(string)
	if !ok {
		return true
	}
	return strings.TrimSpace(name) == ""
}

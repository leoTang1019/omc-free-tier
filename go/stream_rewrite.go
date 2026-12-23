package main

import (
	"encoding/json"
	"sort"
	"strings"
)

// Streaming rewrite helpers for streamPump: lift leaked leading <think:SUF>
// blocks into reasoning_content, and optionally convert DSML tool-call markup
// (reply.markupRepair) into delta.tool_calls chunks. finish_reason always follows
// converted calls, real structured tool_calls disable markup repair, and
// credit/usage metadata stays only on the original frame.

func (p *streamPump) initRewrite() {
	if p.think == nil {
		p.think = map[int]*thinkTag{}
	}
	if !p.toolIdxInit {
		p.maxToolIdx = -1
		p.toolIdxInit = true
	}
	if !p.markupInit {
		p.markupInit = true
		if p.reply.markupRepair {
			p.markup = newMarkupRepair(p.reply.toolAllowlist, true)
		}
	}
}

func (p *streamPump) markupActive() bool {
	return p.markup != nil && !p.markupOff
}

func appendDeltaReasoning(delta map[string]any, extra string) {
	if extra == "" {
		return
	}
	prev, _ := delta["reasoning_content"].(string)
	delta["reasoning_content"] = prev + extra
}

func setDeltaContent(delta map[string]any, content string) {
	if content == "" {
		delete(delta, "content")
		return
	}
	delta["content"] = content
}

func isEmptyDeltaObject(obj map[string]any) bool {
	if u, ok := obj["usage"]; ok && u != nil {
		return false
	}
	choices, _ := obj["choices"].([]any)
	if len(choices) == 0 {
		return false
	}
	for _, raw := range choices {
		c, ok := raw.(map[string]any)
		if !ok {
			return false
		}
		if fr, ok := c["finish_reason"].(string); ok && fr != "" {
			return false
		}
		delta, ok := c["delta"].(map[string]any)
		if !ok {
			return false
		}
		for _, key := range []string{"role", "content", "reasoning_content", "reasoning", "tool_calls", "function_call"} {
			if v, exists := delta[key]; exists && v != nil {
				if s, isStr := v.(string); isStr && s == "" {
					continue
				}
				if list, isList := v.([]any); isList && len(list) == 0 {
					continue
				}
				return false
			}
		}
	}
	return true
}

func takeObjFinishReason(obj map[string]any) string {
	fr := ""
	choices, _ := obj["choices"].([]any)
	for _, raw := range choices {
		c, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if v, ok := c["finish_reason"].(string); ok && v != "" && fr == "" {
			fr = v
		}
		delete(c, "finish_reason")
	}
	return fr
}

func rewriteStopFinish(obj map[string]any) bool {
	changed := false
	choices, _ := obj["choices"].([]any)
	for _, raw := range choices {
		c, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if v, ok := c["finish_reason"].(string); ok && v == "stop" {
			c["finish_reason"] = "tool_calls"
			changed = true
		}
	}
	return changed
}

func chunkFrameMap(src map[string]any, index int, delta map[string]any, finish string) map[string]any {
	frame := map[string]any{
		"object": "chat.completion.chunk",
	}
	if src != nil {
		for _, k := range []string{"id", "created", "model"} {
			if v, ok := src[k]; ok && v != nil {
				frame[k] = v
			}
		}
	}
	choice := map[string]any{"index": index, "delta": delta}
	if finish != "" {
		choice["finish_reason"] = finish
	}
	frame["choices"] = []any{choice}
	return frame
}

func mustFrameJSON(obj map[string]any) []byte {
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil
	}
	return raw
}

func (p *streamPump) dsmlCallFrames(src map[string]any, calls []markupCall) []sseFrame {
	out := make([]sseFrame, 0, len(calls))
	for _, call := range calls {
		p.maxToolIdx++
		tcs := markupDeltaToolCalls([]markupCall{call}, 0)
		tcs[0].(map[string]any)["index"] = float64(p.maxToolIdx)
		frame := chunkFrameMap(src, 0, map[string]any{"tool_calls": tcs}, "")
		if raw := mustFrameJSON(frame); raw != nil {
			out = append(out, sseFrame{Data: raw})
		}
	}
	return out
}

func (p *streamPump) rewriteFrames(frames []sseFrame, flush bool) []sseFrame {
	p.initRewrite()
	out := make([]sseFrame, 0, len(frames))
	var lastSrc map[string]any
	for _, frame := range frames {
		if frame.refusal != nil || frame.measurementOnly {
			out = append(out, frame)
			continue
		}
		var obj map[string]any
		if json.Unmarshal(frame.Data, &obj) != nil {
			out = append(out, frame)
			continue
		}
		choices, ok := obj["choices"].([]any)
		if !ok || len(choices) == 0 {
			out = append(out, frame)
			continue
		}
		lastSrc = obj

		realToolDelta := false
		for _, rawC := range choices {
			c, ok := rawC.(map[string]any)
			if !ok {
				continue
			}
			delta, ok := c["delta"].(map[string]any)
			if !ok {
				continue
			}
			if tcs, ok := delta["tool_calls"].([]any); ok && len(tcs) > 0 {
				realToolDelta = true
				for _, rawTC := range tcs {
					if tc, ok := rawTC.(map[string]any); ok {
						if idx := int(numberOf(tc["index"])); idx > p.maxToolIdx {
							p.maxToolIdx = idx
						}
					}
				}
			}
		}
		markupTail := ""
		if realToolDelta && p.markupActive() {
			markupTail = p.markup.Flush()
			p.markupOff = true
		}

		dirty := false
		var newCalls []markupCall
		for _, rawC := range choices {
			c, ok := rawC.(map[string]any)
			if !ok {
				continue
			}
			delta, ok := c["delta"].(map[string]any)
			if !ok {
				continue
			}
			ci := int(numberOf(c["index"]))
			rawContent, isStringContent := delta["content"].(string)
			if raw := delta["content"]; raw != nil && !isStringContent {
				continue
			}
			bodyParts := strings.Builder{}
			thinkParts := strings.Builder{}

			st := p.think[ci]
			if st == nil && rawContent != "" {
				st = &thinkTag{}
				p.think[ci] = st
			}
			if st != nil && !st.passThrough() && rawContent != "" {
				th, nb := st.Feed(rawContent)
				thinkParts.WriteString(th)
				bodyParts.WriteString(nb)
			} else {
				bodyParts.WriteString(rawContent)
			}

			processedBody := bodyParts.String()
			if ci == 0 && p.markupActive() && (processedBody != "" || p.markup.buffering()) {
				vis, calls := p.markup.Feed(processedBody)
				processedBody = vis
				newCalls = append(newCalls, calls...)
			}
			if ci == 0 && markupTail != "" {
				processedBody = markupTail + processedBody
			}

			finish, _ := c["finish_reason"].(string)
			if finish != "" {
				if st != nil && !st.flushed {
					fth, fbody := st.Flush()
					thinkParts.WriteString(fth)
					if p.markupActive() {
						vis, calls := p.markup.Feed(fbody)
						processedBody += vis
						newCalls = append(newCalls, calls...)
					} else {
						processedBody += fbody
					}
				}
				if ci == 0 && p.markupActive() {
					processedBody += p.markup.Flush()
				}
			}

			if thinkParts.Len() > 0 {
				appendDeltaReasoning(delta, thinkParts.String())
				dirty = true
			}
			if processedBody != rawContent {
				setDeltaContent(delta, processedBody)
				dirty = true
			}
		}

		if len(newCalls) == 0 {
			if p.synthCalls > 0 && !p.toolFinishSent && rewriteStopFinish(obj) {
				p.toolFinishSent = true
				dirty = true
			}
			if !dirty {
				out = append(out, frame)
				continue
			}
			raw := mustFrameJSON(obj)
			if raw == nil {
				out = append(out, frame)
				continue
			}
			nf := frame
			nf.Data = raw
			if isEmptyDeltaObject(obj) && nf.credits == nil {
				continue
			}
			out = append(out, nf)
			continue
		}

		fr := takeObjFinishReason(obj)
		if fr == "stop" {
			fr = "tool_calls"
		}
		if raw := mustFrameJSON(obj); raw != nil {
			nf := frame
			nf.Data = raw
			out = append(out, nf)
		}
		out = append(out, p.dsmlCallFrames(lastSrc, newCalls)...)
		p.synthCalls += len(newCalls)
		if fr != "" {
			finFrame := chunkFrameMap(lastSrc, 0, map[string]any{}, fr)
			if raw := mustFrameJSON(finFrame); raw != nil {
				out = append(out, sseFrame{Data: raw})
			}
			if fr == "tool_calls" {
				p.toolFinishSent = true
			}
		}
	}

	if flush {
		keys := make([]int, 0, len(p.think))
		for k, st := range p.think {
			if !st.flushed {
				keys = append(keys, k)
			}
		}
		sort.Ints(keys)
		var residualBody, residualThink strings.Builder
		var residualCalls []markupCall
		for _, k := range keys {
			th, fb := p.think[k].Flush()
			residualThink.WriteString(th)
			if p.markupActive() {
				vis, calls := p.markup.Feed(fb)
				residualBody.WriteString(vis)
				residualCalls = append(residualCalls, calls...)
			} else {
				residualBody.WriteString(fb)
			}
		}
		if p.markupActive() {
			residualBody.WriteString(p.markup.Flush())
		}
		if residualBody.Len() > 0 || residualThink.Len() > 0 {
			delta := map[string]any{}
			if residualBody.Len() > 0 {
				delta["content"] = residualBody.String()
			}
			if residualThink.Len() > 0 {
				delta["reasoning_content"] = residualThink.String()
			}
			frame := chunkFrameMap(lastSrc, 0, delta, "")
			if raw := mustFrameJSON(frame); raw != nil {
				out = append(out, sseFrame{Data: raw})
			}
		}
		if len(residualCalls) > 0 {
			out = append(out, p.dsmlCallFrames(lastSrc, residualCalls)...)
		}
	}
	return out
}

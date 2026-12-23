package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Adapted from the MIT-licensed workbuddy2api-panel project
// (https://github.com/misakano7545/workbuddy2api-panel). See NOTICE.md.

// DeepSeek-family models sometimes emit their native DSML tool syntax in plain
// content when tools declarations were dropped by an intermediary. Repair is
// opt-in (tool_markup_repair), never overwrites structured tool_calls, and never
// swallows bytes: rejected or unclosed blocks are returned verbatim.
const (
	markupPipe        = "\uFF5C\uFF5C"
	markupOpen        = "<" + markupPipe + "DSML" + markupPipe + " calls>"
	markupClose       = "</" + markupPipe + "DSML" + markupPipe + " calls>"
	markupInvokeClose = "</" + markupPipe + "DSML" + markupPipe + " invoke>"
	markupParamClose  = "</" + markupPipe + "DSML" + markupPipe + " parameter>"
	markupMaxBlock    = 256 * 1024
)

var (
	markupTagPrefix = regexp.QuoteMeta("<" + markupPipe + "DSML" + markupPipe)
	markupInvokeRe  = regexp.MustCompile(markupTagPrefix + `\s+invoke\s+name="([^"]*)"\s*>`)
	markupParamRe   = regexp.MustCompile(markupTagPrefix + `\s+parameter\s+name="([^"]*)"(?:\s+string="(true|false)")?\s*>`)
	markupToolName  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:-]{0,63}$`)
	dsmlResidueLine = regexp.MustCompile(`^\s*</[^<>\n]*DSML[^<>\n]*>\s*$`)
)

type markupCall struct {
	Name      string
	Arguments string
}

type markupRepair struct {
	allowed      map[string]bool
	allowUnknown bool
	hold         string
	inBlock      bool
	pending      string
	converted    int
}

func newMarkupRepair(allowed map[string]bool, allowUnknown bool) *markupRepair {
	return &markupRepair{allowed: allowed, allowUnknown: allowUnknown}
}

func (r *markupRepair) enabled() bool {
	return r != nil && (len(r.allowed) > 0 || r.allowUnknown)
}

func (r *markupRepair) buffering() bool {
	return r != nil && (r.hold != "" || r.pending != "" || r.inBlock)
}

func (r *markupRepair) emitPlain(b *strings.Builder, s string) {
	if s == "" {
		return
	}
	s = r.pending + s
	r.pending = ""
	if n := dsmlResidueHoldLen(s); n > 0 {
		r.pending, s = s[len(s)-n:], s[:len(s)-n]
	}
	kept, _ := stripDSMLResidueLines(s)
	b.WriteString(kept)
}

func (r *markupRepair) emitVerbatim(b *strings.Builder, s string) {
	b.WriteString(r.pending)
	r.pending = ""
	b.WriteString(s)
}

func stripDSMLResidueLines(s string) (string, int) {
	if !strings.Contains(s, "DSML") {
		return s, 0
	}
	var out strings.Builder
	dropped := 0
	for s != "" {
		line := s
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			line, s = s[:i+1], s[i+1:]
		} else {
			s = ""
		}
		if dsmlResidueLine.MatchString(line) {
			dropped++
			continue
		}
		out.WriteString(line)
	}
	return out.String(), dropped
}

func dsmlResidueHoldLen(s string) int {
	tail := s[strings.LastIndexByte(s, '\n')+1:]
	t := strings.TrimSpace(tail)
	if t == "" {
		return 0
	}
	if dsmlResidueLine.MatchString(t) || (strings.HasPrefix(t, "</") && !strings.Contains(t, ">")) {
		return len(tail)
	}
	return 0
}

func (r *markupRepair) Feed(text string) (string, []markupCall) {
	if !r.enabled() {
		return text, nil
	}
	s := r.hold + text
	r.hold = ""
	var emit strings.Builder
	var calls []markupCall
	for {
		if !r.inBlock {
			i := markupStartIndex(s)
			if i < 0 {
				r.emitPlain(&emit, s)
				break
			}
			if len(s)-i < len(markupOpen) {
				r.emitPlain(&emit, s[:i])
				r.hold = s[i:]
				break
			}
			r.emitPlain(&emit, s[:i])
			s = s[i+len(markupOpen):]
			r.inBlock = true
			continue
		}
		k := strings.Index(s, markupClose)
		if k < 0 {
			if len(s) > markupMaxBlock {
				r.emitVerbatim(&emit, markupOpen+s)
				r.inBlock = false
				break
			}
			r.hold = s
			break
		}
		inner := s[:k]
		s = s[k+len(markupClose):]
		r.inBlock = false
		if got, ok := parseMarkupBlock(inner, r.allowed); ok {
			calls = append(calls, got...)
			r.converted += len(got)
			continue
		}
		r.emitVerbatim(&emit, markupOpen+inner+markupClose)
	}
	return emit.String(), calls
}

func (r *markupRepair) Flush() string {
	if !r.enabled() {
		return ""
	}
	out := r.hold
	if r.inBlock {
		out = markupOpen + r.hold
	}
	r.hold = ""
	r.inBlock = false
	if r.pending != "" {
		kept, _ := stripDSMLResidueLines(r.pending)
		out = kept + out
		r.pending = ""
	}
	return out
}

func markupStartIndex(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] != '<' {
			continue
		}
		rest := s[i:]
		if len(rest) >= len(markupOpen) {
			if rest[:len(markupOpen)] == markupOpen {
				return i
			}
			continue
		}
		if strings.HasPrefix(markupOpen, rest) {
			return i
		}
	}
	return -1
}

func parseMarkupBlock(inner string, allowed map[string]bool) ([]markupCall, bool) {
	strict := len(allowed) > 0
	var out []markupCall
	pos := 0
	for {
		loc := markupInvokeRe.FindStringSubmatchIndex(inner[pos:])
		if loc == nil {
			break
		}
		if strings.TrimSpace(inner[pos:pos+loc[0]]) != "" {
			return nil, false
		}
		name := inner[pos+loc[2] : pos+loc[3]]
		bodyStart := pos + loc[1]
		end := strings.Index(inner[bodyStart:], markupInvokeClose)
		if end < 0 {
			return nil, false
		}
		body := inner[bodyStart : bodyStart+end]
		pos = bodyStart + end + len(markupInvokeClose)
		args, ok := parseMarkupParams(body)
		if !ok {
			return nil, false
		}
		if strict {
			if !allowed[name] {
				return nil, false
			}
		} else if !markupToolName.MatchString(name) {
			return nil, false
		}
		out = append(out, markupCall{Name: name, Arguments: args})
	}
	if len(out) == 0 || strings.TrimSpace(inner[pos:]) != "" {
		return nil, false
	}
	return out, true
}

func parseMarkupParams(body string) (string, bool) {
	args := map[string]any{}
	pos := 0
	for {
		loc := markupParamRe.FindStringSubmatchIndex(body[pos:])
		if loc == nil {
			break
		}
		if strings.TrimSpace(body[pos:pos+loc[0]]) != "" {
			return "", false
		}
		name := body[pos+loc[2] : pos+loc[3]]
		isString := loc[4] >= 0 && body[pos+loc[4]:pos+loc[5]] == "true"
		valStart := pos + loc[1]
		end := strings.Index(body[valStart:], markupParamClose)
		if end < 0 {
			return "", false
		}
		raw := body[valStart : valStart+end]
		pos = valStart + end + len(markupParamClose)
		if isString {
			args[name] = raw
			continue
		}
		var v any
		if json.Unmarshal([]byte(strings.TrimSpace(raw)), &v) == nil {
			args[name] = v
		} else {
			args[name] = raw
		}
	}
	if strings.TrimSpace(body[pos:]) != "" {
		return "", false
	}
	out, err := json.Marshal(args)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// toolNameAllowlist gathers tool names from declared tools, legacy functions and
// prior tool calls in history. An empty result enables weak identifier matching.
func toolNameAllowlistFromChat(chat map[string]any) map[string]bool {
	names := map[string]bool{}
	if tools, ok := chat["tools"].([]any); ok {
		for _, raw := range tools {
			t, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if fn, ok := t["function"].(map[string]any); ok {
				if name, ok := fn["name"].(string); ok && name != "" {
					names[name] = true
					continue
				}
			}
			if name, ok := t["name"].(string); ok && name != "" {
				names[name] = true
			}
		}
	}
	if fns, ok := chat["functions"].([]any); ok {
		for _, raw := range fns {
			if f, ok := raw.(map[string]any); ok {
				if name, ok := f["name"].(string); ok && name != "" {
					names[name] = true
				}
			}
		}
	}
	if msgs, ok := chat["messages"].([]any); ok {
		for _, raw := range msgs {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if tcs, ok := m["tool_calls"].([]any); ok {
				for _, traw := range tcs {
					tc, ok := traw.(map[string]any)
					if !ok {
						continue
					}
					if fn, ok := tc["function"].(map[string]any); ok {
						if name, ok := fn["name"].(string); ok && name != "" {
							names[name] = true
						}
					}
				}
			}
			if fc, ok := m["function_call"].(map[string]any); ok {
				if name, ok := fc["name"].(string); ok && name != "" {
					names[name] = true
				}
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

func markupMessageToolCalls(calls []markupCall) []any {
	out := make([]any, 0, len(calls))
	for _, call := range calls {
		out = append(out, map[string]any{
			"id":   "call_" + randomID()[:24],
			"type": "function",
			"function": map[string]any{
				"name":      call.Name,
				"arguments": call.Arguments,
			},
		})
	}
	return out
}

func markupDeltaToolCalls(calls []markupCall, base int) []any {
	out := make([]any, 0, len(calls))
	for i, call := range calls {
		out = append(out, map[string]any{
			"index": float64(base + i),
			"id":    "call_" + randomID()[:24],
			"type":  "function",
			"function": map[string]any{
				"name":      call.Name,
				"arguments": call.Arguments,
			},
		})
	}
	return out
}

// repairAggregatedPayload repairs non-streaming message content only when the
// choice ended with finish_reason=stop and has no structured tool_calls.
func repairAggregatedPayload(payload []byte, allowed map[string]bool) []byte {
	var obj map[string]any
	if json.Unmarshal(payload, &obj) != nil {
		return payload
	}
	r := newMarkupRepair(allowed, true)
	if !r.enabled() {
		return payload
	}
	choices, ok := obj["choices"].([]any)
	if !ok {
		return payload
	}
	changed := false
	for _, ci := range choices {
		c, ok := ci.(map[string]any)
		if !ok {
			continue
		}
		msg, ok := c["message"].(map[string]any)
		if !ok {
			continue
		}
		if tcs, ok := msg["tool_calls"].([]any); ok && len(tcs) > 0 {
			continue
		}
		if fr, _ := c["finish_reason"].(string); fr != "stop" {
			continue
		}
		text, _ := msg["content"].(string)
		if text == "" || !strings.Contains(text, markupPipe) {
			continue
		}
		emit, calls := r.Feed(text)
		emit += r.Flush()
		if len(calls) == 0 {
			continue
		}
		msg["content"] = emit
		msg["tool_calls"] = markupMessageToolCalls(calls)
		c["finish_reason"] = "tool_calls"
		changed = true
	}
	if !changed {
		return payload
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return payload
	}
	return out
}

package main

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Schema and regex normalization adapted from the MIT-licensed workbuddy2api-panel
// project (https://github.com/misakano7545/workbuddy2api-panel). See NOTICE.md.

var (
	schemaJSEscape = regexp.MustCompile(`\\u\{([0-9a-fA-F]{1,6})\}|\\u([0-9a-fA-F]{4})`)
	schemaNULPat   = regexp.MustCompile(`\\x\{0+\}|\\x00|\\u0{4}|\\u\{0+\}`)
)

func schemaRE2Pattern(p string) (string, bool) {
	if !strings.Contains(p, `\u`) {
		return p, true
	}
	q := schemaJSEscape.ReplaceAllStringFunc(p, func(m string) string {
		return `\x{` + strings.Trim(m[2:], "{}") + `}`
	})
	if _, err := regexp.Compile(q); err != nil {
		return "", false
	}
	return q, true
}

// normalizeToolSchemas cleans every tool's parameter schema and reports whether
// the tools array changed. JSON map keys marshal in sorted order, so byte
// comparison is an exact change detector and keeps the transform idempotent.
func normalizeToolSchemas(chat map[string]any) bool {
	rawTools, ok := chat["tools"].([]any)
	if !ok || len(rawTools) == 0 {
		return false
	}
	before, _ := json.Marshal(rawTools)
	changed := false
	for _, raw := range rawTools {
		tool, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if fn, ok := tool["function"].(map[string]any); ok {
			fn["parameters"] = normalizeToolParameters(fn["parameters"])
		}
		if p, ok := tool["parameters"]; ok {
			tool["parameters"] = normalizeToolParameters(p)
		}
	}
	after, _ := json.Marshal(rawTools)
	changed = !bytes.Equal(before, after)
	return changed
}

func normalizeToolParameters(node any) any {
	if node == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	params, ok := node.(map[string]any)
	if !ok {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	// Only a top-level $ref is inlined; nested $refs are accepted by upstream.
	if ref, ok := params["$ref"].(string); ok {
		delete(params, "$ref")
		if defs, ok := params["$defs"].(map[string]any); ok && strings.HasPrefix(ref, "#/$defs/") {
			budget := 10000
			if t, ok := inlineSchemaRef(map[string]any{"$ref": ref}, defs, nil, 0, &budget).(map[string]any); ok {
				for k, v := range t {
					if _, dup := params[k]; !dup {
						params[k] = v
					}
				}
			}
		}
	}
	if t, ok := params["type"].(string); !ok || strings.TrimSpace(t) == "" {
		params["type"] = "object"
	} else if canonical, ok := canonicalSchemaType(t); ok {
		params["type"] = canonical
	}
	if params["type"] == "object" {
		if _, hasProps := params["properties"].(map[string]any); !hasProps {
			params["properties"] = map[string]any{}
		}
	}
	normalizeSchemaTree(params)
	return params
}

func canonicalSchemaType(t string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "str":
		return "string", true
	case "int":
		return "integer", true
	case "float":
		return "number", true
	case "bool":
		return "boolean", true
	case "dict":
		return "object", true
	case "list":
		return "array", true
	}
	return "", false
}

var (
	schemaContainerKeys = map[string]bool{
		"properties": true, "patternProperties": true, "$defs": true,
		"definitions": true, "dependentSchemas": true, "dependentRequired": true,
		"dependencies": true,
	}
	schemaDataKeys = map[string]bool{
		"default": true, "const": true, "enum": true, "example": true, "examples": true,
	}
	schemaNumberKeys = []string{
		"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf",
		"minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties",
	}
	schemaBoolKeys   = []string{"uniqueItems", "deprecated", "readOnly", "writeOnly"}
	schemaStringKeys = []string{"description", "title", "format", "pattern"}
)

func coerceSchemaKeywords(n map[string]any) {
	for _, k := range schemaNumberKeys {
		if v, ok := n[k]; ok {
			if num, ok := schemaNumberValue(v); ok {
				n[k] = num
			} else {
				delete(n, k)
			}
		}
	}
	for _, k := range schemaBoolKeys {
		if v, ok := n[k]; ok {
			if b, ok := schemaBoolValue(v); ok {
				n[k] = b
			} else {
				delete(n, k)
			}
		}
	}
	for _, k := range schemaStringKeys {
		if v, ok := n[k]; ok {
			if _, isStr := v.(string); !isStr {
				delete(n, k)
			}
		}
	}
	if v, ok := n["additionalProperties"]; ok {
		if _, isSchema := v.(map[string]any); !isSchema {
			if b, ok := schemaBoolValue(v); ok {
				n["additionalProperties"] = b
			} else {
				delete(n, "additionalProperties")
			}
		}
	}
	for _, k := range []string{"enum", "examples"} {
		if v, ok := n[k]; ok {
			if _, isList := v.([]any); !isList {
				delete(n, k)
			}
		}
	}
}

func schemaNumberValue(v any) (any, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, false
		}
		return x, true
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return f, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return f, true
	}
	return nil, false
}

func schemaBoolValue(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}
	return false, false
}

func normalizeSchemaTree(node any) {
	switch n := node.(type) {
	case map[string]any:
		coerceSchemaKeywords(n)
		for k, v := range n {
			if v == nil && !schemaDataKeys[k] {
				delete(n, k)
			}
		}
		if t, ok := n["type"].(string); ok {
			if canonical, ok := canonicalSchemaType(t); ok {
				n["type"] = canonical
			} else if strings.TrimSpace(t) == "" {
				if _, hasProps := n["properties"]; hasProps {
					n["type"] = "object"
				}
			}
		}
		if req, hasReq := n["required"]; hasReq {
			if reqList, ok := req.([]any); ok {
				cleaned := make([]any, 0, len(reqList))
				seen := make(map[string]bool, len(reqList))
				for _, item := range reqList {
					if s, ok := item.(string); ok {
						s = strings.TrimSpace(s)
						if s != "" && !seen[s] {
							seen[s] = true
							cleaned = append(cleaned, s)
						}
					}
				}
				if len(cleaned) == 0 {
					delete(n, "required")
				} else {
					n["required"] = cleaned
				}
			} else {
				delete(n, "required")
			}
		}
		if items, hasItems := n["items"]; hasItems {
			if items == nil {
				delete(n, "items")
			} else if itemList, ok := items.([]any); ok {
				var firstDict map[string]any
				for _, it := range itemList {
					if d, ok := it.(map[string]any); ok {
						firstDict = d
						break
					}
				}
				if firstDict != nil {
					n["items"] = firstDict
				} else {
					n["items"] = map[string]any{"type": "string"}
				}
			}
		}
		if p, ok := n["pattern"].(string); ok {
			if strings.Contains(p, `\_`) {
				p = strings.ReplaceAll(p, `\_`, `_`)
			}
			if fixed, compiled := schemaRE2Pattern(p); compiled && !schemaNULPat.MatchString(fixed) && !strings.ContainsRune(fixed, 0) {
				n["pattern"] = fixed
			} else {
				delete(n, "pattern")
			}
		}
		if props, ok := n["patternProperties"].(map[string]any); ok {
			rebuilt := false
			fixed := make(map[string]any, len(props))
			for k, v := range props {
				if strings.Contains(k, `\_`) {
					k = strings.ReplaceAll(k, `\_`, "_")
					rebuilt = true
				}
				fixed[k] = v
			}
			if rebuilt {
				n["patternProperties"] = fixed
			}
		}
		if _, hasType := n["type"]; !hasType {
			if e, ok := n["enum"].([]any); ok && len(e) > 0 {
				if t := inferEnumType(e); t != "" {
					n["type"] = t
				}
			}
		}
		for k, v := range n {
			if schemaDataKeys[k] {
				continue
			}
			if schemaContainerKeys[k] {
				if c, ok := v.(map[string]any); ok {
					for childKey, child := range c {
						if child == nil {
							delete(c, childKey)
							continue
						}
						normalizeSchemaTree(child)
					}
				}
				continue
			}
			normalizeSchemaTree(v)
		}
	case []any:
		for _, v := range n {
			normalizeSchemaTree(v)
		}
	}
}

func inferEnumType(values []any) string {
	var strs, nums, ints, bools int
	for _, v := range values {
		switch x := v.(type) {
		case string:
			strs++
		case bool:
			bools++
		case float64:
			nums++
			if x == math.Trunc(x) {
				ints++
			}
		default:
			return ""
		}
	}
	n := len(values)
	switch {
	case strs == n:
		return "string"
	case bools == n:
		return "boolean"
	case nums == n && ints == n:
		return "integer"
	case nums == n:
		return "number"
	}
	return ""
}

func inlineSchemaRef(node any, defs map[string]any, seen map[string]bool, depth int, budget *int) any {
	if *budget <= 0 {
		return nil
	}
	*budget = *budget - 1
	if depth > 64 {
		return map[string]any{}
	}
	switch v := node.(type) {
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			if *budget <= 0 {
				break
			}
			out[i] = inlineSchemaRef(x, defs, seen, depth+1, budget)
		}
		return out
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok && strings.HasPrefix(ref, "#/$defs/") {
			name := strings.TrimPrefix(ref, "#/$defs/")
			name = strings.ReplaceAll(strings.ReplaceAll(name, "~1", "/"), "~0", "~")
			if seen[name] {
				return map[string]any{}
			}
			target, ok := defs[name]
			if !ok {
				return map[string]any{"type": "object"}
			}
			next := make(map[string]bool, len(seen)+1)
			for k, x := range seen {
				next[k] = x
			}
			next[name] = true
			return inlineSchemaRef(target, defs, next, depth+1, budget)
		}
		out := make(map[string]any, len(v))
		for k, x := range v {
			if *budget <= 0 {
				break
			}
			if k != "$defs" && k != "$schema" {
				out[k] = inlineSchemaRef(x, defs, seen, depth+1, budget)
			}
		}
		return out
	default:
		return node
	}
}

package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func miniMaxCodeAsMap(value any) map[string]any {
	if value == nil {
		return nil
	}
	if m, ok := value.(map[string]any); ok {
		return m
	}
	return nil
}

func miniMaxCodeAsString(value any) string {
	if s, ok := value.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func miniMaxCodeRawString(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

func miniMaxCodeAsNumber(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case float32:
		f := float64(v)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

func miniMaxCodeAsBool(value any) (bool, bool) {
	switch v := value.(type) {
	case bool:
		return v, true
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes":
			return true, true
		case "false", "0", "no":
			return false, true
		}
	}
	return false, false
}

func miniMaxCodeFirstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := miniMaxCodeAsString(m[key]); value != "" {
			return value
		}
	}
	return ""
}

func miniMaxCodeFirstScalarString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		switch value := m[key].(type) {
		case string:
			if text := strings.TrimSpace(value); text != "" {
				return text
			}
		case float64:
			if math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}
			if value == math.Trunc(value) {
				return strconv.FormatInt(int64(value), 10)
			}
			return strconv.FormatFloat(value, 'f', -1, 64)
		case float32:
			return strconv.FormatFloat(float64(value), 'f', -1, 32)
		case int:
			return strconv.Itoa(value)
		case int64:
			return strconv.FormatInt(value, 10)
		case json.Number:
			return value.String()
		}
	}
	return ""
}

func miniMaxCodeFirstRawString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := m[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

func miniMaxCodeFirstNumber(m map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		if value, ok := miniMaxCodeAsNumber(m[key]); ok {
			return value, true
		}
	}
	return 0, false
}

func miniMaxCodeNestedMap(m map[string]any, keys ...string) map[string]any {
	if m == nil {
		return nil
	}
	for _, key := range keys {
		if nested := miniMaxCodeAsMap(m[key]); nested != nil {
			return nested
		}
	}
	return nil
}

type miniMaxCodeFormResponse struct {
	Status int
	Body   map[string]any
	Raw    []byte
}

func miniMaxCodePostForm(sender httpSender, target string, values url.Values) (miniMaxCodeFormResponse, error) {
	var out miniMaxCodeFormResponse
	body := []byte(values.Encode())
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method: http.MethodPost,
		URL:    target,
		Headers: http.Header{
			"Accept":       {"application/json"},
			"Content-Type": {"application/x-www-form-urlencoded"},
			"User-Agent":   {"MiniMaxCode"},
		},
		Body: body,
	})
	if err != nil {
		return out, err
	}
	out.Status = resp.StatusCode
	out.Raw = append([]byte(nil), resp.Body...)
	if len(resp.Body) > 0 {
		_ = json.Unmarshal(resp.Body, &out.Body)
	}
	return out, nil
}

func miniMaxCodeJWTClaims(token string) map[string]any {
	segments := strings.Split(strings.TrimSpace(token), ".")
	if len(segments) != 3 || segments[1] == "" {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(segments[1])
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(segments[1])
		if err != nil {
			return nil
		}
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return nil
	}
	return claims
}

func miniMaxCodeUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return randomID()
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]),
	)
}

func miniMaxCodeTimezoneOffset() string {
	_, offset := time.Now().Zone()
	return strconv.Itoa(offset)
}

func miniMaxCodeHeaderSessionID(headers http.Header) string {
	if headers == nil {
		return ""
	}
	for _, name := range []string{"X-Mavis-Session-Id", "X-Session-Id", "Session_id"} {
		value := strings.TrimSpace(headers.Get(name))
		if value == "" || len(value) > 128 {
			continue
		}
		valid := true
		for _, r := range value {
			if r <= 0x20 || r == 0x7f {
				valid = false
				break
			}
		}
		if valid {
			return value
		}
	}
	return ""
}

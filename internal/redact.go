package internal

import (
	"encoding/json"
	"strings"
)

const redactedPlaceholder = "[REDACTED]"

// DefaultRedactedHeaders adalah daftar header sensitif yang disamarkan secara default.
var DefaultRedactedHeaders = []string{
	"authorization",
	"proxy-authorization",
	"cookie",
	"set-cookie",
	"x-api-key",
	"x-auth-token",
	"x-csrf-token",
	"x-xsrf-token",
}

// DefaultRedactedBodyFields adalah daftar key JSON sensitif yang disamarkan secara default.
var DefaultRedactedBodyFields = []string{
	"password",
	"passwd",
	"pwd",
	"secret",
	"token",
	"access_token",
	"refresh_token",
	"api_key",
	"apikey",
	"authorization",
	"credit_card",
	"card_number",
	"cvv",
	"ssn",
	"pin",
}

func makeLookupSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		normalized := strings.ToLower(strings.TrimSpace(item))
		if normalized != "" {
			set[normalized] = struct{}{}
		}
	}
	return set
}

func redactHeaders(headers map[string]interface{}, sensitive map[string]struct{}) map[string]interface{} {
	if len(headers) == 0 || len(sensitive) == 0 {
		return headers
	}
	cleaned := make(map[string]interface{}, len(headers))
	for k, v := range headers {
		if _, match := sensitive[strings.ToLower(k)]; match {
			cleaned[k] = redactedPlaceholder
		} else {
			cleaned[k] = v
		}
	}
	return cleaned
}

func sanitizeBody(raw []byte, maxBytes int, sensitive map[string]struct{}) *string {
	if len(raw) == 0 {
		return nil
	}

	truncated := false
	data := raw
	if maxBytes > 0 && len(data) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}

	if !truncated && len(sensitive) > 0 {
		var parsed interface{}
		if err := json.Unmarshal(data, &parsed); err == nil {
			redacted, changed := redactJSONValue(parsed, sensitive)
			if changed {
				if encoded, err := json.Marshal(redacted); err == nil {
					s := string(encoded)
					return &s
				}
			}
		}
	}

	s := string(data)
	if truncated {
		s += "... [TRUNCATED]"
	}
	return &s
}

func redactJSONValue(v interface{}, sensitive map[string]struct{}) (interface{}, bool) {
	switch typed := v.(type) {
	case map[string]interface{}:
		changed := false
		out := make(map[string]interface{}, len(typed))
		for k, val := range typed {
			if _, match := sensitive[strings.ToLower(k)]; match {
				out[k] = redactedPlaceholder
				changed = true
				continue
			}
			redactedVal, childChanged := redactJSONValue(val, sensitive)
			if childChanged {
				changed = true
			}
			out[k] = redactedVal
		}
		return out, changed
	case []interface{}:
		changed := false
		out := make([]interface{}, len(typed))
		for i, item := range typed {
			redactedItem, childChanged := redactJSONValue(item, sensitive)
			if childChanged {
				changed = true
			}
			out[i] = redactedItem
		}
		return out, changed
	default:
		return v, false
	}
}

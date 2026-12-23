package internal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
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

// DefaultRedactedBodyFields adalah daftar field sensitif yang disamarkan secara default.
// Pencocokan mengabaikan huruf besar/kecil, "_" dan "-", sehingga "access_token" juga mencakup "accessToken".
var DefaultRedactedBodyFields = []string{
	"password",
	"password_confirmation",
	"confirm_password",
	"current_password",
	"new_password",
	"old_password",
	"passwd",
	"pwd",
	"secret",
	"client_secret",
	"private_key",
	"token",
	"access_token",
	"refresh_token",
	"id_token",
	"api_key",
	"authorization",
	"credit_card",
	"card_number",
	"cvv",
	"ssn",
	"pin",
	"otp",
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

var fieldNameReplacer = strings.NewReplacer("_", "", "-", "")

func normalizeField(name string) string {
	return fieldNameReplacer.Replace(strings.ToLower(strings.TrimSpace(name)))
}

func makeFieldSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		if normalized := normalizeField(item); normalized != "" {
			set[normalized] = struct{}{}
		}
	}
	return set
}

func isSensitiveField(name string, sensitive map[string]struct{}) bool {
	_, match := sensitive[normalizeField(name)]
	return match
}

// redactHeaders menyamarkan header sensitif, termasuk query string pada header berisi URL.
func redactHeaders(headers map[string]interface{}, sensitive, sensitiveFields map[string]struct{}) map[string]interface{} {
	cleaned := make(map[string]interface{}, len(headers))
	for k, v := range headers {
		name := strings.ToLower(k)
		if _, match := sensitive[name]; match {
			cleaned[k] = redactedPlaceholder
			continue
		}
		if s, ok := v.(string); ok && (name == "referer" || name == "location") {
			v = redactURL(s, sensitiveFields)
		}
		cleaned[k] = v
	}
	return cleaned
}

// redactURL menyamarkan nilai parameter sensitif pada query string dan fragment.
func redactURL(raw string, sensitive map[string]struct{}) string {
	if len(sensitive) == 0 {
		return raw
	}
	base, fragment, hasFragment := strings.Cut(raw, "#")
	if path, query, ok := strings.Cut(base, "?"); ok {
		base = path + "?" + redactForm(query, sensitive)
	}
	if hasFragment {
		return base + "#" + redactForm(fragment, sensitive)
	}
	return base
}

// redactForm menyamarkan nilai pada data key=value&key=value tanpa mengubah bagian lain.
func redactForm(raw string, sensitive map[string]struct{}) string {
	if len(sensitive) == 0 {
		return raw
	}
	pairs := strings.Split(raw, "&")
	for i, pair := range pairs {
		key, _, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		name := key
		if decoded, err := url.QueryUnescape(key); err == nil {
			name = decoded
		}
		if formFieldSensitive(name, sensitive) {
			pairs[i] = key + "=" + redactedPlaceholder
		}
	}
	return strings.Join(pairs, "&")
}

// formFieldSensitive juga mengenali notasi bersarang seperti user[password] dan user.password.
func formFieldSensitive(name string, sensitive map[string]struct{}) bool {
	if isSensitiveField(name, sensitive) {
		return true
	}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool {
		return r == '[' || r == ']' || r == '.'
	}) {
		if isSensitiveField(part, sensitive) {
			return true
		}
	}
	return false
}

func looksLikeJSON(data []byte) bool {
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

// jsonPairPattern dipakai sebagai cadangan untuk JSON yang tidak valid.
var jsonPairPattern = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"(\s*:\s*)("(?:[^"\\]|\\.)*"?|[^\s,}\]]+)`)

// redactJSON menyamarkan nilai field sensitif langsung pada teks aslinya. Urutan key, format,
// dan presisi angka tidak berubah, dan JSON yang terpotong di tengah tetap tersamarkan.
func redactJSON(data []byte, sensitive map[string]struct{}) string {
	type frame struct{ object, wantKey bool }

	var (
		out    bytes.Buffer
		stack  []frame
		copied int
	)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	valueDone := func() {
		if n := len(stack); n > 0 {
			stack[n-1].wantKey = stack[n-1].object
		}
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			rest := data[copied:]
			if !errors.Is(err, io.EOF) {
				rest = redactLooseJSON(rest, sensitive)
			}
			out.Write(rest)
			return out.String()
		}

		if delim, ok := tok.(json.Delim); ok {
			if delim == '{' || delim == '[' {
				stack = append(stack, frame{object: delim == '{', wantKey: delim == '{'})
			} else {
				stack = stack[:len(stack)-1]
				valueDone()
			}
			continue
		}

		if n := len(stack); n == 0 || !stack[n-1].wantKey {
			valueDone()
			continue
		}

		stack[len(stack)-1].wantKey = false
		key, _ := tok.(string)
		if !isSensitiveField(key, sensitive) {
			continue
		}

		start := int(dec.InputOffset())
		for start < len(data) && strings.IndexByte(" \t\r\n:", data[start]) >= 0 {
			start++
		}
		out.Write(data[copied:start])
		out.WriteString(`"` + redactedPlaceholder + `"`)

		var skipped json.RawMessage
		if err := dec.Decode(&skipped); err != nil {
			// Batas akhir nilai rahasia tidak diketahui, jadi sisanya tidak disimpan.
			return out.String()
		}
		copied = int(dec.InputOffset())
		valueDone()
	}
}

func redactLooseJSON(data []byte, sensitive map[string]struct{}) []byte {
	return jsonPairPattern.ReplaceAllFunc(data, func(match []byte) []byte {
		groups := jsonPairPattern.FindSubmatch(match)
		if groups == nil || !isSensitiveField(string(groups[1]), sensitive) {
			return match
		}
		return []byte(`"` + string(groups[1]) + `"` + string(groups[2]) + `"` + redactedPlaceholder + `"`)
	})
}

package internal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"unicode/utf8"
)

const (
	truncatedSuffix   = "... [TRUNCATED]"
	streamPlaceholder = "[STREAM]"
)

// sanitizeBody mengubah body mentah menjadi teks yang aman disimpan: field sensitif disamarkan,
// ukuran dibatasi, dan konten biner diganti ringkasan. Hasilnya tidak berbagi memori dengan raw.
func sanitizeBody(raw []byte, contentType, contentEncoding string, maxBytes int, sensitive map[string]struct{}) *string {
	if len(raw) == 0 {
		return nil
	}

	// Body terkompresi sengaja tidak didekompresi: ukuran hasilnya dikendalikan pengirim.
	if enc := strings.TrimSpace(contentEncoding); enc != "" && !strings.EqualFold(enc, "identity") {
		return strPtr(cleanText(fmt.Sprintf("[COMPRESSED %s, %d bytes]", enc, len(raw))))
	}

	mediaType, params, _ := mime.ParseMediaType(contentType)
	if mediaType == "multipart/form-data" {
		if summary, ok := summarizeMultipart(raw, params["boundary"], maxBytes, sensitive); ok {
			return strPtr(summary)
		}
		return strPtr(fmt.Sprintf("[MULTIPART, %d bytes]", len(raw)))
	}

	data, truncated := truncateBytes(raw, maxBytes)
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		if mediaType == "" {
			mediaType = "unknown"
		}
		return strPtr(fmt.Sprintf("[BINARY %s, %d bytes]", mediaType, len(raw)))
	}

	var text string
	switch {
	case len(sensitive) == 0:
		text = string(data)
	case mediaType == "application/x-www-form-urlencoded":
		text = redactForm(string(data), sensitive)
	case looksLikeJSON(data):
		text = redactJSON(data, sensitive)
	default:
		text = string(data)
	}
	if truncated {
		text += truncatedSuffix
	}
	return &text
}

// summarizeMultipart mengubah multipart form menjadi JSON; isi file hanya dicatat nama dan ukurannya.
func summarizeMultipart(raw []byte, boundary string, maxBytes int, sensitive map[string]struct{}) (string, bool) {
	if boundary == "" {
		return "", false
	}

	fields := make(map[string]interface{})
	add := func(name, value string) {
		switch existing := fields[name].(type) {
		case nil:
			fields[name] = value
		case string:
			fields[name] = []string{existing, value}
		case []string:
			fields[name] = append(existing, value)
		}
	}

	remaining := maxBytes
	reader := multipart.NewReader(bytes.NewReader(raw), boundary)
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false
		}

		name := part.FormName()
		if formFieldSensitive(name, sensitive) {
			add(name, redactedPlaceholder)
			continue
		}
		if part.FileName() != "" {
			size, err := io.Copy(io.Discard, part)
			if err != nil {
				return "", false
			}
			add(name, fmt.Sprintf("[FILE %s, %d bytes]", part.FileName(), size))
			continue
		}

		value, err := io.ReadAll(part)
		if err != nil {
			return "", false
		}
		if maxBytes > 0 {
			if remaining <= 0 {
				add(name, truncatedSuffix)
				continue
			}
			kept, cut := truncateBytes(value, remaining)
			remaining -= len(value)
			value = kept
			if cut {
				value = append(value[:len(value):len(value)], truncatedSuffix...)
			}
		}
		add(name, string(value))
	}

	encoded, err := json.Marshal(fields)
	if err != nil {
		return "", false
	}
	return string(encoded), true
}

// truncateBytes memotong data tanpa membelah karakter UTF-8 di ujungnya.
func truncateBytes(data []byte, maxBytes int) ([]byte, bool) {
	if maxBytes <= 0 || len(data) <= maxBytes {
		return data, false
	}
	cut := maxBytes
	for cut > 0 && maxBytes-cut < utf8.UTFMax && !utf8.RuneStart(data[cut]) {
		cut--
	}
	return data[:cut], true
}

// cleanText membuang byte yang ditolak kolom teks/jsonb PostgreSQL dan selalu menyalin string,
// karena Fiber memakai ulang buffer-nya setelah handler selesai.
func cleanText(s string) string {
	return strings.Clone(strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", ""))
}

// limitText menerapkan cleanText lalu membatasi panjang sesuai ukuran kolom (dalam karakter).
func limitText(s string, maxRunes int) string {
	s = cleanText(s)
	if len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func strPtr(s string) *string { return &s }

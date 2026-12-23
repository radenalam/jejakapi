package internal

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRedactJSONPreservesOriginalText(t *testing.T) {
	sensitive := makeFieldSet(DefaultRedactedBodyFields)
	tests := []struct{ name, in, want string }{
		{"order, spacing and big numbers", `{ "z": 9007199254740993, "accessToken" : "s3", "a": [1, {"pin":12}] }`, `{ "z": 9007199254740993, "accessToken" : "[REDACTED]", "a": [1, {"pin":"[REDACTED]"}] }`},
		{"object and array values", `{"secret":{"a":[1,2]},"token":["s3"],"ok":true}`, `{"secret":"[REDACTED]","token":"[REDACTED]","ok":true}`},
		{"string equal to a field name is not a key", `{"a":"password","b":["token","x"]}`, `{"a":"password","b":["token","x"]}`},
		{"escaped key", `{"pass\u0077ord":"s3"}`, `{"pass\u0077ord":"[REDACTED]"}`},
		{"truncated inside secret", `{"a":1,"password":"s3cr`, `{"a":1,"password":"[REDACTED]"`},
		{"truncated after secret", `{"password":"s3","b":"xy`, `{"password":"[REDACTED]","b":"xy`},
		{"multiple documents", "{\"token\":\"s3\"}\n{\"token\":\"s3\",\"n\":1}", "{\"token\":\"[REDACTED]\"}\n{\"token\":\"[REDACTED]\",\"n\":1}"},
		{"invalid json", `{"a":1,, "password": "s3", "n": 2}`, `{"a":1,, "password": "[REDACTED]", "n": 2}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactJSON([]byte(tt.in), sensitive); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// Pemotongan di posisi mana pun tidak boleh membocorkan bagian dari nilai rahasia.
func TestRedactJSONNeverLeaksAtAnyCutPoint(t *testing.T) {
	body := []byte(`{"user":{"name":"alam","password":"QQQQ\"QQQQ"},"tokens":[{"token":{"v":"QQQQ"}}],"end":"é"}`)
	sensitive := makeFieldSet(DefaultRedactedBodyFields)
	for size := 1; size <= len(body); size++ {
		got := *sanitizeBody(body, "application/json", "", size, sensitive)
		if strings.Contains(got, "Q") {
			t.Fatalf("size %d leaked: %s", size, got)
		}
		if !utf8.ValidString(got) || strings.HasPrefix(got, "[BINARY") {
			t.Fatalf("size %d was not kept as text: %s", size, got)
		}
	}
}

func TestRedactFormAndURL(t *testing.T) {
	sensitive := makeFieldSet(DefaultRedactedBodyFields)
	got := redactURL("/cb?user%5Bpassword%5D=x&page=2&api-key=x&flag#access_token=x&state=1", sensitive)
	want := "/cb?user%5Bpassword%5D=[REDACTED]&page=2&api-key=[REDACTED]&flag#access_token=[REDACTED]&state=1"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	headers := redactHeaders(map[string]interface{}{"Location": "/next?token=x"}, nil, sensitive)
	if headers["Location"] != "/next?token=[REDACTED]" {
		t.Errorf("Location = %v", headers["Location"])
	}
}

func TestSanitizeBodyPlaceholders(t *testing.T) {
	if got := *sanitizeBody([]byte("\x89PNG\x00\xff"), "image/png", "", 100, nil); got != "[BINARY image/png, 6 bytes]" {
		t.Errorf("binary: %s", got)
	}
	if got := *sanitizeBody([]byte("abc"), "application/json", "br", 100, nil); got != "[COMPRESSED br, 3 bytes]" {
		t.Errorf("compressed: %s", got)
	}
}

func TestSanitizeMultipart(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("name", "alam")
	_ = w.WriteField("password", "hunter2")
	_ = w.WriteField("tag", "a")
	_ = w.WriteField("tag", "b")
	file, _ := w.CreateFormFile("avatar", "me.png")
	_, _ = file.Write([]byte{0, 0xff, 1})
	_ = w.Close()

	got := sanitizeBody(buf.Bytes(), w.FormDataContentType(), "", 1024, makeFieldSet(DefaultRedactedBodyFields))
	var fields map[string]interface{}
	if err := json.Unmarshal([]byte(*got), &fields); err != nil {
		t.Fatalf("not JSON: %s", *got)
	}
	if fields["name"] != "alam" || fields["password"] != redactedPlaceholder || fields["avatar"] != "[FILE me.png, 3 bytes]" {
		t.Errorf("unexpected fields: %v", fields)
	}
	if tags, _ := fields["tag"].([]interface{}); len(tags) != 2 {
		t.Errorf("repeated field lost: %v", fields["tag"])
	}
}

func TestMatchExcludePath(t *testing.T) {
	tests := []struct {
		path, pattern string
		want          bool
	}{
		{"/health", "/health", true},
		{"/health/live", "/health", true},
		{"/healthcare", "/health", false},
		{"/healthcare", "/health*", true},
		{"/static/a.css", "/static/", true},
		{"/anything", "/", true},
		{"/anything", "", false},
	}
	for _, tt := range tests {
		if got := matchExcludePath(tt.path, tt.pattern); got != tt.want {
			t.Errorf("matchExcludePath(%q, %q) = %v, want %v", tt.path, tt.pattern, got, tt.want)
		}
	}
}

package internal

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm/logger"
)

func TestJSONValuerAndScanner(t *testing.T) {
	// Ensure JSON implements driver.Valuer at compile time.
	var _ driver.Valuer = JSON{}

	orig := JSON{"key": "value", "count": float64(3)}
	val, err := orig.Value()
	if err != nil {
		t.Fatalf("Value() unexpected error: %v", err)
	}
	strVal, ok := val.(string)
	if !ok {
		t.Fatalf("Value() returned %T, want string", val)
	}

	var decoded JSON
	if err := decoded.Scan(strVal); err != nil {
		t.Fatalf("Scan(string) unexpected error: %v", err)
	}
	if decoded["key"] != "value" || decoded["count"] != float64(3) {
		t.Fatalf("Scan(string) decoded = %#v, want %#v", decoded, orig)
	}

	var decodedBytes JSON
	if err := decodedBytes.Scan([]byte(strVal)); err != nil {
		t.Fatalf("Scan([]byte) unexpected error: %v", err)
	}
	if decodedBytes["key"] != "value" {
		t.Fatalf("Scan([]byte) decoded = %#v", decodedBytes)
	}

	var nilJSON JSON
	v, err := nilJSON.Value()
	if err != nil || v != nil {
		t.Fatalf("nil JSON Value() = (%v, %v), want (nil, nil)", v, err)
	}
	if err := decoded.Scan(nil); err != nil || decoded != nil {
		t.Fatalf("Scan(nil) = (%#v, %v), want (nil, nil)", decoded, err)
	}
}

func TestRedactHeadersAndBody(t *testing.T) {
	hdrs := map[string]interface{}{
		"Authorization": "Bearer secret-jwt",
		"Cookie":        "session=abc",
		"Content-Type":  "application/json",
	}
	cleaned := redactHeaders(hdrs, makeLookupSet(DefaultRedactedHeaders), makeFieldSet(DefaultRedactedBodyFields))
	if cleaned["Authorization"] != redactedPlaceholder {
		t.Errorf("Authorization was not redacted: %v", cleaned["Authorization"])
	}
	if cleaned["Cookie"] != redactedPlaceholder {
		t.Errorf("Cookie was not redacted: %v", cleaned["Cookie"])
	}
	if cleaned["Content-Type"] != "application/json" {
		t.Errorf("Content-Type unexpectedly modified: %v", cleaned["Content-Type"])
	}

	rawBody := []byte(`{"username":"alam","password":"secret","nested":{"access_token":"tok123","ok":true},"items":[{"api_key":"k1"}]}`)
	sanitized := sanitizeBody(rawBody, "application/json", "", DefaultMaxBodySize, makeFieldSet(DefaultRedactedBodyFields))
	if sanitized == nil {
		t.Fatal("sanitizeBody returned nil")
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(*sanitized), &parsed); err != nil {
		t.Fatalf("sanitized body is not valid JSON: %v", err)
	}
	if parsed["username"] != "alam" {
		t.Errorf("username changed: %v", parsed["username"])
	}
	if parsed["password"] != redactedPlaceholder {
		t.Errorf("password not redacted: %v", parsed["password"])
	}
	nested := parsed["nested"].(map[string]interface{})
	if nested["access_token"] != redactedPlaceholder {
		t.Errorf("nested access_token not redacted: %v", nested["access_token"])
	}
	items := parsed["items"].([]interface{})
	if items[0].(map[string]interface{})["api_key"] != redactedPlaceholder {
		t.Errorf("array item api_key not redacted")
	}

	// Truncation check
	longBody := []byte(strings.Repeat("a", 100))
	truncated := sanitizeBody(longBody, "text/plain", "", 20, makeFieldSet(DefaultRedactedBodyFields))
	if truncated == nil || !strings.HasSuffix(*truncated, "... [TRUNCATED]") {
		t.Fatalf("expected truncated suffix, got: %v", truncated)
	}
}

func TestCustomSQLLoggerLogModeAndConcurrency(t *testing.T) {
	base := logger.Default.LogMode(logger.Silent)
	sqlLogger := NewCustomSQLLogger(base)

	// LogMode must preserve CustomSQLLogger wrapper
	derived := sqlLogger.LogMode(logger.Info)
	if _, ok := derived.(*CustomSQLLogger); !ok {
		t.Fatalf("LogMode returned %T, want *CustomSQLLogger", derived)
	}

	collector := &SQLQueryCollector{}
	ctx := context.WithValue(context.Background(), SQLQueriesKey, collector)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			derived.Trace(ctx, time.Now(), func() (string, int64) {
				return "SELECT 1", 1
			}, nil)
		}()
	}
	wg.Wait()

	got := collector.Snapshot()
	if len(got) != 20 {
		t.Fatalf("captured %d queries, want 20", len(got))
	}
}

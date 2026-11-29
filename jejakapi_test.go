package jejakapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"github.com/radenalam/jejakapi"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	// SQLite in-memory works best with a single shared connection under concurrent tests.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func waitForLogCount(t *testing.T, j *jejakapi.JejakAPI, want int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, total, err := j.GetCollector().GetLogs(1, 20)
		if err == nil && total == want {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	_, total, _ := j.GetCollector().GetLogs(1, 20)
	t.Fatalf("timed out waiting for log count %d, got %d", want, total)
}

func TestMiddlewareRedactionSQLAndEndpoints(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.New(db)
	j.GetCollector().SetupSQLLogger(logger.Default.LogMode(logger.Silent))

	app := fiber.New()
	app.Use(j.Middleware())
	j.SetupRoutes(app)

	app.Post("/api/login", func(c *fiber.Ctx) error {
		var count int64
		db.WithContext(c.UserContext()).Raw("SELECT 1").Scan(&count)
		c.Set("Set-Cookie", "sid=super-secret-cookie")
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"user":  "alam",
			"token": "jwt-response-secret",
		})
	})
	app.Get("/health", func(c *fiber.Ctx) error {
		return c.SendString("ok")
	})

	// Excluded path should not be recorded
	reqHealth := httptest.NewRequest(http.MethodGet, "/health", nil)
	if resp, err := app.Test(reqHealth); err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /health failed: resp=%v err=%v", resp, err)
	}

	// Recorded path with sensitive headers and body
	payload := `{"email":"alam@example.com","password":"my-plain-password"}`
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer top-secret")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("POST /api/login failed: %v", err)
	}
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	waitForLogCount(t, j, 1)

	// Fetch logs list via API
	listResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/logs", nil))
	if err != nil || listResp.StatusCode != fiber.StatusOK {
		t.Fatalf("GET /jejakapi/api/logs failed: resp=%v err=%v", listResp, err)
	}
	var listBody struct {
		Logs    []map[string]interface{} `json:"logs"`
		Total   int64                    `json:"total"`
		Enabled bool                     `json:"enabled"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&listBody); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if listBody.Total != 1 || !listBody.Enabled {
		t.Fatalf("unexpected list response: total=%d enabled=%v", listBody.Total, listBody.Enabled)
	}

	logID := listBody.Logs[0]["id"].(string)

	// Fetch detail via API
	detailResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/logs/"+logID, nil))
	if err != nil || detailResp.StatusCode != fiber.StatusOK {
		t.Fatalf("GET /jejakapi/api/logs/:id failed: resp=%v err=%v", detailResp, err)
	}
	detailRaw, _ := io.ReadAll(detailResp.Body)
	detailStr := string(detailRaw)

	if strings.Contains(detailStr, "top-secret") {
		t.Errorf("Authorization header was leaked in stored log: %s", detailStr)
	}
	if strings.Contains(detailStr, "my-plain-password") {
		t.Errorf("request password was leaked in stored log: %s", detailStr)
	}
	if strings.Contains(detailStr, "jwt-response-secret") {
		t.Errorf("response token was leaked in stored log: %s", detailStr)
	}
	if strings.Contains(detailStr, "super-secret-cookie") {
		t.Errorf("Set-Cookie header was leaked in stored log: %s", detailStr)
	}
	if !strings.Contains(detailStr, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker in stored log: %s", detailStr)
	}
	if !strings.Contains(detailStr, "SELECT 1") {
		t.Errorf("expected SQL query to be captured in stored log: %s", detailStr)
	}

	// Invalid UUID returns 400
	badResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/logs/not-a-uuid", nil))
	if err != nil || badResp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("expected 400 for invalid UUID, got resp=%v err=%v", badResp, err)
	}

	// Toggle monitoring OFF via API and confirm requests are no longer recorded
	toggleResp, err := app.Test(httptest.NewRequest(http.MethodPost, "/jejakapi/api/toggle", nil))
	if err != nil || toggleResp.StatusCode != fiber.StatusOK {
		t.Fatalf("POST /jejakapi/api/toggle failed: resp=%v err=%v", toggleResp, err)
	}
	var toggleBody struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.NewDecoder(toggleResp.Body).Decode(&toggleBody)
	if toggleBody.Enabled || j.IsEnabled() {
		t.Fatalf("expected monitoring disabled after toggle")
	}

	// Make another request while disabled
	req2 := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(payload))
	req2.Header.Set("Content-Type", "application/json")
	if _, err := app.Test(req2); err != nil {
		t.Fatalf("second request failed: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	_, total, _ := j.GetCollector().GetLogs(1, 20)
	if total != 1 {
		t.Fatalf("expected total to stay 1 while disabled, got %d", total)
	}

	// Clear logs
	delResp, err := app.Test(httptest.NewRequest(http.MethodDelete, "/jejakapi/api/logs", nil))
	if err != nil || delResp.StatusCode != fiber.StatusOK {
		t.Fatalf("DELETE /jejakapi/api/logs failed: resp=%v err=%v", delResp, err)
	}
	waitForLogCount(t, j, 0)
}

func TestSetupRoutesWithAuthMiddleware(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.New(db)
	j.GetCollector().SetupSQLLogger(logger.Default.LogMode(logger.Silent))

	app := fiber.New()
	authGuard := func(c *fiber.Ctx) error {
		if c.Get("X-Admin-Key") != "secret-admin" {
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		return c.Next()
	}
	j.SetupRoutes(app, authGuard)

	unauthResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/status", nil))
	if err != nil || unauthResp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("expected 401 without auth header, got resp=%v err=%v", unauthResp, err)
	}

	authReq := httptest.NewRequest(http.MethodGet, "/jejakapi/api/status", nil)
	authReq.Header.Set("X-Admin-Key", "secret-admin")
	authResp, err := app.Test(authReq)
	if err != nil || authResp.StatusCode != fiber.StatusOK {
		t.Fatalf("expected 200 with valid auth header, got resp=%v err=%v", authResp, err)
	}
}

func TestConcurrentToggleAndRequests(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.NewWithConfig(db, jejakapi.Config{
		MaxBodySize: 128,
	})
	j.GetCollector().SetupSQLLogger(logger.Default.LogMode(logger.Silent))

	app := fiber.New()
	app.Use(j.Middleware())
	j.SetupRoutes(app)
	app.Get("/ping", func(c *fiber.Ctx) error {
		return c.SendString("pong")
	})

	var wg sync.WaitGroup
	for i := 0; i < 15; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			_, _ = app.Test(httptest.NewRequest(http.MethodGet, "/ping", nil))
		}()
		go func() {
			defer wg.Done()
			_, _ = app.Test(httptest.NewRequest(http.MethodPost, "/jejakapi/api/toggle", nil))
		}()
		go func() {
			defer wg.Done()
			j.AddExcludePath("/tmp-exclude")
			_ = j.GetCollector().GetExcludePaths()
			j.GetCollector().RemoveExcludePath("/tmp-exclude")
		}()
	}
	wg.Wait()
	// Give async saves a moment to flush before SQLite closes
	time.Sleep(100 * time.Millisecond)
}

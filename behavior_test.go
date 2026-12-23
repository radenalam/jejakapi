package jejakapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/radenalam/jejakapi"
	"github.com/radenalam/jejakapi/internal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func shutdown(t *testing.T, j *jejakapi.JejakAPI) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := j.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

// recordOne menjalankan satu request lalu mengembalikan respons dan log yang tersimpan.
func recordOne(t *testing.T, req *http.Request, setup func(*fiber.App, *gorm.DB, *jejakapi.JejakAPI)) (*http.Response, *internal.RequestLog) {
	t.Helper()
	db := newTestDB(t)
	j := jejakapi.New(db)
	app := fiber.New()
	setup(app, db, j)

	resp, err := app.Test(req, 5000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	shutdown(t, j)
	logs, total, err := j.GetCollector().GetLogs(1, 10)
	if err != nil || total != 1 {
		t.Fatalf("total = %d, err = %v, want exactly 1 log", total, err)
	}
	entry, err := j.GetCollector().GetLogByID(logs[0].ID.String())
	if err != nil {
		t.Fatal(err)
	}
	return resp, entry
}

func TestHandlerErrorStatusIsRecorded(t *testing.T) {
	resp, entry := recordOne(t, httptest.NewRequest(http.MethodGet, "/fail", nil), func(app *fiber.App, _ *gorm.DB, j *jejakapi.JejakAPI) {
		app.Use(j.Middleware())
		app.Get("/fail", func(*fiber.Ctx) error { return fiber.NewError(fiber.StatusTeapot, "short and stout") })
	})
	if resp.StatusCode != fiber.StatusTeapot || entry.StatusCode != fiber.StatusTeapot {
		t.Errorf("client got %d, log has %d, want 418", resp.StatusCode, entry.StatusCode)
	}
	if entry.ResponseBody == nil || *entry.ResponseBody != "short and stout" {
		t.Errorf("response body = %v", entry.ResponseBody)
	}
}

func TestPanicIsRecordedAndStillPropagates(t *testing.T) {
	resp, entry := recordOne(t, httptest.NewRequest(http.MethodGet, "/panic", nil), func(app *fiber.App, _ *gorm.DB, j *jejakapi.JejakAPI) {
		app.Use(recover.New(), j.Middleware())
		app.Get("/panic", func(*fiber.Ctx) error { panic("boom") })
	})
	if resp.StatusCode != 500 || entry.StatusCode != 500 {
		t.Errorf("client got %d, log has %d, want 500", resp.StatusCode, entry.StatusCode)
	}
}

func TestStreamingResponseIsNotBuffered(t *testing.T) {
	_, entry := recordOne(t, httptest.NewRequest(http.MethodGet, "/events", nil), func(app *fiber.App, _ *gorm.DB, j *jejakapi.JejakAPI) {
		app.Use(func(c *fiber.Ctx) error {
			err := c.Next()
			if !c.Response().IsBodyStream() {
				t.Error("middleware consumed the response stream")
			}
			return err
		}, j.Middleware())
		app.Get("/events", func(c *fiber.Ctx) error {
			c.Context().SetBodyStreamWriter(func(w *bufio.Writer) { _, _ = w.WriteString("data: hi\n\n") })
			return nil
		})
	})
	if entry.ResponseBody == nil || *entry.ResponseBody != "[STREAM]" {
		t.Errorf("response body = %v", entry.ResponseBody)
	}
}

func TestOversizedURLAndSecretsInURL(t *testing.T) {
	target := "/x?token=hunter2&q=" + strings.Repeat("a", 2000)
	_, entry := recordOne(t, httptest.NewRequest(http.MethodGet, target, nil), func(app *fiber.App, _ *gorm.DB, j *jejakapi.JejakAPI) {
		app.Use(j.Middleware())
	})
	if len(entry.URL) != 500 || strings.Contains(entry.URL, "hunter2") {
		t.Errorf("len = %d, url = %.60s", len(entry.URL), entry.URL)
	}
	if entry.StatusCode != 404 {
		t.Errorf("status = %d, want 404", entry.StatusCode)
	}
}

func TestSQLCapturedFromBothContexts(t *testing.T) {
	_, entry := recordOne(t, httptest.NewRequest(http.MethodGet, "/sql", nil), func(app *fiber.App, db *gorm.DB, j *jejakapi.JejakAPI) {
		app.Use(j.Middleware())
		app.Get("/sql", func(c *fiber.Ctx) error {
			var n int
			db.WithContext(c.UserContext()).Raw("SELECT 1").Scan(&n)
			db.WithContext(c.Context()).Raw("SELECT 2").Scan(&n)
			return nil
		})
	})
	if queries, _ := entry.SQLQueries["queries"].([]interface{}); len(queries) != 2 {
		t.Errorf("queries = %v, want 2", entry.SQLQueries)
	}
}

func TestApplicationLoggerIsPreserved(t *testing.T) {
	var output bytes.Buffer
	db := newTestDB(t)
	db.Logger = logger.New(log.New(&output, "", 0), logger.Config{LogLevel: logger.Info, ParameterizedQueries: true})

	j := jejakapi.New(db)
	app := fiber.New()
	app.Use(j.Middleware())
	app.Get("/", func(c *fiber.Ctx) error {
		return db.WithContext(c.UserContext()).Exec("SELECT ?", "hunter2").Error
	})
	_, _ = app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
	shutdown(t, j)

	if !strings.Contains(output.String(), "SELECT ?") {
		t.Errorf("application logger lost its query output: %q", output.String())
	}
	if !strings.Contains(output.String(), "behavior_test.go:") {
		t.Errorf("caller location points at the wrapper: %q", output.String())
	}
	if strings.Contains(output.String(), "request_logs") {
		t.Errorf("JejakAPI's own queries leaked into the application log: %q", output.String())
	}
	logs, _, _ := j.GetCollector().GetLogs(1, 1)
	entry, _ := j.GetCollector().GetLogByID(logs[0].ID.String())
	if raw, _ := json.Marshal(entry.SQLQueries); strings.Contains(string(raw), "hunter2") {
		t.Errorf("ParameterizedQueries was ignored: %s", raw)
	}
}

func TestDashboardIsNeverRecorded(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.NewWithConfig(db, jejakapi.Config{ExcludePaths: []string{"/metrics"}})
	app := fiber.New()
	app.Use(j.Middleware())
	j.SetupRoutes(app)
	_, _ = app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/logs", nil))
	shutdown(t, j)
	if _, total, _ := j.GetCollector().GetLogs(1, 1); total != 0 {
		t.Errorf("dashboard request was recorded")
	}
}

func seed(t *testing.T, db *gorm.DB, entries ...internal.RequestLog) {
	t.Helper()
	if err := db.Create(&entries).Error; err != nil {
		t.Fatal(err)
	}
}

func TestShutdownFlushesQueueAndRejectsNewLogs(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.New(db)
	app := fiber.New()
	app.Use(j.Middleware())
	for i := 0; i < 100; i++ {
		if _, err := app.Test(httptest.NewRequest(http.MethodGet, "/x", nil)); err != nil {
			t.Fatal(err)
		}
	}
	shutdown(t, j)
	shutdown(t, j) // aman dipanggil dua kali
	_, _ = app.Test(httptest.NewRequest(http.MethodGet, "/late", nil))

	if _, total, _ := j.GetCollector().GetLogs(1, 1); total != 100 {
		t.Errorf("total = %d, want 100", total)
	}
	if dropped := j.GetCollector().DroppedLogs(); dropped != 1 {
		t.Errorf("dropped = %d, want 1", dropped)
	}
}

func TestShutdownHonoursContext(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.New(db)
	app := fiber.New()
	app.Use(j.Middleware())

	// Tahan satu-satunya koneksi agar writer tidak dapat menyelesaikan antrean
	tx := db.Begin()
	_, _ = app.Test(httptest.NewRequest(http.MethodGet, "/x", nil))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := j.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want deadline exceeded", err)
	}
	tx.Rollback()
	shutdown(t, j)
}

func TestPrune(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.New(db)
	now := time.Now()
	for i := 0; i < 10; i++ {
		seed(t, db, internal.RequestLog{Method: "GET", URL: fmt.Sprintf("/%d", i), StatusCode: 200, CreatedAt: now.Add(-time.Duration(i) * time.Hour)})
	}
	c := j.GetCollector()
	check := func(want int64, newest string) {
		t.Helper()
		if err := c.Prune(); err != nil {
			t.Fatal(err)
		}
		logs, total, _ := c.GetLogs(1, 20)
		if total != want || logs[0].URL != newest {
			t.Errorf("total = %d, newest = %s, want %d and %s", total, logs[0].URL, want, newest)
		}
	}
	check(10, "/0") // default: tidak ada yang dihapus
	c.SetRetention(0, 5*time.Hour+30*time.Minute)
	check(6, "/0")
	c.SetRetention(3, 0)
	check(3, "/0")
	c.SetRetention(3, 0)
	check(3, "/0")
}

func TestLogFiltersAPI(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.New(db)
	app := fiber.New()
	j.SetupRoutes(app)
	seed(t, db,
		internal.RequestLog{Method: "GET", URL: "/api/Users", StatusCode: 200},
		internal.RequestLog{Method: "POST", URL: "/api/users", StatusCode: 422},
		internal.RequestLog{Method: "GET", URL: "/api/100%_done", StatusCode: 500},
	)
	for query, want := range map[string]int64{
		"":                         3,
		"?method=get":              2,
		"?status=4xx":              1,
		"?status=error":            2,
		"?status=200":              1,
		"?q=USERS":                 2,
		"?q=%25_":                  1,
		"?q=%25&status=2xx":        0,
		"?method=POST&status=5xx":  0,
		"?q=users&method=POST":     1,
		"?q=%27%20OR%201%3D1%20--": 0,
	} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/logs"+query, nil))
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Total int64 `json:"total"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		if resp.StatusCode != 200 || body.Total != want {
			t.Errorf("%q: status %d, total %d, want %d", query, resp.StatusCode, body.Total, want)
		}
	}
	resp, _ := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/logs?status=abc", nil))
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Errorf("invalid status filter: got %d, want 400", resp.StatusCode)
	}
}

func TestDashboardSecurity(t *testing.T) {
	j := jejakapi.New(newTestDB(t))
	app := fiber.New()
	j.SetupRoutes(app)

	req := httptest.NewRequest(http.MethodPost, "/jejakapi/api/toggle", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if resp, _ := app.Test(req); resp.StatusCode != fiber.StatusForbidden || !j.IsEnabled() {
		t.Errorf("cross-site toggle: status %d, enabled %v", resp.StatusCode, j.IsEnabled())
	}

	for path, want := range map[string]int{
		"/jejakapi":                       200,
		"/jejakapi/logs/x":                200,
		"/jejakapi/assets/app.css":        200,
		"/jejakapi/assets/common.js":      200,
		"/jejakapi/assets/dashboard.js":   200,
		"/jejakapi/assets/detail.js":      200,
		"/jejakapi/assets/dashboard.html": 404,
	} {
		resp, _ := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if resp.StatusCode != want {
			t.Errorf("%s: status %d, want %d", path, resp.StatusCode, want)
		}
		if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'self'") {
			t.Errorf("%s: missing CSP", path)
		}
	}
}

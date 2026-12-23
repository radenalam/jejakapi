package jejakapi_test

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/radenalam/jejakapi"
	"github.com/radenalam/jejakapi/internal"
)

func dashboardStatus(t *testing.T, app *fiber.App, username, password string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/jejakapi/api/status", nil)
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &output
}

func TestInstallProtectsDashboardAndFlushesOnShutdown(t *testing.T) {
	output := captureLog(t)
	t.Setenv("JEJAKAPI_USERNAME", "ops")
	t.Setenv("JEJAKAPI_PASSWORD", "from-env")
	t.Setenv("JEJAKAPI_EXCLUDE_PATHS", "/metrics, /internal*")

	app := fiber.New()
	j, err := jejakapi.Install(app, newTestDB(t), jejakapi.Config{Username: "code", Password: "from-code"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		username, password string
		want               int
	}{{"", "", 401}, {"code", "from-code", 401}, {"ops", "wrong", 401}, {"ops", "from-env", 200}} {
		if got := dashboardStatus(t, app, tt.username, tt.password); got != tt.want {
			t.Errorf("login %q/%q: got %d, want %d", tt.username, tt.password, got, tt.want)
		}
	}
	if strings.Contains(output.String(), "from-env") {
		t.Errorf("configured password was printed: %s", output)
	}

	for _, path := range []string{"/a", "/metrics", "/internal-x", "/health"} {
		_, _ = app.Test(httptest.NewRequest(http.MethodGet, path, nil))
	}
	_ = app.Shutdown()
	if _, total, _ := j.GetCollector().GetLogs(1, 1); total != 1 {
		t.Errorf("total = %d, want only /a to be saved by app.Shutdown", total)
	}
}

func TestInstallGeneratesPassword(t *testing.T) {
	output := captureLog(t)
	app := fiber.New()
	j, err := jejakapi.Install(app, newTestDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer shutdown(t, j)

	match := regexp.MustCompile(`password "([0-9a-f]{24})"`).FindStringSubmatch(output.String())
	if match == nil {
		t.Fatalf("no generated password in log: %s", output)
	}
	if got := dashboardStatus(t, app, "admin", match[1]); got != 200 {
		t.Errorf("generated password: got %d, want 200", got)
	}
	if got := dashboardStatus(t, app, "", ""); got != 401 {
		t.Errorf("no password: got %d, want 401", got)
	}
}

func TestInstallErrorsLeaveAppUntouched(t *testing.T) {
	captureLog(t)
	check := func(name string, prefork, closeDB bool) {
		t.Helper()
		db := newTestDB(t)
		if closeDB {
			sqlDB, _ := db.DB()
			_ = sqlDB.Close()
		}
		app := fiber.New(fiber.Config{Prefork: prefork})
		if _, err := jejakapi.Install(app, db); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if n := app.HandlersCount(); n != 0 {
			t.Errorf("%s: %d handlers were registered", name, n)
		}
	}
	check("prefork without password", true, false)
	check("database unavailable", false, true)
	for name, value := range map[string]string{
		"JEJAKAPI_ENABLED":   "maybe",
		"JEJAKAPI_MAX_LOGS":  "-1",
		"JEJAKAPI_RETENTION": "week",
		"JEJAKAPI_USERNAME":  "a:b",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			db := newTestDB(t)
			if _, err := jejakapi.Install(fiber.New(), db); err == nil {
				t.Errorf("%s=%s: expected an error", name, value)
			}
		})
	}
}

func TestInstallDisabled(t *testing.T) {
	t.Setenv("JEJAKAPI_ENABLED", "false")
	db := newTestDB(t)
	app := fiber.New()
	j, err := jejakapi.Install(app, db)
	if err != nil {
		t.Fatal(err)
	}
	if app.HandlersCount() != 0 || j.IsEnabled() || db.Migrator().HasTable("request_logs") {
		t.Error("disabled install must not register handlers or create tables")
	}
	shutdown(t, j)
}

func TestInstallRetentionSettings(t *testing.T) {
	captureLog(t)
	remaining := func() int64 {
		db := newTestDB(t)
		j, err := jejakapi.Install(fiber.New(), db)
		if err != nil {
			t.Fatal(err)
		}
		defer shutdown(t, j)
		for _, age := range []time.Duration{0, 36 * time.Hour, 30 * 24 * time.Hour} {
			seed(t, db, internal.RequestLog{Method: "GET", URL: "/", StatusCode: 200, CreatedAt: time.Now().Add(-age)})
		}
		if err := j.GetCollector().Prune(); err != nil {
			t.Fatal(err)
		}
		_, total, _ := j.GetCollector().GetLogs(1, 1)
		_ = db.Exec("DELETE FROM request_logs")
		return total
	}
	if got := remaining(); got != 2 {
		t.Errorf("default: %d logs left, want 2", got)
	}
	t.Setenv("JEJAKAPI_RETENTION", "1d")
	if got := remaining(); got != 1 {
		t.Errorf("1d: %d logs left, want 1", got)
	}
	t.Setenv("JEJAKAPI_RETENTION", "0")
	if got := remaining(); got != 3 {
		t.Errorf("0: %d logs left, want 3", got)
	}
	t.Setenv("JEJAKAPI_MAX_LOGS", "1")
	if got := remaining(); got != 1 {
		t.Errorf("max 1: %d logs left, want 1", got)
	}
}

func TestStatsAPI(t *testing.T) {
	db := newTestDB(t)
	j := jejakapi.New(db)
	defer shutdown(t, j)
	app := fiber.New()
	j.SetupRoutes(app)

	get := func(path string, target interface{}) {
		t.Helper()
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api"+path, nil))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v %v", path, resp, err)
		}
		if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
			t.Fatal(err)
		}
	}

	var empty internal.Stats
	get("/stats", &empty)
	if empty.Total != 0 || len(empty.Buckets) != 0 {
		t.Errorf("empty stats = %+v", empty)
	}

	now := time.Now()
	for _, entry := range []internal.RequestLog{
		{Method: "GET", URL: "/a", StatusCode: 200, Duration: 100, CreatedAt: now},
		{Method: "GET", URL: "/a", StatusCode: 404, Duration: 200, CreatedAt: now.Add(-10 * time.Minute)},
		{Method: "POST", URL: "/b", StatusCode: 500, Duration: 900, CreatedAt: now.Add(-5 * time.Hour)},
		{Method: "GET", URL: "/a", StatusCode: 302, Duration: 400, CreatedAt: now.Add(-3 * 24 * time.Hour)},
		{Method: "GET", URL: "/a", StatusCode: 200, Duration: 400, CreatedAt: now.Add(-90 * 24 * time.Hour)},
	} {
		seed(t, db, entry)
	}

	for query, want := range map[string]internal.Stats{
		"?range=1h":             {Total: 2, ClientErrors: 1, AvgDuration: 150, MaxDuration: 200},
		"?range=24h":            {Total: 3, ClientErrors: 1, ServerErrors: 1, AvgDuration: 400, MaxDuration: 900},
		"?range=7d":             {Total: 4, ClientErrors: 1, ServerErrors: 1, AvgDuration: 400, MaxDuration: 900},
		"?range=30d&method=GET": {Total: 3, ClientErrors: 1, AvgDuration: 233, MaxDuration: 400},
		"?range=all":            {Total: 5, ClientErrors: 1, ServerErrors: 1, AvgDuration: 400, MaxDuration: 900},
		"?q=/b":                 {Total: 1, ServerErrors: 1, AvgDuration: 900, MaxDuration: 900},
		"?range=24h&q=/nothing": {},
	} {
		var got internal.Stats
		get("/stats"+query, &got)
		var sum, clientErrors, serverErrors int64
		for _, bucket := range got.Buckets {
			sum += bucket.Total
			clientErrors += bucket.ClientErrors
			serverErrors += bucket.ServerErrors
		}
		if sum != got.Total || clientErrors != got.ClientErrors || serverErrors != got.ServerErrors {
			t.Errorf("%s: buckets do not add up to the totals: %+v", query, got)
		}
		got.Buckets, got.BucketSeconds = nil, 0
		if got.Total != want.Total || got.ClientErrors != want.ClientErrors || got.ServerErrors != want.ServerErrors ||
			got.AvgDuration != want.AvgDuration || got.MaxDuration != want.MaxDuration {
			t.Errorf("%s: got %+v, want %+v", query, got, want)
		}

		// Daftar dan ringkasan harus memakai rentang yang sama
		var list struct {
			Total int64 `json:"total"`
		}
		get("/logs"+query, &list)
		if list.Total != got.Total {
			t.Errorf("%s: list has %d logs, stats %d", query, list.Total, got.Total)
		}
	}

	var sorted struct {
		Logs []struct {
			Duration int64 `json:"duration"`
		} `json:"logs"`
	}
	get("/logs?sort=slowest", &sorted)
	if len(sorted.Logs) != 5 || sorted.Logs[0].Duration != 900 || sorted.Logs[4].Duration != 100 {
		t.Errorf("slowest first = %+v", sorted.Logs)
	}

	resp, _ := app.Test(httptest.NewRequest(http.MethodGet, "/jejakapi/api/stats?range=2h", nil))
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Errorf("invalid range: got %d, want 400", resp.StatusCode)
	}
}

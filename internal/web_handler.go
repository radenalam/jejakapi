package internal

import (
	"embed"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

//go:embed views
var viewFiles embed.FS

// contentSecurityPolicy membatasi halaman ke aset lokal, karena isinya menampilkan data dari client.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; " +
	"img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// WebHandler menangani routing untuk web interface jejakapi
type WebHandler struct {
	collector *Collector
}

// NewWebHandler membuat instance baru dari WebHandler
func NewWebHandler(collector *Collector) *WebHandler {
	return &WebHandler{
		collector: collector,
	}
}

// SetupRoutes mensetup routing untuk jejakapi web interface.
// Middleware opsional (mis. autentikasi) dapat dikirim agar seluruh rute /jejakapi terlindungi.
func (h *WebHandler) SetupRoutes(app *fiber.App, middlewares ...fiber.Handler) {
	jejakapi := app.Group(dashboardPath, middlewares...)
	jejakapi.Use(secureHeaders)

	// Web interface
	jejakapi.Get("/", h.dashboard)
	jejakapi.Get("/logs/:id", h.logDetail)
	jejakapi.Get("/assets/:file", h.asset)

	// API endpoints
	api := jejakapi.Group("/api")
	api.Get("/status", h.getStatus)
	api.Get("/stats", h.getStats)
	api.Get("/logs", h.getLogs)
	api.Get("/logs/:id", h.getLogByID)
	api.Delete("/logs", h.clearLogs)
	api.Post("/toggle", h.toggleEnabled)
}

// secureHeaders memasang header keamanan dan menolak aksi yang dipicu dari situs lain (CSRF).
func secureHeaders(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set(fiber.HeaderReferrerPolicy, "same-origin")
	c.Set(fiber.HeaderContentSecurityPolicy, contentSecurityPolicy)

	if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
		// Header ini hanya dikirim browser; curl dan client lain tidak terpengaruh.
		switch c.Get("Sec-Fetch-Site") {
		case "", "same-origin", "none":
		default:
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"error": "Cross-site request rejected",
			})
		}
	}
	return c.Next()
}

// sendView mengirim file dari folder views yang tertanam di binary.
func sendView(c *fiber.Ctx, name, contentType string) error {
	content, err := viewFiles.ReadFile("views/" + name)
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}
	c.Set(fiber.HeaderContentType, contentType)
	return c.Send(content)
}

// dashboard menampilkan halaman dashboard utama
func (h *WebHandler) dashboard(c *fiber.Ctx) error {
	return sendView(c, "dashboard.html", fiber.MIMETextHTMLCharsetUTF8)
}

// asset mengirim CSS dan JavaScript dashboard
func (h *WebHandler) asset(c *fiber.Ctx) error {
	switch file := c.Params("file"); file {
	case "app.css":
		return sendView(c, file, "text/css; charset=utf-8")
	case "common.js", "dashboard.js", "detail.js":
		return sendView(c, file, "text/javascript; charset=utf-8")
	default:
		return c.SendStatus(fiber.StatusNotFound)
	}
}

// parseStatusFilter menerima kode persis ("404"), kelas ("4xx"), "ok" (< 400), atau "error" (>= 400).
func parseStatusFilter(value string) (lowest, highest int, ok bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return 0, 0, true
	}
	if value == "ok" {
		return 0, 399, true
	}
	if value == "error" {
		return 400, 0, true
	}
	if len(value) == 3 && value[0] >= '1' && value[0] <= '5' {
		if value[1:] == "xx" {
			class := int(value[0]-'0') * 100
			return class, class + 99, true
		}
		if code, err := strconv.Atoi(value); err == nil {
			return code, code, true
		}
	}
	return 0, 0, false
}

// getStatus mengembalikan status monitoring saat ini
func (h *WebHandler) getStatus(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"enabled": h.collector.IsEnabled(),
	})
}

// parseLogFilter membaca filter dari query string. problem berisi pesan bila ada nilai yang tidak valid.
func parseLogFilter(c *fiber.Ctx) (filter LogFilter, problem string) {
	statusMin, statusMax, ok := parseStatusFilter(c.Query("status"))
	if !ok {
		return filter, "Invalid status filter, use e.g. 404, 4xx, ok, or error"
	}
	filter = LogFilter{
		Method:    c.Query("method"),
		Search:    c.Query("q"),
		StatusMin: statusMin,
		StatusMax: statusMax,
	}
	if name := c.Query("range"); name != "" && name != "all" {
		r, ok := timeRanges[name]
		if !ok {
			return filter, "Invalid range, use 1h, 24h, 7d, 30d, or all"
		}
		filter.Since = r.start(time.Now())
	}
	return filter, ""
}

// getStats mengembalikan ringkasan log dan data grafik
func (h *WebHandler) getStats(c *fiber.Ctx) error {
	filter, problem := parseLogFilter(c)
	if problem != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": problem})
	}
	stats, err := h.collector.GetStats(filter, c.Query("range"))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to fetch stats",
		})
	}
	return c.JSON(stats)
}

// getLogs mengembalikan list log dalam format JSON
func (h *WebHandler) getLogs(c *fiber.Ctx) error {
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "20"))

	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}

	filter, problem := parseLogFilter(c)
	if problem != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": problem})
	}

	logs, total, err := h.collector.FindLogs(filter, c.Query("sort") == "slowest", page, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to fetch logs",
		})
	}

	return c.JSON(fiber.Map{
		"logs":    logs,
		"total":   total,
		"page":    page,
		"limit":   limit,
		"enabled": h.collector.IsEnabled(),
	})
}

// getLogByID mengembalikan detail log berdasarkan ID
func (h *WebHandler) getLogByID(c *fiber.Ctx) error {
	id := c.Params("id")
	if _, err := uuid.Parse(id); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid log ID",
		})
	}

	entry, err := h.collector.GetLogByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "Log not found",
			})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to fetch log",
		})
	}

	return c.JSON(entry)
}

// clearLogs menghapus semua log
func (h *WebHandler) clearLogs(c *fiber.Ctx) error {
	if err := h.collector.ClearLogs(); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to clear logs",
		})
	}

	return c.JSON(fiber.Map{
		"message": "All logs cleared successfully",
	})
}

// toggleEnabled mengaktifkan/menonaktifkan monitoring
func (h *WebHandler) toggleEnabled(c *fiber.Ctx) error {
	enabled := h.collector.ToggleEnabled()
	message := "Monitoring disabled"
	if enabled {
		message = "Monitoring enabled"
	}

	return c.JSON(fiber.Map{
		"message": message,
		"enabled": enabled,
	})
}

// logDetail menampilkan detail log
func (h *WebHandler) logDetail(c *fiber.Ctx) error {
	return sendView(c, "detail.html", fiber.MIMETextHTMLCharsetUTF8)
}

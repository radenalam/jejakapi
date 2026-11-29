package internal

import (
	_ "embed"
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

//go:embed views/dashboard.html
var dashboardHTML []byte

//go:embed views/detail.html
var detailHTML []byte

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
	jejakapi := app.Group("/jejakapi", middlewares...)

	// Web interface
	jejakapi.Get("/", h.dashboard)
	jejakapi.Get("/logs/:id", h.logDetail)

	// API endpoints
	api := jejakapi.Group("/api")
	api.Get("/status", h.getStatus)
	api.Get("/logs", h.getLogs)
	api.Get("/logs/:id", h.getLogByID)
	api.Delete("/logs", h.clearLogs)
	api.Post("/toggle", h.toggleEnabled)
}

// dashboard menampilkan halaman dashboard utama
func (h *WebHandler) dashboard(c *fiber.Ctx) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.Send(dashboardHTML)
}

// getStatus mengembalikan status monitoring saat ini
func (h *WebHandler) getStatus(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"enabled": h.collector.IsEnabled(),
	})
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

	logs, total, err := h.collector.GetLogs(page, limit)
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
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.Send(detailHTML)
}

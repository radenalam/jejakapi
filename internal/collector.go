package internal

import (
	"context"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DefaultMaxBodySize membatasi ukuran body request/response yang disimpan (64 KiB).
const DefaultMaxBodySize = 64 * 1024

// Collector bertanggung jawab untuk mengumpulkan dan menyimpan log request
type Collector struct {
	db                 *gorm.DB
	mu                 sync.RWMutex
	enabled            bool
	excludePaths       []string
	redactedHeaders    map[string]struct{}
	redactedBodyFields map[string]struct{}
	maxBodySize        int
}

// NewCollector membuat instance baru dari Collector dengan SQL query monitoring
func NewCollector(db *gorm.DB) *Collector {
	collector := &Collector{
		db:      db,
		enabled: true,
		excludePaths: []string{
			"/jejakapi",
			"/favicon.ico",
			"/health",
		},
		redactedHeaders:    makeLookupSet(DefaultRedactedHeaders),
		redactedBodyFields: makeLookupSet(DefaultRedactedBodyFields),
		maxBodySize:        DefaultMaxBodySize,
	}

	// Setup SQL logger otomatis
	collector.setupDefaultSQLLogger()

	if err := collector.AutoMigrate(); err != nil {
		log.Printf("jejakapi: auto-migrate failed: %v", err)
	}

	return collector
}

// setupDefaultSQLLogger mengatur default SQL logger untuk monitoring
func (c *Collector) setupDefaultSQLLogger() {
	newLogger := logger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags), // io writer
		logger.Config{
			SlowThreshold:             time.Second, // Slow SQL threshold
			LogLevel:                  logger.Info, // Log level
			IgnoreRecordNotFoundError: true,        // Ignore ErrRecordNotFound error for logger
			Colorful:                  false,       // Disable color
		},
	)

	c.SetupSQLLogger(newLogger)
}

// SetupSQLLogger mengatur custom SQL logger untuk GORM
func (c *Collector) SetupSQLLogger(baseLogger logger.Interface) {
	customLogger := NewCustomSQLLogger(baseLogger)
	c.db.Logger = customLogger
}

// AutoMigrate membuat table jika belum ada
func (c *Collector) AutoMigrate() error {
	return c.db.AutoMigrate(&RequestLog{})
}

// Middleware adalah Fiber middleware untuk jejakapi
func (c *Collector) Middleware() fiber.Handler {
	return func(ctx *fiber.Ctx) error {
		if !c.IsEnabled() {
			return ctx.Next()
		}

		// Skip monitoring untuk exclude paths
		if c.shouldExcludePath(ctx.Path()) {
			return ctx.Next()
		}

		start := time.Now()

		// Siapkan collector thread-safe untuk menampung SQL queries
		sqlCollector := &SQLQueryCollector{}
		ctx.SetUserContext(context.WithValue(ctx.UserContext(), SQLQueriesKey, sqlCollector))

		// Ambil konfigurasi redaction & batas body sekali per request
		redactedHeaders, redactedBodyFields, maxBodySize := c.redactionConfig()

		// Capture request body (disamarkan & dibatasi ukurannya)
		requestBody := sanitizeBody(ctx.Body(), maxBodySize, redactedBodyFields)

		// Capture request headers (clone strings because Fiber reuses buffers after handler returns)
		requestHeaders := make(map[string]interface{})
		for key, values := range ctx.GetReqHeaders() {
			if len(values) > 0 {
				requestHeaders[strings.Clone(key)] = strings.Clone(values[0])
			}
		}
		requestHeaders = redactHeaders(requestHeaders, redactedHeaders)

		// Continue to next handler
		err := ctx.Next()

		// Calculate duration
		duration := time.Since(start).Microseconds()

		// Capture response body
		responseBody := sanitizeBody(ctx.Response().Body(), maxBodySize, redactedBodyFields)

		// Capture response headers
		responseHeaders := make(map[string]interface{})
		ctx.Response().Header.VisitAll(func(key, value []byte) {
			responseHeaders[string(key)] = string(value)
		})
		responseHeaders = redactHeaders(responseHeaders, redactedHeaders)

		// Create log entry
		var sqlQueriesJSON JSON
		if queries := sqlCollector.Snapshot(); len(queries) > 0 {
			sqlQueriesJSON = JSON{
				"queries": queries,
			}
		}

		logEntry := RequestLog{
			ID:              uuid.New(),
			Method:          strings.Clone(ctx.Method()),
			URL:             strings.Clone(ctx.OriginalURL()),
			Headers:         JSON(requestHeaders),
			Body:            requestBody,
			StatusCode:      ctx.Response().StatusCode(),
			ResponseHeaders: JSON(responseHeaders),
			ResponseBody:    responseBody,
			SQLQueries:      sqlQueriesJSON,
			Duration:        duration,
			IP:              strings.Clone(ctx.IP()),
			UserAgent:       strings.Clone(ctx.Get("User-Agent")),
			CreatedAt:       time.Now(),
		}

		// Save to database (async)
		go c.saveLog(logEntry)

		return err
	}
}

// saveLog menyimpan log ke database
func (c *Collector) saveLog(entry RequestLog) {
	if err := c.db.Create(&entry).Error; err != nil {
		log.Printf("jejakapi: failed to save request log: %v", err)
	}
}

// GetLogs mengambil list log dengan pagination
func (c *Collector) GetLogs(page, limit int) ([]RequestLog, int64, error) {
	var logs []RequestLog
	var total int64

	offset := (page - 1) * limit

	// Count total
	if err := c.db.Model(&RequestLog{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Get logs with pagination - hanya mengambil field yang diperlukan untuk list
	if err := c.db.Select("id, method, url, status_code, duration, created_at").Order("created_at DESC").Offset(offset).Limit(limit).Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	return logs, total, nil
}

// GetLogByID mengambil log berdasarkan ID
func (c *Collector) GetLogByID(id string) (*RequestLog, error) {
	var entry RequestLog
	if err := c.db.Where("id = ?", id).First(&entry).Error; err != nil {
		return nil, err
	}
	return &entry, nil
}

// ClearLogs menghapus semua log
func (c *Collector) ClearLogs() error {
	return c.db.Where("1 = 1").Delete(&RequestLog{}).Error
}

// IsEnabled mengembalikan status aktif monitoring secara thread-safe.
func (c *Collector) IsEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.enabled
}

// SetEnabled mengaktifkan/menonaktifkan collector secara thread-safe.
func (c *Collector) SetEnabled(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enabled = enabled
}

// ToggleEnabled membalik status monitoring dan mengembalikan status terbaru.
func (c *Collector) ToggleEnabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enabled = !c.enabled
	return c.enabled
}

func (c *Collector) redactionConfig() (map[string]struct{}, map[string]struct{}, int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.redactedHeaders, c.redactedBodyFields, c.maxBodySize
}

// SetRedactedHeaders mengatur daftar header yang disamarkan (case-insensitive).
// Kirim slice kosong/nil untuk menonaktifkan penyamaran header.
func (c *Collector) SetRedactedHeaders(headers []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.redactedHeaders = makeLookupSet(headers)
}

// SetRedactedBodyFields mengatur daftar field JSON yang disamarkan (case-insensitive).
// Kirim slice kosong/nil untuk menonaktifkan penyamaran body.
func (c *Collector) SetRedactedBodyFields(fields []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.redactedBodyFields = makeLookupSet(fields)
}

// SetMaxBodySize mengatur batas maksimal ukuran body dalam byte (<= 0 berarti tanpa batas).
func (c *Collector) SetMaxBodySize(maxBytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxBodySize = maxBytes
}

// shouldExcludePath memeriksa apakah path harus diexclude dari monitoring
func (c *Collector) shouldExcludePath(path string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, excludePath := range c.excludePaths {
		if strings.HasPrefix(path, excludePath) {
			return true
		}
	}
	return false
}

// AddExcludePath menambahkan path ke exclude list
func (c *Collector) AddExcludePath(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, existing := range c.excludePaths {
		if existing == path {
			return
		}
	}
	c.excludePaths = append(c.excludePaths, path)
}

// RemoveExcludePath menghapus path dari exclude list
func (c *Collector) RemoveExcludePath(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, excludePath := range c.excludePaths {
		if excludePath == path {
			c.excludePaths = append(c.excludePaths[:i], c.excludePaths[i+1:]...)
			break
		}
	}
}

// SetExcludePaths mengatur semua exclude paths
func (c *Collector) SetExcludePaths(paths []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	copied := make([]string, len(paths))
	copy(copied, paths)
	c.excludePaths = copied
}

// GetExcludePaths mengambil salinan semua exclude paths
func (c *Collector) GetExcludePaths() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	copied := make([]string, len(c.excludePaths))
	copy(copied, c.excludePaths)
	return copied
}

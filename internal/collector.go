package internal

import (
	"context"
	"log"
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

// dashboardPath adalah prefix web interface; selalu dikecualikan agar dashboard tidak mencatat dirinya sendiri.
const dashboardPath = "/jejakapi"

// Collector bertanggung jawab untuk mengumpulkan dan menyimpan log request
type Collector struct {
	appDB  *gorm.DB // koneksi milik aplikasi, tempat SQL logger dipasang
	db     *gorm.DB // sesi internal tanpa logger untuk membaca/menulis log
	writer *logWriter

	mu                 sync.RWMutex
	enabled            bool
	excludePaths       []string
	redactedHeaders    map[string]struct{}
	redactedBodyFields map[string]struct{}
	maxBodySize        int
	maxLogs            int
	retention          time.Duration

	migrationErr error
}

// NewCollector membuat instance baru dari Collector dengan SQL query monitoring
func NewCollector(db *gorm.DB) *Collector {
	collector := NewIdleCollector(db)
	collector.enabled = true

	// Bungkus logger milik aplikasi agar level dan output-nya tetap seperti semula
	collector.SetupSQLLogger(db.Logger)

	if err := collector.AutoMigrate(); err != nil {
		collector.migrationErr = err
		log.Printf("jejakapi: auto-migrate failed: %v", err)
	}
	return collector
}

// NewIdleCollector membuat Collector nonaktif tanpa menyentuh database maupun logger aplikasi.
func NewIdleCollector(db *gorm.DB) *Collector {
	collector := &Collector{
		appDB: db,
		// Sesi terpisah: query internal JejakAPI tidak ikut tercetak di log aplikasi.
		db: db.Session(&gorm.Session{
			NewDB:   true,
			Context: context.Background(),
			Logger:  logger.Discard,
		}),
		excludePaths: []string{
			dashboardPath,
			"/favicon.ico",
			"/health",
		},
		redactedHeaders:    makeLookupSet(DefaultRedactedHeaders),
		redactedBodyFields: makeFieldSet(DefaultRedactedBodyFields),
		maxBodySize:        DefaultMaxBodySize,
	}

	collector.writer = newLogWriter(collector.db, func() {
		if err := collector.Prune(); err != nil {
			log.Printf("jejakapi: failed to prune request logs: %v", err)
		}
	})

	return collector
}

// SetupSQLLogger mengatur custom SQL logger untuk GORM
func (c *Collector) SetupSQLLogger(baseLogger logger.Interface) {
	c.appDB.Logger = NewCustomSQLLogger(baseLogger)
}

// MigrationError mengembalikan error saat menyiapkan tabel log, atau nil bila berhasil.
func (c *Collector) MigrationError() error {
	return c.migrationErr
}

// AutoMigrate membuat table jika belum ada
func (c *Collector) AutoMigrate() error {
	return c.db.AutoMigrate(&RequestLog{})
}

// Shutdown berhenti menerima log baru dan menunggu log yang masih antre selesai disimpan.
func (c *Collector) Shutdown(ctx context.Context) error {
	return c.writer.close(ctx)
}

// DroppedLogs mengembalikan jumlah log yang dibuang karena antrean penuh atau collector sudah ditutup.
func (c *Collector) DroppedLogs() int64 {
	return c.writer.dropped.Load()
}

// Middleware adalah Fiber middleware untuk jejakapi.
//
// Seperti middleware logger bawaan Fiber, error dari handler diteruskan ke ErrorHandler aplikasi
// di sini agar status dan body yang tercatat sama dengan yang diterima client.
func (c *Collector) Middleware() fiber.Handler {
	return func(ctx *fiber.Ctx) error {
		// Skip monitoring untuk exclude paths
		if !c.IsEnabled() || c.shouldExcludePath(ctx.Path()) {
			return ctx.Next()
		}

		start := time.Now()

		// Siapkan collector thread-safe untuk menampung SQL queries. Dipasang di kedua context
		// agar db.WithContext(c.UserContext()) maupun db.WithContext(c.Context()) tertangkap.
		sqlCollector := &SQLQueryCollector{}
		ctx.SetUserContext(context.WithValue(ctx.UserContext(), SQLQueriesKey, sqlCollector))
		ctx.Context().SetUserValue(SQLQueriesKey, sqlCollector)

		// Ambil konfigurasi redaction & batas body sekali per request
		redactedHeaders, redactedBodyFields, maxBodySize := c.redactionConfig()

		captureRequestBody := func() *string {
			req := ctx.Request()
			if req.IsBodyStream() {
				return strPtr(streamPlaceholder)
			}
			return sanitizeBody(req.Body(), string(req.Header.ContentType()),
				string(req.Header.Peek(fiber.HeaderContentEncoding)), maxBodySize, redactedBodyFields)
		}

		// Data request diambil sebelum handler berjalan karena handler dapat mengubahnya
		entry := RequestLog{
			ID:        uuid.New(),
			Method:    limitText(ctx.Method(), 10),
			URL:       limitText(redactURL(ctx.OriginalURL(), redactedBodyFields), 500),
			IP:        limitText(ctx.IP(), 45),
			UserAgent: limitText(ctx.Get(fiber.HeaderUserAgent), 500),
		}
		requestHeaders := make(map[string]interface{})
		for key, values := range ctx.GetReqHeaders() {
			requestHeaders[cleanText(key)] = cleanText(strings.Join(values, ", "))
		}
		entry.Headers = JSON(redactHeaders(requestHeaders, redactedHeaders, redactedBodyFields))

		// Membaca stream di sini akan menghabiskannya sebelum sampai ke handler
		streamedRequest := ctx.Request().IsBodyStream()
		if !streamedRequest {
			entry.Body = captureRequestBody()
		}

		record := func(panicked bool) {
			entry.Duration = time.Since(start).Microseconds()
			entry.CreatedAt = time.Now()
			if streamedRequest {
				entry.Body = captureRequestBody()
			}

			queries := sqlCollector.Snapshot()
			queryCount := len(queries)
			entry.QueryCount = &queryCount
			if queryCount > 0 {
				entry.SQLQueries = JSON{"queries": queries}
			}

			if panicked {
				// Response final baru dibuat oleh middleware recover di luar middleware ini
				entry.StatusCode = fiber.StatusInternalServerError
				c.writer.enqueue(entry)
				return
			}

			resp := ctx.Response()
			entry.StatusCode = resp.StatusCode()
			responseHeaders := make(map[string]interface{})
			resp.Header.VisitAll(func(key, value []byte) {
				responseHeaders[cleanText(string(key))] = cleanText(string(value))
			})
			entry.ResponseHeaders = JSON(redactHeaders(responseHeaders, redactedHeaders, redactedBodyFields))

			if resp.IsBodyStream() {
				// SSE, SendFile, dll.: membaca stream akan menahan response
				entry.ResponseBody = strPtr(streamPlaceholder)
			} else {
				entry.ResponseBody = sanitizeBody(resp.Body(), string(resp.Header.ContentType()),
					string(resp.Header.Peek(fiber.HeaderContentEncoding)), maxBodySize, redactedBodyFields)
			}
			c.writer.enqueue(entry)
		}

		// Tanpa recover() agar stack trace asli tetap utuh untuk middleware recover aplikasi
		finished := false
		defer func() {
			if !finished {
				record(true)
			}
		}()

		if err := ctx.Next(); err != nil {
			if handlerErr := ctx.App().ErrorHandler(ctx, err); handlerErr != nil {
				_ = ctx.SendStatus(fiber.StatusInternalServerError)
			}
		}
		finished = true
		record(false)

		return nil
	}
}

// LogFilter menyaring daftar log. Field kosong berarti tanpa filter.
type LogFilter struct {
	Method    string // mis. "GET"
	Search    string // potongan URL, tidak membedakan huruf besar/kecil
	StatusMin int    // inklusif
	StatusMax int    // inklusif
	Since     time.Time
}

var likeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func (f LogFilter) apply(tx *gorm.DB) *gorm.DB {
	if f.Method != "" {
		tx = tx.Where("method = ?", strings.ToUpper(f.Method))
	}
	if f.StatusMin > 0 {
		tx = tx.Where("status_code >= ?", f.StatusMin)
	}
	if f.StatusMax > 0 {
		tx = tx.Where("status_code <= ?", f.StatusMax)
	}
	if !f.Since.IsZero() {
		tx = tx.Where("created_at >= ?", f.Since)
	}
	if f.Search != "" {
		tx = tx.Where("LOWER(url) LIKE ? ESCAPE '!'", "%"+likeEscaper.Replace(strings.ToLower(f.Search))+"%")
	}
	return tx
}

// GetLogs mengambil list log dengan pagination
func (c *Collector) GetLogs(page, limit int) ([]RequestLog, int64, error) {
	return c.FindLogs(LogFilter{}, false, page, limit)
}

// FindLogs mengambil list log sesuai filter dengan pagination, diurutkan dari yang terbaru
// atau dari yang paling lambat bila slowestFirst true.
func (c *Collector) FindLogs(filter LogFilter, slowestFirst bool, page, limit int) ([]RequestLog, int64, error) {
	var logs []RequestLog
	var total int64

	if err := filter.apply(c.db.Model(&RequestLog{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	order := "created_at DESC, id DESC"
	if slowestFirst {
		order = "duration DESC, " + order
	}

	// Hanya mengambil field yang diperlukan untuk list
	err := filter.apply(c.db.Select("id, method, url, status_code, duration, query_count, created_at")).
		Order(order).
		Offset((page - 1) * limit).
		Limit(limit).
		Find(&logs).Error
	if err != nil {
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

// SetRetention mengatur pembersihan otomatis: maxLogs membatasi jumlah log dan maxAge membatasi umurnya.
// Nilai <= 0 menonaktifkan batas terkait.
func (c *Collector) SetRetention(maxLogs int, maxAge time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxLogs = maxLogs
	c.retention = maxAge
}

// Prune menghapus log yang melewati batas SetRetention. Dijalankan otomatis setiap menit.
func (c *Collector) Prune() error {
	c.mu.RLock()
	maxLogs, maxAge := c.maxLogs, c.retention
	c.mu.RUnlock()

	if maxAge > 0 {
		if err := c.db.Where("created_at < ?", time.Now().Add(-maxAge)).Delete(&RequestLog{}).Error; err != nil {
			return err
		}
	}
	if maxLogs > 0 {
		// Log terbaru yang berada di luar batas; log ini dan yang lebih lama dihapus
		var oldest []RequestLog
		err := c.db.Select("id, created_at").Order("created_at DESC, id DESC").
			Offset(maxLogs).Limit(1).Find(&oldest).Error
		if err != nil || len(oldest) == 0 {
			return err
		}
		cutoff := oldest[0]
		return c.db.Where("created_at < ? OR (created_at = ? AND id <= ?)", cutoff.CreatedAt, cutoff.CreatedAt, cutoff.ID).
			Delete(&RequestLog{}).Error
	}
	return nil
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

// SetRedactedBodyFields mengatur daftar field body (JSON/form) dan parameter URL yang disamarkan.
// Huruf besar/kecil, "_" dan "-" diabaikan.
// Kirim slice kosong/nil untuk menonaktifkan penyamaran body.
func (c *Collector) SetRedactedBodyFields(fields []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.redactedBodyFields = makeFieldSet(fields)
}

// SetMaxBodySize mengatur batas maksimal ukuran body dalam byte (<= 0 berarti tanpa batas).
func (c *Collector) SetMaxBodySize(maxBytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxBodySize = maxBytes
}

// matchExcludePath mencocokkan per segmen: "/health" mencakup "/health/live" tetapi tidak "/healthcare".
// Akhiri dengan "*" untuk mencocokkan prefix apa pun, mis. "/internal-*".
func matchExcludePath(path, pattern string) bool {
	if pattern == "" {
		return false
	}
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(path, prefix)
	}
	if !strings.HasPrefix(path, pattern) {
		return false
	}
	return len(path) == len(pattern) || strings.HasSuffix(pattern, "/") || path[len(pattern)] == '/'
}

// shouldExcludePath memeriksa apakah path harus diexclude dari monitoring
func (c *Collector) shouldExcludePath(path string) bool {
	if matchExcludePath(path, dashboardPath) {
		return true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, excludePath := range c.excludePaths {
		if matchExcludePath(path, excludePath) {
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

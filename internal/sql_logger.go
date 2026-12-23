package internal

import (
	"context"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SQLQuery menyimpan informasi tentang SQL query yang dijalankan
type SQLQuery struct {
	SQL      string        `json:"sql"`
	Duration time.Duration `json:"duration"`
	Rows     int64         `json:"rows_affected"`
	Error    string        `json:"error,omitempty"`
}

// ContextKey untuk menyimpan SQL queries dalam context
type ContextKey string

const SQLQueriesKey ContextKey = "sql_queries"

// SQLQueryCollector menampung query SQL per request secara aman untuk akses konkuren.
type SQLQueryCollector struct {
	mu      sync.Mutex
	queries []SQLQuery
}

// Add menambahkan satu SQLQuery ke koleksi.
func (c *SQLQueryCollector) Add(q SQLQuery) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queries = append(c.queries, q)
}

// Snapshot mengembalikan salinan daftar SQLQuery yang telah terkumpul.
func (c *SQLQueryCollector) Snapshot() []SQLQuery {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queries) == 0 {
		return nil
	}
	out := make([]SQLQuery, len(c.queries))
	copy(out, c.queries)
	return out
}

// CustomSQLLogger adalah custom logger untuk GORM yang menangkap SQL queries
type CustomSQLLogger struct {
	logger.Interface
}

// NewCustomSQLLogger membuat instance baru dari CustomSQLLogger
func NewCustomSQLLogger(baseLogger logger.Interface) *CustomSQLLogger {
	if baseLogger == nil {
		baseLogger = logger.Discard
	}
	// Hindari pembungkus bertumpuk yang mencatat query yang sama dua kali
	if wrapped, ok := baseLogger.(*CustomSQLLogger); ok {
		baseLogger = wrapped.Interface
	}
	return &CustomSQLLogger{
		Interface: baseLogger,
	}
}

// LogMode menjaga pembungkus CustomSQLLogger tetap aktif ketika log level diubah (mis. db.Debug()).
func (l *CustomSQLLogger) LogMode(level logger.LogLevel) logger.Interface {
	return &CustomSQLLogger{
		Interface: l.Interface.LogMode(level),
	}
}

// ParamsFilter meneruskan opsi logger asli (mis. ParameterizedQueries) yang tersembunyi oleh pembungkus ini.
func (l *CustomSQLLogger) ParamsFilter(ctx context.Context, sql string, params ...interface{}) (string, []interface{}) {
	if filter, ok := l.Interface.(gorm.ParamsFilter); ok {
		return filter.ParamsFilter(ctx, sql, params...)
	}
	return sql, params
}

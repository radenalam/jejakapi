package internal

import (
	"context"
	"sync"
	"time"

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

// Trace menangkap SQL query dan menyimpannya dalam context
func (l *CustomSQLLogger) Trace(ctx context.Context, begin time.Time, fc func() (sql string, rowsAffected int64), err error) {
	// Panggil logger asli terlebih dahulu
	l.Interface.Trace(ctx, begin, fc, err)

	if ctx == nil {
		return
	}

	// Tangkap query info hanya jika context memiliki collector/slice target
	collector, hasCollector := ctx.Value(SQLQueriesKey).(*SQLQueryCollector)
	legacySlice, hasLegacy := ctx.Value(SQLQueriesKey).(*[]SQLQuery)
	if !hasCollector && !hasLegacy {
		return
	}

	sql, rows := fc()
	duration := time.Since(begin)

	query := SQLQuery{
		SQL:      sql,
		Duration: duration,
		Rows:     rows,
	}

	if err != nil {
		query.Error = err.Error()
	}

	if hasCollector && collector != nil {
		collector.Add(query)
		return
	}
	if hasLegacy && legacySlice != nil {
		*legacySlice = append(*legacySlice, query)
	}
}

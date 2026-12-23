package internal

// File ini ditulis manual, bukan hasil generate. GORM melewati file berakhiran ".gen.go" saat mencari
// lokasi pemanggil query, sehingga log SQL aplikasi tetap menunjuk ke kode pengguna, bukan ke pembungkus ini.

import (
	"context"
	"sync"
	"time"
)

// Trace menangkap SQL query dan menyimpannya dalam context
func (l *CustomSQLLogger) Trace(ctx context.Context, begin time.Time, fc func() (sql string, rowsAffected int64), err error) {
	duration := time.Since(begin)
	// Menyusun teks SQL cukup mahal, jadi hasilnya dipakai bersama dengan logger asli
	explain := sync.OnceValues(fc)
	l.Interface.Trace(ctx, begin, explain, err)

	if ctx == nil {
		return
	}

	// Tangkap query info hanya jika context memiliki collector/slice target
	collector, hasCollector := ctx.Value(SQLQueriesKey).(*SQLQueryCollector)
	legacySlice, hasLegacy := ctx.Value(SQLQueriesKey).(*[]SQLQuery)
	if !hasCollector && !hasLegacy {
		return
	}

	sql, rows := explain()
	query := SQLQuery{
		SQL:      cleanText(sql),
		Duration: duration,
		Rows:     rows,
	}

	if err != nil {
		query.Error = cleanText(err.Error())
	}

	if hasCollector && collector != nil {
		collector.Add(query)
		return
	}
	if hasLegacy && legacySlice != nil {
		*legacySlice = append(*legacySlice, query)
	}
}

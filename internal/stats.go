package internal

import (
	"fmt"
	"strings"
	"time"
)

// timeRange adalah rentang waktu dashboard yang dibagi rata menjadi beberapa kolom grafik.
type timeRange struct {
	step  time.Duration
	count int
}

var timeRanges = map[string]timeRange{
	"1h":  {2 * time.Minute, 30},
	"24h": {30 * time.Minute, 48},
	"7d":  {6 * time.Hour, 28},
	"30d": {24 * time.Hour, 30},
}

const allTimeBuckets = 30

// start mengembalikan awal rentang. Batasnya dibulatkan agar kolom grafik tidak bergeser setiap refresh.
func (r timeRange) start(now time.Time) time.Time {
	_, offset := now.Zone()
	shift := time.Duration(offset) * time.Second
	end := now.Add(shift).Truncate(r.step).Add(r.step - shift)
	return end.Add(-time.Duration(r.count) * r.step)
}

// StatsBucket adalah jumlah request pada satu kolom grafik.
type StatsBucket struct {
	Start        time.Time `json:"start"`
	Total        int64     `json:"total"`
	ClientErrors int64     `json:"client_errors"`
	ServerErrors int64     `json:"server_errors"`
}

// Stats adalah ringkasan log untuk dashboard. Durasi dalam mikrodetik.
type Stats struct {
	Total         int64         `json:"total"`
	ClientErrors  int64         `json:"client_errors"`
	ServerErrors  int64         `json:"server_errors"`
	AvgDuration   int64         `json:"avg_duration"`
	MaxDuration   int64         `json:"max_duration"`
	BucketSeconds float64       `json:"bucket_seconds"`
	Buckets       []StatsBucket `json:"buckets"`
}

// GetStats meringkas log sesuai filter. rangeName kosong atau tidak dikenal berarti semua waktu.
func (c *Collector) GetStats(filter LogFilter, rangeName string) (*Stats, error) {
	now := time.Now()
	r, limited := timeRanges[rangeName]
	if limited {
		filter.Since = r.start(now)
	} else {
		var oldest []RequestLog
		err := filter.apply(c.db.Select("id, created_at")).Order("created_at ASC").Limit(1).Find(&oldest).Error
		if err != nil {
			return nil, err
		}
		if len(oldest) == 0 {
			return &Stats{Buckets: []StatsBucket{}}, nil
		}
		filter.Since = oldest[0].CreatedAt
		step := (now.Sub(filter.Since)/allTimeBuckets + time.Second).Truncate(time.Second)
		r = timeRange{step: max(step, time.Second), count: allTimeBuckets}
	}

	stats := &Stats{BucketSeconds: r.step.Seconds(), Buckets: make([]StatsBucket, r.count)}

	// CASE biasa dipakai karena fungsi pembulatan waktu berbeda di setiap database
	var bucket strings.Builder
	var bounds []interface{}
	bucket.WriteString("CASE")
	for i := range stats.Buckets {
		stats.Buckets[i].Start = filter.Since.Add(time.Duration(i) * r.step)
		if i > 0 {
			fmt.Fprintf(&bucket, " WHEN created_at < ? THEN %d", i-1)
			bounds = append(bounds, stats.Buckets[i].Start)
		}
	}
	fmt.Fprintf(&bucket, " ELSE %d END AS bucket, status_code, duration", r.count-1)

	var rows []struct {
		Bucket       int
		Total        int64
		ClientErrors int64
		ServerErrors int64
		DurationSum  float64
		MaxDuration  int64
	}
	source := filter.apply(c.db.Model(&RequestLog{})).Select(bucket.String(), bounds...)
	err := c.db.Table("(?) AS logs", source).
		Select("bucket, COUNT(*) AS total, " +
			"SUM(CASE WHEN status_code BETWEEN 400 AND 499 THEN 1 ELSE 0 END) AS client_errors, " +
			"SUM(CASE WHEN status_code >= 500 THEN 1 ELSE 0 END) AS server_errors, " +
			"SUM(duration) AS duration_sum, MAX(duration) AS max_duration").
		Group("bucket").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	var durationSum float64
	for _, row := range rows {
		b := &stats.Buckets[row.Bucket]
		b.Total, b.ClientErrors, b.ServerErrors = row.Total, row.ClientErrors, row.ServerErrors
		stats.Total += row.Total
		stats.ClientErrors += row.ClientErrors
		stats.ServerErrors += row.ServerErrors
		stats.MaxDuration = max(stats.MaxDuration, row.MaxDuration)
		durationSum += row.DurationSum
	}
	if stats.Total > 0 {
		stats.AvgDuration = int64(durationSum / float64(stats.Total))
	}
	return stats, nil
}

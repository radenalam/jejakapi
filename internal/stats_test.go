package internal

import (
	"testing"
	"time"
)

func TestTimeRangeCoversNowAndStaysAligned(t *testing.T) {
	jakarta := time.FixedZone("WIB", 7*3600)
	now := time.Date(2026, 3, 4, 1, 23, 45, 678, jakarta)
	for name, r := range timeRanges {
		start := r.start(now)
		end := start.Add(time.Duration(r.count) * r.step)
		if !end.After(now) || end.Sub(now) > r.step {
			t.Errorf("%s: end %v does not cover now", name, end)
		}
		if next := r.start(now.Add(time.Second)); !next.Equal(start) {
			t.Errorf("%s: start moved within the same bucket", name)
		}
	}
	if start := timeRanges["30d"].start(now).In(jakarta); start.Hour() != 0 || start.Minute() != 0 {
		t.Errorf("daily buckets must start at local midnight, got %v", start)
	}
}

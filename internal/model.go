package internal

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RequestLog menyimpan log request dan response
type RequestLog struct {
	ID              uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	Method          string    `json:"method" gorm:"size:10;not null"`
	URL             string    `json:"url" gorm:"size:500;not null"`
	Headers         JSON      `json:"headers" gorm:"type:jsonb"`
	Body            *string   `json:"body,omitempty" gorm:"type:text"`
	StatusCode      int       `json:"status_code" gorm:"not null"`
	ResponseHeaders JSON      `json:"response_headers" gorm:"type:jsonb"`
	ResponseBody    *string   `json:"response_body,omitempty" gorm:"type:text"`
	SQLQueries      JSON      `json:"sql_queries,omitempty" gorm:"type:jsonb"`
	QueryCount      *int      `json:"query_count,omitempty"`    // nil untuk log dari versi sebelum kolom ini ada
	Duration        int64     `json:"duration" gorm:"not null"` // in microseconds
	IP              string    `json:"ip" gorm:"size:45"`
	UserAgent       string    `json:"user_agent" gorm:"size:500"`
	CreatedAt       time.Time `json:"created_at" gorm:"autoCreateTime;index"`
}

// BeforeCreate memastikan ID selalu terisi dengan UUID valid lintas database.
func (r *RequestLog) BeforeCreate(_ *gorm.DB) error {
	if r.ID == uuid.Nil {
		r.ID = uuid.New()
	}
	return nil
}

// JSON adalah custom type untuk handling JSON dalam GORM
type JSON map[string]interface{}

// Value mengimplementasikan driver.Valuer agar GORM dan database/sql dapat menyimpan JSON dengan benar.
func (j JSON) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	b, err := json.Marshal(j)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan mengimplementasikan sql.Scanner untuk membaca JSON dari database.
func (j *JSON) Scan(value interface{}) error {
	if value == nil {
		*j = nil
		return nil
	}

	switch v := value.(type) {
	case string:
		if v == "" {
			*j = nil
			return nil
		}
		return json.Unmarshal([]byte(v), j)
	case []byte:
		if len(v) == 0 {
			*j = nil
			return nil
		}
		return json.Unmarshal(v, j)
	default:
		return fmt.Errorf("jejakapi: unsupported JSON scan type %T", value)
	}
}

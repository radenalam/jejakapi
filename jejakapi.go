package jejakapi

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/radenalam/jejakapi/internal"
	"gorm.io/gorm"
)

// Config menyediakan opsi konfigurasi untuk JejakAPI.
type Config struct {
	// ExcludePaths mengganti daftar path yang dikecualikan bila diisi. Pencocokan per segmen path;
	// akhiri dengan "*" untuk prefix bebas. Dashboard /jejakapi selalu dikecualikan.
	ExcludePaths []string
	// RedactedHeaders mengganti daftar header sensitif yang disamarkan bila diisi.
	RedactedHeaders []string
	// RedactedBodyFields mengganti daftar field sensitif pada body JSON/form dan query URL bila diisi.
	// Huruf besar/kecil, "_" dan "-" diabaikan.
	RedactedBodyFields []string
	// DisableRedaction menonaktifkan penyamaran header dan body sensitif jika true.
	DisableRedaction bool
	// MaxBodySize membatasi ukuran body yang disimpan dalam byte (0 menggunakan default 64 KiB; nilai negatif menonaktifkan batas).
	MaxBodySize int
	// MaxLogs membatasi jumlah log yang disimpan; log terlama dihapus otomatis (0 berarti tanpa batas).
	MaxLogs int
	// Retention menghapus otomatis log yang lebih tua dari durasi ini (0 berarti disimpan selamanya).
	Retention time.Duration
	// Username dan Password melindungi dashboard. Hanya dipakai oleh Install.
	Username string
	Password string
}

// JejakAPI adalah struct utama untuk tools monitoring
type JejakAPI struct {
	collector  *internal.Collector
	webHandler *internal.WebHandler
}

// New membuat instance baru dari JejakAPI dengan SQL query monitoring
func New(db *gorm.DB) *JejakAPI {
	collector := internal.NewCollector(db)
	webHandler := internal.NewWebHandler(collector)

	return &JejakAPI{
		collector:  collector,
		webHandler: webHandler,
	}
}

// NewWithConfig membuat instance baru dari JejakAPI dengan konfigurasi kustom.
func NewWithConfig(db *gorm.DB, cfg Config) *JejakAPI {
	j := New(db)

	if len(cfg.ExcludePaths) > 0 {
		j.collector.SetExcludePaths(cfg.ExcludePaths)
	}
	if cfg.DisableRedaction {
		j.collector.SetRedactedHeaders(nil)
		j.collector.SetRedactedBodyFields(nil)
	} else {
		if len(cfg.RedactedHeaders) > 0 {
			j.collector.SetRedactedHeaders(cfg.RedactedHeaders)
		}
		if len(cfg.RedactedBodyFields) > 0 {
			j.collector.SetRedactedBodyFields(cfg.RedactedBodyFields)
		}
	}
	if cfg.MaxBodySize < 0 {
		j.collector.SetMaxBodySize(0)
	} else if cfg.MaxBodySize > 0 {
		j.collector.SetMaxBodySize(cfg.MaxBodySize)
	}
	j.collector.SetRetention(cfg.MaxLogs, cfg.Retention)

	return j
}

// Middleware mengembalikan Fiber middleware untuk monitoring
func (j *JejakAPI) Middleware() fiber.Handler {
	return j.collector.Middleware()
}

// SetupRoutes mensetup routing untuk web interface.
// Middleware opsional (mis. basicauth atau JWT guard) dapat diteruskan untuk melindungi dashboard dan API JejakAPI.
func (j *JejakAPI) SetupRoutes(app *fiber.App, middlewares ...fiber.Handler) {
	j.webHandler.SetupRoutes(app, middlewares...)
}

// Shutdown menunggu log yang masih antre selesai disimpan. Panggil setelah app.Shutdown()
// dan sebelum koneksi database ditutup.
func (j *JejakAPI) Shutdown(ctx context.Context) error {
	return j.collector.Shutdown(ctx)
}

// GetCollector mengembalikan instance collector
func (j *JejakAPI) GetCollector() *internal.Collector {
	return j.collector
}

// SetEnabled mengaktifkan atau menonaktifkan monitoring secara thread-safe.
func (j *JejakAPI) SetEnabled(enabled bool) {
	j.collector.SetEnabled(enabled)
}

// IsEnabled mengembalikan status aktif monitoring saat ini.
func (j *JejakAPI) IsEnabled() bool {
	return j.collector.IsEnabled()
}

// AddExcludePath menambahkan prefix path yang dikecualikan dari monitoring.
func (j *JejakAPI) AddExcludePath(path string) {
	j.collector.AddExcludePath(path)
}

# JejakAPI

JejakAPI adalah tools monitoring request, response, dan SQL query seperti Laravel Telescope untuk aplikasi Go dengan Fiber framework dan GORM.

## Features

- 📊 Monitoring request, response, dan SQL queries (GORM) dengan auto-refresh
- 🔍 Web interface dengan pencarian URL serta filter method dan status
- 🔐 Penyamaran otomatis (*redaction*) header, field JSON/form, dan parameter URL sensitif (`Authorization`, `Cookie`, `password`, `token`, dll.)
- 🛡️ Dukungan middleware autentikasi opsional untuk melindungi dashboard `/jejakapi`
- ⏱️ Durasi response time dan eksekusi SQL query
- 📏 Batas ukuran body otomatis (default 64 KiB) agar log tidak membebani database
- 🧹 Pembersihan log otomatis berdasarkan jumlah atau umur (opsional)
- 🗑️ Clear logs & toggle monitoring on/off secara thread-safe

## Installation

```bash
go get github.com/radenalam/jejakapi
```

## Usage

### Basic Setup

```go
package main

import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/basicauth"
    "github.com/radenalam/jejakapi"
    "gorm.io/gorm"
)

func main() {
    app := fiber.New()

    // Setup database connection
    db := setupDatabase() // your GORM database setup

    // Initialize JejakAPI
    jejakAPI := jejakapi.New(db)

    // Add middleware untuk monitoring (sebelum routes lain)
    app.Use(jejakAPI.Middleware())

    // Setup routes untuk web interface (disarankan menambahkan middleware auth di production)
    jejakAPI.SetupRoutes(app, basicauth.New(basicauth.Config{
        Users: map[string]string{
            "admin": "change-me",
        },
    }))

    // Your application routes
    app.Get("/api/users", getUsersHandler)
    app.Post("/api/users", createUserHandler)

    app.Listen(":3000")
}
```

### Menangkap SQL Query

Query hanya tercatat bila context request diteruskan ke GORM dengan `WithContext`:

```go
func getUsersHandler(c *fiber.Ctx) error {
    var users []User
    if err := db.WithContext(c.UserContext()).Find(&users).Error; err != nil {
        return err
    }
    return c.JSON(users)
}
```

JejakAPI membungkus logger GORM yang sudah terpasang, sehingga level dan output log aplikasi Anda tidak berubah.

### Custom Configuration

```go
jejakAPI := jejakapi.NewWithConfig(db, jejakapi.Config{
    ExcludePaths:       []string{"/jejakapi", "/health", "/metrics"},
    RedactedHeaders:    []string{"authorization", "cookie", "x-custom-secret"},
    RedactedBodyFields: []string{"password", "token", "secret"},
    MaxBodySize:        32 * 1024,          // 32 KiB
    MaxLogs:            10_000,             // simpan 10.000 log terbaru
    Retention:          7 * 24 * time.Hour, // hapus log yang lebih tua dari 7 hari
})
```

- `ExcludePaths` dicocokkan per segmen: `/health` mencakup `/health/live`, tetapi tidak `/healthcare`. Akhiri dengan `*` untuk prefix bebas, mis. `/internal-*`. Dashboard `/jejakapi` selalu dikecualikan.
- `RedactedBodyFields` mengabaikan huruf besar/kecil, `_`, dan `-`, jadi `access_token` juga mencakup `accessToken`. Daftar yang diisi menggantikan daftar bawaan.
- `MaxLogs` dan `Retention` nonaktif secara default, artinya log disimpan sampai dihapus manual. Pembersihan berjalan setiap menit.

### Graceful Shutdown

Log disimpan di background. Panggil `Shutdown` agar log yang masih antre tidak hilang saat aplikasi berhenti:

```go
_ = app.Shutdown()

ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
_ = jejakAPI.Shutdown(ctx) // sebelum koneksi database ditutup
```

### Accessing Web Interface

Setelah setup, Anda bisa mengakses web interface di:

```text
http://localhost:3000/jejakapi
```

### API Endpoints

- `GET /jejakapi/api/status` - Ambil status aktif monitoring
- `GET /jejakapi/api/logs` - Ambil list logs dan status monitoring. Parameter opsional:
  - `page`, `limit` (maks. 100)
  - `method`, mis. `POST`
  - `status`: kode (`404`), kelas (`4xx`), atau `error` (semua >= 400)
  - `q`: potongan URL
- `GET /jejakapi/api/logs/:id` - Detail log berdasarkan UUID
- `DELETE /jejakapi/api/logs` - Hapus semua logs
- `POST /jejakapi/api/toggle` - Toggle monitoring on/off

## Security & Performance Notes

- Di lingkungan production, selalu lindungi rute `/jejakapi` dengan middleware autentikasi saat memanggil `jejakAPI.SetupRoutes(app, authMiddleware)`.
- Header dan field sensitif disamarkan menjadi `[REDACTED]` sebelum disimpan. Nilai di dalam **teks SQL tidak disamarkan**. Untuk menyembunyikannya, aktifkan `ParameterizedQueries: true` pada `logger.Config` GORM. Opsi itu tidak berlaku untuk `Scan()`, kecuali Anda juga mengatur `logger.RecorderParamsFilter`.
- File upload, konten biner, body terkompresi, dan response streaming (SSE, `SendFile`) dicatat sebagai ringkasan, bukan isinya. Bila memakai middleware `compress`, daftarkan sebelum JejakAPI agar body response tetap terbaca.
- Penyimpanan log memakai antrean terbatas. Bila database tidak sanggup mengejar, log dibuang agar request tidak melambat; jumlahnya tersedia di `GetCollector().DroppedLogs()`.
- Seperti middleware `logger` bawaan Fiber, `Middleware()` memanggil `ErrorHandler` aplikasi saat handler mengembalikan error. Middleware yang perlu menerima error tersebut (mis. transaksi) harus didaftarkan setelah JejakAPI.

## License

MIT License — lihat [LICENSE](./LICENSE).

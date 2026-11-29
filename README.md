# JejakAPI

JejakAPI adalah tools monitoring request, response, dan SQL query seperti Laravel Telescope untuk aplikasi Go dengan Fiber framework dan GORM.

## Features

- 📊 Real-time monitoring request, response, dan SQL queries (GORM)
- 🔍 Web interface untuk melihat daftar dan detail log
- 🔐 Penyamaran otomatis (*redaction*) header & field JSON sensitif (`Authorization`, `Cookie`, `password`, `token`, dll.)
- 🛡️ Dukungan middleware autentikasi opsional untuk melindungi dashboard `/jejakapi`
- ⏱️ Durasi response time dan eksekusi SQL query
- 📏 Batas ukuran body otomatis (default 64 KiB) agar log tidak membebani database
- 🗑️ Clear logs & toggle monitoring on/off secara thread-safe
- 🔄 Auto-refresh logs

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

### Custom Configuration

```go
jejakAPI := jejakapi.NewWithConfig(db, jejakapi.Config{
    ExcludePaths:       []string{"/jejakapi", "/health", "/metrics"},
    RedactedHeaders:    []string{"authorization", "cookie", "x-custom-secret"},
    RedactedBodyFields: []string{"password", "token", "secret"},
    MaxBodySize:        32 * 1024, // 32 KiB
})
```

### Accessing Web Interface

Setelah setup, Anda bisa mengakses web interface di:

```text
http://localhost:3000/jejakapi
```

### API Endpoints

- `GET /jejakapi/api/status` - Ambil status aktif monitoring
- `GET /jejakapi/api/logs` - Ambil list logs dengan pagination dan status monitoring
- `GET /jejakapi/api/logs/:id` - Detail log berdasarkan UUID
- `DELETE /jejakapi/api/logs` - Hapus semua logs
- `POST /jejakapi/api/toggle` - Toggle monitoring on/off

## Security & Performance Notes

- Header sensitif (`Authorization`, `Cookie`, `Set-Cookie`, `X-API-Key`, dll.) dan field JSON sensitif (`password`, `token`, `secret`, dll.) otomatis disamarkan menjadi `[REDACTED]` sebelum disimpan ke database.
- Di lingkungan production, selalu lindungi rute `/jejakapi` dengan middleware autentikasi saat memanggil `jejakAPI.SetupRoutes(app, authMiddleware)`.
- Ukuran request/response body dibatasi default 64 KiB dan penyimpanan log berjalan asynchronous.

## License

MIT License — lihat [LICENSE](./LICENSE).

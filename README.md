# JejakAPI

JejakAPI adalah tools monitoring request, response, dan SQL query seperti Laravel Telescope untuk aplikasi Go dengan Fiber framework dan GORM.

## Features

- 📊 Monitoring request, response, dan SQL queries (GORM) dengan auto-refresh
- 📈 Ringkasan dan grafik: jumlah request, persentase gagal, serta rata-rata dan waktu respons terlama
- 🔍 Pencarian URL, filter waktu, method, dan hasil, serta urutan paling lambat
- 🧭 Halaman detail dengan porsi waktu database, peringatan query berulang (N+1), dan salin sebagai cURL
- 🔐 Penyamaran otomatis (*redaction*) header, field JSON/form, dan parameter URL sensitif (`Authorization`, `Cookie`, `password`, `token`, dll.)
- 🛡️ Dashboard dilindungi login sejak awal
- ⏱️ Durasi response time dan eksekusi SQL query
- 📏 Batas ukuran body otomatis (default 64 KiB) agar log tidak membebani database
- 🧹 Pembersihan log otomatis berdasarkan jumlah dan umur
- 🗑️ Clear logs & toggle monitoring on/off secara thread-safe

## Mulai Cepat

**1. Tambahkan package**

```bash
go get github.com/radenalam/jejakapi
```

**2. Pasang sebelum route aplikasi Anda**

```go
app := fiber.New()
db := setupDatabase() // *gorm.DB yang sudah Anda pakai

if _, err := jejakapi.Install(app, db); err != nil {
    log.Println(err) // aplikasi tetap berjalan tanpa JejakAPI
}

app.Get("/api/users", getUsersHandler)
```

**3. Jalankan aplikasi, lalu buka `http://localhost:3000/jejakapi`**

Username-nya `admin`. Password acak dicetak di log aplikasi, atau tentukan sendiri lewat `JEJAKAPI_PASSWORD`. Tabel log dibuat otomatis.

Ingin mencoba tanpa menyiapkan database? Clone repo ini lalu jalankan:

```bash
JEJAKAPI_PASSWORD=rahasia go run ./examples/basic
```

## Memasang di Server

JejakAPI ikut di dalam binary aplikasi Anda, jadi tidak ada service tambahan yang perlu dipasang. Cukup atur environment variable:

| Variable | Default | Keterangan |
|---|---|---|
| `JEJAKAPI_PASSWORD` | acak, dicetak di log | Password dashboard. Wajib diisi bila memakai `Prefork` |
| `JEJAKAPI_USERNAME` | `admin` | Username dashboard |
| `JEJAKAPI_ENABLED` | `true` | `false` mematikan pencatatan dan dashboard |
| `JEJAKAPI_MAX_LOGS` | `10000` | Jumlah log maksimal, `0` berarti tanpa batas |
| `JEJAKAPI_RETENTION` | `7d` | Umur log maksimal, mis. `7d` atau `12h`, `0` berarti tanpa batas |
| `JEJAKAPI_EXCLUDE_PATHS` | kosong | Path tambahan yang tidak dicatat, dipisahkan koma, mis. `/metrics,/internal-*` |

Docker Compose:

```yaml
services:
  api:
    image: aplikasi-anda
    environment:
      JEJAKAPI_PASSWORD: ${JEJAKAPI_PASSWORD}
```

systemd (`sudo systemctl edit aplikasi-anda`):

```ini
[Service]
Environment=JEJAKAPI_PASSWORD=ganti-dengan-password-anda
```

Checklist production:

- Buka dashboard lewat **HTTPS**, karena login Basic Auth terkirim tanpa enkripsi di HTTP.
- Panggil `app.Shutdown()` saat menerima `SIGTERM` agar log yang masih antre ikut tersimpan. Contohnya ada di [`examples/basic/main.go`](./examples/basic/main.go).
- Bila memakai reverse proxy seperti Nginx, atur `ProxyHeader` dan `EnableTrustedProxyCheck` pada `fiber.Config` agar IP client tercatat dengan benar.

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

### Konfigurasi Lewat Kode

```go
jejakAPI, err := jejakapi.Install(app, db, jejakapi.Config{
    Password:           os.Getenv("DASHBOARD_PASSWORD"),
    ExcludePaths:       []string{"/health", "/metrics"},
    RedactedHeaders:    []string{"authorization", "cookie", "x-custom-secret"},
    RedactedBodyFields: []string{"password", "token", "secret"},
    MaxBodySize:        32 * 1024,          // 32 KiB
    MaxLogs:            50_000,             // simpan 50.000 log terbaru
    Retention:          3 * 24 * time.Hour, // hapus log yang lebih tua dari 3 hari
})
```

- Environment variable menggantikan nilai di kode.
- `ExcludePaths` dicocokkan per segmen: `/health` mencakup `/health/live`, tetapi tidak `/healthcare`. Akhiri dengan `*` untuk prefix bebas, mis. `/internal-*`. Dashboard `/jejakapi` selalu dikecualikan.
- `RedactedBodyFields` mengabaikan huruf besar/kecil, `_`, dan `-`, jadi `access_token` juga mencakup `accessToken`. Daftar yang diisi menggantikan daftar bawaan.
- `MaxLogs` dan `Retention` yang negatif berarti tanpa batas. Pembersihan berjalan setiap menit.

### Pemasangan Manual

Bila Anda ingin memakai autentikasi sendiri (mis. JWT), pasang setiap bagian secara terpisah. Di jalur ini tidak ada login bawaan, dan log disimpan tanpa batas kecuali `MaxLogs` atau `Retention` diisi.

```go
jejakAPI := jejakapi.NewWithConfig(db, jejakapi.Config{MaxLogs: 10_000})
app.Use(jejakAPI.Middleware())
jejakAPI.SetupRoutes(app, authMiddleware)

// Saat aplikasi berhenti: setelah app.Shutdown(), sebelum koneksi database ditutup
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
_ = jejakAPI.Shutdown(ctx)
```

### API Endpoints

- `GET /jejakapi/api/status` - Ambil status aktif monitoring
- `GET /jejakapi/api/logs` - Ambil list logs dan status monitoring. Parameter opsional:
  - `page`, `limit` (maks. 100)
  - `range`: `1h`, `24h`, `7d`, `30d`, atau `all`
  - `method`, mis. `POST`
  - `status`: kode (`404`), kelas (`4xx`), `ok` (< 400), atau `error` (>= 400)
  - `q`: potongan URL
  - `sort=slowest`: urutkan dari yang paling lambat
- `GET /jejakapi/api/stats` - Ringkasan dan data grafik, dengan parameter `range`, `method`, `status`, dan `q` yang sama
- `GET /jejakapi/api/logs/:id` - Detail log berdasarkan UUID
- `DELETE /jejakapi/api/logs` - Hapus semua logs
- `POST /jejakapi/api/toggle` - Toggle monitoring on/off

## Security & Performance Notes

- `Install` selalu memasang login. Bila memakai `SetupRoutes` langsung, selalu sertakan middleware autentikasi.
- Header dan field sensitif disamarkan menjadi `[REDACTED]` sebelum disimpan. Nilai di dalam **teks SQL tidak disamarkan**. Untuk menyembunyikannya, aktifkan `ParameterizedQueries: true` pada `logger.Config` GORM. Opsi itu tidak berlaku untuk `Scan()`, kecuali Anda juga mengatur `logger.RecorderParamsFilter`.
- File upload, konten biner, body terkompresi, dan response streaming (SSE, `SendFile`) dicatat sebagai ringkasan, bukan isinya. Bila memakai middleware `compress`, daftarkan sebelum JejakAPI agar body response tetap terbaca.
- Penyimpanan log memakai antrean terbatas. Bila database tidak sanggup mengejar, log dibuang agar request tidak melambat; jumlahnya tersedia di `GetCollector().DroppedLogs()`.
- Seperti middleware `logger` bawaan Fiber, `Middleware()` memanggil `ErrorHandler` aplikasi saat handler mengembalikan error. Middleware yang perlu menerima error tersebut (mis. transaksi) harus didaftarkan setelah JejakAPI.

## License

MIT License — lihat [LICENSE](./LICENSE).

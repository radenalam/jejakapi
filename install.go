package jejakapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/basicauth"
	"github.com/radenalam/jejakapi/internal"
	"gorm.io/gorm"
)

const (
	installMaxLogs         = 10_000
	installRetention       = 7 * 24 * time.Hour
	installShutdownTimeout = 5 * time.Second
)

// Install memasang JejakAPI lengkap dalam satu panggilan: pencatatan, dashboard /jejakapi dengan login,
// pembersihan log otomatis, dan penyimpanan sisa log saat app.Shutdown(). Panggil sebelum mendaftarkan route.
//
// Tanpa Config, log dibatasi 10.000 entri dan 7 hari. MaxLogs atau Retention negatif berarti tanpa batas.
// Bila password tidak diatur, password acak dibuat dan dicetak ke log setiap aplikasi dijalankan.
//
// Environment variable berikut menggantikan nilai Config, sehingga server dapat diatur tanpa mengubah kode:
//
//	JEJAKAPI_ENABLED        false mematikan pencatatan dan dashboard
//	JEJAKAPI_USERNAME       username dashboard (default "admin")
//	JEJAKAPI_PASSWORD       password dashboard
//	JEJAKAPI_MAX_LOGS       jumlah log maksimal, 0 berarti tanpa batas
//	JEJAKAPI_RETENTION      umur log maksimal, mis. "7d" atau "12h", 0 berarti tanpa batas
//	JEJAKAPI_EXCLUDE_PATHS  path tambahan yang tidak dicatat, dipisahkan koma
//
// Bila terjadi error, tidak ada yang dipasang pada app sehingga aplikasi tetap dapat berjalan tanpa JejakAPI.
func Install(app *fiber.App, db *gorm.DB, config ...Config) (*JejakAPI, error) {
	if app == nil || db == nil {
		return nil, errors.New("jejakapi: app and db must not be nil")
	}

	cfg := Config{}
	if len(config) > 0 {
		cfg = config[0]
	}
	env, err := readEnv(&cfg)
	if err != nil {
		return nil, err
	}

	if !env.enabled {
		collector := internal.NewIdleCollector(db)
		return &JejakAPI{collector: collector, webHandler: internal.NewWebHandler(collector)}, nil
	}

	if cfg.Username == "" {
		cfg.Username = "admin"
	}
	if strings.Contains(cfg.Username, ":") {
		return nil, errors.New("jejakapi: username must not contain ':'")
	}
	generated := cfg.Password == ""
	if generated {
		if app.Config().Prefork {
			return nil, errors.New("jejakapi: set JEJAKAPI_PASSWORD when using Prefork, otherwise every process gets a different password")
		}
		if cfg.Password, err = randomPassword(); err != nil {
			return nil, err
		}
	}
	if cfg.MaxLogs == 0 {
		cfg.MaxLogs = installMaxLogs
	}
	if cfg.Retention == 0 {
		cfg.Retention = installRetention
	}

	j := NewWithConfig(db, cfg)
	if err := j.collector.MigrationError(); err != nil {
		_ = j.Shutdown(context.Background())
		return nil, fmt.Errorf("jejakapi: could not prepare the request_logs table: %w", err)
	}
	for _, path := range env.excludePaths {
		j.AddExcludePath(path)
	}

	app.Use(j.Middleware())
	j.SetupRoutes(app, basicauth.New(basicauth.Config{
		Users: map[string]string{cfg.Username: cfg.Password},
		Realm: "JejakAPI",
	}))
	app.Hooks().OnShutdown(func() error {
		ctx, cancel := context.WithTimeout(context.Background(), installShutdownTimeout)
		defer cancel()
		return j.Shutdown(ctx)
	})

	if generated {
		log.Printf("jejakapi: dashboard ready at /jejakapi, username %q, password %q (set JEJAKAPI_PASSWORD to choose your own)", cfg.Username, cfg.Password)
	} else {
		log.Printf("jejakapi: dashboard ready at /jejakapi, username %q", cfg.Username)
	}
	return j, nil
}

type envSettings struct {
	enabled      bool
	excludePaths []string
}

func readEnv(cfg *Config) (envSettings, error) {
	env := envSettings{enabled: true}
	lookup := func(name string) (string, bool) {
		value := strings.TrimSpace(os.Getenv(name))
		return value, value != ""
	}

	if value, ok := lookup("JEJAKAPI_ENABLED"); ok {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return env, fmt.Errorf("jejakapi: JEJAKAPI_ENABLED must be true or false, got %q", value)
		}
		env.enabled = enabled
	}
	if value, ok := lookup("JEJAKAPI_USERNAME"); ok {
		cfg.Username = value
	}
	if value, ok := lookup("JEJAKAPI_PASSWORD"); ok {
		cfg.Password = value
	}
	if value, ok := lookup("JEJAKAPI_MAX_LOGS"); ok {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 0 {
			return env, fmt.Errorf("jejakapi: JEJAKAPI_MAX_LOGS must be a number of at least 0, got %q", value)
		}
		cfg.MaxLogs = limit
		if limit == 0 {
			cfg.MaxLogs = -1
		}
	}
	if value, ok := lookup("JEJAKAPI_RETENTION"); ok {
		age, err := parseAge(value)
		if err != nil {
			return env, fmt.Errorf("jejakapi: JEJAKAPI_RETENTION must look like 7d or 12h, got %q", value)
		}
		cfg.Retention = age
		if age == 0 {
			cfg.Retention = -1
		}
	}
	if value, ok := lookup("JEJAKAPI_EXCLUDE_PATHS"); ok {
		for _, path := range strings.Split(value, ",") {
			if path = strings.TrimSpace(path); path != "" {
				env.excludePaths = append(env.excludePaths, path)
			}
		}
	}
	return env, nil
}

// parseAge menerima format time.ParseDuration ditambah satuan hari, mis. "7d".
func parseAge(value string) (time.Duration, error) {
	const maxDays = 100 * 365
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 || n > maxDays {
			return 0, errors.New("invalid number of days")
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	age, err := time.ParseDuration(value)
	if err == nil && age < 0 {
		err = errors.New("negative duration")
	}
	return age, err
}

func randomPassword() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("jejakapi: could not generate a password: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

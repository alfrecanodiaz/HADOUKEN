package config

import (
	"path/filepath"
	"testing"
)

func TestLoadBindsToPlatformPort(t *testing.T) {
	t.Setenv("PORT", "10000")
	t.Setenv("APP_BIND_ADDR", "127.0.0.1:8080")
	t.Setenv("APP_USER", "test-user")
	t.Setenv("APP_PASSWORD", "test-only-password-1234")
	t.Setenv("PUBLIC_ACCESS", "true")
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "market.db"))
	t.Setenv("COINGECKO_API_KEY", "")
	t.Setenv("COINGECKO_MAX_PAGES", "1")
	t.Setenv("MARKET_REFRESH_SECONDS", "60")
	t.Setenv("HISTORY_RETENTION_DAYS", "14")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.BindAddress != ":10000" {
		t.Fatalf("BindAddress = %q, want %q", cfg.BindAddress, ":10000")
	}
}

func TestLoadDatabaseURL(t *testing.T) {
	t.Setenv("APP_PASSWORD", "test-only-password-1234")
	t.Setenv("APP_BIND_ADDR", "127.0.0.1:8080")
	t.Setenv("PORT", "")
	t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "market.db"))

	t.Setenv("DATABASE_URL", "")
	cfg, err := Load()
	if err != nil || cfg.DatabaseDSN() != cfg.DatabasePath {
		t.Fatalf("sin DATABASE_URL: DSN = %q, err = %v", cfg.DatabaseDSN(), err)
	}

	t.Setenv("DATABASE_URL", "postgres://hadouken@127.0.0.1:5432/hadouken?sslmode=disable")
	cfg, err = Load()
	if err != nil || cfg.DatabaseDSN() != cfg.DatabaseURL {
		t.Fatalf("con DATABASE_URL: DSN = %q, err = %v", cfg.DatabaseDSN(), err)
	}

	t.Setenv("DATABASE_URL", "mysql://algo")
	if _, err := Load(); err == nil {
		t.Fatal("DATABASE_URL que no es Postgres debería fallar")
	}
}

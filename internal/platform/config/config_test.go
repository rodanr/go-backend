package config_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/go-backend/internal/platform/config"
)

const dbURL = "postgres://app:s3cret@localhost:5432/app?sslmode=disable"

func TestLoadDefaultsAndFallbacks(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(map[string]string{"DATABASE_URL": dbURL})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.Role != config.RoleAll || cfg.SignupMode != config.SignupInvite {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.DatabaseDirectURL != dbURL || cfg.MigrateDatabaseURL != dbURL {
		t.Fatal("direct and migrate URLs must fall back to DATABASE_URL")
	}
	if !cfg.RunsAPI() || !cfg.RunsWorkers() {
		t.Fatal("role all runs both")
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	t.Parallel()

	_, err := config.LoadFrom(map[string]string{
		"DATABASE_URL": "mysql://nope",
		"APP_ENV":      "staging",
		"APP_ROLE":     "everything",
		"SIGNUP_MODE":  "maybe",
		"LOG_LEVEL":    "loud",
	})
	if err == nil {
		t.Fatal("expected validation error")
	}
	for _, want := range []string{"APP_ENV", "APP_ROLE", "SIGNUP_MODE", "LOG_LEVEL", "DATABASE_URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestProductionRejectsInsecureDatabase(t *testing.T) {
	t.Parallel()

	_, err := config.LoadFrom(map[string]string{"DATABASE_URL": dbURL, "APP_ENV": "production"})
	if err == nil || !strings.Contains(err.Error(), "sslmode=disable") {
		t.Fatalf("expected sslmode error, got %v", err)
	}
}

func TestSecretFromFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(path, []byte(dbURL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(map[string]string{"DATABASE_URL_FILE": path})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.DatabaseURL != dbURL {
		t.Fatalf("DatabaseURL = %q", cfg.DatabaseURL)
	}
}

func TestLogValueRedactsPasswords(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(map[string]string{"DATABASE_URL": dbURL})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).InfoContext(context.Background(), "config", "config", cfg)

	if strings.Contains(buf.String(), "s3cret") {
		t.Fatalf("password leaked into logs: %s", buf.String())
	}
}

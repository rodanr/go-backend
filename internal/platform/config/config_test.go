package config_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestDBMaxConns(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(map[string]string{"DATABASE_URL": dbURL})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.DBMaxConns != 10 {
		t.Fatalf("DB_MAX_CONNS default = %d, want 10", cfg.DBMaxConns)
	}

	cases := map[string]struct {
		env  map[string]string
		want string // substring of the error; empty means valid
	}{
		"below the minimum": {
			env:  map[string]string{"DB_MAX_CONNS": "1", "APP_ROLE": "api"},
			want: "DB_MAX_CONNS must be at least 2",
		},
		"all role needs room for the workers": {
			env:  map[string]string{"DB_MAX_CONNS": "6", "JOB_WORKERS": "5"},
			want: "DB_MAX_CONNS must exceed JOB_WORKERS + 1",
		},
		"worker role needs room for the workers": {
			env:  map[string]string{"DB_MAX_CONNS": "6", "JOB_WORKERS": "5", "APP_ROLE": "worker"},
			want: "DB_MAX_CONNS must exceed JOB_WORKERS + 1",
		},
		"api role runs no workers so a small pool is fine": {
			env: map[string]string{"DB_MAX_CONNS": "2", "JOB_WORKERS": "5", "APP_ROLE": "api"},
		},
		"just enough for the workers": {
			env: map[string]string{"DB_MAX_CONNS": "7", "JOB_WORKERS": "5"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"DATABASE_URL": dbURL}
			for k, v := range tc.env {
				env[k] = v
			}
			_, err := config.LoadFrom(env)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestPoolSizeComesFromDBMaxConnsOnly(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"DATABASE_URL", "DATABASE_DIRECT_URL", "MIGRATE_DATABASE_URL"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"DATABASE_URL": dbURL}
			env[name] = dbURL + "&pool_max_conns=3"
			_, err := config.LoadFrom(env)
			if err == nil || !strings.Contains(err.Error(), name+": set the pool size with DB_MAX_CONNS, not pool_max_conns") {
				t.Fatalf("want a pool_max_conns error for %s, got %v", name, err)
			}
		})
	}
}

func TestRequestTimeout(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(map[string]string{"DATABASE_URL": dbURL})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.RequestTimeout != 15*time.Second {
		t.Fatalf("REQUEST_TIMEOUT default = %v, want 15s", cfg.RequestTimeout)
	}

	for value, wantErr := range map[string]bool{"1s": false, "59s": false, "0s": true, "-1s": true, "60s": true, "2m": true} {
		_, err := config.LoadFrom(map[string]string{"DATABASE_URL": dbURL, "REQUEST_TIMEOUT": value})
		if (err != nil) != wantErr {
			t.Errorf("REQUEST_TIMEOUT=%s: error = %v, want error: %v", value, err, wantErr)
		}
		if err != nil && !strings.Contains(err.Error(), "REQUEST_TIMEOUT must be between 0 and the 60s server write timeout") {
			t.Errorf("REQUEST_TIMEOUT=%s: unhelpful error %v", value, err)
		}
	}
}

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

	cfg, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.Role != config.RoleAll || cfg.SignupMode != config.SignupInvite {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.DatabaseDirectURL != dbURL {
		t.Fatal("the direct URL must fall back to DATABASE_URL")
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

const prodURL = "postgres://app:s3cret@localhost:5432/app?sslmode=verify-full"

func prodEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"APP_ENV": "production", "DATABASE_URL": prodURL,
		"SMTP_ADDR": "smtp.example.com:587", "SMTP_FROM": "noreply@example.com", "SMTP_REQUIRE_TLS": "true",
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func TestAppEnvHasNoDefault(t *testing.T) {
	t.Parallel()

	_, err := config.LoadFrom(map[string]string{"DATABASE_URL": dbURL})
	if err == nil || !strings.Contains(err.Error(), "APP_ENV") {
		t.Fatalf("a missing APP_ENV must stop startup, got %v", err)
	}
}

func TestProductionRequiresTLSToEveryDatabaseConnection(t *testing.T) {
	t.Parallel()

	if _, err := config.LoadFrom(prodEnv(nil)); err != nil {
		t.Fatalf("a correct production configuration must load: %v", err)
	}
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"disable", map[string]string{"DATABASE_URL": dbURL}, "DATABASE_URL: must set sslmode"},
		{"prefer falls back to plaintext", map[string]string{"DATABASE_URL": "postgres://app:x@db:5432/app?sslmode=prefer"}, "DATABASE_URL: must set sslmode"},
		{"missing sslmode defaults to prefer", map[string]string{"DATABASE_URL": "postgres://app:x@db:5432/app"}, "DATABASE_URL: must set sslmode"},
		{"case does not matter for the bad value", map[string]string{"DATABASE_URL": "postgres://app:x@db:5432/app?sslmode=DISABLE"}, "DATABASE_URL: must set sslmode"},
		{"the direct URL is checked too", map[string]string{"DATABASE_DIRECT_URL": "postgres://app:x@db:5432/app?sslmode=disable"}, "DATABASE_DIRECT_URL: must set sslmode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.LoadFrom(prodEnv(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestProductionWithWorkersNeedsSMTP(t *testing.T) {
	t.Parallel()

	env := prodEnv(nil)
	delete(env, "SMTP_ADDR")
	if _, err := config.LoadFrom(env); err == nil || !strings.Contains(err.Error(), "SMTP_ADDR") {
		t.Fatalf("workers in production without SMTP must be refused, got %v", err)
	}
	env["APP_ROLE"] = "api"
	if _, err := config.LoadFrom(env); err != nil {
		t.Fatalf("the API role sends no mail and needs no SMTP: %v", err)
	}
}

func TestSMTPFromMustBeAPlainAddress(t *testing.T) {
	t.Parallel()

	for from, ok := range map[string]bool{
		"noreply@example.com":           true,
		"App <noreply@example.com>":     false,
		`"x" <noreply@example.com>`:     false,
		"noreply@example.com\r\nBcc: x": false,
	} {
		_, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL, "SMTP_ADDR": "localhost:1025", "SMTP_FROM": from})
		if (err == nil) != ok {
			t.Errorf("SMTP_FROM=%q: err = %v, want ok=%v", from, err, ok)
		}
	}
}

func TestPublicURL(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		url  string
		prod bool
		ok   bool
	}{
		{"https://app.example.com", true, true},
		{"https://app.example.com/base", true, true},
		{"http://localhost:3000", false, true},
		{"http://app.example.com", true, false},
		{"https://app.example.com/", true, false},
		{"https://app.example.com?x=1", true, false},
		{"not a url", false, false},
	} {
		env := map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL, "PUBLIC_URL": tc.url}
		if tc.prod {
			env = prodEnv(map[string]string{"PUBLIC_URL": tc.url})
		}
		_, err := config.LoadFrom(env)
		if (err == nil) != tc.ok {
			t.Errorf("PUBLIC_URL=%q prod=%v: err = %v, want ok=%v", tc.url, tc.prod, err, tc.ok)
		}
	}
}

func TestTrustedProxyHops(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL})
	if err != nil || cfg.TrustedProxyHops != 1 {
		t.Fatalf("default hops = %d, err %v", cfg.TrustedProxyHops, err)
	}
	for _, v := range []string{"0", "11", "-1"} {
		if _, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL, "TRUSTED_PROXY_HOPS": v}); err == nil {
			t.Errorf("TRUSTED_PROXY_HOPS=%s must be refused", v)
		}
	}
}

func TestLoadMigrateNeedsOnlyTheSchemaOwnerURL(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadMigrateFrom(map[string]string{"APP_ENV": "development", "MIGRATE_DATABASE_URL": dbURL})
	if err != nil || cfg.DatabaseURL != dbURL {
		t.Fatalf("a release job with only the owner URL must load: %+v %v", cfg, err)
	}
	if _, err := config.LoadMigrateFrom(map[string]string{"APP_ENV": "development"}); err == nil {
		t.Fatal("MIGRATE_DATABASE_URL must be required: falling back to the runtime role cannot create tables")
	}
	if _, err := config.LoadMigrateFrom(map[string]string{"APP_ENV": "production", "MIGRATE_DATABASE_URL": dbURL}); err == nil {
		t.Fatal("production migrations need TLS too")
	}
}

func TestSecretFromFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(path, []byte(dbURL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL_FILE": path})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.DatabaseURL != dbURL {
		t.Fatalf("DatabaseURL = %q", cfg.DatabaseURL)
	}
}

func TestLogValueRedactsPasswords(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL})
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

	cfg, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL})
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
			env := map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL}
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
			env := map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL}
			env[name] = dbURL + "&pool_max_conns=3"
			var err error
			if name == "MIGRATE_DATABASE_URL" {
				_, err = config.LoadMigrateFrom(env)
			} else {
				_, err = config.LoadFrom(env)
			}
			if err == nil || !strings.Contains(err.Error(), name+": set the pool size with DB_MAX_CONNS, not pool_max_conns") {
				t.Fatalf("want a pool_max_conns error for %s, got %v", name, err)
			}
		})
	}
}

func TestRequestTimeout(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL})
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.RequestTimeout != 15*time.Second {
		t.Fatalf("REQUEST_TIMEOUT default = %v, want 15s", cfg.RequestTimeout)
	}

	for value, wantErr := range map[string]bool{"1s": false, "55s": false, "56s": true, "0s": true, "-1s": true, "60s": true, "2m": true} {
		_, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL, "REQUEST_TIMEOUT": value})
		if (err != nil) != wantErr {
			t.Errorf("REQUEST_TIMEOUT=%s: error = %v, want error: %v", value, err, wantErr)
		}
		if err != nil && !strings.Contains(err.Error(), "REQUEST_TIMEOUT must be between 0 and 55s") {
			t.Errorf("REQUEST_TIMEOUT=%s: unhelpful error %v", value, err)
		}
	}
}

func TestMetricsAddress(t *testing.T) {
	t.Parallel()

	for addr, ok := range map[string]bool{"": true, "127.0.0.1:9090": true, ":9090": true, "nonsense": false, ":8080": false} {
		_, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL, "METRICS_ADDR": addr})
		if (err == nil) != ok {
			t.Errorf("METRICS_ADDR=%q: err = %v, want ok=%v", addr, err, ok)
		}
	}
	if _, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL, "DEBUG_PPROF": "true"}); err == nil {
		t.Fatal("DEBUG_PPROF=true without METRICS_ADDR must fail")
	}
	if _, err := config.LoadFrom(map[string]string{"APP_ENV": "development", "DATABASE_URL": dbURL, "METRICS_ADDR": "127.0.0.1:9090", "DEBUG_PPROF": "true"}); err != nil {
		t.Fatalf("DEBUG_PPROF=true with METRICS_ADDR failed: %v", err)
	}
}

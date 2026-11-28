// Package config loads and validates process configuration from the environment.
//
// Configuration is read once at startup, validated eagerly, and passed down
// explicitly: no package reads os.Getenv on its own. Secrets can be supplied
// as NAME or as NAME_FILE (a path to a file holding the value), which is how
// Docker and Kubernetes secrets are mounted.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Environment names.
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// Role selects which parts of the process run.
type Role string

// Process roles.
const (
	RoleAll    Role = "all"    // HTTP API and background workers (default)
	RoleAPI    Role = "api"    // HTTP API only
	RoleWorker Role = "worker" // background workers only
)

// Signup modes.
const (
	SignupInvite = "invite"
	SignupOpen   = "open"
)

// Config is the complete process configuration.
type Config struct {
	Env           string        `env:"APP_ENV" envDefault:"development"`
	Role          Role          `env:"APP_ROLE" envDefault:"all"`
	HTTPAddr      string        `env:"HTTP_ADDR" envDefault:":8080"`
	LogLevel      string        `env:"LOG_LEVEL" envDefault:"info"`
	ShutdownGrace time.Duration `env:"SHUTDOWN_GRACE" envDefault:"25s"`
	// RequestTimeout bounds how long one API request may run. It must stay below
	// the 60s server write timeout, or the connection is cut before the 504.
	RequestTimeout time.Duration `env:"REQUEST_TIMEOUT" envDefault:"15s"`
	// DrainDelay is how long the instance keeps serving after turning unready,
	// so load balancers stop routing to it before the listener closes.
	DrainDelay time.Duration `env:"DRAIN_DELAY" envDefault:"3s"`

	// DatabaseURL is the runtime (least-privilege) connection; it may point at a
	// transaction pooler.
	DatabaseURL string `env:"DATABASE_URL,required"`
	// DatabaseDirectURL must be a session-mode connection (River LISTEN). It
	// defaults to DatabaseURL.
	DatabaseDirectURL string `env:"DATABASE_DIRECT_URL"`
	// MigrateDatabaseURL connects as the schema owner and is used only by
	// `app migrate`. It defaults to DatabaseDirectURL.
	MigrateDatabaseURL string `env:"MIGRATE_DATABASE_URL"`

	// DBMaxConns is the size of the main connection pool. It is the only place
	// the pool size is set (pool_max_conns in a URL is rejected). Job workers run
	// their business code on this pool too, so it must exceed JobWorkers.
	DBMaxConns int `env:"DB_MAX_CONNS" envDefault:"10"`

	// TrustedProxyHeader names the header that carries the client IP when the
	// service runs behind a trusted proxy. Empty means forwarding headers are
	// never trusted.
	TrustedProxyHeader string `env:"TRUSTED_PROXY_HEADER"`

	SignupMode string `env:"SIGNUP_MODE" envDefault:"invite"`
	// AuthRateLimit is the number of requests per minute one client IP may make
	// to /v1/auth/*. Counters live in Postgres, so the limit holds across instances.
	AuthRateLimit int `env:"AUTH_RATE_LIMIT" envDefault:"20"`

	// JobWorkers is how many background jobs this process runs at once (worker
	// and all roles).
	JobWorkers int `env:"JOB_WORKERS" envDefault:"5"`

	// SMTP delivery. Leave SMTPAddr empty in development to log email instead of
	// sending it (or point it at Mailpit, localhost:1025).
	SMTPAddr       string `env:"SMTP_ADDR"`
	SMTPUsername   string `env:"SMTP_USERNAME"`
	SMTPPassword   string `env:"SMTP_PASSWORD"`
	SMTPFrom       string `env:"SMTP_FROM"`
	SMTPRequireTLS bool   `env:"SMTP_REQUIRE_TLS" envDefault:"false"`
}

// secretVars lists variables that may also be supplied as <NAME>_FILE. It is a
// function so the package keeps no global state.
func secretVars() []string {
	return []string{"DATABASE_URL", "DATABASE_DIRECT_URL", "MIGRATE_DATABASE_URL", "SMTP_PASSWORD"}
}

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(environ())
}

// LoadFrom reads configuration from the given variables (for tests).
func LoadFrom(vars map[string]string) (Config, error) {
	vars, err := resolveFileSecrets(vars)
	if err != nil {
		return Config{}, err
	}

	var cfg Config
	if err := env.ParseWithOptions(&cfg, env.Options{Environment: vars}); err != nil {
		return Config{}, fmt.Errorf("parse environment: %w", err)
	}

	if cfg.DatabaseDirectURL == "" {
		cfg.DatabaseDirectURL = cfg.DatabaseURL
	}
	if cfg.MigrateDatabaseURL == "" {
		cfg.MigrateDatabaseURL = cfg.DatabaseDirectURL
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate reports every problem at once so a misconfigured deploy fails fast
// with a complete message.
func (c Config) Validate() error {
	var errs []error

	if c.Env != EnvDevelopment && c.Env != EnvProduction {
		errs = append(errs, fmt.Errorf("APP_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, c.Env))
	}
	switch c.Role {
	case RoleAll, RoleAPI, RoleWorker:
	default:
		errs = append(errs, fmt.Errorf("APP_ROLE must be all, api or worker, got %q", c.Role))
	}
	switch c.SignupMode {
	case SignupInvite, SignupOpen:
	default:
		errs = append(errs, fmt.Errorf("SIGNUP_MODE must be invite or open, got %q", c.SignupMode))
	}
	if _, err := ParseLogLevel(c.LogLevel); err != nil {
		errs = append(errs, err)
	}
	if c.ShutdownGrace <= 0 {
		errs = append(errs, errors.New("SHUTDOWN_GRACE must be positive"))
	}
	if c.RequestTimeout <= 0 || c.RequestTimeout >= 60*time.Second {
		errs = append(errs, errors.New("REQUEST_TIMEOUT must be between 0 and the 60s server write timeout"))
	}
	if c.JobWorkers < 1 {
		errs = append(errs, errors.New("JOB_WORKERS must be at least 1"))
	}
	if c.DBMaxConns < 2 {
		errs = append(errs, errors.New("DB_MAX_CONNS must be at least 2"))
	} else if c.RunsWorkers() && c.DBMaxConns <= c.JobWorkers+1 {
		errs = append(errs, errors.New("DB_MAX_CONNS must exceed JOB_WORKERS + 1 (workers run on this pool; leave room for HTTP)"))
	}
	if c.SMTPAddr != "" {
		if _, _, err := net.SplitHostPort(c.SMTPAddr); err != nil {
			errs = append(errs, errors.New("SMTP_ADDR must be host:port"))
		}
		if _, err := mail.ParseAddress(c.SMTPFrom); err != nil {
			errs = append(errs, errors.New("SMTP_FROM must be a valid email address when SMTP_ADDR is set"))
		}
		if c.IsProduction() && !c.SMTPRequireTLS {
			errs = append(errs, errors.New("SMTP_REQUIRE_TLS must be true in production"))
		}
		if c.SMTPUsername != "" && c.SMTPPassword == "" {
			errs = append(errs, errors.New("SMTP_PASSWORD is required with SMTP_USERNAME"))
		}
	}
	if c.AuthRateLimit < 1 {
		errs = append(errs, errors.New("AUTH_RATE_LIMIT must be at least 1"))
	}
	if c.DrainDelay < 0 || c.DrainDelay >= c.ShutdownGrace {
		errs = append(errs, errors.New("DRAIN_DELAY must be zero or positive and shorter than SHUTDOWN_GRACE"))
	}
	if c.Role != RoleWorker && strings.TrimSpace(c.HTTPAddr) == "" {
		errs = append(errs, errors.New("HTTP_ADDR must not be empty"))
	}
	for name, raw := range map[string]string{
		"DATABASE_URL":         c.DatabaseURL,
		"DATABASE_DIRECT_URL":  c.DatabaseDirectURL,
		"MIGRATE_DATABASE_URL": c.MigrateDatabaseURL,
	} {
		if err := validatePostgresURL(raw); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	if c.IsProduction() && strings.Contains(c.DatabaseURL, "sslmode=disable") {
		errs = append(errs, errors.New("DATABASE_URL must not use sslmode=disable in production"))
	}

	return errors.Join(errs...)
}

// IsProduction reports whether the process runs in production.
func (c Config) IsProduction() bool { return c.Env == EnvProduction }

// RunsAPI reports whether this process serves HTTP.
func (c Config) RunsAPI() bool { return c.Role == RoleAll || c.Role == RoleAPI }

// RunsWorkers reports whether this process executes background jobs.
func (c Config) RunsWorkers() bool { return c.Role == RoleAll || c.Role == RoleWorker }

// LogValue implements slog.LogValuer so the configuration can be logged at
// startup without leaking database passwords.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("env", c.Env),
		slog.String("role", string(c.Role)),
		slog.String("http_addr", c.HTTPAddr),
		slog.String("log_level", c.LogLevel),
		slog.Duration("shutdown_grace", c.ShutdownGrace),
		slog.Duration("request_timeout", c.RequestTimeout),
		slog.Duration("drain_delay", c.DrainDelay),
		slog.String("database_url", redactURL(c.DatabaseURL)),
		slog.String("database_direct_url", redactURL(c.DatabaseDirectURL)),
		slog.String("migrate_database_url", redactURL(c.MigrateDatabaseURL)),
		slog.String("trusted_proxy_header", c.TrustedProxyHeader),
		slog.String("signup_mode", c.SignupMode),
		slog.Int("auth_rate_limit", c.AuthRateLimit),
		slog.Int("db_max_conns", c.DBMaxConns),
		slog.Int("job_workers", c.JobWorkers),
		slog.String("smtp_addr", c.SMTPAddr),
		slog.Bool("smtp_require_tls", c.SMTPRequireTLS),
	)
}

// ParseLogLevel converts a level name to a slog level.
func ParseLogLevel(s string) (slog.Level, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return 0, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", s)
	}
	return l, nil
}

func validatePostgresURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("is not a valid URL")
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return errors.New("must use the postgres:// or postgresql:// scheme")
	}
	if u.Host == "" {
		return errors.New("must include a host")
	}
	if u.Query().Has("pool_max_conns") {
		return errors.New("set the pool size with DB_MAX_CONNS, not pool_max_conns")
	}
	return nil
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid>"
	}
	return u.Redacted()
}

// resolveFileSecrets fills NAME from NAME_FILE when NAME is unset.
func resolveFileSecrets(vars map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(vars))
	maps.Copy(out, vars)
	for _, name := range secretVars() {
		path := out[name+"_FILE"]
		if path == "" || out[name] != "" {
			continue
		}
		b, err := os.ReadFile(path) //nolint:gosec // path comes from operator-controlled configuration
		if err != nil {
			return nil, fmt.Errorf("read %s_FILE: %w", name, err)
		}
		out[name] = strings.TrimSpace(string(b))
	}
	return out, nil
}

func environ() map[string]string {
	vars := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			vars[k] = v
		}
	}
	return vars
}

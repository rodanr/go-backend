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

// maxRequestTimeout is the longest request deadline: the HTTP server's 60s write
// timeout runs from the end of the request headers, and the 504 problem
// response still has to be written inside it.
const maxRequestTimeout = 55 * time.Second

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
	// Env has no default on purpose: a forgotten variable must stop the process,
	// not silently switch off every production safeguard.
	Env           string        `env:"APP_ENV,required"`
	Role          Role          `env:"APP_ROLE" envDefault:"all"`
	HTTPAddr      string        `env:"HTTP_ADDR" envDefault:":8080"`
	LogLevel      string        `env:"LOG_LEVEL" envDefault:"info"`
	ShutdownGrace time.Duration `env:"SHUTDOWN_GRACE" envDefault:"25s"`
	// RequestTimeout bounds how long one API request may run. It must leave room
	// below the 60s server write timeout to send the 504, or the connection is cut
	// first (see maxRequestTimeout).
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

	// DBMaxConns is the size of the main connection pool. It is the only place
	// the pool size is set (pool_max_conns in a URL is rejected). Job workers run
	// their business code on this pool too, so it must exceed JobWorkers.
	DBMaxConns int `env:"DB_MAX_CONNS" envDefault:"10"`

	// TrustedProxyHeader names the header that carries the client IP when the
	// service runs behind a trusted proxy. Empty means forwarding headers are
	// never trusted.
	TrustedProxyHeader string `env:"TRUSTED_PROXY_HEADER"`
	// TrustedProxyHops is how many trusted proxies append to that header; the
	// client address is the Hops-th entry from the right (CDN plus load balancer: 2).
	TrustedProxyHops int `env:"TRUSTED_PROXY_HOPS" envDefault:"1"`

	SignupMode string `env:"SIGNUP_MODE" envDefault:"invite"`
	// AuthRateLimit is the number of requests per minute one client IP may make
	// to /v1/auth/*. Counters live in Postgres, so the limit holds across instances.
	AuthRateLimit int `env:"AUTH_RATE_LIMIT" envDefault:"20"`

	// APIRateLimit is the number of requests per minute one client IP may make to
	// /v1/ in total (counted in Postgres like AuthRateLimit). It bounds how much
	// database work anonymous traffic, such as random bearer tokens, can cause;
	// size it well above what a real client (or a NAT of them) sends.
	APIRateLimit int `env:"API_RATE_LIMIT" envDefault:"600"`

	// MetricsAddr, when set, serves /metrics (Prometheus text format) on a listener
	// of its own, never on HTTP_ADDR. Bind it to an interface only your monitoring
	// can reach. Empty means no metrics endpoint.
	MetricsAddr string `env:"METRICS_ADDR"`

	// DebugPprof, when true alongside MetricsAddr, mounts net/http/pprof handlers
	// on the internal-only METRICS_ADDR listener (never on HTTP_ADDR).
	DebugPprof bool `env:"DEBUG_PPROF" envDefault:"false"`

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

	// PublicURL is the base URL of the client application; emails link to
	// <PublicURL>/verify-email?token=... and /reset-password?token=.... Empty
	// means emails carry the bare token.
	PublicURL string `env:"PUBLIC_URL"`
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
	if c.RequestTimeout <= 0 || c.RequestTimeout > maxRequestTimeout {
		errs = append(errs, fmt.Errorf("REQUEST_TIMEOUT must be between 0 and %s (the server write timeout is 60s and must leave room to send the 504)", maxRequestTimeout))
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
		// A bare address: it goes into MAIL FROM:<...> and the From header as is.
		if addr, err := mail.ParseAddress(c.SMTPFrom); err != nil || addr.Address != c.SMTPFrom || addr.Name != "" {
			errs = append(errs, errors.New("SMTP_FROM must be a single plain email address (no display name) when SMTP_ADDR is set"))
		}
		if c.IsProduction() && !c.SMTPRequireTLS {
			errs = append(errs, errors.New("SMTP_REQUIRE_TLS must be true in production"))
		}
		if c.SMTPUsername != "" && c.SMTPPassword == "" {
			errs = append(errs, errors.New("SMTP_PASSWORD is required with SMTP_USERNAME"))
		}
	}
	if c.TrustedProxyHops < 1 || c.TrustedProxyHops > 10 {
		errs = append(errs, errors.New("TRUSTED_PROXY_HOPS must be between 1 and 10"))
	}
	if c.AuthRateLimit < 1 {
		errs = append(errs, errors.New("AUTH_RATE_LIMIT must be at least 1"))
	}
	if c.MetricsAddr != "" {
		if _, _, err := net.SplitHostPort(c.MetricsAddr); err != nil {
			errs = append(errs, errors.New("METRICS_ADDR must be host:port (or empty for no metrics endpoint)"))
		} else if c.MetricsAddr == c.HTTPAddr {
			errs = append(errs, errors.New("METRICS_ADDR must differ from HTTP_ADDR: metrics are never served on the public listener"))
		}
	} else if c.DebugPprof {
		errs = append(errs, errors.New("DEBUG_PPROF requires METRICS_ADDR (pprof is never served on HTTP_ADDR)"))
	}
	if c.APIRateLimit < 1 {
		errs = append(errs, errors.New("API_RATE_LIMIT must be at least 1"))
	}
	if c.DrainDelay < 0 || c.DrainDelay >= c.ShutdownGrace {
		errs = append(errs, errors.New("DRAIN_DELAY must be zero or positive and shorter than SHUTDOWN_GRACE"))
	}
	if strings.TrimSpace(c.HTTPAddr) == "" {
		errs = append(errs, errors.New("HTTP_ADDR must not be empty"))
	}
	for name, raw := range map[string]string{
		"DATABASE_URL":        c.DatabaseURL,
		"DATABASE_DIRECT_URL": c.DatabaseDirectURL,
	} {
		if err := validatePostgresURL(raw, c.IsProduction()); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	if c.PublicURL != "" {
		if err := validatePublicURL(c.PublicURL, c.IsProduction()); err != nil {
			errs = append(errs, fmt.Errorf("PUBLIC_URL: %w", err))
		}
	}
	if c.IsProduction() && c.RunsWorkers() && c.SMTPAddr == "" {
		errs = append(errs, errors.New("SMTP_ADDR and SMTP_FROM are required in production for roles that run workers: without them every email job fails and retries"))
	}

	return errors.Join(errs...)
}

// IsProduction reports whether the process runs in production.
func (c Config) IsProduction() bool { return c.Env == EnvProduction }

// RunsAPI reports whether this process serves the API. A worker-only process
// still listens on HTTP_ADDR, but only for /livez and /readyz.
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
		slog.String("trusted_proxy_header", c.TrustedProxyHeader),
		slog.Int("trusted_proxy_hops", c.TrustedProxyHops),
		slog.String("signup_mode", c.SignupMode),
		slog.Int("auth_rate_limit", c.AuthRateLimit),
		slog.Int("api_rate_limit", c.APIRateLimit),
		slog.String("metrics_addr", c.MetricsAddr),
		slog.Bool("debug_pprof", c.DebugPprof),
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

// demandsTLS reports whether an sslmode value refuses to fall back to plaintext.
func demandsTLS(mode string) bool {
	switch strings.ToLower(mode) {
	case "require", "verify-ca", "verify-full":
		return true
	}
	return false
}

func validatePostgresURL(raw string, production bool) error {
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
	q := u.Query()
	if q.Has("pool_max_conns") {
		return errors.New("set the pool size with DB_MAX_CONNS, not pool_max_conns")
	}
	// pgx defaults to sslmode=prefer, which falls back to plaintext (and so to a
	// downgrade by anyone on the path), and also honours PGSSLMODE: in production
	// the URL itself must demand TLS.
	if production && !demandsTLS(q.Get("sslmode")) {
		return errors.New("must set sslmode=require, verify-ca or verify-full in production")
	}
	return nil
}

func validatePublicURL(raw string, production bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(u.Path, "/") {
		return errors.New("must be an absolute http(s) URL without query, fragment or trailing slash")
	}
	if u.Scheme != "https" && (production || u.Scheme != "http") {
		return errors.New("must use https in production")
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

// MigrateConfig is what `app migrate` needs: nothing else of the runtime
// configuration, so a release job can run with just this.
type MigrateConfig struct {
	Env      string `env:"APP_ENV,required"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`
	// DatabaseURL connects as the schema owner (never the runtime role).
	DatabaseURL string `env:"MIGRATE_DATABASE_URL,required"`
}

// IsProduction reports whether the process runs in production.
func (c MigrateConfig) IsProduction() bool { return c.Env == EnvProduction }

// LoadMigrate reads and validates the settings of `app migrate`.
func LoadMigrate() (MigrateConfig, error) { return LoadMigrateFrom(environ()) }

// LoadMigrateFrom is LoadMigrate over the given variables (for tests).
func LoadMigrateFrom(vars map[string]string) (MigrateConfig, error) {
	vars, err := resolveFileSecrets(vars)
	if err != nil {
		return MigrateConfig{}, err
	}
	var cfg MigrateConfig
	if err := env.ParseWithOptions(&cfg, env.Options{Environment: vars}); err != nil {
		return MigrateConfig{}, fmt.Errorf("parse environment: %w", err)
	}
	var errs []error
	if cfg.Env != EnvDevelopment && cfg.Env != EnvProduction {
		errs = append(errs, fmt.Errorf("APP_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, cfg.Env))
	}
	if _, err := ParseLogLevel(cfg.LogLevel); err != nil {
		errs = append(errs, err)
	}
	if err := validatePostgresURL(cfg.DatabaseURL, cfg.IsProduction()); err != nil {
		errs = append(errs, fmt.Errorf("MIGRATE_DATABASE_URL: %w", err))
	}
	if err := errors.Join(errs...); err != nil {
		return MigrateConfig{}, err
	}
	return cfg, nil
}

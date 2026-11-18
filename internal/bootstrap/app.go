// Package bootstrap is the composition root: the one place that knows about
// every module and wires them together with explicit constructors. There is no
// dependency-injection framework; reading this package shows exactly what runs.
//
// Only cmd/ imports bootstrap. When a module is added, its constructor call and
// route registration are added here, nowhere else.
package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/health"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/lifecycle"
	"example.com/go-backend/internal/platform/pg"
	"example.com/go-backend/migrations"
)

const (
	maxBodyBytes  = 1 << 20 // 1 MiB; raise per route when an endpoint needs more
	readyzTimeout = time.Second
)

// App is the assembled process.
type App struct {
	cfg     config.Config
	log     *slog.Logger
	health  *health.Handler
	handler http.Handler
}

// New wires the application. The pool is created by the caller so tests can
// supply a cloned database.
func New(cfg config.Config, log *slog.Logger, pool *pgxpool.Pool) *App {
	hh := health.New(log, readyzTimeout)
	hh.Add("database", func(ctx context.Context) error { return pool.Ping(ctx) })
	hh.Add("migrations", func(ctx context.Context) error {
		return pg.MigrationsCurrent(ctx, pool, migrations.FS)
	})

	resp := httpx.NewResponder(log)
	mux := http.NewServeMux()
	hh.Register(mux)
	// Module routes are registered here as modules are added, for example:
	//   gen.HandlerFromMux(gen.NewStrictHandler(api, nil), mux)
	mux.HandleFunc("/", resp.NotFound) // lowest-priority pattern: anything unmatched

	handler := httpx.Chain(mux,
		httpx.RequestIDMiddleware(),
		httpx.AccessLog(log),
		httpx.Recover(log, resp),
		httpx.SecurityHeaders(),
		httpx.MaxBody(maxBodyBytes),
	)

	return &App{cfg: cfg, log: log, health: hh, handler: handler}
}

// Handler returns the root HTTP handler (used by end-to-end tests).
func (a *App) Handler() http.Handler { return a.handler }

// Run starts the configured components and blocks until ctx is cancelled or a
// component fails, then shuts down in order: unready, drain, stop.
func (a *App) Run(ctx context.Context) error {
	var services []lifecycle.Service
	if a.cfg.RunsAPI() {
		srv := httpx.NewServer(a.cfg.HTTPAddr, a.handler, a.log)
		services = append(services, lifecycle.HTTPServer("http", srv))
	}
	if a.cfg.RunsWorkers() {
		// The job runner is added here when jobs land (docs/extending.md).
		a.log.InfoContext(ctx, "no background workers configured")
	}
	if len(services) == 0 {
		return errors.New("nothing to run for APP_ROLE=" + string(a.cfg.Role))
	}

	a.log.InfoContext(ctx, "starting", "config", a.cfg)
	return lifecycle.Run(ctx, lifecycle.Options{
		Log:        a.log,
		Grace:      a.cfg.ShutdownGrace,
		Drain:      a.health.SetDraining,
		DrainDelay: a.cfg.DrainDelay,
	}, services...)
}

// Migrate applies pending database migrations as the schema owner.
func Migrate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	log.InfoContext(ctx, "applying migrations")
	if err := pg.Migrate(ctx, cfg.MigrateDatabaseURL, migrations.FS); err != nil {
		return err
	}
	log.InfoContext(ctx, "migrations applied")
	return nil
}

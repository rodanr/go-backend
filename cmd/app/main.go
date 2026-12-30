// Command app is the server binary.
//
//	app serve        run the HTTP API and/or workers according to APP_ROLE (default)
//	app migrate      apply database migrations as the schema owner, then exit
//	app admin ...    operator commands: invite, create-user, revoke-sessions (see `app admin`)
//	app healthcheck  probe /livez on this instance; exit 0 if healthy (for container HEALTHCHECK)
//	app version      print the build version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"example.com/go-backend/internal/bootstrap"
	infraotel "example.com/go-backend/internal/infra/otel"
	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/logging"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	// After the first signal, stop intercepting: a second Ctrl-C (or SIGTERM)
	// then terminates the process even if graceful shutdown is stuck.
	go func() {
		<-ctx.Done()
		stop()
	}()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}

	var err error
	switch cmd {
	case "serve":
		err = serve(ctx, stderr)
	case "migrate":
		err = migrate(ctx, stderr)
	case "admin":
		err = admin(ctx, args[1:], os.Stdin, stdout, stderr)
	case "healthcheck":
		err = healthcheck(ctx)
	case "version":
		_, err = fmt.Fprintln(stdout, version)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\nusage: app [serve|migrate|admin|healthcheck|version]\n", cmd)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", cmd, err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, stderr io.Writer) error {
	infraotel.Setup(nil)

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log, err := newLogger(cfg.LogLevel, cfg.IsProduction(), stderr)
	if err != nil {
		return err
	}

	opts := postgres.DefaultPoolOptions()
	opts.MaxConns = int32(cfg.DBMaxConns) //nolint:gosec // validated: a small positive count
	pool, err := postgres.Connect(ctx, cfg.DatabaseURL, opts)
	if err != nil {
		return err
	}
	defer pool.Close()

	// Workers listen for notifications, which needs a session-mode connection. If
	// DATABASE_URL points at a transaction pooler, DATABASE_DIRECT_URL differs and
	// the job runner gets its own pool.
	var appOpts []bootstrap.Option
	if cfg.RunsWorkers() && cfg.DatabaseDirectURL != cfg.DatabaseURL {
		direct, err := postgres.Connect(ctx, cfg.DatabaseDirectURL, postgres.PoolOptions{MaxConns: int32(cfg.JobWorkers) + 2, MaxConnLifetime: opts.MaxConnLifetime, MaxConnIdleTime: opts.MaxConnIdleTime}) //nolint:gosec // JobWorkers is a small validated count
		if err != nil {
			return err
		}
		defer direct.Close()
		appOpts = append(appOpts, bootstrap.WithJobsPool(direct))
	}

	app, err := bootstrap.New(cfg, log, pool, appOpts...)
	if err != nil {
		return err
	}
	return app.Run(ctx)
}

func migrate(ctx context.Context, stderr io.Writer) error {
	cfg, err := config.LoadMigrate()
	if err != nil {
		return err
	}
	log, err := newLogger(cfg.LogLevel, cfg.IsProduction(), stderr)
	if err != nil {
		return err
	}
	return bootstrap.Migrate(ctx, cfg.DatabaseURL, log)
}

// healthcheck needs no database settings, so it reads only HTTP_ADDR.
func healthcheck(ctx context.Context) error {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/livez", nil) //nolint:gosec // G704: addr is the operator-controlled HTTP_ADDR, probing our own listener
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req) //nolint:gosec // G704: request targets our own listener
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errors.New("livez returned " + resp.Status)
	}
	return nil
}

func newLogger(levelName string, json bool, w io.Writer) (*slog.Logger, error) {
	level, err := config.ParseLogLevel(levelName)
	if err != nil {
		return nil, err
	}
	base := logging.New(w, logging.Options{Level: level, JSON: json})
	return slog.New(infraotel.LogHandler(base.Handler())), nil
}

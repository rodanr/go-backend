// Package bootstrap is the composition root: the one place that knows about
// every feature and wires them together with explicit constructors. There is no
// dependency-injection framework; reading this package shows exactly what runs.
//
// Only cmd/ imports bootstrap. When a feature is added, its constructor call and
// route registration are added here, nowhere else.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/db/migrations"
	identityhttp "example.com/go-backend/internal/features/identity/ports/httpapi"
	noteshttp "example.com/go-backend/internal/features/notes/ports/httpapi"
	"example.com/go-backend/internal/gen/api"
	infraotel "example.com/go-backend/internal/infra/otel"
	"example.com/go-backend/internal/infra/postgres"
	pgidempotency "example.com/go-backend/internal/infra/postgres/idempotency"
	pgratelimit "example.com/go-backend/internal/infra/postgres/ratelimit"
	pgwebhook "example.com/go-backend/internal/infra/postgres/webhook"
	"example.com/go-backend/internal/infra/river"
	"example.com/go-backend/internal/infra/smtp"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/health"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/idempotency"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/lifecycle"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/metrics"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/resilience"
	"example.com/go-backend/internal/platform/tx"
	"example.com/go-backend/internal/platform/webhook"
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
	// probes serves only /livez and /readyz: what a worker-only process listens
	// on, so the image health check and orchestrators can probe every role.
	probes http.Handler
	// metrics serves /metrics on its own listener (METRICS_ADDR), if configured.
	metrics http.Handler
	admin   *Admin
	runner  *river.Runner
}

// Option customises New. Production wiring uses the defaults; tests and
// features added later inject their own.
type Option func(*options)

type options struct {
	authn     authctx.Authenticator
	publisher events.Publisher
	clock     clock.Clock
	sender    mail.Sender
	jobsPool  *pgxpool.Pool
	jobPoll   time.Duration
	webhooks  *webhook.Registry
}

// WithWebhooks accepts provider webhooks at POST /webhooks/<provider> for every
// provider in reg, and registers their processing jobs. None are accepted by
// default: a project adds providers (see docs/extending.md).
func WithWebhooks(reg *webhook.Registry) Option { return func(o *options) { o.webhooks = reg } }

// WithSender sets the email delivery adapter (tests use a fake).
func WithSender(s mail.Sender) Option { return func(o *options) { o.sender = s } }

// WithJobsPool sets the session-mode pool the job runner uses. River listens for
// notifications, which does not work through a transaction pooler, so a process
// whose DATABASE_URL points at one passes a direct pool here.
func WithJobsPool(p *pgxpool.Pool) Option { return func(o *options) { o.jobsPool = p } }

// WithJobPollInterval shortens how often idle workers poll (tests).
func WithJobPollInterval(d time.Duration) Option { return func(o *options) { o.jobPoll = d } }

// WithAuthenticator sets how bearer tokens become principals. The default
// rejects every token until the identity feature is wired.
func WithAuthenticator(a authctx.Authenticator) Option { return func(o *options) { o.authn = a } }

// WithPublisher sets the event outbox. The default discards events until the job
// runner is wired.
func WithPublisher(p events.Publisher) Option { return func(o *options) { o.publisher = p } }

// WithClock sets the time source (tests).
func WithClock(c clock.Clock) Option { return func(o *options) { o.clock = c } }

// deps are the shared pieces every feature's wiring needs.
type deps struct {
	cfg       config.Config
	log       *slog.Logger
	pool      *pgxpool.Pool
	publisher events.Publisher
	clock     clock.Clock
	limiter   ratelimit.Limiter
	jobClient jobs.Enqueuer
	txMgr     tx.Manager
	cqrs      cqrs.Decorators
	evReg     *events.Registry
	jobReg    *jobs.Registry
}

// apiHandlers composes every feature's handlers into the one type that must
// implement the generated interface. A missing operation is a compile error, not
// a runtime 404: that is the point of generating the interface from the spec.
type apiHandlers struct {
	*identityAPI
	*notesAPI
}

// Aliases give each embedded handler a distinct field name (both packages call
// their type Handler).
type (
	identityAPI = identityhttp.Handler
	notesAPI    = noteshttp.Handler
)

var _ api.StrictServerInterface = apiHandlers{}

// New wires the application. The pool is created by the caller so tests can
// supply a cloned database.
func New(cfg config.Config, log *slog.Logger, pool *pgxpool.Pool, opts ...Option) (*App, error) {
	o := options{clock: clock.System{}}
	for _, opt := range opts {
		opt(&o)
	}

	registry, httpMetrics, cqrsMetrics, hh := buildObservability(log, pool, o.clock)
	resp := httpx.NewResponder(log)

	// Background plumbing: job client is bound when the River runner is built below.
	evReg := events.NewRegistry()
	jobReg := jobs.NewRegistry()
	jobClient := river.NewClient()
	txMgr := postgres.NewTxManager(pool)
	webhookStore := pgwebhook.New(pool)
	if o.publisher == nil {
		o.publisher = events.NewOutbox(evReg, jobClient)
	}
	if o.sender == nil {
		o.sender = newSender(cfg, log, o.clock)
	}
	if o.jobsPool == nil {
		o.jobsPool = pool
	}

	// Shared Postgres capability stores and their cleanup jobs.
	limiter := pgratelimit.New(pool, o.clock)
	pgratelimit.RegisterJobs(jobReg, pool, o.clock)
	idempotencyStore := pgidempotency.New(pool)
	pgidempotency.RegisterJobs(jobReg, idempotencyStore, o.clock)

	// Features: one wire_<feature>.go each, called here explicitly.
	d := deps{
		cfg: cfg, log: log, pool: pool, publisher: o.publisher, clock: o.clock,
		limiter: limiter, jobClient: jobClient, txMgr: txMgr,
		cqrs:  cqrs.Decorators{Log: log, Metrics: cqrsMetrics, Tracer: infraotel.NewTracer(nil, "app"), Clock: o.clock},
		evReg: evReg, jobReg: jobReg,
	}
	identityCmds, identityAuthn, identityHandler := wireIdentity(d)
	if o.authn == nil {
		o.authn = identityAuthn
	}
	handlers := apiHandlers{identityAPI: identityHandler, notesAPI: wireNotes(d)}

	// Register platform workers and build the River runner.
	events.RegisterWorker(jobReg, evReg)
	mail.RegisterWorker(jobReg, o.sender)
	if o.webhooks != nil {
		o.webhooks.RegisterJobs(jobReg, webhookStore, log)
	}
	workers := 0
	if cfg.RunsWorkers() {
		workers = cfg.JobWorkers
	}
	runner, err := river.New(o.jobsPool, jobClient, jobReg, river.Config{Log: log, Workers: workers, PollInterval: o.jobPoll})
	if err != nil {
		return nil, err
	}

	handler, err := buildHTTP(cfg, log, handlers, o, hh, resp, httpMetrics, limiter, idempotencyStore, txMgr, webhookStore, jobClient)
	if err != nil {
		return nil, err
	}
	probes := buildProbes(cfg, log, hh, resp, httpMetrics)

	return &App{
		cfg:     cfg,
		log:     log,
		health:  hh,
		handler: handler,
		probes:  probes,
		metrics: registry.Handler(),
		admin:   &Admin{identity: identityCmds, jobs: river.NewInspector(pool)},
		runner:  runner,
	}, nil
}

func buildObservability(log *slog.Logger, pool *pgxpool.Pool, clk clock.Clock) (*metrics.Registry, *metrics.HTTP, *metrics.CQRS, *health.Handler) {
	httpMetrics := metrics.NewHTTP()
	cqrsMetrics := metrics.NewCQRS()
	registry := metrics.NewRegistry()
	registry.Register(httpMetrics)
	registry.Register(cqrsMetrics)
	registry.Register(metrics.NewRuntime(clk.Now()))
	registry.Register(postgres.NewPoolMetrics(pool))
	registry.Register(river.NewJobsMetrics(pool, clk))

	hh := health.New(log, readyzTimeout)
	hh.Add("database", func(ctx context.Context) error { return pool.Ping(ctx) })
	hh.Add("migrations", func(ctx context.Context) error {
		return postgres.MigrationsCurrent(ctx, pool, migrations.FS)
	})
	return registry, httpMetrics, cqrsMetrics, hh
}

func buildHTTP(
	cfg config.Config, log *slog.Logger, handlers apiHandlers, o options,
	hh *health.Handler, resp *httpx.Responder, httpMetrics *metrics.HTTP,
	limiter ratelimit.Limiter, idempotencyStore idempotency.Store,
	txMgr tx.Manager, webhookStore webhook.Store, jobClient jobs.Enqueuer,
) (http.Handler, error) {
	spec, err := api.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load embedded OpenAPI spec: %w", err)
	}

	// Generated routes live on their own mux so contract validation, auth, and
	// idempotency wrap exactly /v1/, never /livez, /readyz, or webhooks.
	apiMux := http.NewServeMux()
	api.HandlerWithOptions(
		api.NewStrictHandlerWithOptions(handlers, nil, api.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  resp.RequestDecodeError,
			ResponseErrorHandlerFunc: resp.Error,
		}),
		api.StdHTTPServerOptions{
			BaseRouter: apiMux,
			ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
				log.DebugContext(r.Context(), "request parameter rejected", "error", err)
				resp.Status(w, r, http.StatusBadRequest, errs.CodeInvalidRequest, "a path or query parameter is invalid")
			},
		},
	)
	apiMux.HandleFunc("/", resp.NotFound)

	trust := httpx.ProxyTrust{Header: cfg.TrustedProxyHeader, Hops: cfg.TrustedProxyHops}
	idempotentRoutes := httpx.IdempotentRoutesFromSpec(spec)
	idempotentAPI := httpx.Idempotency(idempotencyStore, o.clock, cfg.RequestTimeout+30*time.Second, idempotentRoutes, resp)(apiMux)
	tieredLimiter := ratelimit.NewTiered(ratelimit.NewMemory(o.clock), limiter)

	mux := http.NewServeMux()
	hh.Register(mux)
	mux.Handle("/v1/", httpx.Chain(idempotentAPI,
		httpx.RouteFrom(apiMux),
		httpx.Timeout(cfg.RequestTimeout),
		httpx.OnPrefix("/v1/auth/", httpx.RateLimit(tieredLimiter, "auth", cfg.AuthRateLimit, time.Minute, trust, resp)),
		httpx.RateLimit(tieredLimiter, "api", cfg.APIRateLimit, time.Minute, trust, resp),
		authctx.Middleware(),
		httpx.ValidateAndAuthenticate(spec, o.authn, resp),
	))
	if o.webhooks != nil {
		hooks := http.NewServeMux()
		o.webhooks.Mount(hooks, txMgr, webhookStore, jobClient, resp, log)
		hooks.HandleFunc("/", resp.NotFound)
		mux.Handle("/webhooks/", httpx.Chain(hooks, httpx.RouteFrom(hooks), httpx.Timeout(cfg.RequestTimeout)))
	}
	if !cfg.IsProduction() {
		if rawSpec, err := spec.MarshalJSON(); err == nil {
			mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = w.Write(rawSpec)
			})
		}
	}
	mux.HandleFunc("/", resp.NotFound)

	return httpx.Chain(mux,
		httpx.RequestIDMiddleware(),
		infraotel.HTTPMiddleware("http"),
		httpx.AccessLog(log, httpMetrics),
		httpx.Recover(log, resp),
		httpx.SecurityHeaders(cfg.IsProduction()),
		httpx.MaxBody(maxBodyBytes),
	), nil
}

func buildProbes(cfg config.Config, log *slog.Logger, hh *health.Handler, resp *httpx.Responder, httpMetrics *metrics.HTTP) http.Handler {
	probeMux := http.NewServeMux()
	hh.Register(probeMux)
	probeMux.HandleFunc("/", resp.NotFound)
	return httpx.Chain(probeMux,
		httpx.RequestIDMiddleware(),
		httpx.AccessLog(log, httpMetrics),
		httpx.Recover(log, resp),
		httpx.SecurityHeaders(cfg.IsProduction()),
	)
}

func newSender(cfg config.Config, log *slog.Logger, clk clock.Clock) mail.Sender {
	switch {
	case cfg.SMTPAddr != "":
		breaker := resilience.NewCircuitBreaker(resilience.CircuitBreakerConfig{}, clk)
		return smtp.New(smtp.Config{
			Addr: cfg.SMTPAddr, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword,
			From: cfg.SMTPFrom, RequireTLS: cfg.SMTPRequireTLS, Breaker: breaker,
		}, clk)
	case !cfg.IsProduction():
		return devSender{log: log}
	default:
		return unconfiguredSender{}
	}
}

type devSender struct{ log *slog.Logger }

func (s devSender) Send(ctx context.Context, m mail.Message) error {
	s.log.InfoContext(ctx, "email (development only, not sent)", "to", m.To, "subject", m.Subject, "text", m.Text)
	return nil
}

var errNoSMTP = errors.New("SMTP is not configured: set SMTP_ADDR and SMTP_FROM")

type unconfiguredSender struct{}

func (unconfiguredSender) Send(context.Context, mail.Message) error { return errNoSMTP }

// Jobs returns the background job runner as a lifecycle service, for tests that
// need workers without running the whole process.
func (a *App) Jobs() lifecycle.Service { return a.runner.Service() }

// Admin returns operator-level actions (invitations, account creation, session
// revocation) for the `app admin` command and for tests.
func (a *App) Admin() *Admin { return a.admin }

// Handler returns the root HTTP handler (used by end-to-end tests).
func (a *App) Handler() http.Handler { return a.handler }

// Metrics returns the handler that serves /metrics (used by tests; Run serves it
// on METRICS_ADDR).
func (a *App) Metrics() http.Handler { return a.metrics }

// Probes returns the handler a worker-only process serves: the health probes and
// nothing else.
func (a *App) Probes() http.Handler { return a.probes }

// Run starts the configured components and blocks until ctx is cancelled or a
// component fails, then shuts down in order: unready, drain, stop.
func (a *App) Run(ctx context.Context) error {
	// Services stop in reverse order, so list the background workers first: on
	// shutdown the HTTP server drains first, while workers can still finish the
	// jobs those requests enqueued, and the workers stop last.
	var services []lifecycle.Service
	if a.cfg.MetricsAddr != "" {
		// Started first, so it stops last: the metrics of a draining instance stay visible.
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", a.metrics)
		if a.cfg.DebugPprof {
			mux.HandleFunc("/debug/pprof/", pprof.Index)
			mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
			mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
			mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
			mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		}
		metricsSvc := lifecycle.HTTPServer("metrics", httpx.NewServer(a.cfg.MetricsAddr, mux, a.log))
		metricsSvc.StopBudget = 2 * time.Second
		services = append(services, metricsSvc)
	}
	if a.cfg.RunsWorkers() {
		services = append(services, a.runner.Service())
	}
	if a.cfg.RunsAPI() {
		srv := httpx.NewServer(a.cfg.HTTPAddr, a.handler, a.log)
		httpSvc := lifecycle.HTTPServer("http", srv)
		httpSvc.StopBudget = a.cfg.RequestTimeout
		services = append(services, httpSvc)
	} else {
		srv := httpx.NewServer(a.cfg.HTTPAddr, a.probes, a.log)
		probeSvc := lifecycle.HTTPServer("probes", srv)
		probeSvc.StopBudget = 2 * time.Second
		services = append(services, probeSvc)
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
func Migrate(ctx context.Context, schemaOwnerURL string, log *slog.Logger) error {
	log.InfoContext(ctx, "applying migrations")
	if err := postgres.Migrate(ctx, schemaOwnerURL, migrations.FS); err != nil {
		return err
	}
	log.InfoContext(ctx, "migrations applied")
	return nil
}

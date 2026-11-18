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
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/gen/api"
	identityapp "example.com/go-backend/internal/identity/app"
	identityhttp "example.com/go-backend/internal/identity/httpapi"
	identitypg "example.com/go-backend/internal/identity/postgres"
	notesapp "example.com/go-backend/internal/notes/app"
	noteshttp "example.com/go-backend/internal/notes/httpapi"
	notespg "example.com/go-backend/internal/notes/postgres"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/health"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/lifecycle"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/password"
	"example.com/go-backend/internal/platform/pg"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/webhook"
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
	admin   *Admin
	runner  *jobs.Runner
}

// Option customises New. Production wiring uses the defaults; tests and
// modules added later inject their own.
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
// rejects every token until the identity module is wired.
func WithAuthenticator(a authctx.Authenticator) Option { return func(o *options) { o.authn = a } }

// WithPublisher sets the event outbox. The default discards events until the job
// runner is wired.
func WithPublisher(p events.Publisher) Option { return func(o *options) { o.publisher = p } }

// WithClock sets the time source (tests).
func WithClock(c clock.Clock) Option { return func(o *options) { o.clock = c } }

// apiHandlers composes every module's handlers into the one type that must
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

	hh := health.New(log, readyzTimeout)
	hh.Add("database", func(ctx context.Context) error { return pool.Ping(ctx) })
	hh.Add("migrations", func(ctx context.Context) error {
		return pg.MigrationsCurrent(ctx, pool, migrations.FS)
	})

	resp := httpx.NewResponder(log)

	// Background plumbing. The job client is created unbound and bound when the
	// runner is built below, because stores (which publish events) and the mail
	// queue must exist before the workers that depend on them are registered.
	evReg := events.NewRegistry()
	jobReg := jobs.NewRegistry()
	jobClient := jobs.NewClient()
	if o.publisher == nil {
		o.publisher = events.NewOutbox(evReg, jobClient)
	}
	if o.sender == nil {
		o.sender = newSender(cfg, log, o.clock)
	}
	if o.jobsPool == nil {
		o.jobsPool = pool
	}

	// One limiter, shared by every instance through Postgres.
	limiter := ratelimit.NewPostgres(pool, o.clock)
	ratelimit.RegisterJobs(jobReg, pool, o.clock)

	// Modules: construct each one here, explicitly.
	identityCfg := identityapp.DefaultConfig()
	identityCfg.OpenSignup = cfg.SignupMode == config.SignupOpen
	identitySvc := identityapp.NewService(
		identitypg.NewStore(pool, o.publisher),
		// At most min(4, CPUs) concurrent hashes bounds memory on small hosts.
		password.NewHasher(password.Default(), min(4, runtime.NumCPU())),
		identityMailer{q: mail.NewQueue(jobClient)}, limiter, jobClient, o.clock, log, identityCfg,
	)
	identitySvc.RegisterSubscribers(evReg)
	identitySvc.RegisterJobs(jobReg)
	if o.authn == nil {
		o.authn = identitySvc // bearer tokens are resolved by the identity module
	}

	notesSvc := notesapp.NewService(notespg.NewStore(pool, o.publisher), o.clock)
	handlers := apiHandlers{identityAPI: identityhttp.New(identitySvc), notesAPI: noteshttp.New(notesSvc)}

	events.RegisterWorker(jobReg, evReg)
	mail.RegisterWorker(jobReg, o.sender)
	if o.webhooks != nil {
		o.webhooks.RegisterJobs(jobReg, pool, log)
	}
	workers := 0
	if cfg.RunsWorkers() {
		workers = cfg.JobWorkers
	}
	runner, err := jobs.New(o.jobsPool, jobClient, jobReg, jobs.Config{Log: log, Workers: workers, PollInterval: o.jobPoll})
	if err != nil {
		return nil, err
	}

	spec, err := api.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load embedded OpenAPI spec: %w", err)
	}

	// The generated routes live on their own mux so the contract validator and
	// authentication wrap exactly the API, never /livez, /readyz or webhooks.
	apiMux := http.NewServeMux()
	api.HandlerWithOptions(
		api.NewStrictHandlerWithOptions(handlers, nil, api.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  resp.RequestDecodeError,
			ResponseErrorHandlerFunc: resp.Error,
		}),
		api.StdHTTPServerOptions{
			BaseRouter: apiMux,
			ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
				resp.Status(w, r, http.StatusBadRequest, errs.CodeInvalidRequest, err.Error())
			},
		},
	)
	apiMux.HandleFunc("/", resp.NotFound)

	mux := http.NewServeMux()
	hh.Register(mux)
	mux.Handle("/v1/", httpx.Chain(apiMux,
		// Cheapest check first: throttle credential endpoints per client IP.
		httpx.OnPrefix("/v1/auth/", httpx.RateLimit(limiter, "auth", cfg.AuthRateLimit, time.Minute, cfg.TrustedProxyHeader, resp)),
		authctx.Middleware(), // outermost: installs the principal holder
		httpx.ValidateAndAuthenticate(spec, o.authn, resp), // security first, then the contract
	))
	if o.webhooks != nil {
		// Outside the OpenAPI contract: signatures are verified over the raw body.
		o.webhooks.Mount(mux, pool, jobClient, resp, log)
	}
	mux.HandleFunc("/", resp.NotFound) // lowest priority: anything unmatched

	handler := httpx.Chain(mux,
		httpx.RequestIDMiddleware(),
		httpx.AccessLog(log),
		httpx.Recover(log, resp),
		httpx.SecurityHeaders(),
		httpx.MaxBody(maxBodyBytes),
	)

	return &App{cfg: cfg, log: log, health: hh, handler: handler, admin: &Admin{svc: identitySvc}, runner: runner}, nil
}

// Jobs returns the background job runner as a lifecycle service, for tests that
// need workers without running the whole process.
func (a *App) Jobs() lifecycle.Service { return a.runner.Service() }

// Admin returns operator-level actions (invitations, account creation, session
// revocation) for the `app admin` command and for tests.
func (a *App) Admin() *Admin { return a.admin }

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
		services = append(services, a.runner.Service())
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

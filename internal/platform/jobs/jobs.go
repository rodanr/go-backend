// Package jobs is the background-job layer: a thin wrapper around River (a
// Postgres-backed queue) so no feature imports River directly.
//
// Jobs live in the same database as business data, so a job can be inserted in
// the transaction that makes it necessary (the transactional outbox): it exists
// if and only if that transaction commits.
//
// Wiring order matters. Workers are registered on a Registry first, then New
// builds the runner. Components that must enqueue jobs but are constructed before
// the runner (stores that publish events, the mail queue) hold a Client that is
// bound once the runner exists; see Client.Bind.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"example.com/go-backend/internal/platform/lifecycle"
)

// Args is the payload of a job. Kind must be unique and stable: it is stored in
// the database and selects the worker. Prefer ids over data; the exceptions
// (event envelopes, rendered emails) are documented where they are used.
type Args interface {
	Kind() string
}

// Worker processes one kind of job. Work must be idempotent: a job can run more
// than once (retries, crashes). Returning an error retries with backoff; wrap it
// with Cancel to stop retrying.
type Worker[A Args] interface {
	Work(ctx context.Context, args A) error
}

// Registry collects workers and periodic jobs before the runner is built.
type Registry struct {
	workers  *river.Workers
	periodic []*river.PeriodicJob
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry { return &Registry{workers: river.NewWorkers()} }

type adapter[A Args] struct {
	river.WorkerDefaults[A]
	w Worker[A]
}

func (a *adapter[A]) Work(ctx context.Context, job *river.Job[A]) error {
	return a.w.Work(ctx, job.Args)
}

// Register adds a worker for jobs of type A.
func Register[A Args](r *Registry, w Worker[A]) {
	river.AddWorker(r.workers, &adapter[A]{w: w})
}

// RegisterPeriodic enqueues a job of type A every interval (and once at startup),
// for housekeeping such as deleting expired tokens.
func RegisterPeriodic[A Args](r *Registry, every time.Duration, args func() A) {
	r.periodic = append(r.periodic, river.NewPeriodicJob(
		river.PeriodicInterval(every),
		func() (river.JobArgs, *river.InsertOpts) { return args(), nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	))
}

// Cancel marks err as permanent: the job is not retried.
func Cancel(err error) error { return river.JobCancel(err) }

// InsertOpts tune one inserted job.
type InsertOpts struct {
	// UniqueByArgs makes inserting identical args a no-op while a matching job is
	// pending, which is how events are delivered at most once per subscriber.
	UniqueByArgs bool
	// MaxAttempts overrides the default retry budget (0 = default).
	MaxAttempts int
}

func (o *InsertOpts) river() *river.InsertOpts {
	if o == nil {
		return nil
	}
	ro := &river.InsertOpts{MaxAttempts: o.MaxAttempts}
	if o.UniqueByArgs {
		ro.UniqueOpts = river.UniqueOpts{ByArgs: true}
	}
	return ro
}

// ErrNotBound is returned when a Client is used before the runner exists.
var ErrNotBound = errors.New("jobs: client used before the job runner was built")

// Client inserts jobs. It starts unbound so it can be handed to components that
// are constructed before the runner; New binds it.
type Client struct {
	rc *river.Client[pgx.Tx]
}

// NewClient returns an unbound Client.
func NewClient() *Client { return &Client{} }

// InsertTx inserts a job inside tx: it exists only if tx commits.
func (c *Client) InsertTx(ctx context.Context, tx pgx.Tx, args Args, opts *InsertOpts) error {
	if c.rc == nil {
		return ErrNotBound
	}
	if _, err := c.rc.InsertTx(ctx, tx, args, opts.river()); err != nil {
		return fmt.Errorf("insert %s job: %w", args.Kind(), err)
	}
	return nil
}

// Insert inserts a job in its own transaction.
func (c *Client) Insert(ctx context.Context, args Args, opts *InsertOpts) error {
	if c.rc == nil {
		return ErrNotBound
	}
	if _, err := c.rc.Insert(ctx, args, opts.river()); err != nil {
		return fmt.Errorf("insert %s job: %w", args.Kind(), err)
	}
	return nil
}

// Config configures the runner.
type Config struct {
	Log *slog.Logger
	// Workers is the maximum number of jobs processed concurrently by this
	// process. Zero builds an insert-only runner (the API role): it can enqueue
	// jobs but never executes them.
	Workers int
	// PollInterval is how often idle workers look for work when no notification
	// arrives. Zero uses River's default; tests lower it.
	PollInterval time.Duration
}

// Runner executes jobs.
type Runner struct {
	rc      *river.Client[pgx.Tx]
	working bool
}

// New builds the runner over pool and binds client to it. pool must be a
// session-mode connection when Workers > 0 (River listens for notifications).
func New(pool *pgxpool.Pool, client *Client, reg *Registry, cfg Config) (*Runner, error) {
	rc := &river.Config{
		Logger: cfg.Log,
		// Completed jobs carry rendered emails and event envelopes: keep them only
		// as long as debugging needs, then let River delete them.
		CompletedJobRetentionPeriod: time.Hour,
		DiscardedJobRetentionPeriod: 24 * time.Hour,
		CancelledJobRetentionPeriod: 24 * time.Hour,
		// River's nightly REINDEX CONCURRENTLY needs table ownership, which the
		// runtime role deliberately lacks; it would fail every night. An empty,
		// non-nil list disables it. Reindex out of band as the schema owner if
		// bloat ever matters.
		ReindexerIndexNames: []string{},
	}
	if cfg.Workers > 0 {
		rc.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.Workers}}
		rc.Workers = reg.workers
		rc.PeriodicJobs = reg.periodic
		rc.FetchPollInterval = cfg.PollInterval
	}

	c, err := river.NewClient(riverpgxv5.New(pool), rc)
	if err != nil {
		return nil, fmt.Errorf("create job client: %w", err)
	}
	client.rc = c
	return &Runner{rc: c, working: cfg.Workers > 0}, nil
}

// Working reports whether this runner executes jobs.
func (r *Runner) Working() bool { return r.working }

// Service adapts the runner to the process lifecycle. Stopping waits for running
// jobs to finish within the grace period, then cancels what is left (their jobs
// are retried by the next process).
func (r *Runner) Service() lifecycle.Service {
	return lifecycle.Service{
		Name: "jobs",
		Start: func(ctx context.Context) error {
			// River cancels every running job when the context passed to Start is
			// cancelled (River v0.51: an abrupt stop, same as StopAndCancel). ctx is
			// the process signal context, so passing it directly would kill jobs the
			// moment SIGTERM arrives and make the graceful Stop below pointless.
			// Detach it: jobs finish during Stop, within the shutdown grace period.
			if err := r.rc.Start(context.WithoutCancel(ctx)); err != nil {
				return fmt.Errorf("start job runner: %w", err)
			}
			<-ctx.Done()
			return nil
		},
		Stop: func(ctx context.Context) error {
			if err := r.rc.Stop(ctx); err != nil {
				if cancelErr := r.rc.StopAndCancel(context.WithoutCancel(ctx)); cancelErr != nil {
					return errors.Join(err, cancelErr)
				}
			}
			return nil
		},
	}
}

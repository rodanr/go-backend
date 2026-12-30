// Package river implements the platform/jobs ports (Enqueuer, Runner,
// Inspector/DLQ) and queue metrics over River backed by PostgreSQL.
package river

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"

	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/lifecycle"
	"example.com/go-backend/internal/platform/logging"
	"example.com/go-backend/internal/platform/tx"
)

type dynamicArgs struct{ kind string }

func (a dynamicArgs) Kind() string                { return a.kind }
func (a *dynamicArgs) UnmarshalJSON([]byte) error { return nil }

type dynamicWorker struct {
	river.WorkerDefaults[dynamicArgs]
	work func(ctx context.Context, raw []byte) error
}

func (w *dynamicWorker) Work(ctx context.Context, job *river.Job[dynamicArgs]) error {
	var meta map[string]string
	if json.Unmarshal(job.Metadata, &meta) == nil && len(meta) > 0 {
		if id := meta["request_id"]; id != "" {
			ctx = logging.With(ctx, slog.String("request_id", id))
		}
		ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(meta))
	}
	ctx, span := otel.Tracer("river").Start(ctx, "job."+job.Kind)
	span.SetAttributes(
		attribute.String("job.kind", job.Kind),
		attribute.String("job.queue", job.Queue),
		attribute.Int("job.attempt", int(job.Attempt)),
	)
	defer span.End()

	err := w.work(ctx, job.EncodedArgs)
	if err != nil {
		span.RecordError(err)
		if jobs.IsCancelled(err) {
			return river.JobCancel(err)
		}
	}
	return err
}

func toRiverOpts(ctx context.Context, o *jobs.InsertOpts) *river.InsertOpts {
	ro := &river.InsertOpts{}
	if o != nil {
		ro.Queue = o.Queue
		ro.MaxAttempts = o.MaxAttempts
		if o.UniqueByArgs {
			ro.UniqueOpts = river.UniqueOpts{ByArgs: true}
		}
	}
	meta := map[string]string{}
	if id, ok := logging.Attr(ctx, "request_id"); ok {
		meta["request_id"] = id
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.MapCarrier(meta))
	if len(meta) > 0 {
		if b, err := json.Marshal(meta); err == nil {
			ro.Metadata = b
		}
	}
	return ro
}

// Client implements jobs.Enqueuer over River. It starts unbound so components
// constructed before the runner can hold it; New binds it.
type Client struct {
	rc *river.Client[pgx.Tx]
}

var _ jobs.Enqueuer = (*Client)(nil)

// NewClient returns an unbound Client.
func NewClient() *Client { return &Client{} }

// Enqueue implements jobs.Enqueuer: joins an active ctx tx if present, or
// inserts in its own transaction.
func (c *Client) Enqueue(ctx context.Context, args jobs.Args, opts *jobs.InsertOpts) error {
	if c.rc == nil {
		return jobs.ErrNotBound
	}
	if t, ok := postgres.TxFromContext(ctx); ok {
		if _, err := c.rc.InsertTx(ctx, t, args, toRiverOpts(ctx, opts)); err != nil {
			return fmt.Errorf("insert %s job: %w", args.Kind(), err)
		}
		return nil
	}
	if _, err := c.rc.Insert(ctx, args, toRiverOpts(ctx, opts)); err != nil {
		return fmt.Errorf("insert %s job: %w", args.Kind(), err)
	}
	return nil
}

// EnqueueTx implements jobs.Enqueuer: strictly requires an active pgx.Tx in ctx
// (failing closed with tx.ErrNoActiveTransaction otherwise).
func (c *Client) EnqueueTx(ctx context.Context, args jobs.Args, opts *jobs.InsertOpts) error {
	if c.rc == nil {
		return jobs.ErrNotBound
	}
	t, ok := postgres.TxFromContext(ctx)
	if !ok {
		return tx.ErrNoActiveTransaction
	}
	if _, err := c.rc.InsertTx(ctx, t, args, toRiverOpts(ctx, opts)); err != nil {
		return fmt.Errorf("insert %s job: %w", args.Kind(), err)
	}
	return nil
}

type failureLogger struct{ log *slog.Logger }

func (f failureLogger) HandleError(ctx context.Context, job *rivertype.JobRow, err error) *river.ErrorHandlerResult {
	f.record(ctx, job, err.Error(), false)
	return nil
}

func (f failureLogger) HandlePanic(ctx context.Context, job *rivertype.JobRow, panicVal any, _ string) *river.ErrorHandlerResult {
	f.record(ctx, job, fmt.Sprint(panicVal), true)
	return nil
}

func (f failureLogger) record(ctx context.Context, job *rivertype.JobRow, reason string, panicked bool) {
	f.log.ErrorContext(ctx, "job failed",
		"job_id", job.ID, "kind", job.Kind, "attempt", job.Attempt, "max_attempts", job.MaxAttempts,
		"will_retry", job.Attempt < job.MaxAttempts, "panicked", panicked, "error", reason)
}

// Config configures the River runner.
type Config struct {
	Log          *slog.Logger
	Workers      int
	PollInterval time.Duration
	Middleware   []rivertype.Middleware
}

const cancelWait = 5 * time.Second

// Runner executes River jobs.
type Runner struct {
	rc      *river.Client[pgx.Tx]
	working bool
}

// New builds the River runner over pool, binds client to it, and registers
// every worker and periodic schedule from reg.
func New(pool *pgxpool.Pool, client *Client, reg *jobs.Registry, cfg Config) (*Runner, error) {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	rc := &river.Config{
		Logger:                      cfg.Log,
		CompletedJobRetentionPeriod: time.Hour,
		DiscardedJobRetentionPeriod: 24 * time.Hour,
		CancelledJobRetentionPeriod: 24 * time.Hour,
		ReindexerIndexNames:         []string{},
		ErrorHandler:                failureLogger{log: cfg.Log},
		Middleware:                  cfg.Middleware,
	}
	if cfg.Workers > 0 {
		workers := river.NewWorkers()
		for _, spec := range reg.Workers() {
			river.AddWorkerArgs(workers, dynamicArgs{kind: spec.Kind}, &dynamicWorker{work: spec.WorkJSON})
		}
		var periodic []*river.PeriodicJob
		for _, p := range reg.Periodic() {
			argsFn := p.Args
			queue := p.Queue
			periodic = append(periodic, river.NewPeriodicJob(
				river.PeriodicInterval(p.Every),
				func() (river.JobArgs, *river.InsertOpts) {
					var opts *river.InsertOpts
					if queue != "" {
						opts = &river.InsertOpts{Queue: queue}
					}
					return argsFn(), opts
				},
				&river.PeriodicJobOpts{RunOnStart: true},
			))
		}
		criticalWorkers := max(1, cfg.Workers/2)
		defaultWorkers := max(1, cfg.Workers-criticalWorkers-1)
		rc.Queues = map[string]river.QueueConfig{
			jobs.QueueCritical:    {MaxWorkers: criticalWorkers},
			jobs.QueueDefault:     {MaxWorkers: defaultWorkers},
			jobs.QueueMaintenance: {MaxWorkers: 1},
		}
		rc.Workers = workers
		rc.PeriodicJobs = periodic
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

// Service adapts the runner to lifecycle.Service.
func (r *Runner) Service() lifecycle.Service {
	return lifecycle.Service{
		Name: "jobs",
		Start: func(ctx context.Context) error {
			if err := r.rc.Start(context.WithoutCancel(ctx)); err != nil {
				return fmt.Errorf("start job runner: %w", err)
			}
			<-ctx.Done()
			return nil
		},
		Stop: func(ctx context.Context) error {
			if err := r.rc.Stop(ctx); err != nil {
				cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelWait)
				defer cancel()
				if cancelErr := r.rc.StopAndCancel(cancelCtx); cancelErr != nil {
					return errors.Join(err, cancelErr)
				}
			}
			return nil
		},
	}
}

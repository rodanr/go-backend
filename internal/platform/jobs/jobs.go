// Package jobs defines the technology-agnostic background-job ports: Args,
// Worker, Registry, Enqueuer and Inspector (DLQ). Concrete queue backends (such
// as River in internal/infra/river) implement these ports without leaking their
// types into platform or business features.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Args is the payload of a background job. Kind must be unique and stable: it
// selects the worker across deploys. Prefer IDs over full records.
type Args interface {
	Kind() string
}

// Worker processes one kind of job. Work must be idempotent: delivery is at
// least once. Returning an error retries with backoff; wrap with Cancel to stop
// retrying permanently.
type Worker[A Args] interface {
	Work(ctx context.Context, args A) error
}

// Queue names partition background work so slow relays or maintenance purges
// cannot head-of-line block time-sensitive jobs such as transactional email.
const (
	QueueDefault     = "default"
	QueueCritical    = "critical"
	QueueMaintenance = "maintenance"
)

// InsertOpts tune one enqueued job.
type InsertOpts struct {
	// Queue selects the queue for this job (empty = QueueDefault).
	Queue string
	// UniqueByArgs makes inserting identical args a no-op while a matching job
	// is pending.
	UniqueByArgs bool
	// MaxAttempts overrides the default retry budget (0 = backend default).
	MaxAttempts int
}

// ErrNotBound is returned when a backend client is used before its runner is built.
var ErrNotBound = errors.New("jobs: client used before the job runner was built")

// Enqueuer inserts background jobs.
type Enqueuer interface {
	// Enqueue inserts a job in its own transaction (or joins an active
	// transaction in ctx when one is present).
	Enqueue(ctx context.Context, args Args, opts *InsertOpts) error
	// EnqueueTx inserts a job strictly inside the active transaction in ctx,
	// failing closed with tx.ErrNoActiveTransaction if none is active.
	EnqueueTx(ctx context.Context, args Args, opts *InsertOpts) error
}

// DeadLetterItem is a redacted view of a discarded (permanently failed) job.
// Raw job arguments are intentionally excluded because jobs such as mail.send
// carry single-use tokens.
type DeadLetterItem struct {
	ID          int64
	Kind        string
	Queue       string
	State       string
	Attempt     int
	MaxAttempts int
	Errors      []string
	RequestID   string
	CreatedAt   time.Time
	FinalizedAt *time.Time
}

// QueueStats summarizes current job counts by state.
type QueueStats struct {
	Available int64
	Running   int64
	Retryable int64
	Scheduled int64
	Discarded int64
}

// Inspector provides redacted DLQ inspection and replay over the job store.
type Inspector interface {
	ListDiscarded(ctx context.Context, limit int) ([]DeadLetterItem, error)
	RetryDiscarded(ctx context.Context, jobID int64) error
	Stats(ctx context.Context) (QueueStats, error)
}

type cancelledError struct{ err error }

func (e cancelledError) Error() string { return e.err.Error() }
func (e cancelledError) Unwrap() error { return e.err }

// Cancel marks err as permanent so the job backend will not retry it.
func Cancel(err error) error {
	if err == nil {
		return nil
	}
	return cancelledError{err: err}
}

// IsCancelled reports whether err was marked permanent with Cancel.
func IsCancelled(err error) bool {
	var c cancelledError
	return errors.As(err, &c)
}

// WorkerSpec is the type-erased registration consumed by a concrete runner.
type WorkerSpec struct {
	Kind     string
	WorkJSON func(ctx context.Context, raw []byte) error
}

// PeriodicSpec describes one recurring job registered on a Registry.
type PeriodicSpec struct {
	Every time.Duration
	Queue string
	Args  func() Args
}

// Registry collects workers and periodic schedules before a runner is built.
type Registry struct {
	workers  []WorkerSpec
	periodic []PeriodicSpec
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry { return &Registry{} }

// Workers returns the registered worker specs in registration order.
func (r *Registry) Workers() []WorkerSpec {
	return append([]WorkerSpec(nil), r.workers...)
}

// Periodic returns the registered periodic job specs in registration order.
func (r *Registry) Periodic() []PeriodicSpec {
	return append([]PeriodicSpec(nil), r.periodic...)
}

// Register adds a typed worker for jobs of type A.
func Register[A Args](r *Registry, w Worker[A]) {
	var zero A
	kind := zero.Kind()
	r.workers = append(r.workers, WorkerSpec{
		Kind: kind,
		WorkJSON: func(ctx context.Context, raw []byte) error {
			var args A
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &args); err != nil {
					return Cancel(fmt.Errorf("decode %s args: %w", kind, err))
				}
			}
			return w.Work(ctx, args)
		},
	})
}

// RegisterPeriodic schedules a recurring housekeeping job of type A every
// interval (and once at startup) on QueueMaintenance.
func RegisterPeriodic[A Args](r *Registry, every time.Duration, args func() A) {
	r.periodic = append(r.periodic, PeriodicSpec{
		Every: every,
		Queue: QueueMaintenance,
		Args:  func() Args { return args() },
	})
}

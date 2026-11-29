package events_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/pg"
	"example.com/go-backend/internal/testutil"
)

type thingHappened struct {
	Name string `json:"name"`
}

const eventType = "test.thing_happened"

var at = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

type harness struct {
	pool   *pgxpool.Pool
	outbox *events.Outbox
	got    chan thingHappened
}

// start builds the real stack: Postgres, River, registry, outbox. workers=0
// builds an insert-only runner, as the API role does.
func start(t *testing.T, workers int, handler func(ctx context.Context, p thingHappened) error) *harness {
	t.Helper()
	pool := testutil.NewDB(t)
	h := &harness{pool: pool, got: make(chan thingHappened, 16)}

	evReg := events.NewRegistry()
	events.Subscribe(evReg, "recorder", eventType, 1, func(ctx context.Context, _ events.Envelope, p thingHappened) error {
		if handler != nil {
			if err := handler(ctx, p); err != nil {
				return err
			}
		}
		h.got <- p
		return nil
	})

	jobReg := jobs.NewRegistry()
	events.RegisterWorker(jobReg, evReg)
	client := jobs.NewClient()
	h.outbox = events.NewOutbox(evReg, client)

	runner, err := jobs.New(pool, client, jobReg, jobs.Config{
		Log: slogDiscard(), Workers: workers, PollInterval: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if workers > 0 {
		svc := runner.Service()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- svc.Start(ctx) }()
		t.Cleanup(func() {
			cancel()
			stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			if err := svc.Stop(stopCtx); err != nil {
				t.Errorf("stop runner: %v", err)
			}
			if err := <-done; err != nil {
				t.Errorf("runner exited with error: %v", err)
			}
		})
	}
	return h
}

func (h *harness) publish(t *testing.T, name string, commit bool) events.Envelope {
	t.Helper()
	env, err := events.New(eventType, 1, ids.New(), at, thingHappened{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	errRollback := errors.New("rollback")
	err = pg.InTx(context.Background(), h.pool, func(tx pgx.Tx) error {
		if err := h.outbox.Publish(context.Background(), tx, env); err != nil {
			return err
		}
		if !commit {
			return errRollback
		}
		return nil
	})
	if commit && err != nil || !commit && !errors.Is(err, errRollback) {
		t.Fatalf("publish: %v", err)
	}
	return env
}

func (h *harness) waitFor(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-h.got:
		if got.Name != want {
			t.Fatalf("delivered %q, want %q", got.Name, want)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
	}
}

func (h *harness) jobCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), `SELECT count(*) FROM river_job WHERE kind = 'event.deliver'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCommittedEventIsDeliveredToItsSubscriber(t *testing.T) {
	t.Parallel()
	h := start(t, 2, nil)

	h.publish(t, "first", true)

	h.waitFor(t, "first")
}

func TestRolledBackEventIsNeverDelivered(t *testing.T) {
	t.Parallel()
	h := start(t, 2, nil)

	h.publish(t, "rolled-back", false)
	h.publish(t, "committed", true)

	h.waitFor(t, "committed")
	if n := h.jobCount(t); n != 1 {
		t.Fatalf("%d delivery jobs exist, want 1: a rolled-back transaction must leave no job behind", n)
	}
	select {
	case p := <-h.got:
		t.Fatalf("unexpected extra delivery: %+v", p)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestPublishingTheSameEventTwiceDeliversOnce(t *testing.T) {
	t.Parallel()
	h := start(t, 0, nil) // insert-only: inspect the queue without a worker racing us
	env := h.publish(t, "dup", true)

	err := pg.InTx(context.Background(), h.pool, func(tx pgx.Tx) error {
		return h.outbox.Publish(context.Background(), tx, env)
	})
	if err != nil {
		t.Fatal(err)
	}

	if n := h.jobCount(t); n != 1 {
		t.Fatalf("%d jobs for one event and subscriber, want 1 (unique by args)", n)
	}
}

func TestFailedHandlerIsRetried(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	h := start(t, 2, func(context.Context, thingHappened) error {
		if attempts.Add(1) == 1 {
			return errors.New("transient failure")
		}
		return nil
	})

	h.publish(t, "flaky", true)

	h.waitFor(t, "flaky")
	if attempts.Load() < 2 {
		t.Fatalf("attempts = %d, want a retry after the first failure", attempts.Load())
	}
}

func TestInsertOnlyRunnerCanPublishButDoesNotWork(t *testing.T) {
	t.Parallel()
	h := start(t, 0, nil)

	h.publish(t, "queued", true)

	select {
	case p := <-h.got:
		t.Fatalf("an insert-only runner must not execute jobs: %+v", p)
	case <-time.After(400 * time.Millisecond):
	}
	if n := h.jobCount(t); n != 1 {
		t.Fatalf("jobs = %d, want the event waiting for a worker process", n)
	}
}

func TestEventsWithoutSubscribersCostNothing(t *testing.T) {
	t.Parallel()
	h := start(t, 0, nil)
	env, _ := events.New("test.nobody_listens", 1, ids.New(), at, thingHappened{})

	if err := pg.InTx(context.Background(), h.pool, func(tx pgx.Tx) error {
		return h.outbox.Publish(context.Background(), tx, env)
	}); err != nil {
		t.Fatal(err)
	}
	if n := h.jobCount(t); n != 0 {
		t.Fatalf("jobs = %d, want none", n)
	}
}

func TestUnboundClientFailsLoudly(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	outbox := events.NewOutbox(func() *events.Registry {
		r := events.NewRegistry()
		events.Subscribe(r, "s", eventType, 1, func(context.Context, events.Envelope, thingHappened) error { return nil })
		return r
	}(), jobs.NewClient())
	env, _ := events.New(eventType, 1, ids.New(), at, thingHappened{})

	err := pg.InTx(context.Background(), pool, func(tx pgx.Tx) error {
		return outbox.Publish(context.Background(), tx, env)
	})
	if !errors.Is(err, jobs.ErrNotBound) {
		t.Fatalf("err = %v, want ErrNotBound: a misordered wiring must not silently drop events", err)
	}
}

// A second subscriber with the same name would be dropped silently: River
// de-duplicates its delivery job, and the registry always resolves the first.
func TestDuplicateAndEmptySubscriberNamesAreRejectedAtRegistration(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, events.Envelope, thingHappened) error { return nil }
	reg := events.NewRegistry()
	events.Subscribe(reg, "audit", eventType, 1, noop)

	for name, call := range map[string]func(){
		"duplicate": func() { events.Subscribe(reg, "audit", eventType, 1, noop) },
		"empty":     func() { events.Subscribe(reg, "", eventType, 1, noop) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s subscriber name must panic at startup", name)
				}
			}()
			call()
		}()
	}
	// The same name for another event is fine: the name is unique per event.
	events.Subscribe(reg, "audit", "test.other", 1, noop)
}

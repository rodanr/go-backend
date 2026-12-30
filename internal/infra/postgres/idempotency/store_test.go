package idempotency_test

import (
	"bytes"
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	pgidemp "example.com/go-backend/internal/infra/postgres/idempotency"
	platidemp "example.com/go-backend/internal/platform/idempotency"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/testutil"
)

func TestPostgresIdempotencyStoreLifecycleLeaseReclaimAndPurge(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	store := pgidemp.New(pool)
	ctx := context.Background()

	principal := ids.New()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	hashA := platidemp.HashRequest("POST", "/v1/notes", []byte(`{"title":"a"}`))
	hashB := platidemp.HashRequest("POST", "/v1/notes", []byte(`{"title":"b"}`))

	// 1. Acquire creates an in_progress lease.
	st, rec, err := store.Acquire(ctx, principal, "k-1", hashA, now.Add(30*time.Second), now)
	if err != nil || st != platidemp.StateAcquired || rec != nil {
		t.Fatalf("first Acquire = (%v, %+v, %v), want StateAcquired", st, rec, err)
	}

	// 2. Active lease returns StateInProgress for same hash, StateMismatch for different hash.
	st, _, err = store.Acquire(ctx, principal, "k-1", hashA, now.Add(30*time.Second), now.Add(10*time.Second))
	if err != nil || st != platidemp.StateInProgress {
		t.Fatalf("active lease Acquire = (%v, %v), want StateInProgress", st, err)
	}
	st, _, err = store.Acquire(ctx, principal, "k-1", hashB, now.Add(30*time.Second), now.Add(10*time.Second))
	if err != nil || st != platidemp.StateMismatch {
		t.Fatalf("mismatch Acquire = (%v, %v), want StateMismatch", st, err)
	}

	// 3. Expired lease is reclaimed atomically for matching payload hash.
	reclaimAt := now.Add(31 * time.Second)
	st, _, err = store.Acquire(ctx, principal, "k-1", hashA, reclaimAt.Add(30*time.Second), reclaimAt)
	if err != nil || st != platidemp.StateAcquired {
		t.Fatalf("expired lease reclaim = (%v, %v), want StateAcquired", st, err)
	}

	// 4. Complete persists response; subsequent Acquire replays exact record.
	want := platidemp.Record{
		Status:  http.StatusCreated,
		Headers: map[string]string{"Content-Type": "application/json", "ETag": `"1"`},
		Body:    []byte(`{"id":"1"}`),
	}
	if err := store.Complete(ctx, principal, "k-1", want, reclaimAt); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	st, got, err := store.Acquire(ctx, principal, "k-1", hashA, reclaimAt.Add(time.Minute), reclaimAt.Add(time.Second))
	if err != nil || st != platidemp.StateCompleted || got == nil {
		t.Fatalf("replay Acquire = (%v, %+v, %v), want StateCompleted", st, got, err)
	}
	if got.Status != want.Status || !bytes.Equal(got.Body, want.Body) || got.Headers["ETag"] != `"1"` {
		t.Fatalf("replayed record = %+v, want %+v", got, want)
	}

	// 5. Release removes in_progress keys but never deletes completed keys.
	if err := store.Release(ctx, principal, "k-1"); err != nil {
		t.Fatalf("Release completed: %v", err)
	}
	if st, _, err := store.Acquire(ctx, principal, "k-1", hashA, reclaimAt.Add(time.Minute), reclaimAt.Add(2*time.Second)); err != nil || st != platidemp.StateCompleted {
		t.Fatalf("completed key was deleted by Release: (%v, %v)", st, err)
	}

	if _, _, err := store.Acquire(ctx, principal, "k-rel", hashA, now.Add(30*time.Second), now); err != nil {
		t.Fatal(err)
	}
	if err := store.Release(ctx, principal, "k-rel"); err != nil {
		t.Fatalf("Release in_progress: %v", err)
	}
	if st, _, err := store.Acquire(ctx, principal, "k-rel", hashA, now.Add(30*time.Second), now); err != nil || st != platidemp.StateAcquired {
		t.Fatalf("re-acquire after Release = (%v, %v), want StateAcquired", st, err)
	}

	// 6. PurgeBefore deletes only rows older than cutoff.
	if _, _, err := store.Acquire(ctx, principal, "k-fresh", hashA, now.Add(48*time.Hour), now.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	purged, err := store.PurgeBefore(ctx, now.Add(24*time.Hour), 100)
	if err != nil || purged != 2 {
		t.Fatalf("PurgeBefore = (%d, %v), want 2", purged, err)
	}
}

func TestPostgresIdempotencyStoreConcurrentAcquireAllowsExactlyOneWinner(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	store := pgidemp.New(pool)
	ctx := context.Background()

	principal := ids.New()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	hash := platidemp.HashRequest("POST", "/v1/notes", []byte(`{"title":"race"}`))

	const callers = 20
	var wg sync.WaitGroup
	states := make(chan platidemp.State, callers)
	for range callers {
		wg.Go(func() {
			st, _, err := store.Acquire(ctx, principal, "k-race", hash, now.Add(30*time.Second), now)
			if err != nil {
				t.Errorf("Acquire: %v", err)
				return
			}
			states <- st
		})
	}
	wg.Wait()
	close(states)

	acquired, inProgress := 0, 0
	for st := range states {
		switch st {
		case platidemp.StateAcquired:
			acquired++
		case platidemp.StateInProgress:
			inProgress++
		default:
			t.Fatalf("unexpected state %v", st)
		}
	}
	if acquired != 1 || inProgress != callers-1 {
		t.Fatalf("acquired=%d inProgress=%d, want 1 and %d", acquired, inProgress, callers-1)
	}
}

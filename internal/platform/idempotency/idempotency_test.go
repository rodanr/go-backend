package idempotency_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/idempotency"
	"example.com/go-backend/internal/platform/ids"
)

func TestParseKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		ok   bool
	}{
		{"valid uuid", "0194f000-0000-7000-8000-000000000001", true},
		{"max length", strings.Repeat("a", idempotency.MaxKeyLength), true},
		{"empty", "", false},
		{"too long", strings.Repeat("a", idempotency.MaxKeyLength+1), false},
		{"space", "abc def", false},
		{"newline", "abc\ndef", false},
		{"non-ascii", "clé-1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := idempotency.ParseKey(tt.in)
			if (err == nil) != tt.ok {
				t.Fatalf("ParseKey(%q) err=%v, want ok=%v", tt.in, err, tt.ok)
			}
			if tt.ok && got != tt.in {
				t.Fatalf("ParseKey(%q) = %q", tt.in, got)
			}
		})
	}
}

func TestMemoryStoreLifecycleAndLeaseRecovery(t *testing.T) {
	t.Parallel()

	store := idempotency.NewMemoryStore()
	ctx := context.Background()
	p1, p2 := ids.New(), ids.New()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	hashA := idempotency.HashRequest("POST", "/v1/notes", []byte(`{"title":"a"}`))
	hashB := idempotency.HashRequest("POST", "/v1/notes", []byte(`{"title":"b"}`))

	state, _, err := store.Acquire(ctx, p1, "k1", hashA, now.Add(time.Minute), now)
	if err != nil || state != idempotency.StateAcquired {
		t.Fatalf("first acquire = (%v, %v), want Acquired", state, err)
	}

	// Concurrent duplicate while lease is active -> InProgress.
	state, _, err = store.Acquire(ctx, p1, "k1", hashA, now.Add(time.Minute), now.Add(10*time.Second))
	if err != nil || state != idempotency.StateInProgress {
		t.Fatalf("in-flight acquire = (%v, %v), want InProgress", state, err)
	}

	// Different payload -> Mismatch.
	state, _, err = store.Acquire(ctx, p1, "k1", hashB, now.Add(time.Minute), now.Add(10*time.Second))
	if err != nil || state != idempotency.StateMismatch {
		t.Fatalf("mismatch acquire = (%v, %v), want Mismatch", state, err)
	}

	// Different principal with same key is isolated -> Acquired.
	state, _, err = store.Acquire(ctx, p2, "k1", hashB, now.Add(time.Minute), now.Add(10*time.Second))
	if err != nil || state != idempotency.StateAcquired {
		t.Fatalf("other principal acquire = (%v, %v), want Acquired", state, err)
	}

	// Expired lease (crashed worker) is reclaimed -> Acquired.
	state, _, err = store.Acquire(ctx, p1, "k1", hashA, now.Add(2*time.Minute), now.Add(time.Minute))
	if err != nil || state != idempotency.StateAcquired {
		t.Fatalf("expired lease acquire = (%v, %v), want Acquired", state, err)
	}

	// Complete and replay.
	want := idempotency.Record{Status: 201, Headers: map[string]string{"ETag": `"1"`}, Body: []byte(`{"id":"1"}`)}
	if err := store.Complete(ctx, p1, "k1", want, now.Add(time.Minute)); err != nil {
		t.Fatalf("Complete() = %v", err)
	}
	state, got, err := store.Acquire(ctx, p1, "k1", hashA, now.Add(3*time.Minute), now.Add(2*time.Minute))
	if err != nil || state != idempotency.StateCompleted || got == nil || got.Status != 201 || string(got.Body) != `{"id":"1"}` {
		t.Fatalf("replay = (%v, %+v, %v), want Completed 201", state, got, err)
	}

	// Purge old records.
	n, err := store.PurgeBefore(ctx, now.Add(24*time.Hour), 10)
	if err != nil || n != 2 {
		t.Fatalf("PurgeBefore = (%d, %v), want 2", n, err)
	}
}

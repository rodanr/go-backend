package ratelimit_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/testutil"
)

var t0 = time.Date(2026, 11, 18, 10, 0, 30, 0, time.UTC)

func exercise(t *testing.T, l ratelimit.Limiter, clk *clock.Manual) {
	t.Helper()
	ctx := context.Background()
	const limit = 3

	for i := range limit {
		if ok, _, err := l.Allow(ctx, "k", limit, time.Minute); err != nil || !ok {
			t.Fatalf("hit %d: ok=%v err=%v", i+1, ok, err)
		}
	}
	ok, retry, err := l.Allow(ctx, "k", limit, time.Minute)
	if err != nil || ok {
		t.Fatalf("the hit over the limit must be refused: ok=%v err=%v", ok, err)
	}
	if retry < time.Second || retry > time.Minute {
		t.Fatalf("retryAfter = %s, want within the window", retry)
	}
	if ok, _, _ := l.Allow(ctx, "other", limit, time.Minute); !ok {
		t.Fatal("another key has its own budget")
	}

	clk.Advance(time.Minute) // next window
	if ok, _, _ := l.Allow(ctx, "k", limit, time.Minute); !ok {
		t.Fatal("the budget must reset in the next window")
	}
}

func TestMemoryLimiter(t *testing.T) {
	t.Parallel()
	clk := clock.NewManual(t0)
	exercise(t, ratelimit.NewMemory(clk), clk)
}

func TestPostgresLimiter(t *testing.T) {
	t.Parallel()
	clk := clock.NewManual(t0)
	exercise(t, ratelimit.NewPostgres(testutil.NewDB(t), clk), clk)
}

func TestPostgresLimiterCountsEachConcurrentRequestExactlyOnce(t *testing.T) {
	t.Parallel()
	l := ratelimit.NewPostgres(testutil.NewDB(t), clock.NewManual(t0))
	ctx := context.Background()

	const requests, limit = 40, 10
	var wg sync.WaitGroup
	results := make(chan bool, requests)
	for range requests {
		wg.Go(func() {
			ok, _, err := l.Allow(ctx, "burst", limit, time.Minute)
			if err != nil {
				t.Errorf("allow: %v", err)
			}
			results <- ok
		})
	}
	wg.Wait()
	close(results)

	allowed := 0
	for ok := range results {
		if ok {
			allowed++
		}
	}
	if allowed != limit {
		t.Fatalf("%d of %d concurrent requests were allowed, want exactly %d: counting must be atomic across instances", allowed, requests, limit)
	}
}

func TestKeysDoNotContainTheEmailAddress(t *testing.T) {
	t.Parallel()
	k := ratelimit.KeyForEmail("login", "  Alice@Example.com ")
	if k != ratelimit.KeyForEmail("login", "alice@example.com") {
		t.Fatal("keys must be case- and whitespace-insensitive")
	}
	for _, leak := range []string{"alice", "example"} {
		if contains(k, leak) {
			t.Fatalf("key %q leaks the address", k)
		}
	}
	if ratelimit.KeyForEmail("login", "a@x.io") == ratelimit.KeyForEmail("reset", "a@x.io") {
		t.Fatal("different scopes must have different keys")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

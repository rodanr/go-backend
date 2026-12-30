package ratelimit_test

import (
	"context"
	"sync"
	"testing"
	"time"

	pgratelimit "example.com/go-backend/internal/infra/postgres/ratelimit"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/testutil"
)

var rlT0 = time.Date(2026, 11, 18, 10, 0, 30, 0, time.UTC)

func TestPostgresLimiter(t *testing.T) {
	t.Parallel()
	clk := clock.NewManual(rlT0)
	l := pgratelimit.New(testutil.NewDB(t), clk)
	ctx := context.Background()
	const limit = 3

	for i := range limit {
		if ok, _, err := l.Allow(ctx, "k", limit, time.Minute); err != nil || !ok {
			t.Fatalf("hit %d: ok=%v err=%v", i+1, ok, err)
		}
	}
	ok, retry, err := l.Allow(ctx, "k", limit, time.Minute)
	if err != nil || ok {
		t.Fatalf("hit over limit must be refused: ok=%v err=%v", ok, err)
	}
	if retry < time.Second || retry > time.Minute {
		t.Fatalf("retryAfter = %s, want within the window", retry)
	}
	clk.Advance(time.Minute)
	if ok, _, _ := l.Allow(ctx, "k", limit, time.Minute); !ok {
		t.Fatal("budget must reset in the next window")
	}
}

func TestPostgresLimiterCountsEachConcurrentRequestExactlyOnce(t *testing.T) {
	t.Parallel()
	l := pgratelimit.New(testutil.NewDB(t), clock.NewManual(rlT0))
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
		t.Fatalf("%d of %d concurrent requests allowed, want %d", allowed, requests, limit)
	}
}

func TestPurgeClearsABacklogLargerThanOneHundredBatches(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	clk := clock.NewManual(rlT0)
	ctx := context.Background()

	const stale = 105_000
	if _, err := pool.Exec(ctx, `
		INSERT INTO rate_limits (key, window_start, hits)
		SELECT 'old:' || g, $1, 1 FROM generate_series(1, $2) g`, rlT0.Add(-48*time.Hour), stale); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO rate_limits (key, window_start, hits) VALUES ('live', $1, 1)`, rlT0); err != nil {
		t.Fatal(err)
	}

	if err := pgratelimit.Purge(ctx, pool, clk); err != nil {
		t.Fatal(err)
	}

	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM rate_limits`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Fatalf("%d rows left, want only the live window", left)
	}
}

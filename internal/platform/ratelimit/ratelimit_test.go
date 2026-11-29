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

// An IPv6 client normally controls a whole /64, so keying on the full address
// would let it rotate source addresses and never meet the limit.
func TestKeyForIPGroupsIPv6ByPrefixAndUnmapsIPv4(t *testing.T) {
	t.Parallel()

	same := [][2]string{
		{"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff"}, // one /64
		{"2001:DB8:1:2::1", "2001:db8:1:2:0:0:0:1"},             // spelling does not matter
		{"::ffff:198.51.100.7", "198.51.100.7"},                 // IPv4-mapped is the same client
	}
	for _, p := range same {
		if ratelimit.KeyForIP("s", p[0]) != ratelimit.KeyForIP("s", p[1]) {
			t.Errorf("%s and %s must share a key", p[0], p[1])
		}
	}

	different := [][2]string{
		{"2001:db8:1:2::1", "2001:db8:1:3::1"}, // neighbouring /64s
		{"198.51.100.7", "198.51.100.8"},       // IPv4 stays per address
		{"198.51.100.7", "2001:db8::7"},
	}
	for _, p := range different {
		if ratelimit.KeyForIP("s", p[0]) == ratelimit.KeyForIP("s", p[1]) {
			t.Errorf("%s and %s must not share a key", p[0], p[1])
		}
	}

	if ratelimit.KeyForIP("a", "198.51.100.7") == ratelimit.KeyForIP("b", "198.51.100.7") {
		t.Error("different scopes must have different keys")
	}
	// Anything that is not an address keeps its own key instead of failing open.
	if ratelimit.KeyForIP("s", "not-an-ip") == ratelimit.KeyForIP("s", "other") {
		t.Error("unparseable values must not collapse into one key")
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

// One run must clear a backlog of any size, not a fixed number of batches: an
// attacker sending one-off keys can create rows faster than a capped purge deletes.
func TestPurgeClearsABacklogLargerThanOneHundredBatches(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	clk := clock.NewManual(t0)
	ctx := context.Background()

	const stale = 105_000 // more than 100 batches of 1000
	if _, err := pool.Exec(ctx, `
		INSERT INTO rate_limits (key, window_start, hits)
		SELECT 'old:' || g, $1, 1 FROM generate_series(1, $2) g`, t0.Add(-48*time.Hour), stale); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO rate_limits (key, window_start, hits) VALUES ('live', $1, 1)`, t0); err != nil {
		t.Fatal(err)
	}

	if err := ratelimit.Purge(ctx, pool, clk); err != nil {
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

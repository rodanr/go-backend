package ratelimit_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/ratelimit"
)

var t0 = time.Date(2026, 11, 18, 10, 0, 30, 0, time.UTC)

func TestMemoryLimiter(t *testing.T) {
	t.Parallel()
	clk := clock.NewManual(t0)
	l := ratelimit.NewMemory(clk)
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
		t.Fatalf("retryAfter = %s", retry)
	}
	if ok, _, _ := l.Allow(ctx, "other", limit, time.Minute); !ok {
		t.Fatal("another key has its own budget")
	}
	clk.Advance(time.Minute)
	if ok, _, _ := l.Allow(ctx, "k", limit, time.Minute); !ok {
		t.Fatal("budget must reset in the next window")
	}
}

func TestKeysDoNotContainTheEmailAddress(t *testing.T) {
	t.Parallel()
	k := ratelimit.KeyForEmail("login", "  Alice@Example.com ")
	if k != ratelimit.KeyForEmail("login", "alice@example.com") {
		t.Fatal("keys must be case- and whitespace-insensitive")
	}
	for _, leak := range []string{"alice", "example"} {
		if strings.Contains(k, leak) {
			t.Fatalf("key %q leaks the address", k)
		}
	}
	if ratelimit.KeyForEmail("login", "a@x.io") == ratelimit.KeyForEmail("reset", "a@x.io") {
		t.Fatal("different scopes must have different keys")
	}
}

func TestKeyForIPGroupsIPv6ByPrefixAndUnmapsIPv4(t *testing.T) {
	t.Parallel()

	same := [][2]string{
		{"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff"},
		{"2001:DB8:1:2::1", "2001:db8:1:2:0:0:0:1"},
		{"::ffff:198.51.100.7", "198.51.100.7"},
	}
	for _, p := range same {
		if ratelimit.KeyForIP("s", p[0]) != ratelimit.KeyForIP("s", p[1]) {
			t.Errorf("%s and %s must share a key", p[0], p[1])
		}
	}

	different := [][2]string{
		{"2001:db8:1:2::1", "2001:db8:1:3::1"},
		{"198.51.100.7", "198.51.100.8"},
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
	if ratelimit.KeyForIP("s", "not-an-ip") == ratelimit.KeyForIP("s", "other") {
		t.Error("unparseable values must not collapse into one key")
	}
}

type countingLimiter struct {
	calls int
}

func (c *countingLimiter) Allow(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	c.calls++
	return true, 0, nil
}

func TestTieredShortCircuitsRejectionsWithoutCallingBacking(t *testing.T) {
	t.Parallel()
	clk := clock.NewManual(t0)
	backing := &countingLimiter{}
	tiered := ratelimit.NewTiered(ratelimit.NewMemory(clk), backing)
	ctx := context.Background()

	for range 2 {
		if ok, _, err := tiered.Allow(ctx, "ip:1", 2, time.Minute); err != nil || !ok {
			t.Fatalf("expected allow, got ok=%v err=%v", ok, err)
		}
	}
	if backing.calls != 2 {
		t.Fatalf("backing calls = %d, want 2", backing.calls)
	}
	if ok, _, err := tiered.Allow(ctx, "ip:1", 2, time.Minute); err != nil || ok {
		t.Fatalf("3rd hit must be rejected in memory: ok=%v err=%v", ok, err)
	}
	if backing.calls != 2 {
		t.Fatalf("backing was called on a fast-rejected request: calls=%d, want 2", backing.calls)
	}
}

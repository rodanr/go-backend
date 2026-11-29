package testutil

import (
	"testing"
	"time"
)

// Eventually waits until cond holds, polling on a ticker, and fails the test with
// what if it does not within 20 seconds. Use it to wait for something another
// goroutine or the job queue does. Never wait with time.Sleep (the linter forbids
// it): a sleep is a guess about scheduling, a condition is a fact.
func Eventually(t testing.TB, what string, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	for !cond() {
		select {
		case <-tick.C:
		case <-timeout.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

package testutil

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/platform/events"
)

// EventRecorder is a fake events.Publisher for tests: the outbox is a boundary
// (River), so it may be faked, unlike our own repositories. It records what was
// published and can be told to fail to prove a write is atomic with its events.
type EventRecorder struct {
	mu   sync.Mutex
	got  []events.Envelope
	fail error
}

// FailWith makes every following Publish return err.
func (r *EventRecorder) FailWith(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail = err
}

// Publish implements events.Publisher.
func (r *EventRecorder) Publish(_ context.Context, _ pgx.Tx, env ...events.Envelope) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.got = append(r.got, env...)
	return nil
}

// Types returns the event types published so far, in order.
func (r *EventRecorder) Types() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.got))
	for i, e := range r.got {
		out[i] = e.Type
	}
	return out
}

// Payloads returns the JSON payload of every event published so far, in order.
func (r *EventRecorder) Payloads() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.got))
	for i, e := range r.got {
		out[i] = string(e.Payload)
	}
	return out
}

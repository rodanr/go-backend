// Package events defines the technology-agnostic domain event envelope,
// subscriber registry, and transactional outbox publisher port.
//
// Features publish versioned integration events through Publisher.Publish(ctx, ...)
// inside a tx.Manager.WithinTx closure. Concrete job/broker backends live in
// internal/infra/ (for example internal/infra/river).
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Envelope is the stable wrapper around every published event. Payload types
// are versioned: a breaking change publishes a new Version, and subscribers
// register per (Type, Version).
type Envelope struct {
	ID          ids.ID          `json:"event_id"`
	Type        string          `json:"type"`
	Version     int             `json:"version"`
	OccurredAt  time.Time       `json:"occurred_at"`
	AggregateID ids.ID          `json:"aggregate_id"`
	Payload     json.RawMessage `json:"payload"`
}

// New builds an Envelope, serialising payload.
func New(eventType string, version int, aggregateID ids.ID, occurredAt time.Time, payload any) (Envelope, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, fmt.Errorf("marshal %s payload: %w", eventType, err)
	}
	return Envelope{
		ID: ids.New(), Type: eventType, Version: version,
		OccurredAt: occurredAt, AggregateID: aggregateID, Payload: raw,
	}, nil
}

// Publisher writes events to the transactional outbox or event bus.
// Transactional implementations require an active transaction in ctx (via
// tx.Manager.WithinTx) and fail closed with tx.ErrNoActiveTransaction otherwise.
type Publisher interface {
	Publish(ctx context.Context, envelopes ...Envelope) error
}

// Discard drops events. Useful in tests that do not assert event delivery.
type Discard struct{}

// Publish implements Publisher.
func (Discard) Publish(context.Context, ...Envelope) error { return nil }

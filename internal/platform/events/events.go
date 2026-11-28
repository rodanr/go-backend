// Package events defines the envelope for domain events and the port that
// publishes them inside the caller's transaction (the transactional outbox).
//
// Features record domain events on their aggregates. The feature's repository maps
// them to public contract types (internal/<m>/events), wraps them in an
// Envelope and publishes them in the same transaction that saved the aggregate,
// so a committed change always has its follow-up work and a rolled-back change
// never does. The River-backed publisher arrives with the jobs step;
// until then Discard keeps the write path complete and testable.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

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

// Publisher writes events to the outbox inside tx.
type Publisher interface {
	Publish(ctx context.Context, tx pgx.Tx, envelopes ...Envelope) error
}

// Discard drops events. It is the default until the job runner is added.
type Discard struct{}

// Publish implements Publisher.
func (Discard) Publish(context.Context, pgx.Tx, ...Envelope) error { return nil }

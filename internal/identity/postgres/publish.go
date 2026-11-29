package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	idevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/events"
)

// publish writes the events to the outbox inside tx. Every write path calls it,
// so an event cannot be forgotten.
func (r *Repository) publish(ctx context.Context, tx pgx.Tx, evs []idevents.Event) error {
	if len(evs) == 0 {
		return nil
	}
	envelopes := make([]events.Envelope, 0, len(evs))
	for _, e := range evs {
		env, err := toEnvelope(e)
		if err != nil {
			return err
		}
		envelopes = append(envelopes, env)
	}
	if err := r.events.Publish(ctx, tx, envelopes...); err != nil {
		return fmt.Errorf("publish identity events: %w", err)
	}
	return nil
}

// toEnvelope wraps a public event in the versioned envelope. An unmapped event
// fails the write, so adding an event type without mapping it cannot go unnoticed.
func toEnvelope(e idevents.Event) (events.Envelope, error) {
	switch ev := e.(type) {
	case idevents.UserRegisteredV1:
		return events.New(idevents.TypeUserRegistered, 1, ev.UserID, ev.At, ev)
	case idevents.EmailVerifiedV1:
		return events.New(idevents.TypeEmailVerified, 1, ev.UserID, ev.At, ev)
	case idevents.PasswordChangedV1:
		return events.New(idevents.TypePasswordChanged, 1, ev.UserID, ev.At, ev)
	case idevents.LoginSucceededV1:
		return events.New(idevents.TypeLoginSucceeded, 1, ev.UserID, ev.At, ev)
	case idevents.AccountDeletedV1:
		return events.New(idevents.TypeAccountDeleted, 1, ev.UserID, ev.At, ev)
	case idevents.LoginFailedV1:
		return events.New(idevents.TypeLoginFailed, 1, ev.UserID, ev.At, ev)
	default:
		return events.Envelope{}, fmt.Errorf("unmapped identity event %T: add it to toEnvelope", e)
	}
}

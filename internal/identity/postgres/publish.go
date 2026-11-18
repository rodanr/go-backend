package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/identity"
	idevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/events"
)

// publish drains the aggregate's events into the outbox inside tx. Every write
// path calls it, so an event cannot be forgotten.
func (s *Store) publish(ctx context.Context, tx pgx.Tx, u *identity.User) error {
	domainEvents := u.PullEvents()
	if len(domainEvents) == 0 {
		return nil
	}
	envelopes := make([]events.Envelope, 0, len(domainEvents))
	for _, de := range domainEvents {
		env, err := toEnvelope(de)
		if err != nil {
			return err
		}
		envelopes = append(envelopes, env)
	}
	if err := s.events.Publish(ctx, tx, envelopes...); err != nil {
		return fmt.Errorf("publish identity events: %w", err)
	}
	return nil
}

func toEnvelope(e identity.Event) (events.Envelope, error) {
	switch ev := e.(type) {
	case identity.UserRegistered:
		return events.New(idevents.TypeUserRegistered, 1, ev.UserID, ev.At,
			idevents.UserRegisteredV1{UserID: ev.UserID, Email: ev.Email.String(), At: ev.At})
	case identity.EmailVerified:
		return events.New(idevents.TypeEmailVerified, 1, ev.UserID, ev.At,
			idevents.EmailVerifiedV1{UserID: ev.UserID, At: ev.At})
	case identity.PasswordChanged:
		return events.New(idevents.TypePasswordChanged, 1, ev.UserID, ev.At,
			idevents.PasswordChangedV1{UserID: ev.UserID, At: ev.At})
	case identity.LoginSucceeded:
		return events.New(idevents.TypeLoginSucceeded, 1, ev.UserID, ev.At,
			idevents.LoginSucceededV1{UserID: ev.UserID, At: ev.At})
	case identity.LoginFailed:
		return events.New(idevents.TypeLoginFailed, 1, ev.UserID, ev.At,
			idevents.LoginFailedV1{UserID: ev.UserID, Failures: ev.Failures, At: ev.At})
	default:
		return events.Envelope{}, fmt.Errorf("unmapped identity event %T: add it to toEnvelope", e)
	}
}

package service

import (
	"context"
	"encoding/json"

	"example.com/go-backend/internal/identity/domain"

	idevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
)

const auditSubscriber = "identity.audit_log"

// RegisterSubscribers subscribes the auth audit log to this module's own
// published events. Delivery is at least once and the insert is idempotent on the
// event id, so redelivery never duplicates a row.
func (s *Service) RegisterSubscribers(reg *events.Registry) {
	events.Subscribe(reg, auditSubscriber, idevents.TypeUserRegistered, 1,
		func(ctx context.Context, env events.Envelope, p idevents.UserRegisteredV1) error {
			// The audit log keeps the user id only: the email address stays in the
			// account row, so deleting the account removes it everywhere.
			return s.audit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeEmailVerified, 1,
		func(ctx context.Context, env events.Envelope, p idevents.EmailVerifiedV1) error {
			return s.audit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypePasswordChanged, 1,
		func(ctx context.Context, env events.Envelope, p idevents.PasswordChangedV1) error {
			return s.audit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeLoginSucceeded, 1,
		func(ctx context.Context, env events.Envelope, p idevents.LoginSucceededV1) error {
			return s.audit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeLoginFailed, 1,
		func(ctx context.Context, env events.Envelope, p idevents.LoginFailedV1) error {
			return s.audit(ctx, env, p.UserID, map[string]any{"failures": p.Failures})
		})
}

func (s *Service) audit(ctx context.Context, env events.Envelope, userID ids.ID, details map[string]any) error {
	var raw []byte
	if details != nil {
		var err error
		if raw, err = json.Marshal(details); err != nil {
			return jobs.Cancel(err)
		}
	}
	return s.repo.RecordAudit(ctx, domain.AuditEntry{
		EventID: env.ID, UserID: &userID, EventType: env.Type, OccurredAt: env.OccurredAt, Details: raw,
	})
}

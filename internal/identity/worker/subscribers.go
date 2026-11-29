package worker

import (
	"context"

	idevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/events"
)

const auditSubscriber = "identity.audit_log"

// registerSubscribers subscribes the auth audit log to this feature's own
// published events. Delivery is at least once and RecordAudit is idempotent on the
// event id, so redelivery never duplicates a row.
func registerSubscribers(reg *events.Registry, svc *service.Service) {
	events.Subscribe(reg, auditSubscriber, idevents.TypeUserRegistered, 1,
		func(ctx context.Context, env events.Envelope, p idevents.UserRegisteredV1) error {
			// The audit log keeps the user id only (the event carries no email address
			// either): personal data stays in the account row.
			return svc.RecordAudit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeEmailVerified, 1,
		func(ctx context.Context, env events.Envelope, p idevents.EmailVerifiedV1) error {
			return svc.RecordAudit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypePasswordChanged, 1,
		func(ctx context.Context, env events.Envelope, p idevents.PasswordChangedV1) error {
			return svc.RecordAudit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeLoginSucceeded, 1,
		func(ctx context.Context, env events.Envelope, p idevents.LoginSucceededV1) error {
			return svc.RecordAudit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeAccountDeleted, 1,
		func(ctx context.Context, env events.Envelope, p idevents.AccountDeletedV1) error {
			return svc.RecordAudit(ctx, env, p.UserID, nil)
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeLoginFailed, 1,
		func(ctx context.Context, env events.Envelope, p idevents.LoginFailedV1) error {
			return svc.RecordAudit(ctx, env, p.UserID, map[string]any{"failures": p.Failures})
		})
}

package worker

import (
	"context"

	"example.com/go-backend/internal/features/identity/app"
	"example.com/go-backend/internal/features/identity/app/command"
	idevents "example.com/go-backend/internal/features/identity/events"
	"example.com/go-backend/internal/platform/events"
)

const auditSubscriber = "identity.audit_log"

func registerSubscribers(reg *events.Registry, cmds app.Commands) {
	events.Subscribe(reg, auditSubscriber, idevents.TypeUserRegistered, 1,
		func(ctx context.Context, env events.Envelope, p idevents.UserRegisteredV1) error {
			return cmds.RecordAudit.Handle(ctx, command.RecordAudit{
				EventID: env.ID, UserID: p.UserID, EventType: env.Type, OccurredAt: env.OccurredAt,
			})
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeEmailVerified, 1,
		func(ctx context.Context, env events.Envelope, p idevents.EmailVerifiedV1) error {
			return cmds.RecordAudit.Handle(ctx, command.RecordAudit{
				EventID: env.ID, UserID: p.UserID, EventType: env.Type, OccurredAt: env.OccurredAt,
			})
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypePasswordChanged, 1,
		func(ctx context.Context, env events.Envelope, p idevents.PasswordChangedV1) error {
			return cmds.RecordAudit.Handle(ctx, command.RecordAudit{
				EventID: env.ID, UserID: p.UserID, EventType: env.Type, OccurredAt: env.OccurredAt,
			})
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeLoginSucceeded, 1,
		func(ctx context.Context, env events.Envelope, p idevents.LoginSucceededV1) error {
			return cmds.RecordAudit.Handle(ctx, command.RecordAudit{
				EventID: env.ID, UserID: p.UserID, EventType: env.Type, OccurredAt: env.OccurredAt,
			})
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeAccountDeleted, 1,
		func(ctx context.Context, env events.Envelope, p idevents.AccountDeletedV1) error {
			return cmds.RecordAudit.Handle(ctx, command.RecordAudit{
				EventID: env.ID, UserID: p.UserID, EventType: env.Type, OccurredAt: env.OccurredAt,
			})
		})
	events.Subscribe(reg, auditSubscriber, idevents.TypeLoginFailed, 1,
		func(ctx context.Context, env events.Envelope, p idevents.LoginFailedV1) error {
			return cmds.RecordAudit.Handle(ctx, command.RecordAudit{
				EventID: env.ID, UserID: p.UserID, EventType: env.Type, OccurredAt: env.OccurredAt,
				Details: map[string]any{"failures": p.Failures},
			})
		})
}

// Package worker is the inbound async port of the identity feature: it
// registers periodic housekeeping, password-reset job workers, and audit log
// event subscribers against app.Commands.
package worker

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/app"
	"example.com/go-backend/internal/features/identity/app/command"
	idevents "example.com/go-backend/internal/features/identity/events"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/jobs"
)

const (
	cleanupInterval = time.Hour
	auditSubscriber = "identity.audit_log"
)

// Register wires identity background jobs and audit event subscribers.
func Register(jobReg *jobs.Registry, evReg *events.Registry, cmds app.Commands) {
	registerJobs(jobReg, cmds)
	registerSubscribers(evReg, cmds)
}

// CleanupArgs is the periodic housekeeping job.
type CleanupArgs struct{}

// Kind implements jobs.Args.
func (CleanupArgs) Kind() string { return "identity.cleanup" }

type cleanupWorker struct{ cmds app.Commands }

func (w cleanupWorker) Work(ctx context.Context, _ CleanupArgs) error {
	return w.cmds.Cleanup.Handle(ctx, command.Cleanup{})
}

type passwordResetWorker struct{ cmds app.Commands }

func (w passwordResetWorker) Work(ctx context.Context, a command.PasswordResetJobArgs) error {
	return w.cmds.HandlePasswordReset.Handle(ctx, command.HandlePasswordReset(a))
}

func registerJobs(reg *jobs.Registry, cmds app.Commands) {
	jobs.Register[CleanupArgs](reg, cleanupWorker{cmds: cmds})
	jobs.Register[command.PasswordResetJobArgs](reg, passwordResetWorker{cmds: cmds})
	jobs.RegisterPeriodic(reg, cleanupInterval, func() CleanupArgs { return CleanupArgs{} })
}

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

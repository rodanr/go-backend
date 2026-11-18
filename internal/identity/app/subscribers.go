package app

import (
	"context"
	"encoding/json"
	"time"

	idevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/identity/postgres"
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
	return s.store.RecordAudit(ctx, postgres.AuditEntry{
		EventID: env.ID, UserID: &userID, EventType: env.Type, OccurredAt: env.OccurredAt, Details: raw,
	})
}

// Retention for housekeeping. Tokens and invites are useless once expired; they
// are kept a day for debugging. Audit entries are kept a year.
const (
	tokenRetention   = 24 * time.Hour
	sessionRetention = 30 * 24 * time.Hour
	auditRetention   = 365 * 24 * time.Hour
	cleanupInterval  = time.Hour
)

// CleanupArgs is the periodic housekeeping job.
type CleanupArgs struct{}

// Kind implements jobs.Args.
func (CleanupArgs) Kind() string { return "identity.cleanup" }

type cleanupWorker struct{ svc *Service }

func (w cleanupWorker) Work(ctx context.Context, _ CleanupArgs) error {
	now := w.svc.clock.Now()
	res, err := w.svc.store.Cleanup(ctx, postgres.CleanupCutoffs{
		Tokens: now.Add(-tokenRetention), Session: now.Add(-sessionRetention), Audit: now.Add(-auditRetention),
	})
	if err != nil {
		return err
	}
	w.svc.log.InfoContext(ctx, "identity cleanup",
		"access_tokens", res.AccessTokens, "refresh_tokens", res.RefreshTokens, "email_tokens", res.EmailTokens,
		"invites", res.Invites, "sessions", res.Sessions, "audit_entries", res.AuditEntries)
	return nil
}

// RegisterJobs registers the periodic housekeeping job.
func (s *Service) RegisterJobs(reg *jobs.Registry) {
	jobs.Register[CleanupArgs](reg, cleanupWorker{svc: s})
	jobs.Register[PasswordResetArgs](reg, passwordResetWorker{svc: s})
	jobs.RegisterPeriodic(reg, cleanupInterval, func() CleanupArgs { return CleanupArgs{} })
}

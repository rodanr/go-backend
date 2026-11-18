package service

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/platform/jobs"
)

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
	res, err := w.svc.repo.Cleanup(ctx, domain.CleanupCutoffs{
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

package worker

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/jobs"
)

const cleanupInterval = time.Hour

// CleanupArgs is the periodic housekeeping job.
type CleanupArgs struct{}

// Kind implements jobs.Args.
func (CleanupArgs) Kind() string { return "identity.cleanup" }

type cleanupWorker struct{ svc *service.Service }

func (w cleanupWorker) Work(ctx context.Context, _ CleanupArgs) error {
	return w.svc.Cleanup(ctx)
}

// passwordResetWorker does the lookup, token and email of a reset request. The
// args type lives in service because the RequestPasswordReset use case enqueues it.
type passwordResetWorker struct{ svc *service.Service }

func (w passwordResetWorker) Work(ctx context.Context, a service.PasswordResetArgs) error {
	return w.svc.HandlePasswordReset(ctx, a.Email)
}

func registerJobs(reg *jobs.Registry, svc *service.Service) {
	jobs.Register[CleanupArgs](reg, cleanupWorker{svc: svc})
	jobs.Register[service.PasswordResetArgs](reg, passwordResetWorker{svc: svc})
	jobs.RegisterPeriodic(reg, cleanupInterval, func() CleanupArgs { return CleanupArgs{} })
}

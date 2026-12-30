package worker

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/app"
	"example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/platform/jobs"
)

const cleanupInterval = time.Hour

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

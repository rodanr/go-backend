package worker

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/jobs"
)

const cleanupInterval = time.Hour

// CleanupArgs is the periodic housekeeping job.
type CleanupArgs struct{}

// Kind implements jobs.Args.
func (CleanupArgs) Kind() string { return "identity.cleanup" }

type cleanupWorker struct{ cmds ports.Commands }

func (w cleanupWorker) Work(ctx context.Context, _ CleanupArgs) error {
	return w.cmds.Cleanup.Handle(ctx, ports.CleanupCommand{})
}

type passwordResetWorker struct{ cmds ports.Commands }

func (w passwordResetWorker) Work(ctx context.Context, a ports.PasswordResetJobArgs) error {
	return w.cmds.HandlePasswordReset.Handle(ctx, ports.HandlePasswordResetCommand(a))
}

func registerJobs(reg *jobs.Registry, cmds ports.Commands) {
	jobs.Register[CleanupArgs](reg, cleanupWorker{cmds: cmds})
	jobs.Register[ports.PasswordResetJobArgs](reg, passwordResetWorker{cmds: cmds})
	jobs.RegisterPeriodic(reg, cleanupInterval, func() CleanupArgs { return CleanupArgs{} })
}

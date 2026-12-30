// Package worker is the inbound async adapter of the identity feature: it
// registers periodic housekeeping, password-reset job workers, and audit log
// event subscribers against app.Commands.
package worker

import (
	"example.com/go-backend/internal/features/identity/app"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/jobs"
)

// Register wires identity background jobs and audit event subscribers.
func Register(jobReg *jobs.Registry, evReg *events.Registry, cmds app.Commands) {
	registerJobs(jobReg, cmds)
	registerSubscribers(evReg, cmds)
}

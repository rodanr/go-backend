// Package worker is the background entry point of the identity feature, next to
// httpapi (HTTP): it registers the job workers and the event subscribers and
// calls use cases on the feature's Service. It holds no business rules and no SQL.
package worker

import (
	"example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/jobs"
)

// Register wires the periodic housekeeping, the password-reset job and the audit
// log subscribers into the job and event registries.
func Register(jobReg *jobs.Registry, evReg *events.Registry, svc *service.Service) {
	registerJobs(jobReg, svc)
	registerSubscribers(evReg, svc)
}

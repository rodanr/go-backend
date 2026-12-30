package bootstrap

import (
	"context"
	"time"

	identityapp "example.com/go-backend/internal/features/identity/app"
	identitycmd "example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
)

// Admin exposes operator actions. They run with the authority of whoever has
// shell access to the server, not on behalf of an API caller, so they are
// reachable only through the `app admin` command (and tests).
type Admin struct {
	identity identityapp.Commands
	jobs     jobs.Inspector
}

// CreateInvite issues a single-use invitation code for an address.
func (a *Admin) CreateInvite(ctx context.Context, email string) (code string, expires time.Time, err error) {
	res, err := a.identity.AdminCreateInvite.Handle(ctx, identitycmd.AdminCreateInvite{Email: email})
	if err != nil {
		return "", time.Time{}, err
	}
	return res.Code, res.Expires, nil
}

// CreateUser creates a verified account directly.
func (a *Admin) CreateUser(ctx context.Context, email, plainPassword string) (ids.ID, error) {
	return a.identity.AdminCreateUser.Handle(ctx, identitycmd.AdminCreateUser{Email: email, Password: plainPassword})
}

// RevokeSessions ends every session of the account with this address.
func (a *Admin) RevokeSessions(ctx context.Context, email string) error {
	return a.identity.AdminRevokeSessions.Handle(ctx, identitycmd.AdminRevokeSessions{Email: email})
}

// DeleteAccount erases the account with this address (no password).
func (a *Admin) DeleteAccount(ctx context.Context, email string) error {
	return a.identity.AdminDeleteAccount.Handle(ctx, identitycmd.AdminDeleteAccount{Email: email})
}

// ListFailedJobs returns redacted metadata for discarded (DLQ) jobs.
func (a *Admin) ListFailedJobs(ctx context.Context, limit int) ([]jobs.DeadLetterItem, error) {
	return a.jobs.ListDiscarded(ctx, limit)
}

// RetryFailedJob re-enqueues a single discarded job by ID.
func (a *Admin) RetryFailedJob(ctx context.Context, jobID int64) error {
	return a.jobs.RetryDiscarded(ctx, jobID)
}

// JobStats returns current job counts by state.
func (a *Admin) JobStats(ctx context.Context) (jobs.QueueStats, error) {
	return a.jobs.Stats(ctx)
}

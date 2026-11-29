package bootstrap

import (
	"context"
	"time"

	identitysvc "example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/ids"
)

// Admin exposes operator actions. They run with the authority of whoever has
// shell access to the server, not on behalf of an API caller, so they are
// reachable only through the `app admin` command (and tests).
type Admin struct {
	svc *identitysvc.Service
}

// CreateInvite issues a single-use invitation code for an address.
func (a *Admin) CreateInvite(ctx context.Context, email string) (code string, expires time.Time, err error) {
	return a.svc.CreateInvite(ctx, email)
}

// CreateUser creates a verified account directly.
func (a *Admin) CreateUser(ctx context.Context, email, plainPassword string) (ids.ID, error) {
	return a.svc.CreateUser(ctx, email, plainPassword)
}

// RevokeSessions ends every session of the account with this address.
func (a *Admin) RevokeSessions(ctx context.Context, email string) error {
	return a.svc.RevokeSessionsOf(ctx, email)
}

// DeleteAccount erases the account with this address (the operator's version of
// POST /v1/me/delete: no password).
func (a *Admin) DeleteAccount(ctx context.Context, email string) error {
	return a.svc.DeleteAccountOf(ctx, email)
}

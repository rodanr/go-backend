// Package worker is the background entry point of the notes feature, next to
// httpapi (HTTP): it registers the event subscribers and calls use cases on the
// feature's Service. It holds no business rules and no SQL.
package worker

import (
	"context"

	identityevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/notes/service"
	"example.com/go-backend/internal/platform/events"
)

// eraseSubscriber is stored with each delivery job: it must never change.
const eraseSubscriber = "notes.erase_on_account_deleted"

// Register subscribes the notes feature to the public events of other features it
// reacts to: when an account is deleted, the user's notes go with it.
func Register(reg *events.Registry, svc *service.Service) {
	events.Subscribe(reg, eraseSubscriber, identityevents.TypeAccountDeleted, 1,
		func(ctx context.Context, _ events.Envelope, p identityevents.AccountDeletedV1) error {
			return svc.EraseOwner(ctx, p.UserID)
		})
}

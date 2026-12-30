// Package worker is the inbound async adapter of the notes feature: it
// subscribes to public cross-feature events and invokes inbound command ports.
package worker

import (
	"context"

	identityevents "example.com/go-backend/internal/features/identity/events"
	"example.com/go-backend/internal/features/notes/ports"
	"example.com/go-backend/internal/platform/events"
)

// eraseSubscriber is stored with each delivery job: it must never change.
const eraseSubscriber = "notes.erase_on_account_deleted"

// Register subscribes the notes feature to cross-feature events it reacts to.
func Register(reg *events.Registry, cmds ports.Commands) {
	events.Subscribe(reg, eraseSubscriber, identityevents.TypeAccountDeleted, 1,
		func(ctx context.Context, _ events.Envelope, p identityevents.AccountDeletedV1) error {
			return cmds.EraseOwner.Handle(ctx, ports.EraseOwnerNotesCommand{OwnerID: p.UserID})
		})
}

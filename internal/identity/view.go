package identity

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// View is the read model of an account.
type View struct {
	ID            ids.ID
	Email         string
	EmailVerified bool
	CreatedAt     time.Time
}

// ViewOf builds the read model from a snapshot.
func ViewOf(s State) View {
	return View{ID: s.ID, Email: s.Email, EmailVerified: s.EmailVerifiedAt != nil, CreatedAt: s.CreatedAt}
}

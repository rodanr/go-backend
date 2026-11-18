package service

import (
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/platform/ids"
)

// Account is the read model of a user returned by the service. It carries no
// credential, so the password hash cannot leak through an API response or a log.
type Account struct {
	ID            ids.ID
	Email         string
	EmailVerified bool
	CreatedAt     time.Time
}

func accountOf(u *domain.User) Account {
	return Account{ID: u.ID, Email: u.Email.String(), EmailVerified: u.Verified(), CreatedAt: u.CreatedAt}
}

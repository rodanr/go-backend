package service

import (
	"context"

	"example.com/go-backend/internal/identity/domain"
)

// PasswordHasher hashes and verifies passwords. *password.Hasher satisfies it.
type PasswordHasher interface {
	Hash(ctx context.Context, plain string) (string, error)
	Verify(ctx context.Context, plain, encoded string) (ok, needsRehash bool, err error)
	// DummyVerify burns the time of a real verification, for unknown accounts.
	DummyVerify(ctx context.Context, plain string)
}

// Message is a transactional email.
type Message struct {
	To      string
	Subject string
	Text    string
}

// Mailer delivers transactional email. Implementations must return quickly
// (enqueue the message, do not talk SMTP inline): the time a request spends here
// must not depend on whether the account exists, or response timing would reveal
// which addresses are registered. Delivery failures never fail the user's request.
type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// Token prefixes used by this module.
const (
	prefixAccess  = domain.TokenPrefixAccess
	prefixRefresh = domain.TokenPrefixRefresh
	prefixEmail   = domain.TokenPrefixEmail
	prefixInvite  = domain.TokenPrefixInvite
)

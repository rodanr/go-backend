// Package app holds the use cases of the identity module: one file and one
// Service method per use case. It orchestrates hashing, tokens and the Store; the
// rules about emails, passwords and throttling live in the identity domain.
package app

import (
	"log/slog"
	"time"

	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/clock"
)

// Config holds the tunable policy of the module.
type Config struct {
	// OpenSignup lets anyone register (their email must then be verified).
	// When false, registration requires an invitation.
	OpenSignup bool
	// PublicURL, when set, is the base URL of the client application used to
	// build links in emails. Without it emails contain the bare token.
	PublicURL string

	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	VerifyEmailTTL time.Duration
	ResetTTL       time.Duration
	InviteTTL      time.Duration
}

// DefaultConfig returns the recommended lifetimes with invite-only signup.
func DefaultConfig() Config {
	return Config{
		AccessTTL:      15 * time.Minute,
		RefreshTTL:     30 * 24 * time.Hour,
		VerifyEmailTTL: 24 * time.Hour,
		ResetTTL:       time.Hour,
		InviteTTL:      7 * 24 * time.Hour,
	}
}

// Service is the identity application service.
type Service struct {
	store  *postgres.Store
	hasher PasswordHasher
	mailer Mailer
	clock  clock.Clock
	log    *slog.Logger
	cfg    Config
}

// NewService returns a Service.
func NewService(store *postgres.Store, hasher PasswordHasher, mailer Mailer, clk clock.Clock, log *slog.Logger, cfg Config) *Service {
	return &Service{store: store, hasher: hasher, mailer: mailer, clock: clk, log: log, cfg: cfg}
}

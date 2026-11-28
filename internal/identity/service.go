// Package identity is the identity feature: accounts, sessions, tokens, email
// verification and password recovery. It holds the User entity, Email and the
// password policy with their rules, the error codes, the Repository interface,
// and the Service with one file per use case (hashing, tokens, mail, and the
// events that happened). Business code lives here and does no I/O of its own: it
// imports no net/http, SQL or generated code. Plumbing is in identity/postgres
// (storage), identity/httpapi (HTTP) and identity/worker (jobs and subscribers).
package identity

import (
	"log/slog"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/ratelimit"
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

// Service holds the identity use cases.
type Service struct {
	repo   Repository
	hasher PasswordHasher
	mailer Mailer
	limits ratelimit.Limiter
	jobs   *jobs.Client
	clock  clock.Clock
	log    *slog.Logger
	cfg    Config
}

// NewService returns a Service.
func NewService(repo Repository, hasher PasswordHasher, mailer Mailer, limits ratelimit.Limiter, jobClient *jobs.Client, clk clock.Clock, log *slog.Logger, cfg Config) *Service {
	return &Service{repo: repo, hasher: hasher, mailer: mailer, limits: limits, jobs: jobClient, clock: clk, log: log, cfg: cfg}
}

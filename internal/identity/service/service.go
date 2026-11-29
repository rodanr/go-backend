// Package service holds the identity use cases: it orchestrates hashing, tokens,
// mail and the domain.Repository, and says which events happened. The rules live
// in identity/domain. It never imports net/http, SQL or generated code.
package service

import (
	"log/slog"
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/ratelimit"
)

// Config holds the tunable policy of the feature.
type Config struct {
	// OpenSignup lets anyone register (their email must then be verified).
	// When false, registration requires an invitation.
	OpenSignup bool
	// PublicURL, when set, is the base URL of the client application used to
	// build links in emails. Without it emails contain the bare token.
	PublicURL string

	AccessTTL  time.Duration
	RefreshTTL time.Duration
	// MaxSessionAge is the longest a session lives, however often its refresh
	// token is rotated: after it, signing in again is required.
	MaxSessionAge  time.Duration
	VerifyEmailTTL time.Duration
	ResetTTL       time.Duration
	InviteTTL      time.Duration
}

// DefaultConfig returns the recommended lifetimes with invite-only signup.
func DefaultConfig() Config {
	return Config{
		AccessTTL:      15 * time.Minute,
		RefreshTTL:     30 * 24 * time.Hour,
		MaxSessionAge:  90 * 24 * time.Hour,
		VerifyEmailTTL: 24 * time.Hour,
		ResetTTL:       time.Hour,
		InviteTTL:      7 * 24 * time.Hour,
	}
}

// Service holds the identity use cases.
type Service struct {
	repo   domain.Repository
	hasher PasswordHasher
	mailer Mailer
	limits ratelimit.Limiter
	jobs   *jobs.Client
	clock  clock.Clock
	log    *slog.Logger
	cfg    Config
}

// NewService returns a Service.
func NewService(repo domain.Repository, hasher PasswordHasher, mailer Mailer, limits ratelimit.Limiter, jobClient *jobs.Client, clk clock.Clock, log *slog.Logger, cfg Config) *Service {
	return &Service{repo: repo, hasher: hasher, mailer: mailer, limits: limits, jobs: jobClient, clock: clk, log: log, cfg: cfg}
}

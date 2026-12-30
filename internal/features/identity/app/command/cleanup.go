package command

import (
	"context"
	"log/slog"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
)

const (
	tokenRetention   = 24 * time.Hour
	sessionRetention = 30 * 24 * time.Hour
)

// Cleanup purges expired tokens, invites, revoked sessions and old audit rows.
type Cleanup struct{}

// CleanupHandler is the decorated handler contract for Cleanup.
type CleanupHandler = cqrs.CommandHandler[Cleanup]

// Cleaner deletes expired tokens, invites, revoked sessions and old audit entries.
type Cleaner interface {
	Cleanup(ctx context.Context, c domain.CleanupCutoffs) (domain.CleanupResult, error)
}

type cleanupHandler struct {
	cleaner Cleaner
	clock   clock.Clock
	log     *slog.Logger
}

// NewCleanupHandler returns a CleanupHandler.
func NewCleanupHandler(cleaner Cleaner, clk clock.Clock, log *slog.Logger) CleanupHandler {
	return &cleanupHandler{cleaner: cleaner, clock: clk, log: log}
}

func (h *cleanupHandler) Handle(ctx context.Context, _ Cleanup) error {
	now := h.clock.Now()
	res, err := h.cleaner.Cleanup(ctx, domain.CleanupCutoffs{
		Tokens:  now.Add(-tokenRetention),
		Session: now.Add(-sessionRetention),
	})
	if err != nil {
		return err
	}
	h.log.InfoContext(ctx, "identity cleanup",
		"access_tokens", res.AccessTokens, "refresh_tokens", res.RefreshTokens,
		"email_tokens", res.EmailTokens, "invites", res.Invites,
		"sessions", res.Sessions, "audit_entries", res.AuditEntries)
	return nil
}

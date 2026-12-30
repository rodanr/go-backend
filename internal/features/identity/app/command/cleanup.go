package command

import (
	"context"
	"log/slog"
	"time"

	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
)

const (
	tokenRetention   = 24 * time.Hour
	sessionRetention = 30 * 24 * time.Hour
)

// CleanupHandler deletes expired tokens, invites, revoked sessions and old audit entries.
type CleanupHandler struct {
	cleaner ports.Cleaner
	clock   clock.Clock
	log     *slog.Logger
}

// NewCleanupHandler returns a CleanupHandler.
func NewCleanupHandler(cleaner ports.Cleaner, clk clock.Clock, log *slog.Logger) *CleanupHandler {
	return &CleanupHandler{cleaner: cleaner, clock: clk, log: log}
}

// Handle implements cqrs.CommandHandler[ports.CleanupCommand].
func (h *CleanupHandler) Handle(ctx context.Context, _ ports.CleanupCommand) error {
	now := h.clock.Now()
	res, err := h.cleaner.Cleanup(ctx, ports.CleanupCutoffs{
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

package command

import (
	"context"
	"log/slog"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/token"
)

// RefreshHandler rotates a single-use refresh token.
type RefreshHandler struct {
	sessions ports.SessionStore
	clock    clock.Clock
	log      *slog.Logger
	cfg      ports.Config
}

// NewRefreshHandler returns a RefreshHandler.
func NewRefreshHandler(sessions ports.SessionStore, clk clock.Clock, log *slog.Logger, cfg ports.Config) *RefreshHandler {
	return &RefreshHandler{sessions: sessions, clock: clk, log: log, cfg: cfg}
}

// Handle implements cqrs.CommandResultHandler[ports.RefreshSessionCommand, ports.SessionTokens].
func (h *RefreshHandler) Handle(ctx context.Context, cmd ports.RefreshSessionCommand) (ports.SessionTokens, error) {
	if !token.WellFormed(cmd.RefreshToken, domain.TokenPrefixRefresh) {
		return ports.SessionTokens{}, domain.ErrInvalidRefresh
	}
	now := h.clock.Now()
	sess, tokens, err := newSessionTokens(h.cfg, now)
	if err != nil {
		return ports.SessionTokens{}, err
	}

	res, err := h.sessions.RotateRefresh(ctx, token.Hash(cmd.RefreshToken), tokens, now, now.Add(-h.cfg.MaxSessionAge))
	if err != nil {
		return ports.SessionTokens{}, err
	}
	switch res.Outcome {
	case ports.Rotated:
		return sess, nil
	case ports.Reused:
		h.log.WarnContext(ctx, "refresh token reuse detected; session revoked", "session_id", res.SessionID)
		return ports.SessionTokens{}, domain.ErrInvalidRefresh
	default:
		return ports.SessionTokens{}, domain.ErrInvalidRefresh
	}
}

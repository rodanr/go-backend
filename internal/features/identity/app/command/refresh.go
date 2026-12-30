package command

import (
	"context"
	"log/slog"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/token"
)

// RefreshSession rotates a single-use refresh token.
type RefreshSession struct {
	RefreshToken string
}

// RefreshHandlerContract is the decorated handler contract for RefreshSession.
type RefreshHandlerContract = cqrs.CommandResultHandler[RefreshSession, SessionTokens]

// RefreshHandler rotates a single-use refresh token.
type RefreshHandler struct {
	sessions SessionStore
	clock    clock.Clock
	log      *slog.Logger
	cfg      Config
}

// NewRefreshHandler returns a RefreshHandler.
func NewRefreshHandler(sessions SessionStore, clk clock.Clock, log *slog.Logger, cfg Config) *RefreshHandler {
	return &RefreshHandler{sessions: sessions, clock: clk, log: log, cfg: cfg}
}

// Handle implements RefreshHandlerContract.
func (h *RefreshHandler) Handle(ctx context.Context, cmd RefreshSession) (SessionTokens, error) {
	if !token.WellFormed(cmd.RefreshToken, domain.TokenPrefixRefresh) {
		return SessionTokens{}, domain.ErrInvalidRefresh
	}
	now := h.clock.Now()
	sess, tokens, err := newSessionTokens(h.cfg, now)
	if err != nil {
		return SessionTokens{}, err
	}

	res, err := h.sessions.RotateRefresh(ctx, token.Hash(cmd.RefreshToken), tokens, now, now.Add(-h.cfg.MaxSessionAge))
	if err != nil {
		return SessionTokens{}, err
	}
	switch res.Outcome {
	case domain.Rotated:
		return sess, nil
	case domain.Reused:
		h.log.WarnContext(ctx, "refresh token reuse detected; session revoked", "session_id", res.SessionID)
		return SessionTokens{}, domain.ErrInvalidRefresh
	default:
		return SessionTokens{}, domain.ErrInvalidRefresh
	}
}

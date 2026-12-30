package command

import (
	"context"

	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
)

// LogoutHandler ends the caller's current session.
type LogoutHandler struct {
	sessions ports.SessionStore
	clock    clock.Clock
}

// NewLogoutHandler returns a LogoutHandler.
func NewLogoutHandler(sessions ports.SessionStore, clk clock.Clock) *LogoutHandler {
	return &LogoutHandler{sessions: sessions, clock: clk}
}

// Handle implements cqrs.CommandHandler[ports.LogoutCommand].
func (h *LogoutHandler) Handle(ctx context.Context, cmd ports.LogoutCommand) error {
	return h.sessions.RevokeSession(ctx, cmd.SessionID, h.clock.Now())
}

// LogoutAllHandler ends every session of a user.
type LogoutAllHandler struct {
	sessions ports.SessionStore
	clock    clock.Clock
}

// NewLogoutAllHandler returns a LogoutAllHandler.
func NewLogoutAllHandler(sessions ports.SessionStore, clk clock.Clock) *LogoutAllHandler {
	return &LogoutAllHandler{sessions: sessions, clock: clk}
}

// Handle implements cqrs.CommandHandler[ports.LogoutAllCommand].
func (h *LogoutAllHandler) Handle(ctx context.Context, cmd ports.LogoutAllCommand) error {
	return h.sessions.RevokeAllSessions(ctx, cmd.UserID, h.clock.Now())
}

// RevokeSessionHandler ends one session owned by the caller.
type RevokeSessionHandler struct {
	sessions ports.SessionStore
	clock    clock.Clock
}

// NewRevokeSessionHandler returns a RevokeSessionHandler.
func NewRevokeSessionHandler(sessions ports.SessionStore, clk clock.Clock) *RevokeSessionHandler {
	return &RevokeSessionHandler{sessions: sessions, clock: clk}
}

// Handle implements cqrs.CommandHandler[ports.RevokeSessionCommand].
func (h *RevokeSessionHandler) Handle(ctx context.Context, cmd ports.RevokeSessionCommand) error {
	return h.sessions.RevokeUserSession(ctx, cmd.UserID, cmd.SessionID, h.clock.Now())
}

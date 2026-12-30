package command

import (
	"context"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
)

// Logout ends the caller's current session.
type Logout struct {
	SessionID ids.ID
}

// LogoutHandlerContract is the decorated handler contract for Logout.
type LogoutHandlerContract = cqrs.CommandHandler[Logout]

// LogoutHandler ends the caller's current session.
type LogoutHandler struct {
	sessions SessionStore
	clock    clock.Clock
}

// NewLogoutHandler returns a LogoutHandler.
func NewLogoutHandler(sessions SessionStore, clk clock.Clock) *LogoutHandler {
	return &LogoutHandler{sessions: sessions, clock: clk}
}

// Handle implements LogoutHandlerContract.
func (h *LogoutHandler) Handle(ctx context.Context, cmd Logout) error {
	return h.sessions.RevokeSession(ctx, cmd.SessionID, h.clock.Now())
}

// LogoutAll ends all sessions of UserID.
type LogoutAll struct {
	UserID ids.ID
}

// LogoutAllHandlerContract is the decorated handler contract for LogoutAll.
type LogoutAllHandlerContract = cqrs.CommandHandler[LogoutAll]

// LogoutAllHandler ends every session of a user.
type LogoutAllHandler struct {
	sessions SessionStore
	clock    clock.Clock
}

// NewLogoutAllHandler returns a LogoutAllHandler.
func NewLogoutAllHandler(sessions SessionStore, clk clock.Clock) *LogoutAllHandler {
	return &LogoutAllHandler{sessions: sessions, clock: clk}
}

// Handle implements LogoutAllHandlerContract.
func (h *LogoutAllHandler) Handle(ctx context.Context, cmd LogoutAll) error {
	return h.sessions.RevokeAllSessions(ctx, cmd.UserID, h.clock.Now())
}

// RevokeSession ends one specific session owned by UserID.
type RevokeSession struct {
	UserID    ids.ID
	SessionID ids.ID
}

// RevokeSessionHandlerContract is the decorated handler contract for RevokeSession.
type RevokeSessionHandlerContract = cqrs.CommandHandler[RevokeSession]

// RevokeSessionHandler ends one session owned by the caller.
type RevokeSessionHandler struct {
	sessions SessionStore
	clock    clock.Clock
}

// NewRevokeSessionHandler returns a RevokeSessionHandler.
func NewRevokeSessionHandler(sessions SessionStore, clk clock.Clock) *RevokeSessionHandler {
	return &RevokeSessionHandler{sessions: sessions, clock: clk}
}

// Handle implements RevokeSessionHandlerContract.
func (h *RevokeSessionHandler) Handle(ctx context.Context, cmd RevokeSession) error {
	return h.sessions.RevokeUserSession(ctx, cmd.UserID, cmd.SessionID, h.clock.Now())
}

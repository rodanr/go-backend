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

// LogoutHandler is the decorated handler contract for Logout.
type LogoutHandler = cqrs.CommandHandler[Logout]

type logoutHandler struct {
	sessions SessionStore
	clock    clock.Clock
}

// NewLogoutHandler returns a LogoutHandler.
func NewLogoutHandler(sessions SessionStore, clk clock.Clock) LogoutHandler {
	return &logoutHandler{sessions: sessions, clock: clk}
}

func (h *logoutHandler) Handle(ctx context.Context, cmd Logout) error {
	return h.sessions.RevokeSession(ctx, cmd.SessionID, h.clock.Now())
}

// LogoutAll ends all sessions of UserID.
type LogoutAll struct {
	UserID ids.ID
}

// LogoutAllHandler is the decorated handler contract for LogoutAll.
type LogoutAllHandler = cqrs.CommandHandler[LogoutAll]

type logoutAllHandler struct {
	sessions SessionStore
	clock    clock.Clock
}

// NewLogoutAllHandler returns a LogoutAllHandler.
func NewLogoutAllHandler(sessions SessionStore, clk clock.Clock) LogoutAllHandler {
	return &logoutAllHandler{sessions: sessions, clock: clk}
}

func (h *logoutAllHandler) Handle(ctx context.Context, cmd LogoutAll) error {
	return h.sessions.RevokeAllSessions(ctx, cmd.UserID, h.clock.Now())
}

// RevokeSession ends one specific session owned by UserID.
type RevokeSession struct {
	UserID    ids.ID
	SessionID ids.ID
}

// RevokeSessionHandler is the decorated handler contract for RevokeSession.
type RevokeSessionHandler = cqrs.CommandHandler[RevokeSession]

type revokeSessionHandler struct {
	sessions SessionStore
	clock    clock.Clock
}

// NewRevokeSessionHandler returns a RevokeSessionHandler.
func NewRevokeSessionHandler(sessions SessionStore, clk clock.Clock) RevokeSessionHandler {
	return &revokeSessionHandler{sessions: sessions, clock: clk}
}

func (h *revokeSessionHandler) Handle(ctx context.Context, cmd RevokeSession) error {
	return h.sessions.RevokeUserSession(ctx, cmd.UserID, cmd.SessionID, h.clock.Now())
}

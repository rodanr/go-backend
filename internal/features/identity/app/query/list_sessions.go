package query

import (
	"context"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
)

const maxListedSessions = 50

// SessionInfo is a raw active session record returned by SessionReader.
type SessionInfo struct {
	ID        ids.ID
	CreatedAt time.Time
}

// SessionView is one active session as seen by its owner.
type SessionView struct {
	ID        ids.ID
	CreatedAt time.Time
	ExpiresAt time.Time
	Current   bool
}

// ListSessions lists the caller's active sessions.
type ListSessions struct {
	UserID           ids.ID
	CurrentSessionID ids.ID
}

// ListSessionsHandler is the decorated handler contract for ListSessions.
type ListSessionsHandler = cqrs.QueryHandler[ListSessions, []SessionView]

// SessionReader lists active sessions of a user.
type SessionReader interface {
	ListSessions(ctx context.Context, userID ids.ID, now, oldestSession time.Time, limit int) ([]SessionInfo, error)
}

type listSessionsHandler struct {
	reader        SessionReader
	clock         clock.Clock
	maxSessionAge time.Duration
}

// NewListSessionsHandler returns a ListSessionsHandler.
func NewListSessionsHandler(reader SessionReader, clk clock.Clock, maxSessionAge time.Duration) ListSessionsHandler {
	return &listSessionsHandler{reader: reader, clock: clk, maxSessionAge: maxSessionAge}
}

func (h *listSessionsHandler) Handle(ctx context.Context, q ListSessions) ([]SessionView, error) {
	now := h.clock.Now()
	rows, err := h.reader.ListSessions(ctx, q.UserID, now, now.Add(-h.maxSessionAge), maxListedSessions)
	if err != nil {
		return nil, err
	}
	out := make([]SessionView, len(rows))
	for i, r := range rows {
		out[i] = SessionView{
			ID:        r.ID,
			CreatedAt: r.CreatedAt,
			ExpiresAt: r.CreatedAt.Add(h.maxSessionAge),
			Current:   r.ID == q.CurrentSessionID,
		}
	}
	return out, nil
}

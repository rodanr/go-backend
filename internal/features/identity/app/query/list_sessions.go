package query

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
)

const maxListedSessions = 50

// ListSessionsHandler lists the caller's active refreshable sessions.
type ListSessionsHandler struct {
	reader        ports.SessionReader
	clock         clock.Clock
	maxSessionAge time.Duration
}

// NewListSessionsHandler returns a ListSessionsHandler.
func NewListSessionsHandler(reader ports.SessionReader, clk clock.Clock, maxSessionAge time.Duration) *ListSessionsHandler {
	return &ListSessionsHandler{reader: reader, clock: clk, maxSessionAge: maxSessionAge}
}

// Handle implements cqrs.QueryHandler[ports.ListSessionsQuery, []ports.SessionView].
func (h *ListSessionsHandler) Handle(ctx context.Context, q ports.ListSessionsQuery) ([]ports.SessionView, error) {
	now := h.clock.Now()
	rows, err := h.reader.ListSessions(ctx, q.UserID, now, now.Add(-h.maxSessionAge), maxListedSessions)
	if err != nil {
		return nil, err
	}
	out := make([]ports.SessionView, len(rows))
	for i, r := range rows {
		out[i] = ports.SessionView{
			ID:        r.ID,
			CreatedAt: r.CreatedAt,
			ExpiresAt: r.CreatedAt.Add(h.maxSessionAge),
			Current:   r.ID == q.CurrentSessionID,
		}
	}
	return out, nil
}

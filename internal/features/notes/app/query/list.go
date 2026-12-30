package query

import (
	"context"

	"example.com/go-backend/internal/features/notes/ports"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/page"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// ListHandler returns a keyset-paginated page of the caller's notes.
type ListHandler struct {
	reader ports.NoteReader
}

// NewListHandler returns a ListHandler.
func NewListHandler(reader ports.NoteReader) *ListHandler { return &ListHandler{reader: reader} }

// Handle implements cqrs.QueryHandler[ports.ListNotesQuery, ports.NotePage].
func (h *ListHandler) Handle(ctx context.Context, q ports.ListNotesQuery) (ports.NotePage, error) {
	var after *ids.ID
	if q.Cursor != "" {
		id, err := page.Decode(q.Cursor)
		if err != nil {
			return ports.NotePage{}, err
		}
		after = &id
	}

	limit := page.Limit(q.Limit, defaultPageSize, maxPageSize)
	rows, err := h.reader.List(ctx, ports.ListParams{
		OwnerID:         q.OwnerID,
		IncludeArchived: q.IncludeArchived,
		After:           after,
		Limit:           limit + 1,
	})
	if err != nil {
		return ports.NotePage{}, err
	}

	items, more := page.Trim(rows, limit)
	res := ports.NotePage{Items: items}
	if more {
		res.NextCursor = page.Encode(items[len(items)-1].ID)
	}
	return res, nil
}

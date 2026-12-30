package query

import (
	"context"

	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/page"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// NotePage is one keyset-paginated page of NoteViews.
type NotePage struct {
	Items      []NoteView
	NextCursor string
}

// ListParams selects a page of an owner's notes, newest first.
type ListParams struct {
	OwnerID         ids.ID
	IncludeArchived bool
	After           *ids.ID
	Limit           int
}

// ListNotes pages through OwnerID's notes, newest first.
type ListNotes struct {
	OwnerID         ids.ID
	Limit           *int
	Cursor          string
	IncludeArchived bool
}

// ListNotesHandler is the decorated handler contract for ListNotes.
type ListNotesHandler = cqrs.QueryHandler[ListNotes, NotePage]

// NoteLister reads paginated NoteView projections.
type NoteLister interface {
	List(ctx context.Context, p ListParams) ([]NoteView, error)
}

// ListHandler returns a keyset-paginated page of the caller's notes.
type ListHandler struct {
	reader NoteLister
}

// NewListHandler returns a ListHandler.
func NewListHandler(reader NoteLister) *ListHandler { return &ListHandler{reader: reader} }

// Handle implements ListNotesHandler.
func (h *ListHandler) Handle(ctx context.Context, q ListNotes) (NotePage, error) {
	var after *ids.ID
	if q.Cursor != "" {
		id, err := page.Decode(q.Cursor)
		if err != nil {
			return NotePage{}, err
		}
		after = &id
	}

	limit := page.Limit(q.Limit, defaultPageSize, maxPageSize)
	rows, err := h.reader.List(ctx, ListParams{
		OwnerID:         q.OwnerID,
		IncludeArchived: q.IncludeArchived,
		After:           after,
		Limit:           limit + 1,
	})
	if err != nil {
		return NotePage{}, err
	}

	items, more := page.Trim(rows, limit)
	res := NotePage{Items: items}
	if more {
		res.NextCursor = page.Encode(items[len(items)-1].ID)
	}
	return res, nil
}

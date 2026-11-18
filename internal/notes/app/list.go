package app

import (
	"context"

	"example.com/go-backend/internal/notes"
	notespg "example.com/go-backend/internal/notes/postgres"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/page"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// ListQuery pages through the caller's notes, newest first.
type ListQuery struct {
	OwnerID         ids.ID
	Limit           *int   // nil = default
	Cursor          string // opaque, from a previous ListResult
	IncludeArchived bool
}

// ListResult is one page.
type ListResult struct {
	Items      []notes.View
	NextCursor string // empty on the last page
}

// List returns a page of notes.
func (s *Service) List(ctx context.Context, q ListQuery) (ListResult, error) {
	var after *ids.ID
	if q.Cursor != "" {
		id, err := page.Decode(q.Cursor)
		if err != nil {
			return ListResult{}, err
		}
		after = &id
	}

	limit := page.Limit(q.Limit, defaultPageSize, maxPageSize)
	// Ask for one extra row: its existence tells us there is a next page.
	rows, err := s.store.List(ctx, notespg.ListParams{
		Owner: q.OwnerID, IncludeArchived: q.IncludeArchived, After: after, Limit: limit + 1,
	})
	if err != nil {
		return ListResult{}, err
	}

	items, more := page.Trim(rows, limit)
	res := ListResult{Items: items}
	if more {
		res.NextCursor = page.Encode(items[len(items)-1].ID)
	}
	return res, nil
}

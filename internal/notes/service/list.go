package service

import (
	"context"

	"example.com/go-backend/internal/notes/domain"

	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/page"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// ListInput pages through the caller's notes, newest first.
type ListInput struct {
	Limit           *int   // nil = default
	Cursor          string // opaque, from a previous ListPage
	IncludeArchived bool
}

// ListPage is one page of notes.
type ListPage struct {
	Items      []*domain.Note
	NextCursor string // empty on the last page
}

// List returns a page of the owner's notes.
func (s *Service) List(ctx context.Context, owner ids.ID, in ListInput) (ListPage, error) {
	var after *ids.ID
	if in.Cursor != "" {
		id, err := page.Decode(in.Cursor)
		if err != nil {
			return ListPage{}, err
		}
		after = &id
	}

	limit := page.Limit(in.Limit, defaultPageSize, maxPageSize)
	// Ask for one extra row: its existence tells us there is a next page.
	rows, err := s.repo.List(ctx, domain.ListParams{
		Owner: owner, IncludeArchived: in.IncludeArchived, After: after, Limit: limit + 1,
	})
	if err != nil {
		return ListPage{}, err
	}

	items, more := page.Trim(rows, limit)
	res := ListPage{Items: items}
	if more {
		res.NextCursor = page.Encode(items[len(items)-1].ID)
	}
	return res, nil
}

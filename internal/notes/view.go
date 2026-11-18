package notes

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// View is the read model returned by queries. Queries skip the aggregate: they
// read rows straight into flat views.
type View struct {
	ID         ids.ID
	Title      string
	Body       string
	Archived   bool
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int
}

// ViewOf builds the read model from a persistence snapshot.
func ViewOf(s State) View {
	return View{
		ID: s.ID, Title: s.Title, Body: s.Body,
		Archived: s.ArchivedAt != nil, ArchivedAt: s.ArchivedAt,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, Version: s.Version,
	}
}

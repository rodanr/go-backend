package query_test

import (
	"context"
	"testing"

	"example.com/go-backend/internal/features/notes/app/query"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

type stubNoteReader struct {
	items []query.NoteView
}

func (s stubNoteReader) Get(_ context.Context, id, ownerID ids.ID) (query.NoteView, error) {
	for _, n := range s.items {
		if n.ID == id && n.OwnerID == ownerID {
			return n, nil
		}
	}
	return query.NoteView{}, errs.ErrNotFound
}

func (s stubNoteReader) List(_ context.Context, p query.ListParams) ([]query.NoteView, error) {
	var out []query.NoteView
	for _, n := range s.items {
		if n.OwnerID != p.OwnerID {
			continue
		}
		if !p.IncludeArchived && n.Archived {
			continue
		}
		out = append(out, n)
		if len(out) >= p.Limit {
			break
		}
	}
	return out, nil
}

func TestGetAndListQueriesWithoutDocker(t *testing.T) {
	t.Parallel()

	owner := ids.New()
	n1 := query.NoteView{ID: ids.New(), OwnerID: owner, Title: "One"}
	n2 := query.NoteView{ID: ids.New(), OwnerID: owner, Title: "Two"}
	n3 := query.NoteView{ID: ids.New(), OwnerID: owner, Title: "Three"}
	reader := stubNoteReader{items: []query.NoteView{n3, n2, n1}}

	got, err := query.NewGetHandler(reader).Handle(context.Background(), query.GetNote{OwnerID: owner, NoteID: n2.ID})
	if err != nil || got.Title != "Two" {
		t.Fatalf("Get = (%+v, %v)", got, err)
	}

	limit := 2
	pg, err := query.NewListHandler(reader).Handle(context.Background(), query.ListNotes{OwnerID: owner, Limit: &limit})
	if err != nil || len(pg.Items) != 2 || pg.NextCursor == "" {
		t.Fatalf("List = (%+v, %v), want 2 items + cursor", pg, err)
	}
}

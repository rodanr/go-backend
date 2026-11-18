package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/notes/app"
	notespg "example.com/go-backend/internal/notes/postgres"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/testutil"
)

var fixedNow = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func newService(t *testing.T) (*app.Service, *pgxpool.Pool) {
	t.Helper()
	pool := testutil.NewDB(t)
	return app.NewService(notespg.NewStore(pool, events.Discard{}), clock.Fixed(fixedNow)), pool
}

func intp(v int) *int { return &v }

func TestCreateGetAndOwnership(t *testing.T) {
	t.Parallel()
	svc, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)

	created, err := svc.Create(ctx, app.CreateCmd{OwnerID: owner, Title: "  Plan  ", Body: "ship it"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "Plan" || created.Version != 1 || !created.CreatedAt.Equal(fixedNow) {
		t.Fatalf("created = %+v", created)
	}

	got, err := svc.Get(ctx, app.GetQuery{ID: created.ID, OwnerID: owner})
	if err != nil || got.ID != created.ID {
		t.Fatalf("Get: %+v %v", got, err)
	}
	if _, err := svc.Get(ctx, app.GetQuery{ID: created.ID, OwnerID: ids.New()}); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a stranger must get not found, got %v", err)
	}
}

func TestCreateRejectsInvalidInputWithFieldErrors(t *testing.T) {
	t.Parallel()
	svc, pool := newService(t)
	_ = pool

	_, err := svc.Create(context.Background(), app.CreateCmd{OwnerID: ids.New(), Title: " "})

	e, ok := errs.As(err)
	if !ok || e.Kind != errs.KindInvalid || len(e.Fields) == 0 {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateWithOptimisticVersion(t *testing.T) {
	t.Parallel()
	svc, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	n, _ := svc.Create(ctx, app.CreateCmd{OwnerID: owner, Title: "v1"})

	updated, err := svc.Update(ctx, app.UpdateCmd{ID: n.ID, ActorID: owner, Title: "v2", IfVersion: intp(1)})
	if err != nil || updated.Version != 2 || updated.Title != "v2" {
		t.Fatalf("updated = %+v err=%v", updated, err)
	}

	_, err = svc.Update(ctx, app.UpdateCmd{ID: n.ID, ActorID: owner, Title: "v3", IfVersion: intp(1)})
	if !errs.Is(err, errs.CodeVersionMismatch) {
		t.Fatalf("stale If-Match: err = %v", err)
	}
	if got, _ := svc.Get(ctx, app.GetQuery{ID: n.ID, OwnerID: owner}); got.Title != "v2" {
		t.Fatalf("stale update must not apply: %+v", got)
	}
}

func TestArchiveThenEditConflicts(t *testing.T) {
	t.Parallel()
	svc, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	n, _ := svc.Create(ctx, app.CreateCmd{OwnerID: owner, Title: "x"})

	if err := svc.Archive(ctx, app.ArchiveCmd{ID: n.ID, ActorID: owner}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Archive(ctx, app.ArchiveCmd{ID: n.ID, ActorID: owner}); !errs.Is(err, "notes.already_archived") {
		t.Fatalf("second archive: %v", err)
	}
	_, err := svc.Update(ctx, app.UpdateCmd{ID: n.ID, ActorID: owner, Title: "y"})
	if !errs.Is(err, "notes.archived") {
		t.Fatalf("editing an archived note: %v", err)
	}
	if err := svc.Archive(ctx, app.ArchiveCmd{ID: n.ID, ActorID: ids.New()}); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a stranger archiving: %v", err)
	}
}

func TestListPaginatesWithOpaqueCursors(t *testing.T) {
	t.Parallel()
	svc, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	for range 5 {
		if _, err := svc.Create(ctx, app.CreateCmd{OwnerID: owner, Title: "n"}); err != nil {
			t.Fatal(err)
		}
	}

	two := 2
	seen := map[ids.ID]bool{}
	var cursor string
	pages := 0
	for {
		res, err := svc.List(ctx, app.ListQuery{OwnerID: owner, Limit: &two, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, it := range res.Items {
			if seen[it.ID] {
				t.Fatalf("note %s returned twice across pages", it.ID)
			}
			seen[it.ID] = true
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	if len(seen) != 5 || pages != 3 {
		t.Fatalf("saw %d notes in %d pages, want 5 in 3", len(seen), pages)
	}
}

func TestListRejectsMalformedCursor(t *testing.T) {
	t.Parallel()
	svc, _ := newService(t)
	_, err := svc.List(context.Background(), app.ListQuery{OwnerID: ids.New(), Cursor: "not-a-cursor"})
	if !errs.Is(err, "request.invalid_cursor") {
		t.Fatalf("err = %v", err)
	}
}

package service_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/notes/domain"
	"example.com/go-backend/internal/notes/postgres"
	"example.com/go-backend/internal/notes/service"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/testutil"
)

var fixedNow = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

// newService builds the real service over the real Postgres repository. The
// outbox is the only fake, because it is a boundary.
func newService(t *testing.T) (*service.Service, *testutil.EventRecorder, *pgxpool.Pool) {
	t.Helper()
	rec := &testutil.EventRecorder{}
	pool := testutil.NewDB(t)
	return service.NewService(postgres.New(pool, rec), clock.Fixed(fixedNow)), rec, pool
}

func TestCreateGetAndOwnership(t *testing.T) {
	t.Parallel()
	svc, rec, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)

	created, err := svc.Create(ctx, owner, service.CreateInput{Title: "  Plan  ", Body: "ship it"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "Plan" || created.Version != 1 || !created.CreatedAt.Equal(fixedNow) {
		t.Fatalf("created = %+v", created)
	}
	if got := rec.Types(); !slices.Equal(got, []string{"notes.note_created"}) {
		t.Fatalf("events = %v, want the creation event", got)
	}

	got, err := svc.Get(ctx, owner, created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("Get: %+v %v", got, err)
	}
	if _, err := svc.Get(ctx, ids.New(), created.ID); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a stranger must get not found, got %v", err)
	}
}

func TestCreateRejectsInvalidInputWithFieldErrors(t *testing.T) {
	t.Parallel()
	svc, rec, _ := newService(t)

	_, err := svc.Create(context.Background(), ids.New(), service.CreateInput{Title: " "})

	e, ok := errs.As(err)
	if !ok || e.Kind != errs.KindInvalid || len(e.Fields) == 0 {
		t.Fatalf("err = %v", err)
	}
	if len(rec.Types()) != 0 {
		t.Fatal("an invalid note must publish nothing")
	}
}

func TestUpdateWithOptimisticVersion(t *testing.T) {
	t.Parallel()
	svc, rec, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	n, _ := svc.Create(ctx, owner, service.CreateInput{Title: "v1"})

	updated, err := svc.Update(ctx, owner, n.ID, service.UpdateInput{Title: "v2", IfVersion: 1})
	if err != nil || updated.Version != 2 || updated.Title != "v2" {
		t.Fatalf("updated = %+v err=%v", updated, err)
	}

	_, err = svc.Update(ctx, owner, n.ID, service.UpdateInput{Title: "v3", IfVersion: 1})
	if !errs.Is(err, errs.CodeVersionMismatch) {
		t.Fatalf("stale If-Match: err = %v", err)
	}
	if got, _ := svc.Get(ctx, owner, n.ID); got.Title != "v2" {
		t.Fatalf("stale update must not apply: %+v", got)
	}
	if got := rec.Types(); !slices.Equal(got, []string{"notes.note_created"}) {
		t.Fatalf("editing publishes no event, got %v", got)
	}
}

func TestArchiveThenEditConflicts(t *testing.T) {
	t.Parallel()
	svc, rec, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	n, _ := svc.Create(ctx, owner, service.CreateInput{Title: "x"})

	if err := svc.Archive(ctx, owner, n.ID); err != nil {
		t.Fatal(err)
	}
	if got := rec.Types(); !slices.Equal(got, []string{"notes.note_created", "notes.note_archived"}) {
		t.Fatalf("events = %v, want creation then archive", got)
	}
	if err := svc.Archive(ctx, owner, n.ID); !errs.Is(err, domain.CodeAlreadyArchived) {
		t.Fatalf("second archive: %v", err)
	}
	if _, err := svc.Update(ctx, owner, n.ID, service.UpdateInput{Title: "y", IfVersion: 2}); !errs.Is(err, domain.CodeArchived) {
		t.Fatalf("editing an archived note: %v", err)
	}
	if err := svc.Archive(ctx, ids.New(), n.ID); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a stranger archiving: %v", err)
	}
	if len(rec.Types()) != 2 {
		t.Fatalf("rejected archives must publish nothing, got %v", rec.Types())
	}
}

func TestListPaginatesWithOpaqueCursors(t *testing.T) {
	t.Parallel()
	svc, _, pool := newService(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	for range 5 {
		if _, err := svc.Create(ctx, owner, service.CreateInput{Title: "n"}); err != nil {
			t.Fatal(err)
		}
	}

	two := 2
	seen := map[ids.ID]bool{}
	var cursor string
	pages := 0
	for {
		res, err := svc.List(ctx, owner, service.ListInput{Limit: &two, Cursor: cursor})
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
	svc, _, _ := newService(t)
	_, err := svc.List(context.Background(), ids.New(), service.ListInput{Cursor: "not-a-cursor"})
	if !errs.Is(err, "request.invalid_cursor") {
		t.Fatalf("err = %v", err)
	}
}

// Event payloads are copied into job rows and kept for a while: ids only, never
// what the user wrote.
func TestEventsCarryNoUserContent(t *testing.T) {
	t.Parallel()
	svc, rec, pool := newService(t)
	owner := testutil.InsertUser(t, pool)

	if _, err := svc.Create(context.Background(), owner, service.CreateInput{Title: "a private title", Body: "a private body"}); err != nil {
		t.Fatal(err)
	}

	for _, payload := range rec.Payloads() {
		if strings.Contains(payload, "private") {
			t.Fatalf("the event payload carries note content: %s", payload)
		}
	}
}

func TestEraseOwnerDeletesOnlyThatUsersNotesAndCanRunAgain(t *testing.T) {
	t.Parallel()
	svc, _, pool := newService(t)
	ctx := context.Background()
	gone := testutil.InsertUser(t, pool)
	kept := testutil.InsertUser(t, pool)
	for i := range 3 {
		if _, err := svc.Create(ctx, gone, service.CreateInput{Title: "doomed " + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	survivor, err := svc.Create(ctx, kept, service.CreateInput{Title: "survivor"})
	if err != nil {
		t.Fatal(err)
	}

	for range 2 { // events are delivered at least once: running it again is harmless
		if err := svc.EraseOwner(ctx, gone); err != nil {
			t.Fatal(err)
		}
	}

	if page, _ := svc.List(ctx, gone, service.ListInput{IncludeArchived: true}); len(page.Items) != 0 {
		t.Fatalf("%d notes left for the deleted user", len(page.Items))
	}
	if _, err := svc.Get(ctx, kept, survivor.ID); err != nil {
		t.Fatalf("another user's note must survive: %v", err)
	}
}

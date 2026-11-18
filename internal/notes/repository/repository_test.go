package repository_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/notes/domain"
	notesevents "example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/notes/repository"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/pg"
	"example.com/go-backend/internal/testutil"
)

func newRepo(t *testing.T) (*repository.Repository, *testutil.EventRecorder, *pgxpool.Pool) {
	t.Helper()
	rec := &testutil.EventRecorder{}
	pool := testutil.NewDB(t)
	return repository.New(pool, rec), rec, pool
}

var now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func created(n *domain.Note) notesevents.Event {
	return notesevents.NoteCreatedV1{NoteID: n.ID, OwnerID: n.OwnerID, Title: n.Title, At: n.CreatedAt}
}

func archived(n *domain.Note, at time.Time) []notesevents.Event {
	return []notesevents.Event{notesevents.NoteArchivedV1{NoteID: n.ID, OwnerID: n.OwnerID, At: at}}
}

func mustCreate(t *testing.T, s *repository.Repository, owner ids.ID, title string, at time.Time) *domain.Note {
	t.Helper()
	n, err := domain.New(ids.New(), owner, title, "body", at)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(context.Background(), n, created(n)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return n
}

func TestCreateThenGetRoundTrips(t *testing.T) {
	t.Parallel()
	s, rec, pool := newRepo(t)
	owner := testutil.InsertUser(t, pool)

	n := mustCreate(t, s, owner, "Groceries", now)

	got, err := s.Get(context.Background(), n.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != n.ID || got.Title != "Groceries" || got.Body != "body" || got.Version != 1 ||
		!got.CreatedAt.Equal(now) || got.Archived() {
		t.Fatalf("got %+v want %+v", got, n)
	}
	if types := rec.Types(); len(types) != 1 || types[0] != "notes.note_created" {
		t.Fatalf("events = %v", types)
	}
}

func TestGetHidesOtherPeoplesNotes(t *testing.T) {
	t.Parallel()
	s, _, pool := newRepo(t)
	n := mustCreate(t, s, testutil.InsertUser(t, pool), "Private", now)

	_, err := s.Get(context.Background(), n.ID, ids.New())

	if !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("err = %v, want not found", err)
	}
}

func TestUpdateSavesBumpsVersionAndPublishesEvents(t *testing.T) {
	t.Parallel()
	s, rec, pool := newRepo(t)
	owner := testutil.InsertUser(t, pool)
	n := mustCreate(t, s, owner, "Old", now)
	id := n.ID

	got, err := s.Update(context.Background(), id, func(n *domain.Note) ([]notesevents.Event, error) {
		at := now.Add(time.Hour)
		if err := n.Archive(owner, at); err != nil {
			return nil, err
		}
		return archived(n, at), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if !got.Archived() || got.Version != 2 {
		t.Fatalf("note = %+v, want archived at version 2", got)
	}
	stored, _ := s.Get(context.Background(), id, owner)
	if !stored.Archived() || stored.Version != 2 {
		t.Fatalf("stored = %+v", stored)
	}
	if types := rec.Types(); len(types) != 2 || types[1] != "notes.note_archived" {
		t.Fatalf("events = %v", types)
	}
}

func TestUpdateOfMissingOrForeignNoteIsNotFoundAndChangesNothing(t *testing.T) {
	t.Parallel()
	s, _, pool := newRepo(t)
	owner := testutil.InsertUser(t, pool)
	n := mustCreate(t, s, owner, "Mine", now)
	id := n.ID

	if _, err := s.Update(context.Background(), ids.New(), func(*domain.Note) ([]notesevents.Event, error) { return nil, nil }); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("missing: err = %v", err)
	}
	stranger := ids.New()
	_, err := s.Update(context.Background(), id, func(n *domain.Note) ([]notesevents.Event, error) {
		return nil, n.Archive(stranger, now)
	})
	if !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("foreign: err = %v", err)
	}
	if v, _ := s.Get(context.Background(), id, owner); v.Archived() || v.Version != 1 {
		t.Fatalf("a rejected update changed the note: %+v", v)
	}
}

func TestFailedClosureRollsBackAndPublishesNothing(t *testing.T) {
	t.Parallel()
	s, rec, pool := newRepo(t)
	owner := testutil.InsertUser(t, pool)
	n := mustCreate(t, s, owner, "Mine", now)
	before := len(rec.Types())

	_, err := s.Update(context.Background(), n.ID, func(n *domain.Note) ([]notesevents.Event, error) {
		if err := n.Archive(owner, now); err != nil {
			return nil, err
		}
		return archived(n, now), errors.New("business step failed after archiving")
	})

	if err == nil {
		t.Fatal("expected the closure error")
	}
	if v, _ := s.Get(context.Background(), n.ID, owner); v.Archived() {
		t.Fatal("changes made before the failure must be rolled back")
	}
	if len(rec.Types()) != before {
		t.Fatal("events of a rolled-back change must not be published")
	}
}

func TestCreateIsAtomicWithEventPublishing(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	rec := &testutil.EventRecorder{}
	rec.FailWith(errors.New("outbox unavailable"))
	s := repository.New(pool, rec)
	owner := testutil.InsertUser(t, pool)
	n, _ := domain.New(ids.New(), owner, "Mine", "", now)

	if err := s.Create(context.Background(), n, created(n)); err == nil {
		t.Fatal("expected the publish failure to fail the write")
	}

	if _, err := s.Get(context.Background(), n.ID, owner); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("the row must not exist when its events could not be published: %v", err)
	}
}

func TestWithTxJoinsTheCallersTransaction(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	s := repository.New(pool, &testutil.EventRecorder{})
	owner := testutil.InsertUser(t, pool)
	n, _ := domain.New(ids.New(), owner, "Mine", "", now)
	errAbort := errors.New("abort the outer transaction")

	err := pg.InTx(context.Background(), pool, func(tx pgx.Tx) error {
		if err := s.WithTx(tx).Create(context.Background(), n, created(n)); err != nil {
			return err
		}
		return errAbort
	})

	if !errors.Is(err, errAbort) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Get(context.Background(), n.ID, owner); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a joined write must roll back with the outer transaction: %v", err)
	}
}

func TestConcurrentUpdatesAreSerialisedWithoutLostUpdates(t *testing.T) {
	t.Parallel()
	s, _, pool := newRepo(t)
	owner := testutil.InsertUser(t, pool)
	n := mustCreate(t, s, owner, "Counter", now)
	id := n.ID

	const writers = 20
	var wg sync.WaitGroup
	errCh := make(chan error, writers)
	for range writers {
		wg.Go(func() {
			_, err := s.Update(context.Background(), id, func(n *domain.Note) ([]notesevents.Event, error) {
				return nil, n.Edit(owner, "edited", "body", now.Add(time.Minute), nil)
			})
			errCh <- err
		})
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent update failed: %v", err)
		}
	}
	got, _ := s.Get(context.Background(), id, owner)
	if got.Version != writers+1 {
		t.Fatalf("version = %d, want %d: a concurrent update was lost", got.Version, writers+1)
	}
}

func TestListIsNewestFirstWithKeysetPagination(t *testing.T) {
	t.Parallel()
	s, _, pool := newRepo(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)

	var noteIDs []ids.ID
	for i := range 5 {
		n := mustCreate(t, s, owner, "note", now.Add(time.Duration(i)*time.Second))
		noteIDs = append(noteIDs, n.ID)
	}
	mustCreate(t, s, testutil.InsertUser(t, pool), "someone else's", now) // must never appear

	first, err := s.List(ctx, domain.ListParams{Owner: owner, Limit: 2})
	if err != nil || len(first) != 2 {
		t.Fatalf("first page: %v %v", first, err)
	}
	if first[0].ID != noteIDs[4] || first[1].ID != noteIDs[3] {
		t.Fatal("expected newest first")
	}
	after := first[1].ID
	second, err := s.List(ctx, domain.ListParams{Owner: owner, Limit: 10, After: &after})
	if err != nil || len(second) != 3 {
		t.Fatalf("second page: %v %v", second, err)
	}
	if second[0].ID != noteIDs[2] || second[2].ID != noteIDs[0] {
		t.Fatal("keyset page must continue exactly where the first ended")
	}
}

func TestListHidesArchivedUnlessAsked(t *testing.T) {
	t.Parallel()
	s, _, pool := newRepo(t)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	keep := mustCreate(t, s, owner, "keep", now)
	gone := mustCreate(t, s, owner, "gone", now)
	if _, err := s.Update(ctx, gone.ID, func(n *domain.Note) ([]notesevents.Event, error) {
		return archived(n, now), n.Archive(owner, now)
	}); err != nil {
		t.Fatal(err)
	}

	visible, _ := s.List(ctx, domain.ListParams{Owner: owner, Limit: 10})
	all, _ := s.List(ctx, domain.ListParams{Owner: owner, Limit: 10, IncludeArchived: true})

	if len(visible) != 1 || visible[0].ID != keep.ID {
		t.Fatalf("visible = %+v", visible)
	}
	if len(all) != 2 {
		t.Fatalf("all = %+v", all)
	}
}

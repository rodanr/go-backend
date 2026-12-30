package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/features/notes/adapters/postgres"
	"example.com/go-backend/internal/features/notes/app/query"
	"example.com/go-backend/internal/features/notes/domain"
	pg "example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
	"example.com/go-backend/internal/testutil"
)

var now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func TestCreateGetUpdateAndListRoundTrip(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	repo := postgres.New(pool)
	txMgr := pg.NewTxManager(pool)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)

	n, err := domain.NewNote(ids.New(), owner, "Groceries", "milk", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, n); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repo.Get(ctx, n.ID(), owner)
	if err != nil || got.Title != "Groceries" || got.Version != 1 || got.Archived {
		t.Fatalf("Get = (%+v, %v)", got, err)
	}
	if _, err := repo.Get(ctx, n.ID(), ids.New()); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("other owner Get err = %v, want not_found", err)
	}

	if err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		locked, err := repo.GetForUpdate(txCtx, n.ID())
		if err != nil {
			return err
		}
		if err := locked.Archive(owner, now.Add(time.Hour)); err != nil {
			return err
		}
		saved, err := repo.Save(txCtx, locked)
		if err != nil {
			return err
		}
		if !saved.Archived() || saved.Version() != 2 {
			t.Fatalf("saved = version %d archived=%v", saved.Version(), saved.Archived())
		}
		return nil
	}); err != nil {
		t.Fatalf("WithinTx archive: %v", err)
	}

	active, err := repo.List(ctx, query.ListParams{OwnerID: owner, Limit: 10})
	if err != nil || len(active) != 0 {
		t.Fatalf("active list = (%+v, %v), want empty", active, err)
	}
	all, err := repo.List(ctx, query.ListParams{OwnerID: owner, IncludeArchived: true, Limit: 10})
	if err != nil || len(all) != 1 || !all[0].Archived {
		t.Fatalf("all list = (%+v, %v), want 1 archived", all, err)
	}
}

func TestWithinTxRollbackDiscardsWrite(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	repo := postgres.New(pool)
	txMgr := pg.NewTxManager(pool)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	n, _ := domain.NewNote(ids.New(), owner, "Transient", "", now)

	abort := errors.New("abort")
	err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		if err := repo.Create(txCtx, n); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("err = %v", err)
	}
	if _, err := repo.Get(ctx, n.ID(), owner); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("rolled-back row still visible: %v", err)
	}
}

func TestConcurrentUpdatesAreSerialisedWithoutLostUpdates(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	repo := postgres.New(pool)
	txMgr := pg.NewTxManager(pool)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	n, _ := domain.NewNote(ids.New(), owner, "Counter", "", now)
	if err := repo.Create(ctx, n); err != nil {
		t.Fatal(err)
	}

	const writers = 20
	var wg sync.WaitGroup
	errCh := make(chan error, writers)
	for range writers {
		wg.Go(func() {
			errCh <- txMgr.WithinTx(ctx, func(txCtx context.Context) error {
				locked, err := repo.GetForUpdate(txCtx, n.ID())
				if err != nil {
					return err
				}
				if err := locked.Edit(owner, "edited", "body", now.Add(time.Minute), locked.Version()); err != nil {
					return err
				}
				_, err = repo.Save(txCtx, locked)
				return err
			})
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent update failed: %v", err)
		}
	}
	got, _ := repo.Get(ctx, n.ID(), owner)
	if got.Version != writers+1 {
		t.Fatalf("version = %d, want %d", got.Version, writers+1)
	}
}

func TestEraseOwnerDeletesOnlyThatUsersNotesAndCanRunAgain(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	repo := postgres.New(pool)
	ctx := context.Background()
	alice := testutil.InsertUser(t, pool)
	bob := testutil.InsertUser(t, pool)

	for range 3 {
		n, _ := domain.NewNote(ids.New(), alice, "Alice", "secret", now)
		if err := repo.Create(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	bobNote, _ := domain.NewNote(ids.New(), bob, "Bob", "keep", now)
	if err := repo.Create(ctx, bobNote); err != nil {
		t.Fatal(err)
	}

	deleted, err := repo.DeleteByOwner(ctx, alice, 100)
	if err != nil || deleted != 3 {
		t.Fatalf("DeleteByOwner = (%d, %v), want 3", deleted, err)
	}
	// Idempotent second run deletes 0.
	again, err := repo.DeleteByOwner(ctx, alice, 100)
	if err != nil || again != 0 {
		t.Fatalf("second DeleteByOwner = (%d, %v), want 0", again, err)
	}
	if _, err := repo.Get(ctx, bobNote.ID(), bob); err != nil {
		t.Fatalf("bob's note was deleted: %v", err)
	}
}

func TestGetForUpdateFailsClosedOutsideWithinTxAndSaveChecksVersion(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	repo := postgres.New(pool)
	txMgr := pg.NewTxManager(pool)
	ctx := context.Background()
	owner := testutil.InsertUser(t, pool)
	n, _ := domain.NewNote(ids.New(), owner, "Initial", "", now)
	if err := repo.Create(ctx, n); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.GetForUpdate(ctx, n.ID()); !errors.Is(err, tx.ErrNoActiveTransaction) {
		t.Fatalf("GetForUpdate outside tx err = %v, want ErrNoActiveTransaction", err)
	}

	// Bump the row to version 2, then attempt to save the stale version 1 snapshot.
	if err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		locked, err := repo.GetForUpdate(txCtx, n.ID())
		if err != nil {
			return err
		}
		if err := locked.Edit(owner, "Updated", "", now.Add(time.Minute), 1); err != nil {
			return err
		}
		_, err = repo.Save(txCtx, locked)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Save(ctx, n); !errs.Is(err, errs.CodeVersionMismatch) {
		t.Fatalf("stale Save err = %v, want version_mismatch", err)
	}
}

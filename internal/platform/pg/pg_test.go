package pg_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"example.com/go-backend/internal/platform/pg"
)

// fakeTx records commit/rollback; the embedded nil interface panics if the code
// under test calls anything else, which would be a bug in this test double.
type fakeTx struct {
	pgx.Tx
	committed, rolledBack bool
	commitErr             error
}

func (f *fakeTx) Commit(context.Context) error {
	f.committed = f.commitErr == nil
	return f.commitErr
}

func (f *fakeTx) Rollback(context.Context) error {
	if f.committed {
		return pgx.ErrTxClosed
	}
	f.rolledBack = true
	return nil
}

type fakeDB struct{ txs []*fakeTx }

func (d *fakeDB) Begin(context.Context) (pgx.Tx, error) {
	tx := &fakeTx{}
	d.txs = append(d.txs, tx)
	return tx, nil
}

var errBoom = errors.New("boom")

func deadlock() error { return &pgconn.PgError{Code: "40P01"} }

func TestInTxCommitsOnSuccess(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	if err := pg.InTx(context.Background(), db, func(pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(db.txs) != 1 || !db.txs[0].committed {
		t.Fatalf("expected one committed tx: %+v", db.txs)
	}
}

func TestInTxRollsBackOnError(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	err := pg.InTx(context.Background(), db, func(pgx.Tx) error { return errBoom })

	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if db.txs[0].committed || !db.txs[0].rolledBack {
		t.Fatal("failed tx must be rolled back, not committed")
	}
}

func TestInTxRetriesDeadlockThenSucceeds(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	calls := 0
	err := pg.InTx(context.Background(), db, func(pgx.Tx) error {
		calls++
		if calls < 3 {
			return fmt.Errorf("update: %w", deadlock())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected success after retries: %v", err)
	}
	if calls != 3 || len(db.txs) != 3 {
		t.Fatalf("calls=%d txs=%d, want 3 each (a fresh tx per attempt)", calls, len(db.txs))
	}
}

func TestInTxGivesUpAfterThreeDeadlocks(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	calls := 0
	err := pg.InTx(context.Background(), db, func(pgx.Tx) error {
		calls++
		return deadlock()
	})

	if err == nil || calls != 3 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestInTxDoesNotRetryOtherErrors(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	calls := 0
	_ = pg.InTx(context.Background(), db, func(pgx.Tx) error {
		calls++
		return &pgconn.PgError{Code: "23505"}
	})
	if calls != 1 {
		t.Fatalf("non-deadlock errors must not be retried, calls=%d", calls)
	}
}

func TestInTxStopsRetryingWhenContextCancelled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := pg.InTx(ctx, &fakeDB{}, func(pgx.Tx) error { return deadlock() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context cancellation", err)
	}
}

func TestConstraintClassification(t *testing.T) {
	t.Parallel()

	unique := fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23505", ConstraintName: "users_email_key"})
	if name, ok := pg.UniqueViolation(unique); !ok || name != "users_email_key" {
		t.Fatalf("unique = %q %v", name, ok)
	}

	for _, code := range []string{"23503", "23001"} {
		fk := &pgconn.PgError{Code: code, ConstraintName: "notes_owner_id_fkey"}
		if name, ok := pg.ForeignKeyViolation(fk); !ok || name != "notes_owner_id_fkey" {
			t.Fatalf("code %s not recognised as foreign key violation", code)
		}
	}
	if _, ok := pg.UniqueViolation(errBoom); ok {
		t.Fatal("plain error is not a unique violation")
	}
}

func TestRunnerStartsItsOwnTransaction(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	if err := pg.NewRunner(db).InTx(context.Background(), func(pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(db.txs) != 1 || !db.txs[0].committed {
		t.Fatalf("expected one committed tx: %+v", db.txs)
	}

	db = &fakeDB{}
	err := pg.NewRunner(db).InTx(context.Background(), func(pgx.Tx) error { return errBoom })
	if !errors.Is(err, errBoom) || db.txs[0].committed || !db.txs[0].rolledBack {
		t.Fatalf("a failing fn must roll back: err=%v tx=%+v", err, db.txs[0])
	}
}

func TestRunnerJoinsTheCallersTransactionWithoutCommitting(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	caller := &fakeTx{}
	var got pgx.Tx
	err := pg.NewRunner(db).WithTx(caller).InTx(context.Background(), func(tx pgx.Tx) error {
		got = tx
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != pgx.Tx(caller) {
		t.Fatal("fn must run on the caller's transaction")
	}
	if len(db.txs) != 0 || caller.committed || caller.rolledBack {
		t.Fatalf("a joined transaction belongs to the caller: began=%d committed=%v rolledBack=%v", len(db.txs), caller.committed, caller.rolledBack)
	}
}

func TestRunnerRetriesDeadlocksLikeInTx(t *testing.T) {
	t.Parallel()

	db := &fakeDB{}
	calls := 0
	err := pg.NewRunner(db).InTx(context.Background(), func(pgx.Tx) error {
		calls++
		if calls < 2 {
			return deadlock()
		}
		return nil
	})
	if err != nil || calls != 2 || len(db.txs) != 2 {
		t.Fatalf("err=%v calls=%d txs=%d, want success after one retry with a fresh tx", err, calls, len(db.txs))
	}
}

// Package postgres is the storage adapter of the identity module. It is the only
// package that imports internal/gen/db/identity.
//
// Most writes use the aggregate pattern (Update with a pure closure). Sessions,
// tokens and invites are not aggregates: their operations are single atomic SQL
// statements (for example "use this refresh token exactly once"), because the
// guarantee must come from the database, not from a read-then-write in Go.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/pg"
)

// DB is what a Store needs from the pool.
type DB interface {
	pg.Querier
	pg.Beginner
}

// Store reads and writes accounts, sessions, tokens and invites.
type Store struct {
	q      pg.Querier
	begin  pg.Beginner // nil when joined to a transaction
	tx     pgx.Tx      // set when joined to a transaction
	events events.Publisher
}

// NewStore returns a Store over the pool.
func NewStore(db DB, publisher events.Publisher) *Store {
	return &Store{q: db, begin: db, events: publisher}
}

// WithTx returns a Store that joins the caller's transaction.
func (s *Store) WithTx(tx pgx.Tx) *Store { return &Store{q: tx, tx: tx, events: s.events} }

func (s *Store) queries() *identitydb.Queries { return identitydb.New(s.q) }

func (s *Store) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if s.tx != nil {
		return fn(s.tx)
	}
	return pg.InTx(ctx, s.begin, fn)
}

// Atomically runs fn with a Store joined to one transaction, so several
// operations (create the user AND consume the invite) commit or roll back
// together. fn may run again after a deadlock retry: keep it free of side effects
// outside the database.
func (s *Store) Atomically(ctx context.Context, fn func(tx *Store) error) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return fn(s.WithTx(tx)) })
}

// Create inserts a new user and publishes its events in the same transaction.
// A duplicate email returns identity.ErrEmailTaken.
func (s *Store) Create(ctx context.Context, u *identity.User) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := identitydb.New(tx).CreateUser(ctx, createUserParams(u.State())); err != nil {
			if name, ok := pg.UniqueViolation(err); ok && name == "users_email_key" {
				return identity.ErrEmailTaken
			}
			return fmt.Errorf("insert user: %w", err)
		}
		return s.publish(ctx, tx, u)
	})
}

// Update loads the user under a row lock, runs fn, saves and publishes events in
// one transaction. fn must be pure (it can re-run after a deadlock retry).
func (s *Store) Update(ctx context.Context, id ids.ID, fn func(*identity.User) error) (identity.View, error) {
	var out identity.View
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		q := identitydb.New(tx)
		row, err := q.GetUserForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock user %s: %w", id, err)
		}

		u := identity.Rehydrate(stateFromRow(row))
		if err := fn(u); err != nil {
			return err
		}
		saved, err := q.UpdateUser(ctx, updateUserParams(u.State()))
		if err != nil {
			return fmt.Errorf("update user %s: %w", id, err)
		}
		if err := s.publish(ctx, tx, u); err != nil {
			return err
		}
		out = identity.ViewOf(stateFromRow(saved))
		return nil
	})
	if err != nil {
		return identity.View{}, err
	}
	return out, nil
}

// FindByEmail returns the account with this address, or errs.ErrNotFound.
func (s *Store) FindByEmail(ctx context.Context, email identity.Email) (*identity.User, error) {
	row, err := s.queries().GetUserByEmail(ctx, email.String())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user by email: %w", err)
	}
	return identity.Rehydrate(stateFromRow(row)), nil
}

// FindByID returns the account aggregate, or errs.ErrNotFound.
func (s *Store) FindByID(ctx context.Context, id ids.ID) (*identity.User, error) {
	row, err := s.queries().GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user %s: %w", id, err)
	}
	return identity.Rehydrate(stateFromRow(row)), nil
}

// Get returns the read model of an account.
func (s *Store) Get(ctx context.Context, id ids.ID) (identity.View, error) {
	row, err := s.queries().GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.View{}, errs.ErrNotFound
	}
	if err != nil {
		return identity.View{}, fmt.Errorf("get user %s: %w", id, err)
	}
	return identity.ViewOf(stateFromRow(row)), nil
}

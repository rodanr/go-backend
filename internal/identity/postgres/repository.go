// Package postgres is the storage layer of the identity feature: it implements
// identity.Repository over Postgres. It is the only package that imports
// internal/gen/db/identity. It contains SQL, locking and mapping; no rules.
//
// Accounts are written with Create and Update (a pure closure under a row lock).
// Sessions, tokens and invites are not entities: their operations are single
// atomic SQL statements (for example "use this refresh token exactly once"),
// because the guarantee must come from the database, not from a read-then-write
// in Go.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity"
	idevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/pg"
)

// DB is what a Repository needs from the pool.
type DB interface {
	pg.Querier
	pg.Beginner
}

// Repository reads and writes accounts, sessions, tokens and invites.
type Repository struct {
	q      pg.Querier
	run    pg.Runner
	events events.Publisher
}

var _ identity.Repository = (*Repository)(nil)

// New returns a Repository over the pool.
func New(db DB, publisher events.Publisher) *Repository {
	return &Repository{q: db, run: pg.NewRunner(db), events: publisher}
}

// WithTx returns a Repository that joins the caller's transaction.
func (r *Repository) WithTx(tx pgx.Tx) *Repository {
	return &Repository{q: tx, run: r.run.WithTx(tx), events: r.events}
}

func (r *Repository) queries() *identitydb.Queries { return identitydb.New(r.q) }

func (r *Repository) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return r.run.InTx(ctx, fn)
}

// InTx runs fn with a Repository joined to one transaction, so several
// operations (create the user AND consume the invite) commit or roll back
// together. fn may run again after a deadlock retry: keep it free of side effects
// outside the database.
func (r *Repository) InTx(ctx context.Context, fn func(tx identity.Repository) error) error {
	return r.inTx(ctx, func(tx pgx.Tx) error { return fn(r.WithTx(tx)) })
}

// Create inserts a new user and publishes its events in the same transaction.
// A duplicate email returns identity.ErrEmailTaken.
func (r *Repository) Create(ctx context.Context, u *identity.User, evs ...idevents.Event) error {
	return r.inTx(ctx, func(tx pgx.Tx) error {
		if err := identitydb.New(tx).CreateUser(ctx, createUserParams(u)); err != nil {
			if name, ok := pg.UniqueViolation(err); ok && name == "users_email_key" {
				return identity.ErrEmailTaken
			}
			return fmt.Errorf("insert user: %w", err)
		}
		return r.publish(ctx, tx, evs)
	})
}

// Update loads the user under a row lock, runs fn, saves and publishes events in
// one transaction. fn must be pure (it can re-run after a deadlock retry).
func (r *Repository) Update(ctx context.Context, id ids.ID, fn func(*identity.User) ([]idevents.Event, error)) (*identity.User, error) {
	var out *identity.User
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		q := identitydb.New(tx)
		row, err := q.GetUserForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock user %s: %w", id, err)
		}

		u := userFromRow(row)
		evs, err := fn(u)
		if err != nil {
			return err
		}
		saved, err := q.UpdateUser(ctx, updateUserParams(u))
		if err != nil {
			return fmt.Errorf("update user %s: %w", id, err)
		}
		if err := r.publish(ctx, tx, evs); err != nil {
			return err
		}
		out = userFromRow(saved)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// FindByEmail returns the account with this address, or errs.ErrNotFound.
func (r *Repository) FindByEmail(ctx context.Context, email identity.Email) (*identity.User, error) {
	row, err := r.queries().GetUserByEmail(ctx, email.String())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user by email: %w", err)
	}
	return userFromRow(row), nil
}

// FindByID returns the account aggregate, or errs.ErrNotFound.
func (r *Repository) FindByID(ctx context.Context, id ids.ID) (*identity.User, error) {
	row, err := r.queries().GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user %s: %w", id, err)
	}
	return userFromRow(row), nil
}

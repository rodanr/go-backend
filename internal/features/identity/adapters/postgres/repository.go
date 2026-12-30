// Package postgres is the outbound PostgreSQL adapter of the identity feature.
// It implements write persistence implicitly (without importing app/command)
// and read projections returning app/query DTOs using sqlc-generated queries.
// It joins any active ctx transaction automatically.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/features/identity/domain"
	identitydb "example.com/go-backend/internal/gen/db/identity"
	pg "example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
)

// DB is what Repository needs from the pool. *pgxpool.Pool satisfies it.
type DB interface {
	pg.Querier
	pg.Beginner
}

// Repository implements identity's persistence interfaces over PostgreSQL.
type Repository struct {
	db DB
}

var (
	_ query.AccountReader      = (*Repository)(nil)
	_ query.SessionReader      = (*Repository)(nil)
	_ query.TokenAuthenticator = (*Repository)(nil)
)

// New returns a Repository backed by db.
func New(db DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) queries(ctx context.Context) *identitydb.Queries {
	return identitydb.New(pg.QuerierFromContext(ctx, r.db))
}

func (r *Repository) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if active, ok := pg.TxFromContext(ctx); ok {
		return fn(active)
	}
	return pg.InTx(ctx, r.db, fn)
}

// Create inserts a new user row, mapping unique email violation to domain.ErrEmailTaken.
func (r *Repository) Create(ctx context.Context, u *domain.User) error {
	if err := r.queries(ctx).CreateUser(ctx, createUserParams(u)); err != nil {
		if name, ok := pg.UniqueViolation(err); ok && name == "users_email_key" {
			return domain.ErrEmailTaken
		}
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

// GetByIDForUpdate loads and locks a user row inside the active transaction.
// It fails closed with tx.ErrNoActiveTransaction if called outside tx.Manager.WithinTx.
func (r *Repository) GetByIDForUpdate(ctx context.Context, id ids.ID) (*domain.User, error) {
	if _, ok := pg.TxFromContext(ctx); !ok {
		return nil, tx.ErrNoActiveTransaction
	}
	row, err := r.queries(ctx).GetUserForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock user %s: %w", id, err)
	}
	return userFromRow(row), nil
}

// Save updates a user row using an optimistic version check and returns the
// refreshed aggregate with bumped version.
func (r *Repository) Save(ctx context.Context, u *domain.User) (*domain.User, error) {
	saved, err := r.queries(ctx).UpdateUser(ctx, updateUserParams(u))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrVersionMismatch
	}
	if err != nil {
		return nil, fmt.Errorf("update user %s: %w", u.ID(), err)
	}
	return userFromRow(saved), nil
}

// FindByEmail returns the user aggregate with this address, or errs.ErrNotFound.
func (r *Repository) FindByEmail(ctx context.Context, email domain.Email) (*domain.User, error) {
	row, err := r.queries(ctx).GetUserByEmail(ctx, email.String())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user by email: %w", err)
	}
	return userFromRow(row), nil
}

// FindByID returns the user aggregate, or errs.ErrNotFound.
func (r *Repository) FindByID(ctx context.Context, id ids.ID) (*domain.User, error) {
	row, err := r.queries(ctx).GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user %s: %w", id, err)
	}
	return userFromRow(row), nil
}

// GetAccount implements query.AccountReader without ever selecting password_hash.
func (r *Repository) GetAccount(ctx context.Context, userID ids.ID) (query.AccountView, error) {
	row, err := r.queries(ctx).GetAccountByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return query.AccountView{}, errs.ErrNotFound
	}
	if err != nil {
		return query.AccountView{}, fmt.Errorf("get account %s: %w", userID, err)
	}
	return accountFromRow(row), nil
}

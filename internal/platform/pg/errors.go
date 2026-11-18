package pg

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// SQLSTATE classes the Stores translate into domain errors.
const (
	codeUniqueViolation = "23505"
	// PostgreSQL 18 reports a violated RESTRICT foreign key as 23001
	// (restrict_violation); earlier versions and NO ACTION use 23503.
	codeRestrictViolation   = "23001"
	codeForeignKeyViolation = "23503"
)

// UniqueViolation reports whether err is a unique-constraint violation and
// returns the constraint name. Constraints are named explicitly in migrations
// (for example users_email_key) precisely so callers can map them here to a
// domain error instead of parsing messages.
func UniqueViolation(err error) (constraint string, ok bool) {
	return constraintFor(err, codeUniqueViolation)
}

// ForeignKeyViolation reports whether err is a foreign-key violation (either
// SQLSTATE PostgreSQL 18 uses) and returns the constraint name.
func ForeignKeyViolation(err error) (constraint string, ok bool) {
	if name, ok := constraintFor(err, codeForeignKeyViolation); ok {
		return name, true
	}
	return constraintFor(err, codeRestrictViolation)
}

func constraintFor(err error, code string) (string, bool) {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pgErr.Code != code {
		return "", false
	}
	return pgErr.ConstraintName, true
}

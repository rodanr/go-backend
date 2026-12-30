package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	codeUniqueViolation     = "23505"
	codeRestrictViolation   = "23001"
	codeForeignKeyViolation = "23503"
)

// UniqueViolation reports whether err is a unique-constraint violation and
// returns the constraint name.
func UniqueViolation(err error) (constraint string, ok bool) {
	return constraintFor(err, codeUniqueViolation)
}

// ForeignKeyViolation reports whether err is a foreign-key violation and
// returns the constraint name.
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

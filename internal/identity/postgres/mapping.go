package postgres

import (
	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity"
)

// The only place rows and domain snapshots meet. Mechanical: no rules, no I/O.

func stateFromRow(r identitydb.User) identity.State {
	return identity.State{
		ID: r.ID, Email: r.Email, PasswordHash: r.PasswordHash, EmailVerifiedAt: r.EmailVerifiedAt,
		FailedLogins: int(r.FailedLogins), LockedUntil: r.LockedUntil, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, Version: int(r.Version),
	}
}

func createUserParams(s identity.State) identitydb.CreateUserParams {
	return identitydb.CreateUserParams{
		ID: s.ID, Email: s.Email, PasswordHash: s.PasswordHash, EmailVerifiedAt: s.EmailVerifiedAt,
		FailedLogins: int64(s.FailedLogins), LockedUntil: s.LockedUntil, CreatedAt: s.CreatedAt,
		UpdatedAt: s.UpdatedAt, Version: int64(s.Version),
	}
}

func updateUserParams(s identity.State) identitydb.UpdateUserParams {
	return identitydb.UpdateUserParams{
		ID: s.ID, PasswordHash: s.PasswordHash, EmailVerifiedAt: s.EmailVerifiedAt,
		FailedLogins: int64(s.FailedLogins), LockedUntil: s.LockedUntil, UpdatedAt: s.UpdatedAt,
	}
}

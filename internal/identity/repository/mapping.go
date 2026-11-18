package repository

import (
	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity"
)

// The only place rows and the entity meet. Mechanical: no rules, no I/O. Rows are
// trusted (valid when written), so loading does not validate.

func userFromRow(r identitydb.User) *identity.User {
	return &identity.User{
		ID: r.ID, Email: identity.Email(r.Email), PasswordHash: r.PasswordHash, EmailVerifiedAt: r.EmailVerifiedAt,
		FailedLogins: int(r.FailedLogins), LockedUntil: r.LockedUntil, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, Version: int(r.Version),
	}
}

func createUserParams(u *identity.User) identitydb.CreateUserParams {
	return identitydb.CreateUserParams{
		ID: u.ID, Email: u.Email.String(), PasswordHash: u.PasswordHash, EmailVerifiedAt: u.EmailVerifiedAt,
		FailedLogins: int64(u.FailedLogins), LockedUntil: u.LockedUntil, CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt, Version: int64(u.Version),
	}
}

func updateUserParams(u *identity.User) identitydb.UpdateUserParams {
	return identitydb.UpdateUserParams{
		ID: u.ID, PasswordHash: u.PasswordHash, EmailVerifiedAt: u.EmailVerifiedAt,
		FailedLogins: int64(u.FailedLogins), LockedUntil: u.LockedUntil, UpdatedAt: u.UpdatedAt,
	}
}

package postgres

import (
	"example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/features/identity/domain"
	identitydb "example.com/go-backend/internal/gen/db/identity"
)

func userFromRow(r identitydb.User) *domain.User {
	return domain.RehydrateUser(domain.UserSnapshot{
		ID:              r.ID,
		Email:           domain.Email(r.Email),
		PasswordHash:    r.PasswordHash,
		EmailVerifiedAt: r.EmailVerifiedAt,
		FailedLogins:    int(r.FailedLogins),
		LockedUntil:     r.LockedUntil,
		DeletedAt:       r.DeletedAt,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
		Version:         int(r.Version),
	})
}

func accountFromRow(r identitydb.GetAccountByIDRow) query.AccountView {
	return query.AccountView{
		ID:            r.ID,
		Email:         r.Email,
		EmailVerified: r.EmailVerifiedAt != nil,
		CreatedAt:     r.CreatedAt,
	}
}

func createUserParams(u *domain.User) identitydb.CreateUserParams {
	return identitydb.CreateUserParams{
		ID:              u.ID(),
		Email:           u.Email().String(),
		PasswordHash:    u.PasswordHash(),
		EmailVerifiedAt: u.EmailVerifiedAt(),
		FailedLogins:    int64(u.FailedLogins()),
		LockedUntil:     u.LockedUntil(),
		CreatedAt:       u.CreatedAt(),
		UpdatedAt:       u.UpdatedAt(),
		Version:         int64(u.Version()),
	}
}

func updateUserParams(u *domain.User) identitydb.UpdateUserParams {
	return identitydb.UpdateUserParams{
		ID:              u.ID(),
		Email:           u.Email().String(),
		PasswordHash:    u.PasswordHash(),
		EmailVerifiedAt: u.EmailVerifiedAt(),
		FailedLogins:    int64(u.FailedLogins()),
		LockedUntil:     u.LockedUntil(),
		DeletedAt:       u.DeletedAt(),
		UpdatedAt:       u.UpdatedAt(),
		Version:         int64(u.Version()),
	}
}

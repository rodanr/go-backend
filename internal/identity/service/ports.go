package service

import (
	"context"
)

// PasswordHasher hashes and verifies passwords. *password.Hasher satisfies it.
type PasswordHasher interface {
	Hash(ctx context.Context, plain string) (string, error)
	Verify(ctx context.Context, plain, encoded string) (ok, needsRehash bool, err error)
	// DummyVerify burns the time of a real verification, for unknown accounts.
	DummyVerify(ctx context.Context, plain string)
}

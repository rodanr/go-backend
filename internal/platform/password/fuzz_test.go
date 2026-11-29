package password_test

import (
	"context"
	"testing"

	"example.com/go-backend/internal/platform/password"
)

// A stored hash is read from the database and decoded before use. Whatever it
// holds, verification must neither panic nor allocate what the string asks for.
func FuzzVerifyStoredHash(f *testing.F) {
	h := password.NewHasher(fast(), 1)
	valid, _ := h.Hash(context.Background(), "seed password")
	for _, seed := range []string{valid, "", "$argon2id$", "$argon2id$v=19$m=999999999,t=999,p=255$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5", "$argon2id$v=19$m=64,t=1,p=1$$", "$2a$10$x"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, stored string) {
		// Decoding rejects anything beyond the memory and time bounds, so this stays fast.
		_, _, _ = h.Verify(context.Background(), "seed password", stored)
	})
}

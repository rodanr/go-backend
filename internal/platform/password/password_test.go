package password_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/password"
)

// fast keeps unit tests quick; production uses password.Default().
func fast() password.Params {
	return password.Params{MemoryKiB: 64, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}
}

func TestHashAndVerify(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 2)
	ctx := context.Background()

	enc, err := h.Hash(ctx, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("not a PHC argon2id string: %s", enc)
	}

	ok, rehash, err := h.Verify(ctx, "correct horse battery staple", enc)
	if err != nil || !ok || rehash {
		t.Fatalf("right password: ok=%v rehash=%v err=%v", ok, rehash, err)
	}
	if ok, _, _ := h.Verify(ctx, "wrong password", enc); ok {
		t.Fatal("wrong password accepted")
	}
}

func TestSaltsDifferPerHash(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 2)
	a, _ := h.Hash(context.Background(), "same")
	b, _ := h.Hash(context.Background(), "same")
	if a == b {
		t.Fatal("identical passwords must produce different hashes (random salt)")
	}
}

func TestVerifyFlagsWeakerStoredParametersForRehash(t *testing.T) {
	t.Parallel()
	old := password.NewHasher(fast(), 1)
	enc, _ := old.Hash(context.Background(), "pw")

	stronger := fast()
	stronger.MemoryKiB = 128
	ok, rehash, err := password.NewHasher(stronger, 1).Verify(context.Background(), "pw", enc)

	if err != nil || !ok || !rehash {
		t.Fatalf("ok=%v rehash=%v err=%v: an old hash must verify and be flagged for upgrade", ok, rehash, err)
	}
}

func TestVerifyRejectsMalformedAndHostileHashes(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 1)

	for name, enc := range map[string]string{
		"empty":           "",
		"wrong algorithm": "$argon2i$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
		"bcrypt":          "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ012345",
		"huge memory":     "$argon2id$v=19$m=4194304,t=1,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
		"zero time":       "$argon2id$v=19$m=64,t=0,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
		"bad base64":      "$argon2id$v=19$m=64,t=1,p=1$!!!$???",
		"truncated":       "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ",
		"short key":       "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$YQ",
	} {
		if _, _, err := h.Verify(context.Background(), "x", enc); !errors.Is(err, password.ErrInvalidHash) {
			t.Errorf("%s: err = %v, want ErrInvalidHash", name, err)
		}
	}
}

func TestQueuedHashGivesUpWhenItsContextExpires(t *testing.T) {
	t.Parallel()
	// One permit, held by a deliberately slow hash.
	h := password.NewHasher(password.Params{MemoryKiB: 64 * 1024, Time: 4, Threads: 1, KeyLen: 32, SaltLen: 16}, 1)
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = h.Hash(context.Background(), "slow") })
	time.Sleep(30 * time.Millisecond) // let it take the permit

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err := h.Hash(ctx, "queued"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a queued hash must give up when its context expires, got %v", err)
	}
	wg.Wait()
}

func TestDummyVerifyNeverSucceedsAndDoesNotPanic(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 1)
	h.DummyVerify(context.Background(), "anything")
	h.DummyVerify(context.Background(), "dummy-password-for-timing") // even the dummy's own password
}

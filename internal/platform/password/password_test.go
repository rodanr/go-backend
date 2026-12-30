package password_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/errs"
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
		"trailing params": "$argon2id$v=19$m=64,t=1,p=1junk$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
		"trailing ver":    "$argon2id$v=19x$m=64,t=1,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
	} {
		if _, _, err := h.Verify(context.Background(), "x", enc); !errors.Is(err, password.ErrInvalidHash) {
			t.Errorf("%s: err = %v, want ErrInvalidHash", name, err)
		}
	}
}

func TestQueuedHashGivesUpWhenItsContextExpires(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 1)
	defer h.Hold()()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err := h.Hash(ctx, "queued"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a queued hash must give up when its context expires, got %v", err)
	}
}

// Under load a login must be refused quickly, with a "try again", rather than
// wait out the whole request timeout behind other hashes.
func TestAFullQueueRefusesQuicklyAsUnavailable(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 1, password.WithMaxWait(20*time.Millisecond))
	defer h.Hold()()

	began := time.Now()
	_, err := h.Hash(context.Background(), "queued")

	if !errs.Is(err, errs.CodeUnavailable) || errs.KindOf(err) != errs.KindUnavailable {
		t.Fatalf("err = %v, want an unavailable error", err)
	}
	if !errors.Is(err, password.ErrBusy) {
		t.Fatalf("err = %v, want it to wrap ErrBusy", err)
	}
	if time.Since(began) > time.Second {
		t.Fatal("the refusal must not wait for the request timeout")
	}
}

// DummyVerify is called for every unknown address: it must honour its context
// (and the busy queue) like any other hash, never pile up behind a lock.
func TestDummyVerifyNeverBlocksPastItsContext(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 1)
	defer h.Hold()()

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			h.DummyVerify(ctx, "x")
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("DummyVerify callers are stuck behind the busy queue")
	}
}

func TestStoredHashesAboveTheMemoryBoundAreRefused(t *testing.T) {
	t.Parallel()
	h := password.NewHasher(fast(), 1)
	// 512 MiB: a hostile or corrupt row must not make verification allocate that.
	enc := "$argon2id$v=19$m=524288,t=1,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5"
	if _, _, err := h.Verify(context.Background(), "x", enc); !errors.Is(err, password.ErrInvalidHash) {
		t.Fatalf("err = %v, want ErrInvalidHash", err)
	}
}

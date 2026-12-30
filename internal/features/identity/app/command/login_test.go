package command_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/password"
)

func TestEveryLoginFailureLooksTheSame(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "fay@example.com")

	_, wrongPassword := e.login(t, "fay@example.com", "not the password at all")
	_, unknownEmail := e.login(t, "nobody@example.com", goodPassword)
	_, malformedEmail := e.login(t, "###", goodPassword)

	for name, err := range map[string]error{"wrong password": wrongPassword, "unknown email": unknownEmail, "malformed email": malformedEmail} {
		got, ok := errs.As(err)
		if !ok || got.Code != domain.CodeInvalidCredentials || got.Message != domain.ErrInvalidCredentials.Message || got.Kind != errs.KindUnauthenticated {
			t.Errorf("%s: %+v", name, err)
		}
	}
}

func TestUnknownAccountsCostTheSameHashingWorkAsRealOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "gus@example.com")
	hashesBefore := e.hasher.hashes

	_, _ = e.login(t, "gus@example.com", "wrong password here")
	realVerifies := e.hasher.verifies
	_, _ = e.login(t, "unknown@example.com", "wrong password here")
	_, _ = e.login(t, "###", "wrong password here")

	if realVerifies != 1 || e.hasher.dummies != 2 {
		t.Fatalf("verifies=%d dummies=%d: unknown and malformed emails must each burn one dummy verification", realVerifies, e.hasher.dummies)
	}
	if e.hasher.hashes != hashesBefore {
		t.Fatal("login must not hash anything for a failed attempt")
	}
}

func TestLockoutBacksOffAndEventuallyExpires(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "hal@example.com")

	for range 5 {
		_, _ = e.login(t, "hal@example.com", "guess guess guess guess")
	}

	// Locked: even the correct password is refused, with the same generic error.
	_, err := e.login(t, "hal@example.com", goodPassword)
	if code(err) != domain.CodeInvalidCredentials {
		t.Fatalf("during the backoff window: %v", code(err))
	}
	verifiesDuringLock := e.hasher.verifies
	_, _ = e.login(t, "hal@example.com", goodPassword)
	if e.hasher.verifies != verifiesDuringLock {
		t.Fatal("a locked account must not even check the password: no oracle for guessers")
	}

	e.clock.Advance(61 * time.Second)
	mustLogin(t, e, "hal@example.com")

	// Success cleared the counter: four more failures do not lock again.
	for range 4 {
		_, _ = e.login(t, "hal@example.com", "guess guess guess guess")
	}
	mustLogin(t, e, "hal@example.com")
}

func TestLoginUpgradesWeakerStoredHashes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	// An account created under older, weaker parameters.
	weak := password.NewHasher(password.Params{MemoryKiB: 32, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}, 1)
	oldHash, _ := weak.Hash(ctx, goodPassword)
	user := domain.NewUser(ids.New(), "ivy@example.com", oldHash, true, start)
	if err := e.repo.Create(ctx, user); err != nil {
		t.Fatal(err)
	}

	mustLogin(t, e, "ivy@example.com")

	got, _ := e.repo.FindByEmail(ctx, "ivy@example.com")
	if got.PasswordHash() == oldHash || !strings.Contains(got.PasswordHash(), "m=64,") {
		t.Fatalf("the stored hash must be upgraded to the current parameters: %s", got.PasswordHash())
	}
	mustLogin(t, e, "ivy@example.com") // and still works
}

// ----------------------------------------------------------------- sessions

func TestLoginAttemptsPerAddressAreLimitedForKnownAndUnknownAddressesAlike(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "known@example.com")

	for _, addr := range []string{"known@example.com", "unknown@example.com"} {
		for range 20 {
			_, _ = e.login(t, addr, "guess guess guess guess")
		}
	}
	// Past the budget even the correct password is refused, with the usual generic error.
	if _, err := e.login(t, "known@example.com", goodPassword); code(err) != domain.CodeInvalidCredentials {
		t.Fatalf("over the per-address budget: %v", code(err))
	}

	e.clock.Advance(16 * time.Minute)
	e.clock.Advance(0)
	// (the account backoff also expired by now; the budget is a fresh window)
	if _, err := e.login(t, "known@example.com", goodPassword); err != nil {
		t.Fatalf("the budget resets with the window: %v", err)
	}
}

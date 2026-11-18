package identity_test

import (
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

var t0 = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func TestParseEmail(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in      string
		want    string
		invalid bool
	}{
		{"alice@example.com", "alice@example.com", false},
		{"  Alice@Example.COM ", "alice@example.com", false},
		{"first.last+tag@sub.example.org", "first.last+tag@sub.example.org", false},
		{"", "", true},
		{"no-at-sign", "", true},
		{"a@b", "", true},
		{"@example.com", "", true},
		{"a@example.", "", true},
		{"Alice <alice@example.com>", "", true},
		{"a b@example.com", "", true},
		{"a@example.com, b@example.com", "", true},
		{strings.Repeat("a", 250) + "@example.com", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			got, err := identity.ParseEmail(tt.in)
			if tt.invalid {
				if !errs.Is(err, identity.CodeInvalidEmail) {
					t.Fatalf("err = %v, want invalid email", err)
				}
				return
			}
			if err != nil || got.String() != tt.want {
				t.Fatalf("got %q %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestValidatePassword(t *testing.T) {
	t.Parallel()
	email, _ := identity.ParseEmail("alice@example.com")

	tests := []struct {
		name string
		pw   string
		ok   bool
	}{
		{"long passphrase", "correct horse battery staple", true},
		{"exactly the minimum", "abcdefghijkl", true},
		{"one short of the minimum", "abcdefghijk", false},
		{"unicode counted as characters", "пароль-пароль-12", true},
		{"at the maximum", strings.Repeat("ab", 64), true},
		{"over the maximum", strings.Repeat("ab", 65), false},
		{"one repeated character", strings.Repeat("a", 20), false},
		{"the email address itself", "alice@example.com", false},
		{"the email local part padded to length", "alice", false},
		{"no composition rules are imposed", "alllowercaseletters", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := identity.ValidatePassword(tt.pw, email)
			if tt.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tt.ok && !errs.Is(err, identity.CodeWeakPassword) {
				t.Fatalf("err = %v, want weak password", err)
			}
		})
	}
}

func TestLockoutBackoffGrowsAndIsCapped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		failures int
		want     time.Duration
	}{
		{0, 0},
		{4, 0},
		{5, time.Minute},
		{6, 2 * time.Minute},
		{7, 4 * time.Minute},
		{8, 8 * time.Minute},
		{9, 15 * time.Minute},
		{50, 15 * time.Minute},
	}
	for _, tt := range tests {
		if got := identity.LockoutFor(tt.failures); got != tt.want {
			t.Errorf("LockoutFor(%d) = %s, want %s", tt.failures, got, tt.want)
		}
	}
}

func newUser(verified bool) *identity.User {
	return identity.Register(ids.New(), "alice@example.com", "hash", verified, t0)
}

func TestRegister(t *testing.T) {
	t.Parallel()

	u := newUser(false)
	if err := u.CheckCanSignIn(); !errs.Is(err, identity.CodeEmailNotVerified) {
		t.Fatalf("unverified user may not sign in: %v", err)
	}
	if evs := u.PullEvents(); len(evs) != 1 {
		t.Fatalf("events = %v", evs)
	} else if _, ok := evs[0].(identity.UserRegistered); !ok {
		t.Fatalf("event = %#v", evs[0])
	}

	if err := newUser(true).CheckCanSignIn(); err != nil {
		t.Fatalf("a pre-verified user may sign in: %v", err)
	}
}

func TestVerifyEmailIsIdempotent(t *testing.T) {
	t.Parallel()
	u := newUser(false)
	u.PullEvents()

	u.VerifyEmail(t0)
	u.VerifyEmail(t0.Add(time.Hour))

	if err := u.CheckCanSignIn(); err != nil {
		t.Fatal(err)
	}
	if got := len(u.PullEvents()); got != 1 {
		t.Fatalf("verifying twice must record one event, got %d", got)
	}
	if v := identity.ViewOf(u.State()); !v.EmailVerified {
		t.Fatal("view must show the verified email")
	}
}

func TestFailedLoginsLockTheAccountAndSuccessClearsIt(t *testing.T) {
	t.Parallel()
	u := newUser(true)

	for i := 1; i <= 4; i++ {
		u.RecordFailedLogin(t0)
		if !u.CanAttemptLogin(t0) {
			t.Fatalf("locked after only %d failures", i)
		}
	}
	u.RecordFailedLogin(t0) // fifth
	if u.CanAttemptLogin(t0) || u.CanAttemptLogin(t0.Add(59*time.Second)) {
		t.Fatal("expected a lockout window after the fifth failure")
	}
	if !u.CanAttemptLogin(t0.Add(time.Minute)) {
		t.Fatal("the window must end")
	}

	u.RecordSuccessfulLogin(t0.Add(time.Minute))
	if s := u.State(); s.FailedLogins != 0 || s.LockedUntil != nil {
		t.Fatalf("success must reset throttling: %+v", s)
	}
}

func TestChangePasswordResetsThrottlingAndRecordsEvent(t *testing.T) {
	t.Parallel()
	u := newUser(true)
	for range 6 {
		u.RecordFailedLogin(t0)
	}
	u.PullEvents()

	u.ChangePassword("new-hash", t0)

	s := u.State()
	if s.PasswordHash != "new-hash" || s.FailedLogins != 0 || s.LockedUntil != nil {
		t.Fatalf("state = %+v", s)
	}
	if evs := u.PullEvents(); len(evs) != 1 {
		t.Fatalf("events = %v", evs)
	} else if _, ok := evs[0].(identity.PasswordChanged); !ok {
		t.Fatalf("event = %#v", evs[0])
	}
}

func TestUpgradeHashRecordsNoEvent(t *testing.T) {
	t.Parallel()
	u := newUser(true)
	u.PullEvents()
	u.UpgradeHash("stronger", t0)
	if u.State().PasswordHash != "stronger" || len(u.PullEvents()) != 0 {
		t.Fatal("a rehash must not look like a password change")
	}
}

func TestRehydrateRoundTripsWithoutEvents(t *testing.T) {
	t.Parallel()
	lock := t0.Add(time.Minute)
	s := identity.State{ID: ids.New(), Email: "a@b.co", PasswordHash: "h", FailedLogins: 2, LockedUntil: &lock, CreatedAt: t0, UpdatedAt: t0, Version: 4}
	u := identity.Rehydrate(s)
	if u.State() != s || len(u.PullEvents()) != 0 {
		t.Fatal("rehydrate must round-trip and record nothing")
	}
}

func TestHasPasswordHashDetectsAChangedCredential(t *testing.T) {
	t.Parallel()
	u := newUser(true)
	if !u.HasPasswordHash("hash") {
		t.Fatal("the current hash must match")
	}
	u.ChangePassword("new-hash", t0)
	if u.HasPasswordHash("hash") {
		t.Fatal("after a password change the old hash must no longer match: a login verified against it must be refused")
	}
}

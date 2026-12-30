package domain_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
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
		{"müller@example.com", "", true},
		{"alice@exämple.com", "", true},
		{"alice@[192.0.2.1]", "", true},
		{"al\x00ice@example.com", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			got, err := domain.ParseEmail(tt.in)
			if tt.invalid {
				if !errs.Is(err, domain.CodeInvalidEmail) {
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
	email, _ := domain.ParseEmail("alice@example.com")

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
			err := domain.ValidatePassword(tt.pw, email)
			if tt.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tt.ok && !errs.Is(err, domain.CodeWeakPassword) {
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
		if got := domain.LockoutFor(tt.failures); got != tt.want {
			t.Errorf("LockoutFor(%d) = %s, want %s", tt.failures, got, tt.want)
		}
	}
}

func newUser(verified bool) *domain.User {
	return domain.NewUser(ids.New(), "alice@example.com", "hash", verified, t0)
}

func TestNewUser(t *testing.T) {
	t.Parallel()

	u := newUser(false)
	if err := u.CheckCanSignIn(); !errs.Is(err, domain.CodeEmailNotVerified) {
		t.Fatalf("unverified user may not sign in: %v", err)
	}
	if u.Version() != 1 || u.Verified() {
		t.Fatalf("version=%d verified=%v", u.Version(), u.Verified())
	}
	if err := newUser(true).CheckCanSignIn(); err != nil {
		t.Fatalf("a pre-verified user may sign in: %v", err)
	}
}

func TestVerifyEmailIsIdempotent(t *testing.T) {
	t.Parallel()
	u := newUser(false)

	first := u.VerifyEmail(t0)
	second := u.VerifyEmail(t0.Add(time.Hour))

	if !first || second {
		t.Fatalf("VerifyEmail changed = %v then %v, want true then false", first, second)
	}
	if err := u.CheckCanSignIn(); err != nil {
		t.Fatal(err)
	}
	if !u.Verified() || !u.EmailVerifiedAt().Equal(t0) {
		t.Fatal("the first verification time must be kept")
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
	u.RecordFailedLogin(t0)
	if u.CanAttemptLogin(t0) || u.CanAttemptLogin(t0.Add(59*time.Second)) {
		t.Fatal("expected a lockout window after the fifth failure")
	}
	if !u.CanAttemptLogin(t0.Add(time.Minute)) {
		t.Fatal("the window must end")
	}

	u.RecordSuccessfulLogin(t0.Add(time.Minute))
	if u.FailedLogins() != 0 || u.LockedUntil() != nil {
		t.Fatalf("success must reset throttling: failures=%d locked=%v", u.FailedLogins(), u.LockedUntil())
	}
}

func TestChangePasswordResetsThrottling(t *testing.T) {
	t.Parallel()
	u := newUser(true)
	for range 6 {
		u.RecordFailedLogin(t0)
	}
	u.ChangePassword("new-hash", t0)
	if u.PasswordHash() != "new-hash" || u.FailedLogins() != 0 || u.LockedUntil() != nil {
		t.Fatalf("throttling not reset: hash=%q failures=%d", u.PasswordHash(), u.FailedLogins())
	}
}

func TestUpgradeHashChangesOnlyTheHash(t *testing.T) {
	t.Parallel()
	u := newUser(true)
	u.RecordFailedLogin(t0)
	u.UpgradeHash("stronger", t0.Add(time.Hour))
	if u.PasswordHash() != "stronger" || u.FailedLogins() != 1 {
		t.Fatalf("hash=%q failures=%d", u.PasswordHash(), u.FailedLogins())
	}
}

func TestUserNeverLogsItsPasswordHash(t *testing.T) {
	t.Parallel()
	u := newUser(true)

	var buf strings.Builder
	slog.New(slog.NewTextHandler(&buf, nil)).InfoContext(context.Background(), "loaded", "user", u)

	if strings.Contains(buf.String(), "hash") && strings.Contains(buf.String(), u.PasswordHash()) {
		t.Fatalf("the hash leaked into a log line: %s", buf.String())
	}
	if !strings.Contains(buf.String(), u.ID().String()) {
		t.Fatalf("expected the user id in the log line: %s", buf.String())
	}
}

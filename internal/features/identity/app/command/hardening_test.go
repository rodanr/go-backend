package command_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/testutil"
)

// Event payloads are copied into job rows and kept for a while: ids only, no
// email addresses.
func TestEventsCarryNoPersonalData(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "private.person@example.com")
	invite, _, _ := e.svc.CreateInvite(ctx, "second.person@example.com")
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "second.person@example.com", Password: goodPassword, InviteCode: invite}); err != nil {
		t.Fatal(err)
	}
	mustLogin(t, e, "private.person@example.com")

	payloads := e.rec.Payloads()
	if len(payloads) == 0 {
		t.Fatal("the flows must have published events")
	}
	for _, payload := range payloads {
		if strings.Contains(payload, "@") || strings.Contains(payload, "person") {
			t.Fatalf("an event payload carries personal data: %s", payload)
		}
	}
}

// The reset token and its email are one transaction, and a failure fails the
// job so River retries it: when the email cannot be queued there is no token, and
// the retry produces exactly one email.
func TestAResetThatCannotQueueItsEmailFailsAndLeavesNoTokenBehind(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "nina@example.com")
	testutil.OwnerExec(t, e.pool, `ALTER TABLE river_job RENAME TO river_job_gone`)

	if err := e.svc.HandlePasswordReset(ctx, "nina@example.com"); err == nil {
		t.Fatal("the job must return the error so it is retried")
	}

	testutil.OwnerExec(t, e.pool, `ALTER TABLE river_job_gone RENAME TO river_job`)
	var tokens int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM email_tokens WHERE purpose = 'reset_password'`).Scan(&tokens); err != nil || tokens != 0 {
		t.Fatalf("%d reset tokens exist for an email that was never queued (err %v)", tokens, err)
	}
	if err := e.svc.HandlePasswordReset(ctx, "nina@example.com"); err != nil {
		t.Fatalf("the retry must succeed: %v", err)
	}
	if len(e.mail.all()) != 1 {
		t.Fatalf("the retry must queue exactly one email: %+v", e.mail.all())
	}
}

// Without a per-address limit anyone could make us mail a stranger's address
// again and again (and keep replacing the password of their pending account).
func TestRepeatedSignupsForOneAddressAreThrottled(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	for i := range 6 {
		err := e.svc.Signup(ctx, ports.SignupCommand{Email: "target@example.com", Password: fmt.Sprintf("attacker password %d", i)})
		if err != nil {
			t.Fatalf("attempt %d: a throttled signup must look like any other: %v", i, err)
		}
	}
	if got := len(e.mail.all()); got != 3 {
		t.Fatalf("%d verification emails were sent for one address, want at most 3 per hour", got)
	}
}

func TestInvalidInputDoesNotUseUpTheSignupBudget(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	for range 5 {
		if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "typo@example.com", Password: "short"}); code(err) != domain.CodeWeakPassword {
			t.Fatalf("weak password: %v", code(err))
		}
	}
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "typo@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	if len(e.mail.all()) != 1 {
		t.Fatalf("the corrected signup must go through: %+v", e.mail.all())
	}
}

// Replacing the pending password of an unverified account must also clear the
// lockout earned by guessing against the old one.
func TestRepeatSignupClearsTheLockoutOfAPendingAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "pat@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		_, _ = e.login(t, "pat@example.com", "wrong password entirely")
	}
	email, _ := domain.ParseEmail("pat@example.com")
	if u, _ := e.repo.FindByEmail(ctx, email); u.LockedUntil() == nil {
		t.Fatal("precondition: five failures must lock the account")
	}

	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "pat@example.com", Password: "a fresh password chosen later"}); err != nil {
		t.Fatal(err)
	}

	u, _ := e.repo.FindByEmail(ctx, email)
	if u.LockedUntil() != nil || u.FailedLogins() != 0 {
		t.Fatalf("the replaced credential keeps the old throttling state: %+v", u)
	}
}

// Guessing the signup password with a leaked verification link is a login
// attempt like any other and counts toward the same lockout.
func TestVerifyEmailPasswordGuessesCountTowardsTheLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "quinn@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	link := e.mail.lastToken(t, "quinn@example.com")

	for range 5 {
		if err := e.verify(t, link, "not the signup password"); code(err) != domain.CodePasswordMismatch {
			t.Fatalf("wrong password: %v", code(err))
		}
	}
	if err := e.verify(t, link, goodPassword); code(err) != domain.CodePasswordMismatch {
		t.Fatalf("a locked account must refuse even the right password: %v", code(err))
	}

	e.clock.Advance(16 * time.Minute)
	if err := e.verify(t, link, goodPassword); err != nil {
		t.Fatalf("after the lockout the genuine owner can still verify: %v", err)
	}
}

// An account left unverified by open signup must not be stranded when the
// deployment later switches to invitations.
func TestAnInviteCompletesAnAccountLeftUnverifiedByOpenSignup(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "rae@example.com", Password: "the original password"}); err != nil {
		t.Fatal(err)
	}
	inviteOnly := e.serviceWith(func(c *ports.Config) { c.OpenSignup = false })
	code, _, err := inviteOnly.CreateInvite(ctx, "rae@example.com")
	if err != nil {
		t.Fatal(err)
	}

	if err := inviteOnly.Signup(ctx, ports.SignupCommand{Email: "rae@example.com", Password: goodPassword, InviteCode: code}); err != nil {
		t.Fatal(err)
	}

	if _, err := inviteOnly.Login(ctx, ports.LoginCommand{Email: "rae@example.com", Password: goodPassword}); err != nil {
		t.Fatalf("the invitation proves the address: the account must be usable with the new password: %v", err)
	}
	if _, err := inviteOnly.Login(ctx, ports.LoginCommand{Email: "rae@example.com", Password: "the original password"}); err == nil {
		t.Fatal("the pending password must be replaced")
	}
}

func TestAnInviteDoesNotTakeOverAVerifiedAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "sol@example.com")
	invite, _, _ := e.svc.CreateInvite(ctx, "sol@example.com")

	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "sol@example.com", Password: "an attacker chosen password", InviteCode: invite}); err != nil {
		t.Fatalf("must look like success: %v", err)
	}
	if _, err := e.login(t, "sol@example.com", "an attacker chosen password"); err == nil {
		t.Fatal("a verified account's password must never be replaced by a signup")
	}
	mustLogin(t, e, "sol@example.com")
}

func TestSessionsHaveAnAbsoluteLifetime(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "tess@example.com")
	sess := mustLogin(t, e, "tess@example.com")

	// Keep the chain alive with a refresh every 29 days (each token lives 30).
	for range 3 {
		e.clock.Advance(29 * 24 * time.Hour)
		var err error
		if sess, err = e.svc.Refresh(ctx, sess.RefreshToken); err != nil {
			t.Fatalf("refresh inside the session lifetime: %v", err)
		}
	}
	e.clock.Advance(4 * 24 * time.Hour) // day 91: the newest refresh token is still valid
	if _, err := e.svc.Refresh(ctx, sess.RefreshToken); code(err) != domain.CodeInvalidRefresh {
		t.Fatalf("a session older than its maximum age must need a new sign-in: %v", code(err))
	}
}

// Garbage addresses must not each get their own limiter row.
func TestLoginAttemptsWithMalformedAddressesShareOneBudget(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()

	for i := range 10 {
		_, _ = e.login(t, fmt.Sprintf("not an address %d", i), "whatever password")
	}

	var rows int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM rate_limits WHERE key LIKE 'login:%'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("%d limiter rows for malformed addresses, want 1", rows)
	}
}

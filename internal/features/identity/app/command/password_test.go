package command_test

import (
	"context"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
)

func TestChangePasswordRevokesEverySessionAndNeedsTheCurrentPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "nat@example.com")
	sess := mustLogin(t, e, "nat@example.com")
	me, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	err := e.svc.ChangePassword(ctx, me.UserID, ports.ChangePasswordCommand{CurrentPassword: "definitely not it", NewPassword: "a brand new passphrase"})
	if code(err) != domain.CodeWrongPassword {
		t.Fatalf("wrong current password: %v", code(err))
	}
	if !e.authenticated(sess) {
		t.Fatal("a failed change must not end the session")
	}
	if err := e.svc.ChangePassword(ctx, me.UserID, ports.ChangePasswordCommand{CurrentPassword: goodPassword, NewPassword: "short"}); code(err) != domain.CodeWeakPassword {
		t.Fatalf("weak new password: %v", code(err))
	}

	if err := e.svc.ChangePassword(ctx, me.UserID, ports.ChangePasswordCommand{CurrentPassword: goodPassword, NewPassword: "a brand new passphrase"}); err != nil {
		t.Fatal(err)
	}
	if e.authenticated(sess) {
		t.Fatal("changing the password must end every session")
	}
	if _, err := e.login(t, "nat@example.com", goodPassword); err == nil {
		t.Fatal("the old password must stop working")
	}
	if _, err := e.login(t, "nat@example.com", "a brand new passphrase"); err != nil {
		t.Fatalf("the new password must work: %v", err)
	}
}

func TestGuessingTheCurrentPasswordCountsTowardLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "oli@example.com")
	sess := mustLogin(t, e, "oli@example.com")
	me, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	for range 5 {
		_ = e.svc.ChangePassword(ctx, me.UserID, ports.ChangePasswordCommand{CurrentPassword: "guessing wildly", NewPassword: "another long passphrase"})
	}

	if _, err := e.login(t, "oli@example.com", goodPassword); code(err) != domain.CodeInvalidCredentials {
		t.Fatalf("a thief with a stolen token must not be able to brute-force the password unthrottled: %v", code(err))
	}
}

func TestPasswordResetFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "pam@example.com")
	sess := mustLogin(t, e, "pam@example.com")

	// Unknown and malformed addresses get the same silent success and send nothing.
	for _, addr := range []string{"nobody@example.com", "garbage"} {
		if err := e.svc.RequestPasswordReset(ctx, addr); err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		_ = e.svc.HandlePasswordReset(ctx, addr) // the worker: quiet no-op for unknown or malformed
	}
	if len(e.mail.all()) != 0 {
		t.Fatalf("no email may be sent for unknown addresses: %+v", e.mail.all())
	}

	e.requestReset(t, "pam@example.com")
	tok := e.mail.lastToken(t, "pam@example.com")

	// A policy failure must not burn the link.
	if err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: tok, NewPassword: "short"}); code(err) != domain.CodeWeakPassword {
		t.Fatalf("weak password: %v", code(err))
	}
	if err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: tok, NewPassword: "pam@example.com"}); code(err) != domain.CodeWeakPassword {
		t.Fatalf("password equal to the email: %v", code(err))
	}
	if err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: tok, NewPassword: "a fresh strong passphrase"}); err != nil {
		t.Fatalf("reset: %v", err)
	}

	if e.authenticated(sess) {
		t.Fatal("a reset must end every existing session")
	}
	if _, err := e.login(t, "pam@example.com", "a fresh strong passphrase"); err != nil {
		t.Fatalf("the new password must work: %v", err)
	}
	if err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: tok, NewPassword: "yet another passphrase"}); code(err) != domain.CodeInvalidToken {
		t.Fatalf("a reset link must work only once: %v", code(err))
	}
}

func TestResetLinksExpireAndNewRequestsSupersedeOldOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "quin@example.com")

	e.requestReset(t, "quin@example.com")
	older := e.mail.lastToken(t, "quin@example.com")
	e.clock.Advance(time.Minute)
	e.requestReset(t, "quin@example.com")
	newer := e.mail.lastToken(t, "quin@example.com")

	if err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: older, NewPassword: "a fresh strong passphrase"}); code(err) != domain.CodeInvalidToken {
		t.Fatalf("an older link must stop working once a newer one exists: %v", code(err))
	}
	e.clock.Advance(2 * time.Hour)
	if err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: newer, NewPassword: "a fresh strong passphrase"}); code(err) != domain.CodeInvalidToken {
		t.Fatalf("an expired link: %v", code(err))
	}
}

func TestVerificationTokenCannotResetAPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "rex@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	verifyToken := e.mail.lastToken(t, "rex@example.com")

	err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: verifyToken, NewPassword: "attacker chosen passphrase"})
	if code(err) != domain.CodeInvalidToken {
		t.Fatalf("tokens are purpose-bound: %v", code(err))
	}
}

func TestChangePasswordHonoursTheLoginLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "lock@example.com")
	sess := mustLogin(t, e, "lock@example.com")
	me, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	for range 5 {
		_ = e.svc.ChangePassword(ctx, me.UserID, ports.ChangePasswordCommand{CurrentPassword: "wrong guess here", NewPassword: "another long passphrase"})
	}
	verifies := e.hasher.verifies

	// Locked: even the correct current password is refused, and it is not even checked.
	err := e.svc.ChangePassword(ctx, me.UserID, ports.ChangePasswordCommand{CurrentPassword: goodPassword, NewPassword: "another long passphrase"})
	if code(err) != domain.CodeWrongPassword {
		t.Fatalf("a locked account must refuse a password change: %v", code(err))
	}
	if e.hasher.verifies != verifies {
		t.Fatal("a locked account must not verify guesses: no password oracle")
	}

	e.clock.Advance(2 * time.Minute)
	if err := e.svc.ChangePassword(ctx, me.UserID, ports.ChangePasswordCommand{CurrentPassword: goodPassword, NewPassword: "another long passphrase"}); err != nil {
		t.Fatalf("after the window the change works: %v", err)
	}
}

func TestPasswordResetRequestsAreQueuedAndThrottledPerAddress(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()

	for range 6 {
		if err := e.svc.RequestPasswordReset(ctx, "flood@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.RequestPasswordReset(ctx, "someone-else@example.com"); err != nil {
		t.Fatal(err)
	}

	var jobsForFlood, jobsTotal int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'identity.password_reset' AND args->>'email' = 'flood@example.com'`).Scan(&jobsForFlood); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'identity.password_reset'`).Scan(&jobsTotal); err != nil {
		t.Fatal(err)
	}
	if jobsForFlood != 3 || jobsTotal != 4 {
		t.Fatalf("jobs for the flooded address = %d (want 3, the budget), total = %d (want 4)", jobsForFlood, jobsTotal)
	}
	if len(e.mail.all()) != 0 {
		t.Fatal("the request itself must send nothing: delivery happens in the worker")
	}
}

// The lockout refuses even the correct password, so the owner's way back in is
// the emailed reset link. This pins that guarantee: a reset must clear the lock.
func TestALockedAccountRecoversThroughPasswordReset(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "lia@example.com")

	for range 5 {
		_, _ = e.login(t, "lia@example.com", "guessing wildly")
	}
	if _, err := e.login(t, "lia@example.com", goodPassword); code(err) != domain.CodeInvalidCredentials {
		t.Fatalf("a locked account must refuse even the correct password: %v", code(err))
	}

	e.requestReset(t, "lia@example.com")
	tok := e.mail.lastToken(t, "lia@example.com")
	const fresh = "a recovered passphrase"
	if err := e.svc.ConfirmPasswordReset(ctx, ports.ConfirmPasswordResetCommand{Token: tok, NewPassword: fresh}); err != nil {
		t.Fatalf("reset: %v", err)
	}

	// No clock advance: the lock must be gone because of the reset, not because time passed.
	if _, err := e.login(t, "lia@example.com", fresh); err != nil {
		t.Fatalf("after a reset the owner must be able to sign in at once: %v", err)
	}
}

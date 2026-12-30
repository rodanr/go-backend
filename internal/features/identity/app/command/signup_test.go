package command_test

import (
	"context"
	"strings"
	"testing"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/testutil"
)

func TestInviteOnlySignupFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()

	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "ann@example.com", Password: goodPassword}); code(err) != domain.CodeInvalidInvite {
		t.Fatalf("signup without an invite: %v", err)
	}
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "ann@example.com", Password: goodPassword, InviteCode: "iv_nope"}); code(err) != domain.CodeInvalidInvite {
		t.Fatalf("signup with a junk invite: %v", err)
	}

	invite, _, err := e.svc.CreateInvite(ctx, "ann@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "mallory@example.com", Password: goodPassword, InviteCode: invite}); code(err) != domain.CodeInvalidInvite {
		t.Fatalf("an invite must be bound to its address: %v", err)
	}
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "Ann@Example.com", Password: goodPassword, InviteCode: invite}); err != nil {
		t.Fatalf("valid signup: %v", err)
	}

	// The invitation proved the address, so the account can sign in at once.
	sess := mustLogin(t, e, "ann@example.com")
	if !e.authenticated(sess) {
		t.Fatal("the new session must authenticate")
	}
	if len(e.mail.all()) != 0 {
		t.Fatalf("an invited signup needs no verification email: %+v", e.mail.all())
	}
}

func TestOpenSignupRequiresEmailVerification(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "bea@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	msgs := e.mail.all()
	if len(msgs) != 1 || msgs[0].To != "bea@example.com" {
		t.Fatalf("expected one verification email: %+v", msgs)
	}

	if _, err := e.login(t, "bea@example.com", "wrong password entirely"); code(err) != domain.CodeInvalidCredentials {
		t.Fatalf("a wrong password must not reveal that the account is unverified: %v", code(err))
	}
	if _, err := e.login(t, "bea@example.com", goodPassword); code(err) != domain.CodeEmailNotVerified {
		t.Fatalf("right password, unverified email: %v", code(err))
	}

	if err := e.verify(t, e.mail.lastToken(t, "bea@example.com"), goodPassword); err != nil {
		t.Fatal(err)
	}
	mustLogin(t, e, "bea@example.com")
}

func TestSignupForAnExistingAddressIsIndistinguishableFromSuccess(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{true, false} {
		e := newEnv(t, open)
		ctx := context.Background()
		e.register(t, "cat@example.com")

		cmd := ports.SignupCommand{Email: "cat@example.com", Password: "a different long password"}
		if !open {
			invite, _, _ := e.svc.CreateInvite(ctx, "cat@example.com")
			cmd.InviteCode = invite
		}
		if err := e.svc.Signup(ctx, cmd); err != nil {
			t.Fatalf("open=%v: a duplicate signup must look like success, got %v", open, err)
		}
		if _, err := e.login(t, "cat@example.com", cmd.Password); err == nil {
			t.Fatalf("open=%v: a duplicate signup must not change the existing password", open)
		}
		mustLogin(t, e, "cat@example.com")
	}
}

func TestSignupValidatesInputBeforeAnythingElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "not-an-email", Password: goodPassword}); code(err) != domain.CodeInvalidEmail {
		t.Fatalf("bad email: %v", code(err))
	}
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "dan@example.com", Password: "short"}); code(err) != domain.CodeWeakPassword {
		t.Fatalf("weak password: %v", code(err))
	}
	if e.hasher.hashes != 0 {
		t.Fatal("invalid input must be rejected before any expensive hashing")
	}
}

// The account, its token and its email are one transaction: when the email cannot
// be queued nothing is created, so a signup never leaves an account whose link
// was never sent.
func TestSignupAndItsVerificationEmailCommitTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	testutil.OwnerExec(t, e.pool, `ALTER TABLE river_job RENAME TO river_job_gone`) // the queue is unavailable

	err := e.svc.Signup(ctx, ports.SignupCommand{Email: "eve@example.com", Password: goodPassword})

	if err == nil {
		t.Fatal("a signup whose email cannot be queued must fail, not half succeed")
	}
	testutil.OwnerExec(t, e.pool, `ALTER TABLE river_job_gone RENAME TO river_job`)
	email, _ := domain.ParseEmail("eve@example.com")
	if _, err := e.repo.FindByEmail(ctx, email); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("the account must not exist when its email was never queued: %v", err)
	}
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "eve@example.com", Password: goodPassword}); err != nil {
		t.Fatalf("retrying once the queue is back: %v", err)
	}
	if len(e.mail.all()) != 1 {
		t.Fatalf("exactly one email after the retry: %+v", e.mail.all())
	}
}

// ------------------------------------------------------------------- login

func TestInviteModeSignupDoesNotRevealRegisteredAddresses(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "taken@example.com")
	bogus := "iv_" + strings.Repeat("A", 43) // well-formed, never issued

	existing := e.svc.Signup(ctx, ports.SignupCommand{Email: "taken@example.com", Password: goodPassword, InviteCode: bogus})
	fresh := e.svc.Signup(ctx, ports.SignupCommand{Email: "free@example.com", Password: goodPassword, InviteCode: bogus})

	if code(existing) != domain.CodeInvalidInvite || code(fresh) != domain.CodeInvalidInvite {
		t.Fatalf("a bad invite must fail the same way for a taken and a free address: %q vs %q", code(existing), code(fresh))
	}
}

func TestSignupWithAValidInviteForATakenAddressDoesNotBurnTheInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "dup@example.com")
	invite, _, _ := e.svc.CreateInvite(ctx, "dup@example.com")

	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "dup@example.com", Password: goodPassword, InviteCode: invite}); err != nil {
		t.Fatalf("looks like success: %v", err)
	}
	var used int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM invites WHERE used_at IS NOT NULL`).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != 0 {
		t.Fatal("a signup that creates nothing must not consume the invitation")
	}
}

func TestRepeatSignupForAnUnverifiedAddressReplacesThePendingPasswordAndResendsTheLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	// A squatter registers the victim's address with a password they know.
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "vic@example.com", Password: "the squatters long password"}); err != nil {
		t.Fatal(err)
	}
	first := e.mail.lastToken(t, "vic@example.com")

	// The real owner signs up with their own password.
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "vic@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	second := e.mail.lastToken(t, "vic@example.com")
	if second == first {
		t.Fatal("a repeat signup must send a fresh link")
	}

	if err := e.verify(t, first, goodPassword); code(err) != domain.CodeInvalidToken {
		t.Fatalf("the earlier link must be dead: %v", code(err))
	}
	if err := e.verify(t, second, goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := e.login(t, "vic@example.com", "the squatters long password"); err == nil {
		t.Fatal("the squatter's password must not survive the owner's signup")
	}
	mustLogin(t, e, "vic@example.com")
}

func TestRepeatSignupForAVerifiedAddressChangesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	e.register(t, "real@example.com")
	before := len(e.mail.all())

	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "real@example.com", Password: "an attackers long password"}); err != nil {
		t.Fatal(err)
	}

	if len(e.mail.all()) != before {
		t.Fatal("no email may be sent for an existing verified account")
	}
	if _, err := e.login(t, "real@example.com", "an attackers long password"); err == nil {
		t.Fatal("an existing account's password must never be replaced by a signup")
	}
	mustLogin(t, e, "real@example.com")
}

package command_test

import (
	"context"
	"testing"

	"example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/features/identity/domain"
)

func TestVerifyEmailRejectsJunk(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	for _, junk := range []string{"", "et_short", "garbage"} {
		if err := e.verify(t, junk, goodPassword); code(err) != domain.CodeInvalidToken {
			t.Errorf("%q: %v", junk, code(err))
		}
	}
}

func TestVerificationRequiresTheSignupPasswordSoASquatterCannotHaveTheOwnerActivateTheirAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	// A squatter registers the victim's address with a password only they know.
	if err := e.svc.Signup(ctx, command.Signup{Email: "victim@example.com", Password: "the squatters long password"}); err != nil {
		t.Fatal(err)
	}
	link := e.mail.lastToken(t, "victim@example.com")

	// The victim clicks the link and, not knowing that password, cannot complete it.
	if err := e.verify(t, link, goodPassword); code(err) != domain.CodePasswordMismatch {
		t.Fatalf("verifying with a password other than the signup one: %v", code(err))
	}
	if _, err := e.login(t, "victim@example.com", "the squatters long password"); code(err) != domain.CodeEmailNotVerified {
		t.Fatalf("the squatter's account must stay unusable: %v", code(err))
	}

	// The wrong password did not burn the link; the genuine signer can still use it.
	if err := e.verify(t, link, "the squatters long password"); err != nil {
		t.Fatalf("the link must survive a wrong password: %v", err)
	}
}

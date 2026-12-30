package command_test

import (
	"context"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

func principalOf(t *testing.T, e *env, sess ports.SessionTokens) ids.ID {
	t.Helper()
	p, err := e.svc.Authenticate(context.Background(), sess.AccessToken)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	return p.SessionID
}

func TestSessionsListsTheCallersActiveSessionsAndMarksTheCurrentOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "una@example.com")
	e.register(t, "other@example.com")
	phone := mustLogin(t, e, "una@example.com")
	e.clock.Advance(time.Hour)
	laptop := mustLogin(t, e, "una@example.com")
	mustLogin(t, e, "other@example.com") // someone else's session never shows up
	laptopSession := principalOf(t, e, laptop)

	user, _ := e.svc.Authenticate(ctx, laptop.AccessToken)
	list, err := e.svc.Sessions(ctx, user.UserID, user.SessionID)
	if err != nil {
		t.Fatal(err)
	}

	if len(list) != 2 {
		t.Fatalf("%d sessions, want the two of this user: %+v", len(list), list)
	}
	if list[0].ID != laptopSession || !list[0].Current || list[1].Current {
		t.Fatalf("newest first, current marked: %+v", list)
	}
	if !list[0].ExpiresAt.Equal(list[0].CreatedAt.Add(90 * 24 * time.Hour)) {
		t.Fatalf("a session ends at the latest %v after sign-in: %+v", 90*24*time.Hour, list[0])
	}
	_ = phone
}

func TestAnEndedSessionNoLongerWorksOrAppears(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "vera@example.com")
	phone := mustLogin(t, e, "vera@example.com")
	laptop := mustLogin(t, e, "vera@example.com")
	user, _ := e.svc.Authenticate(ctx, laptop.AccessToken)
	phoneID := principalOf(t, e, phone)

	if err := e.svc.EndSession(ctx, user.UserID, phoneID); err != nil {
		t.Fatal(err)
	}

	if e.authenticated(phone) {
		t.Fatal("the ended session's access token must stop working at once")
	}
	if _, err := e.svc.Refresh(ctx, phone.RefreshToken); code(err) != domain.CodeInvalidRefresh {
		t.Fatalf("its refresh token must be dead too: %v", code(err))
	}
	if !e.authenticated(laptop) {
		t.Fatal("the other session must be untouched")
	}
	if list, _ := e.svc.Sessions(ctx, user.UserID, user.SessionID); len(list) != 1 {
		t.Fatalf("the ended session must disappear from the list: %+v", list)
	}
	if err := e.svc.EndSession(ctx, user.UserID, phoneID); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("ending it twice: %v", err)
	}
}

// Someone else's session and a session that does not exist look the same.
func TestASessionOfAnotherUserCannotBeEnded(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "wes@example.com")
	e.register(t, "xena@example.com")
	wes := mustLogin(t, e, "wes@example.com")
	xena := mustLogin(t, e, "xena@example.com")
	wesUser, _ := e.svc.Authenticate(ctx, wes.AccessToken)
	xenaSession := principalOf(t, e, xena)

	if err := e.svc.EndSession(ctx, wesUser.UserID, xenaSession); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a stranger's session: %v, want not found", err)
	}
	if err := e.svc.EndSession(ctx, wesUser.UserID, ids.New()); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("an unknown session: %v, want not found", err)
	}
	if !e.authenticated(xena) {
		t.Fatal("the other user's session must be untouched")
	}
}

func TestDeletingAnAccountErasesItsPersonalDataAndEndsEverything(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "yan@example.com")
	sess := mustLogin(t, e, "yan@example.com")
	other := mustLogin(t, e, "yan@example.com")
	user, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	if err := e.svc.DeleteAccount(ctx, user.UserID, ports.DeleteAccountCommand{Password: goodPassword}); err != nil {
		t.Fatal(err)
	}

	if e.authenticated(sess) || e.authenticated(other) {
		t.Fatal("every session must end with the account")
	}
	if _, err := e.login(t, "yan@example.com", goodPassword); code(err) != domain.CodeInvalidCredentials {
		t.Fatalf("signing in to a deleted account: %v", code(err))
	}
	var email, hash string
	var deleted *time.Time
	if err := e.pool.QueryRow(ctx, `SELECT email, password_hash, deleted_at FROM users WHERE id = $1`, user.UserID).Scan(&email, &hash, &deleted); err != nil {
		t.Fatalf("the row stays as a tombstone: %v", err)
	}
	if email == "yan@example.com" || hash != "" || deleted == nil {
		t.Fatalf("personal data survived: email=%q hash=%q deleted=%v", email, hash, deleted)
	}
	if got := e.rec.Types(); got[len(got)-1] != "identity.account_deleted" {
		t.Fatalf("other features must be told: %v", got)
	}
	// The address is free again.
	e.register(t, "yan@example.com")
}

func TestDeletingAnAccountNeedsThePasswordAndGuessesCountTowardTheLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "zed@example.com")
	sess := mustLogin(t, e, "zed@example.com")
	user, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	for range 5 {
		if err := e.svc.DeleteAccount(ctx, user.UserID, ports.DeleteAccountCommand{Password: "not the password at all"}); code(err) != domain.CodeWrongPassword {
			t.Fatalf("wrong password: %v", code(err))
		}
	}
	if err := e.svc.DeleteAccount(ctx, user.UserID, ports.DeleteAccountCommand{Password: goodPassword}); code(err) != domain.CodeWrongPassword {
		t.Fatalf("a locked account must refuse even the right password: %v", code(err))
	}
	if !e.authenticated(sess) {
		t.Fatal("a refused deletion must not end anything")
	}
}

func TestDeletingAnAccountInvalidatesItsPendingEmailLinks(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	if err := e.svc.Signup(ctx, ports.SignupCommand{Email: "abe@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	link := e.mail.lastToken(t, "abe@example.com")
	email, _ := domain.ParseEmail("abe@example.com")
	u, _ := e.repo.FindByEmail(ctx, email)

	if err := e.svc.DeleteAccount(ctx, u.ID(), ports.DeleteAccountCommand{Password: goodPassword}); err != nil {
		t.Fatal(err)
	}

	if err := e.verify(t, link, goodPassword); code(err) != domain.CodeInvalidToken {
		t.Fatalf("the pending verification link must be dead: %v", code(err))
	}
}

func TestAnOperatorCanDeleteAnAccountWithoutItsPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "ben@example.com")
	sess := mustLogin(t, e, "ben@example.com")

	if err := e.svc.DeleteAccountOf(ctx, "Ben@Example.com"); err != nil {
		t.Fatal(err)
	}

	if e.authenticated(sess) {
		t.Fatal("the account's sessions must end")
	}
	if err := e.svc.DeleteAccountOf(ctx, "ben@example.com"); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("deleting an address that no longer exists: %v", err)
	}
}

package command_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/errs"
)

func TestRefreshRotatesAndReplayRevokesTheSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "jay@example.com")
	first := mustLogin(t, e, "jay@example.com")

	second, err := e.svc.Refresh(ctx, first.RefreshToken)
	if err != nil || second.RefreshToken == first.RefreshToken || second.AccessToken == first.AccessToken {
		t.Fatalf("refresh: %+v %v", second, err)
	}
	if !e.authenticated(second) {
		t.Fatal("the refreshed access token must work")
	}

	// Replaying the retired refresh token is a theft signal.
	if _, err := e.svc.Refresh(ctx, first.RefreshToken); code(err) != domain.CodeInvalidRefresh {
		t.Fatalf("replay: %v", code(err))
	}
	if e.authenticated(second) {
		t.Fatal("after a replay the whole session, including its newest tokens, must be revoked")
	}
	if _, err := e.svc.Refresh(ctx, second.RefreshToken); code(err) != domain.CodeInvalidRefresh {
		t.Fatalf("the newest refresh token must be dead too: %v", code(err))
	}
}

func TestRefreshRejectsJunkAndExpiredTokens(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "kim@example.com")
	sess := mustLogin(t, e, "kim@example.com")

	for _, junk := range []string{"", "rt_short", sess.AccessToken, strings.Repeat("x", 60)} {
		if _, err := e.svc.Refresh(ctx, junk); code(err) != domain.CodeInvalidRefresh {
			t.Errorf("junk %q: %v", junk, code(err))
		}
	}
	e.clock.Advance(31 * 24 * time.Hour)
	if _, err := e.svc.Refresh(ctx, sess.RefreshToken); code(err) != domain.CodeInvalidRefresh {
		t.Fatalf("expired refresh token: %v", code(err))
	}
}

func TestAccessTokensExpireAndJunkIsRejected(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "lee@example.com")
	sess := mustLogin(t, e, "lee@example.com")

	if !e.authenticated(sess) {
		t.Fatal("fresh token")
	}
	for _, junk := range []string{"", "at_junk", sess.RefreshToken, "Bearer " + sess.AccessToken} {
		if _, err := e.svc.Authenticate(context.Background(), junk); code(err) != errs.CodeUnauthenticated {
			t.Errorf("junk %q: %v", junk, code(err))
		}
	}
	e.clock.Advance(15 * time.Minute)
	if e.authenticated(sess) {
		t.Fatal("an access token must expire after 15 minutes")
	}
}

func TestLogoutEndsOnlyTheCurrentSessionAndLogoutAllEndsEverything(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "max@example.com")
	phone, laptop := mustLogin(t, e, "max@example.com"), mustLogin(t, e, "max@example.com")

	p, _ := e.svc.Authenticate(ctx, phone.AccessToken)
	if err := e.svc.Logout(ctx, p.SessionID); err != nil {
		t.Fatal(err)
	}
	if e.authenticated(phone) || !e.authenticated(laptop) {
		t.Fatal("logout must end only the current session")
	}

	l, _ := e.svc.Authenticate(ctx, laptop.AccessToken)
	if err := e.svc.LogoutAll(ctx, l.UserID); err != nil {
		t.Fatal(err)
	}
	if e.authenticated(laptop) {
		t.Fatal("logout-all must end every session")
	}
}

// ------------------------------------------------------------- passwords

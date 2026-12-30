package query_test

import (
	"context"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
)

type stubAccountReader struct {
	acct ports.AccountView
	err  error
}

func (s stubAccountReader) GetAccount(context.Context, ids.ID) (ports.AccountView, error) {
	return s.acct, s.err
}

type stubSessionReader struct {
	rows []ports.SessionInfo
}

func (s stubSessionReader) ListSessions(context.Context, ids.ID, time.Time, time.Time, int) ([]ports.SessionInfo, error) {
	return s.rows, nil
}

type stubTokenAuth struct {
	uid, sid ids.ID
	err      error
}

func (s stubTokenAuth) Authenticate(context.Context, []byte, time.Time, time.Time) (ids.ID, ids.ID, error) {
	return s.uid, s.sid, s.err
}

func TestIdentityQueriesWithoutDocker(t *testing.T) {
	t.Parallel()

	uid, s1, s2 := ids.New(), ids.New(), ids.New()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	acct, err := query.NewGetMeHandler(stubAccountReader{
		acct: ports.AccountView{ID: uid, Email: "alice@example.com", EmailVerified: true, CreatedAt: now},
	}).Handle(context.Background(), ports.GetMeQuery{UserID: uid})
	if err != nil || acct.Email != "alice@example.com" {
		t.Fatalf("GetMe = (%+v, %v)", acct, err)
	}

	sessions, err := query.NewListSessionsHandler(stubSessionReader{
		rows: []ports.SessionInfo{{ID: s1, CreatedAt: now}, {ID: s2, CreatedAt: now.Add(-time.Hour)}},
	}, clock.Fixed(now), 24*time.Hour).Handle(context.Background(), ports.ListSessionsQuery{UserID: uid, CurrentSessionID: s1})
	if err != nil || len(sessions) != 2 || !sessions[0].Current || sessions[1].Current {
		t.Fatalf("ListSessions = (%+v, %v)", sessions, err)
	}

	authH := query.NewAuthenticateHandler(stubTokenAuth{uid: uid, sid: s1}, clock.Fixed(now), 90*24*time.Hour)
	if _, err := authH.Handle(context.Background(), ports.AuthenticateQuery{AccessToken: "bad"}); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("malformed token err = %v, want unauthenticated", err)
	}
	plain, _, _ := token.New(domain.TokenPrefixAccess)
	p, err := authH.Handle(context.Background(), ports.AuthenticateQuery{AccessToken: plain})
	if err != nil || p.UserID != uid || p.SessionID != s1 {
		t.Fatalf("Authenticate = (%+v, %v)", p, err)
	}
}

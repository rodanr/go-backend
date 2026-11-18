package authctx_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

func TestSetIsVisibleToDownstreamHandlers(t *testing.T) {
	t.Parallel()

	want := authctx.Principal{UserID: ids.New()}
	var got authctx.Principal
	var found bool

	h := authctx.Middleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// The validation layer only sees r.Context(); it sets the principal there.
		authctx.Set(r.Context(), want)
		got, found = authctx.From(r.Context())
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if !found || got != want {
		t.Fatalf("got %+v found=%v", got, found)
	}
}

func TestPrincipalsDoNotLeakBetweenRequests(t *testing.T) {
	t.Parallel()

	var seen []bool
	h := authctx.Middleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, ok := authctx.From(r.Context())
		seen = append(seen, ok)
		authctx.Set(r.Context(), authctx.Principal{UserID: ids.New()})
	}))
	for range 2 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	}
	if seen[0] || seen[1] {
		t.Fatalf("a request started with a principal it did not authenticate: %v", seen)
	}
}

func TestSetWithoutMiddlewareReportsFalse(t *testing.T) {
	t.Parallel()
	if authctx.Set(context.Background(), authctx.Principal{}) {
		t.Fatal("Set must report false when no holder is installed")
	}
}

func TestRequireUser(t *testing.T) {
	t.Parallel()

	if _, err := authctx.RequireUser(context.Background()); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("err = %v", err)
	}
	id := ids.New()
	got, err := authctx.RequireUser(authctx.WithPrincipal(context.Background(), authctx.Principal{UserID: id}))
	if err != nil || got != id {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestDenyAuthenticatesNobody(t *testing.T) {
	t.Parallel()
	if _, err := (authctx.Deny{}).Authenticate(context.Background(), "anything"); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("err = %v", err)
	}
}

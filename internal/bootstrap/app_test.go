package bootstrap_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/go-backend/internal/bootstrap"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/testutil"
)

func newApp(t *testing.T) *bootstrap.App {
	t.Helper()
	cfg, err := config.LoadFrom(map[string]string{
		"DATABASE_URL": "postgres://app:app@localhost:5432/app?sslmode=disable",
	})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	app, err := bootstrap.New(cfg, log, testutil.NewDB(t))
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func do(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), method, path, nil))
	return rec
}

func TestProbesAgainstRealDatabase(t *testing.T) {
	t.Parallel()
	h := newApp(t).Handler()

	if rec := do(h, http.MethodGet, "/livez"); rec.Code != http.StatusOK {
		t.Fatalf("livez = %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("readyz = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestEveryResponseCarriesRequestIDAndSecurityHeaders(t *testing.T) {
	t.Parallel()
	rec := do(newApp(t).Handler(), http.MethodGet, "/livez")

	if rec.Header().Get("X-Request-Id") == "" {
		t.Fatal("missing X-Request-Id")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing security headers")
	}
}

func TestUnknownRouteIsAProblemResponse(t *testing.T) {
	t.Parallel()
	rec := do(newApp(t).Handler(), http.MethodGet, "/nope")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("content type = %q, want problem+json", ct)
	}
}

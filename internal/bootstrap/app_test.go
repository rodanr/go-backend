package bootstrap_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/go-backend/internal/bootstrap"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/testutil"
)

func newApp(t *testing.T) *bootstrap.App {
	t.Helper()
	cfg, err := config.LoadFrom(map[string]string{
		"APP_ENV": "development", "DATABASE_URL": "postgres://app:app@localhost:5432/app?sslmode=disable",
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

// A worker-only process has no API but must still be probeable: the container
// health check and orchestrators ask /livez and /readyz of every role.
func TestWorkerRoleServesOnlyTheProbes(t *testing.T) {
	t.Parallel()
	h := newApp(t).Probes()

	if rec := do(h, http.MethodGet, "/livez"); rec.Code != http.StatusOK {
		t.Fatalf("livez = %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("readyz = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := do(h, http.MethodGet, "/v1/me"); rec.Code != http.StatusNotFound {
		t.Fatalf("the API must not be served by a worker: %d", rec.Code)
	}
}

// What an operator watches: requests by route, the pool, the job queue. And it is
// never reachable on the public handler.
func TestMetricsCoverRequestsPoolAndQueueButAreNotPublic(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	_ = do(app.Handler(), http.MethodGet, "/livez")
	_ = do(app.Handler(), http.MethodGet, "/v1/me") // 401: still a request

	out := do(app.Metrics(), http.MethodGet, "/metrics").Body.String()

	for _, want := range []string{
		`http_requests_total{route="GET /livez",method="GET",status="200"} 1`,
		`http_requests_total{route="GET /v1/me",method="GET",status="401"} 1`,
		"db_pool_max_connections ",
		`jobs{state="available"} `,
		"jobs_discarded_last_hour ",
		"process_uptime_seconds ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if rec := do(app.Handler(), http.MethodGet, "/metrics"); rec.Code != http.StatusNotFound {
		t.Fatalf("/metrics on the public handler = %d, want 404", rec.Code)
	}
}

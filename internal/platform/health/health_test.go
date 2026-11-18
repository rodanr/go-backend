package health_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/health"
)

func newMux(h *health.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	h.Register(mux)
	return mux
}

func get(mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
	return rec
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestLivezNeverChecksDependencies(t *testing.T) {
	t.Parallel()

	h := health.New(quiet(), time.Second)
	h.Add("db", func(context.Context) error { return errors.New("down") })

	if rec := get(newMux(h), "/livez"); rec.Code != http.StatusOK {
		t.Fatalf("livez = %d, must stay up while dependencies are down", rec.Code)
	}
}

func TestReadyzReflectsChecks(t *testing.T) {
	t.Parallel()

	h := health.New(quiet(), time.Second)
	h.Add("db", func(context.Context) error { return nil })
	if rec := get(newMux(h), "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("healthy readyz = %d", rec.Code)
	}

	bad := health.New(quiet(), time.Second)
	bad.Add("db", func(context.Context) error { return errors.New("password authentication failed for user app") })
	rec := get(newMux(bad), "/readyz")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("failing readyz = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "password") {
		t.Fatal("check failure details must not appear in the public response")
	}
	var body struct{ Checks map[string]string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Checks["db"] != "failing" {
		t.Fatalf("body = %s err=%v", rec.Body.String(), err)
	}
}

func TestReadyzTurnsUnreadyWhenDraining(t *testing.T) {
	t.Parallel()

	h := health.New(quiet(), time.Second)
	mux := newMux(h)
	if get(mux, "/readyz").Code != http.StatusOK {
		t.Fatal("expected ready before draining")
	}

	h.SetDraining()

	if rec := get(mux, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("draining readyz = %d", rec.Code)
	}
	if get(mux, "/livez").Code != http.StatusOK {
		t.Fatal("livez must stay up while draining")
	}
}

func TestReadyzTimesOutSlowChecks(t *testing.T) {
	t.Parallel()

	h := health.New(quiet(), 20*time.Millisecond)
	h.Add("slow", func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})

	start := time.Now()
	rec := get(newMux(h), "/readyz")
	if rec.Code != http.StatusServiceUnavailable || time.Since(start) > time.Second {
		t.Fatalf("code=%d elapsed=%s", rec.Code, time.Since(start))
	}
}

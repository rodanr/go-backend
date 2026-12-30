package metrics_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/metrics"
)

func scrape(t *testing.T, r *metrics.Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("status %d, content type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	return rec.Body.String()
}

func TestRequestsAreCountedAndTimedPerRoute(t *testing.T) {
	t.Parallel()
	h := metrics.NewHTTP()
	h.Observe("GET /v1/notes/{id}", "GET", 200, 30*time.Millisecond)
	h.Observe("GET /v1/notes/{id}", "GET", 200, 2*time.Second)
	h.Observe("GET /v1/notes/{id}", "GET", 404, time.Millisecond)
	r := metrics.NewRegistry()
	r.Register(h)

	out := scrape(t, r)
	for _, want := range []string{
		"# TYPE http_requests_total counter",
		`http_requests_total{route="GET /v1/notes/{id}",method="GET",status="200"} 2`,
		`http_requests_total{route="GET /v1/notes/{id}",method="GET",status="404"} 1`,
		"# TYPE http_request_duration_seconds histogram",
		`http_request_duration_seconds_bucket{route="GET /v1/notes/{id}",le="0.005"} 1`,
		`http_request_duration_seconds_bucket{route="GET /v1/notes/{id}",le="0.05"} 2`,
		`http_request_duration_seconds_bucket{route="GET /v1/notes/{id}",le="2.5"} 3`,
		`http_request_duration_seconds_bucket{route="GET /v1/notes/{id}",le="+Inf"} 3`,
		`http_request_duration_seconds_count{route="GET /v1/notes/{id}"} 3`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "# TYPE http_requests_total") != 1 {
		t.Error("a family must be announced once")
	}
}

func TestLabelValuesAreEscaped(t *testing.T) {
	t.Parallel()
	h := metrics.NewHTTP()
	h.Observe("a\"b\\c\nd", "GET", 200, time.Millisecond)
	r := metrics.NewRegistry()
	r.Register(h)

	if out := scrape(t, r); !strings.Contains(out, `route="a\"b\\c\nd"`) {
		t.Fatalf("label not escaped:\n%s", out)
	}
}

func TestCQRSCollectorReportsExecutionsAndDurations(t *testing.T) {
	t.Parallel()
	c := metrics.NewCQRS()
	c.ObserveCQRS("command", "notes.create", "ok", 10*time.Millisecond)
	c.ObserveCQRS("query", "notes.get", "error", 2*time.Millisecond)
	r := metrics.NewRegistry()
	r.Register(c)

	out := scrape(t, r)
	for _, want := range []string{
		`cqrs_executions_total{kind="command",name="notes.create",outcome="ok"} 1`,
		`cqrs_executions_total{kind="query",name="notes.get",outcome="error"} 1`,
		`cqrs_duration_seconds_count{kind="command",name="notes.create"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestHTTPMetricsNormalizesUnknownMethodsToOther(t *testing.T) {
	t.Parallel()
	h := metrics.NewHTTP()
	h.Observe("unmatched", "FOO", 405, time.Millisecond)
	h.Observe("unmatched", "BAR", 405, time.Millisecond)
	h.Observe("unmatched", "GET", 404, time.Millisecond)
	r := metrics.NewRegistry()
	r.Register(h)

	out := scrape(t, r)
	if !strings.Contains(out, `http_requests_total{route="unmatched",method="OTHER",status="405"} 2`) {
		t.Fatalf("expected arbitrary methods collapsed into OTHER:\n%s", out)
	}
	if strings.Contains(out, `method="FOO"`) || strings.Contains(out, `method="BAR"`) {
		t.Fatalf("raw non-standard method leaked into metrics:\n%s", out)
	}
}

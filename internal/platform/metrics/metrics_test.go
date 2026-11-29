package metrics_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/metrics"
	"example.com/go-backend/internal/testutil"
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

func TestRuntimeAndPoolCollectorsReport(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	r := metrics.NewRegistry()
	r.Register(metrics.NewRuntime(time.Now().Add(-time.Minute)))
	r.Register(metrics.NewPool(pool))

	out := scrape(t, r)

	for _, want := range []string{"process_uptime_seconds ", "go_goroutines ", "db_pool_max_connections ", `db_pool_connections{state="idle"}`, "db_pool_empty_acquires_total "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

type noopArgs struct{}

func (noopArgs) Kind() string { return "test.noop" }

// The queue gauges are what an operator alerts on: work piling up, work stuck,
// work that failed for good.
func TestJobQueueGauges(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	client := jobs.NewClient()
	if _, err := jobs.New(pool, client, jobs.NewRegistry(), jobs.Config{}); err != nil { // insert-only: nothing works the jobs
		t.Fatal(err)
	}
	ctx := context.Background()
	for range 3 {
		if err := client.Insert(ctx, noopArgs{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE river_job SET scheduled_at = now() - interval '10 minutes' WHERE id = (SELECT min(id) FROM river_job)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO river_job (state, max_attempts, kind, args, finalized_at) VALUES ('discarded', 1, 'test.noop', '{}', now())`); err != nil {
		t.Fatal(err)
	}
	r := metrics.NewRegistry()
	r.Register(metrics.NewJobs(pool))

	out := scrape(t, r)

	for _, want := range []string{
		"jobs_collector_up 1",
		`jobs{state="available"} 3`,
		`jobs{state="running"} 0`,
		"jobs_discarded_last_hour 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if !strings.Contains(out, `jobs_oldest_age_seconds{state="available"} 6`) { // about ten minutes: 6xx seconds
		t.Errorf("the oldest waiting job is ten minutes old:\n%s", out)
	}
}

func TestAnUnreadableQueueIsReportedNotHidden(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	testutil.OwnerExec(t, pool, `ALTER TABLE river_job RENAME TO river_job_gone`)
	r := metrics.NewRegistry()
	r.Register(metrics.NewJobs(pool))

	if out := scrape(t, r); !strings.Contains(out, "jobs_collector_up 0") {
		t.Fatalf("a scrape that could not read the queue must say so:\n%s", out)
	}
}

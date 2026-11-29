# 0020 Metrics are built in, with the standard library only

- Status: accepted (amends [0008](0008-foundations-only-and-extensions.md): metrics move from "recipe" to "foundation"; tracing stays a recipe)
- Date: 2026-11-29

## Context

ADR 0008 kept metrics out of the template as a recipe. Two reviews of the finished template both named the same gap as a launch blocker: the only signals were log lines. A failed email, a growing job queue, a pool that is always busy, a route that suddenly answers 500: none of them could be seen without extra work, and an operator cannot alert on what they cannot see. The question is not whether a production service has metrics, but whether every project has to rebuild the same few.

## Decision

`internal/platform/metrics` exposes, in the Prometheus text format and with the standard library only:

- `http_requests_total{route,method,status}` and `http_request_duration_seconds{route}`: rate, errors and latency, labelled by the route **pattern** (never the path, an id or a user), fed by the access log middleware;
- `db_pool_*`: connections by state, pool size, acquisitions, how often a caller had to wait;
- `jobs{state}`, `jobs_oldest_age_seconds{state}`, `jobs_discarded_last_hour` (and `jobs_collector_up`): the queue read from `river_job`, cached for five seconds: work piling up, work stuck, work that failed for good;
- `process_uptime_seconds`, `go_goroutines`, `go_memstats_alloc_bytes`.

They are served at `/metrics` on a listener of their own, `METRICS_ADDR` (empty means off, and it must differ from `HTTP_ADDR`). They are never on the public mux and the public handler answers 404 for `/metrics`; the listener belongs on an interface only monitoring can reach, like a database port.

## Consequences

- No dependency is added: about 250 lines and no client library, in line with the "free and open, foundations only" principle of 0008. The cost is that this is a deliberately small set: histograms use fixed buckets, there are no exemplars, no push, no per-tenant series.
- Projects that want OpenTelemetry metrics or tracing follow the recipe in `docs/extending.md`; the metric names above are stable and can be kept when switching.
- The job gauges read one aggregate query per scrape interval from `river_job` (indexed by state). A scrape that cannot read the queue says so (`jobs_collector_up 0`) instead of reporting zeros.
- Suggested alerts are in `docs/deploy.md`.

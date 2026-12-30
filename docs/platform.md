# Platform & Infrastructure packages

`internal/platform` holds the shared, **100% technology-agnostic** building blocks that features use (zero `pgx`, `river`, `smtp`, or `otel/sdk` imports — [ADR 0023](decisions/0023-tech-agnostic-platform-and-infra-separation.md)). Concrete swappable adapters live in `internal/infra/{postgres,river,smtp,otel}/`.

| Group | Packages (`internal/platform/*`) | What they are |
| --- | --- | --- |
| Transport | `httpx`, `authctx`, `idempotency` | Router chain and middleware, RFC 9457 error mapping, request principal & `Authenticator`, HTTP idempotency key parsing & middleware |
| Application | `tx`, `cqrs`, `page`, `ids` | Context-propagated `tx.Manager`, generic logging/metrics/tracing CQRS decorators, keyset pagination cursors, UUIDv7 ids |
| Async | `events`, `jobs`, `mail`, `webhook` | Transport-agnostic transactional outbox, job queue & DLQ contracts, queued email, generic webhook receiver |
| Resilience & Observability | `resilience`, `telemetry`, `metrics`, `logging` | Circuit breaker & full-jitter retry, tracer abstraction, Prometheus metrics, structured `slog` with `trace_id`/`span_id` |
| Security | `password`, `token`, `ratelimit` | argon2id hashing, opaque tokens, rate-limiter contract |
| Runtime & Errors | `config`, `lifecycle`, `health`, `clock`, `errs` | Environment config, ordered shutdown, `/livez` and `/readyz`, injectable clock, error kinds and stable codes |

Features reach infrastructure and third parties through small consumer-side interfaces in `internal/features/<m>/app/` or `internal/platform/`, with concrete adapters in `internal/infra/<tech>/` wired in `internal/bootstrap/`.

## Behaviour worth knowing

- **Request deadline.** `httpx.Timeout` gives every `/v1/` request a context deadline (`REQUEST_TIMEOUT`, default 15s, at most 55s so the 504 can still be written inside the 60s server write timeout). It only sets the deadline; when it expires, the layer that notices returns a `context.DeadlineExceeded` and `httpx.Responder.Error` answers `504` with code `request.timeout`.
- **Transactions.** `tx.Manager.WithinTx` (backed by `internal/infra/postgres`) is the single boundary for opening or joining a deadlock-retried transaction; outbox publishing and transactional mail fail closed outside `WithinTx`.
- **Pool size.** `DB_MAX_CONNS` (default 10) is the only place the main pool is sized; `pool_max_conns` in a URL is rejected. See [data.md](data.md#connections).
- **Graceful job shutdown.** `internal/infra/river` starts River with a context detached from the signal context, so running jobs finish during the shutdown grace period instead of being cancelled the moment SIGTERM arrives.

# Platform packages

`internal/platform` holds the shared building blocks that features use. It never imports a feature, and it stays small: nothing feature-specific goes here, and a new platform package needs a short ADR. Grouped by purpose:

| Group | Packages | What they are |
| --- | --- | --- |
| Transport | `httpx`, `authctx` | Router chain and middleware, RFC 9457 error mapping, the request principal and the `Authenticator` boundary |
| Data | `pg`, `page`, `ids` | Transactions with deadlock retry, keyset pagination cursors, UUIDv7 ids |
| Async | `events`, `jobs`, `mail`, `webhook` | Transactional outbox, River job runner, queued email, generic webhook receiver |
| Security | `password`, `token`, `ratelimit` | argon2id hashing, opaque tokens, the Postgres-backed rate limiter |
| Runtime | `config`, `logging`, `lifecycle`, `health`, `metrics`, `clock` | Environment config, slog setup, ordered shutdown, `/livez` and `/readyz`, Prometheus metrics on their own listener, the injectable clock |
| Errors | `errs` | Error kinds and stable codes shared by every layer |

Features reach third parties through ports (small interfaces in `<m>/service/ports.go`) and adapters in `internal/integrations/<provider>`, never through platform packages directly.

## Behaviour worth knowing

- **Request deadline.** `httpx.Timeout` gives every `/v1/` request a context deadline (`REQUEST_TIMEOUT`, default 15s, at most 55s so the 504 can still be written inside the 60s server write timeout). It only sets the deadline; when it expires, the layer that notices returns a `context.DeadlineExceeded` and `httpx.Responder.Error` answers `504` with code `request.timeout`.
- **Transactions.** `pg.Runner` (`pg.NewRunner(pool)`, `.WithTx(tx)`, `.InTx`) is the one place a repository chooses between joining the caller's transaction and starting its own deadlock-retried one; each feature repository holds a `Runner` instead of its own copy of that logic.
- **Pool size.** `DB_MAX_CONNS` (default 10) is the only place the main pool is sized; `pool_max_conns` in a URL is rejected. See [data.md](data.md#connections).
- **Graceful job shutdown.** `jobs` starts River with a context detached from the signal context, so running jobs finish during the shutdown grace period instead of being cancelled the moment SIGTERM arrives.

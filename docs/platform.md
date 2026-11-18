# Platform packages

`internal/platform` holds the shared building blocks that features use. It never imports a feature, and it stays small: nothing feature-specific goes here, and a new platform package needs a short ADR. Grouped by purpose:

| Group | Packages | What they are |
| --- | --- | --- |
| Transport | `httpx`, `authctx` | Router chain and middleware, RFC 9457 error mapping, the request principal and the `Authenticator` boundary |
| Data | `pg`, `page`, `ids` | Transactions with deadlock retry, keyset pagination cursors, UUIDv7 ids |
| Async | `events`, `jobs`, `mail`, `webhook` | Transactional outbox, River job runner, queued email, generic webhook receiver |
| Security | `password`, `token`, `ratelimit` | argon2id hashing, opaque tokens, the Postgres-backed rate limiter |
| Runtime | `config`, `logging`, `lifecycle`, `health`, `clock` | Environment config, slog setup, ordered shutdown, `/livez` and `/readyz`, the injectable clock |
| Errors | `errs` | Error kinds and stable codes shared by every layer |

Features reach third parties through ports (small interfaces in `<m>/service/ports.go`) and adapters in `internal/integrations/<provider>`, never through platform packages directly.

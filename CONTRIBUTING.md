# Contributing to go-backend

Thank you for contributing! This template prioritizes a small, well-tested core with architecture rules enforced by automated checks.

## Getting Started

1. Fork the repository and create a branch from `main`.
2. Run `make setup` to install pinned dev tools and Git hooks.
3. Start local Postgres and Mailpit with `make up` and apply migrations with `make migrate`.
4. Run the fast loop while iterating:

```sh
make test-unit
```

## Guidelines

- **Follow the architecture.** Every business feature lives under `internal/features/<m>/` with `domain/`, `ports/`, `app/{command,query}/`, `adapters/{httpapi,postgres,worker}/`, and `events/`. `internal/platform/` must stay 100% technology-agnostic (zero `pgx`, `river`, `smtp`, or `otel/sdk` imports). `internal/archtest` enforces these rules automatically.
- **Spec first.** Edit `api/*.yaml` or `*.sql`, then run `make gen`. Never edit `internal/gen/**` by hand.
- **Keep the core small.** Before adding new infrastructure, check [`docs/extending.md`](docs/extending.md) and [`docs/decisions/0008-foundations-only-and-extensions.md`](docs/decisions/0008-foundations-only-and-extensions.md). If your change alters an architectural decision, include a new ADR in [`docs/decisions/`](docs/decisions/README.md).
- **Test every guarantee.** New behaviour and bug fixes must include tests. Parsers of untrusted input need a `Fuzz` target registered in `scripts/fuzz.sh`.
- **Conventional Commits.** Use `type(scope): subject` in imperative mood, 72 characters or fewer (for example, `fix(identity): handle expired refresh token`).

## Before Opening a Pull Request

Run the full check suite (requires Docker):

```sh
make check
make db-check
```

If you changed `internal/features/notes/`, refresh the scaffolder templates with `make newfeature-sync` and verify with `make scaffold-smoke`.

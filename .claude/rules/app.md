---
paths:
  - "internal/*/app/**"
---

# Application layer rules (`internal/<m>/app`)

- One `Service` per module. One use case = one file = one method (`archive.go` holds `ArchiveCmd` and `(*Service).Archive`). Commands are named `<Verb>Cmd`, queries `<Noun>Query`.
- A command loads the aggregate through `Store.Update`, calls domain methods, and returns. It orchestrates; it does not decide. If you are writing an `if` about business meaning, it belongs in the domain.
- Queries skip the domain and return flat read models (`XView`) straight from the Store.
- Time comes from the injected `clock.Clock` and is passed into domain methods. IDs from `ids.New()`.
- Third parties (email, payments, parsers) are reached through a small interface in `ports.go`, declared here because this package consumes it. Never import `integrations/*`.
- Reading another module's data: declare a small interface in `ports.go` that the other module's `app.Service` satisfies; `bootstrap` wires it. Never import another module's `app`, `postgres` or `httpapi`; its `events` package is the only allowed import.
- No `net/http`, no generated code, no SQL, no goroutines. Side effects after commit are events or jobs.
- Test against real Postgres via `testutil.NewDB(t)`. No mocks of our own code.

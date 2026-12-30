# 0025 — Application Facade (`app/app.go`) and Colocated CQRS

- **Status:** accepted (supersedes 0022)
- **Date:** 2026-12-30

## Context

ADR 0022 introduced a separate `internal/features/<m>/ports/` package to hold all
inbound command/query structs, handler interfaces, view DTOs, and outbound
repository interfaces for a feature.

In practice, separating `ports/` from `app/command/` and `app/query/` creates
unnecessary indirection and file hopping for Go developers:

1. Adding or reading one use case (for example `Create` or `Get`) requires
   jumping between `ports/inbound.go`, `ports/outbound.go`, and
   `app/command/create.go` (or `app/query/get.go`).
2. `ports/inbound.go` and `ports/outbound.go` grow into catch-all files in
   larger features like `identity`, forcing artificial splits or repeating
   type names (`ports.CreateNoteCommand` vs `command.Create`).
3. Idiomatic Go defines interfaces at the **consumer** side — right next to the
   handler that uses them — rather than in a separate central interface package.

Meanwhile, the well-established Three Dots Labs ("Wild Workouts") Go CQRS layout
places an `app/app.go` facade (`Application{Commands, Queries}`) at the root of
`app/`, and colocates each command or query struct, handler alias, read DTO,
consumer-side outbound interface, and handler implementation in its own file
under `app/command/` or `app/query/`.

## Decision

Supersede the `ports/` package from ADR 0022 with the `app/app.go` + colocated
CQRS layout. Every business feature under `internal/features/<m>/` has:

```text
internal/features/<m>/
  domain/             Pure encapsulated aggregates, value objects, value types, errors, domain events.
  app/
    app.go            Application{Commands, Queries} facade (and optional Config).
    command/          Write use cases: command struct, handler alias, consumer-side write interfaces, handler.
    query/            Read use cases: query struct, view DTO, consumer-side read interfaces, handler.
  ports/              Inbound entry points (external -> us):
    httpapi/          HTTP handlers; depends on app/, app/command, app/query, gen/api.
    worker/           Optional async job workers & event subscribers; depends on app/, app/command, events/.
  adapters/           Outbound integrations (us -> external):
    postgres/         Postgres repository; depends on domain/, app/query (DTOs), gen/db/<m>, infra/postgres.
  events/             Public versioned integration event contracts (stdlib + platform/ids only).
```

Key invariants enforced mechanically by `internal/archtest`:

1. **`domain/` stays pure.** Stdlib, `platform/errs`, and `platform/ids` only.
   Pure value types shared between `app/command` and `adapters/postgres` (such as
   token pairs or audit entries in `identity/domain/types.go`) live in `domain/`
   so `adapters/postgres` never imports `app/` or `app/command/`.
2. **Strict CQRS separation.** `app/command` never imports `app/` or `app/query`;
   `app/query` never imports `app/` or `app/command`.
3. **Inward dependencies preserved.** `adapters/postgres` implements write
   interfaces implicitly (Go structural typing) and imports only `domain/` and
   `app/query/` (for lean read DTOs). `ports/httpapi` and `ports/worker`
   depend on `app.Application` / `app.Commands` and never import `domain/` or
   `adapters/postgres/`.
4. **Short, non-stuttering names.** Inside `package command`, structs are named
   `Create`, `Login`, `Signup` (called as `command.Create`, `command.Login`),
   not `CreateCommand`. Inside `package query`, structs are named `Get`, `List`,
   `GetMe` with DTOs `NoteView`, `AccountView`, `SessionView`.

## Consequences

- **Positive:** One file per use case — command/query input, consumer-side
  outbound interface, and handler implementation live together. `app/app.go`
  gives an instant index of every operation a feature supports.
- **Positive:** Eliminates the `ports/` package boilerplate and removes one
  layer of type aliasing across every feature, scaffold template, and bootstrap
  wiring file.
- **Trade-off:** `adapters/postgres` imports `app/query` for read-model view
  DTOs (while remaining strictly forbidden from importing `app` or
  `app/command`). This is a deliberate, safe trade-off: read adapters project
  directly into query DTOs without intermediate mapping structs.

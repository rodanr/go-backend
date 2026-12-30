# Glossary

Short explanations of terms used across these docs. Skim it once; come back when a word is unfamiliar.

**Adapter.** The code that implements a port for one particular provider (for example the SMTP sender behind the mail port). See "port" below.

**ADR (architecture decision record).** A short note in [`decisions/`](decisions/README.md) that records one decision and why it was made. To change a decision, you add a new ADR that replaces the old one.

**Aggregate.** A group of objects that must always be consistent together, changed as one unit. In this template it is what one `tx.Manager.WithinTx` locks and saves in a transaction: usually one entity, such as a `Note`, sometimes an entity with children.

**Bounded context.** A part of the system with its own words and rules. Here it is a feature (`internal/features/<m>`). Features talk through events and small interfaces, never by sharing code.

**Composition root.** The single place that creates every part of the program and connects them. Here it is `internal/bootstrap`. Nothing else needs to know how the parts are assembled.

**Distroless image.** A container image that holds only your program and what it needs to run, without a shell or package manager. It is smaller and has less to attack.

**Entity.** A Go type that represents a business object and carries its rules as methods. It does no I/O.

**Expand/contract.** A safe way to change a database schema across deploys: first add the new thing (expand), move the code over, then remove the old thing (contract). Each deploy works with the schema before and after it.

**Forward-only migration.** A database change that is only ever added to the history, never edited or undone. To fix a mistake, you write a new migration.

**Idempotent.** Safe to run more than once with the same result. Job workers and event subscribers must be idempotent because delivery is at least once.

**Keyset pagination.** Paging through results using a cursor that points at the last item seen, rather than an offset. It stays fast and stable on large tables.

**Outbox (transactional outbox).** A pattern where an event or job is saved in the same database transaction as the change that caused it. The change and its follow-up work are committed together or not at all. Here River's job table plays this role.

**Port.** A small interface that the code using it owns (for example "send an email", or "is this user verified?" asked of another feature). Feature ports live next to their consumer in `internal/features/<m>/app/command/` or `app/query/`; shared platform ports live in `internal/platform/`; the matching adapter is wired in `internal/bootstrap`. This keeps third parties and other features at the edge.

**Problem response (RFC 9457).** The standard JSON shape for HTTP errors: `type`, `title`, `status`, `detail`, plus a stable `code` in this template.

**River.** The Postgres-backed job queue used for background jobs, events and the outbox.

**sqlc.** A tool that reads your SQL queries and generates type-safe Go code for them.

**squawk.** A linter for Postgres migrations. It flags changes that can lock a table or cause downtime.

**Strict server.** The generated HTTP layer that decodes requests and calls your handler with typed inputs and outputs, so mismatches with the OpenAPI contract fail at compile time.

**Ubiquitous language.** The same words for the same things in the code, the API, the docs and conversation. Each feature's `README.md` has a short glossary.

**Use case.** One thing the system can do, such as "update a note". Write use cases live in `internal/features/<m>/app/command` and read use cases in `internal/features/<m>/app/query`, while business rules live in the aggregate in `internal/features/<m>/domain`.

**Value object.** A small immutable type defined by its value, with a constructor that validates it (money, a quantity, a status that can only move forward). See ADR 0016.

---
paths:
  - "internal/*/*.go"
---

# Domain package rules (`internal/<m>`)

This is where business rules live. It must stay pure and boring.

- Imports: standard library, `platform/errs`, `platform/ids` only. No database, HTTP, clock, logging, or other modules. The architecture test fails otherwise.
- Aggregates have unexported fields and change only through methods that enforce invariants. `New…` validates and returns `*errs.Error`; `Rehydrate(State)` rebuilds from storage and never validates.
- `XState` + `Rehydrate` + `State()` are the single mapping point to the database. Do not add getters for every field; expose behaviour, not data.
- Take the current time as a `time.Time` parameter. Never call `time.Now`.
- Permission rules ("only the owner may archive") are aggregate methods taking the actor, never SQL or handler code.
- Record events with an unexported slice and expose `PullEvents()`. The Store publishes them in the same transaction.
- Error codes are `"<module>.<reason>"` constants (for example `notes.title_empty`); document each in `docs/api.md`. Never rename a published code.
- Test with plain table-driven unit tests: no Docker, no mocks, `t.Parallel()`.

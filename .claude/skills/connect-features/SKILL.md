---
name: connect-features
description: Let one feature use another feature's logic or data, or react to what it does, without importing it (port, adapter, event subscriber, real-provider test). Use when a feature needs something from another feature.
allowed-tools: Bash(make gen) Bash(make test-unit) Bash(make test) Bash(make docs-check) Bash(make check)
---

# Connect two features

A feature imports another feature only through its `events` package. Everything else goes through a port the consumer declares or an event. The full table is "Features working together" in `docs/architecture.md`; read it first.

1. **Choose.** Name the consumer (needs something) and the provider (has it). Then decide:
   - the consumer needs an answer **during its own request or job** (is this user verified? what is this author's name?) -> a **port** (steps 2-4);
   - the consumer should **react after something happened** (a user registered -> create a welcome note) -> an **event subscriber** (steps 5-6);
   - both features must change in **one transaction** -> stop: they are one feature (merge them or make sub-features, ADR 0014). Do not pass a `pgx.Tx` through a port.
   - the need goes **both ways** -> one direction is a port, the other an event.
2. **Port**, in `internal/<consumer>/ports.go`: the smallest interface that answers the question, in the consumer's words, using only the consumer's own or standard-library types. For lists use a batch method (`Xs(ctx, ids []ids.ID) (map[ids.ID]X, error)`), never one call per row. Keep the other feature's struct out of it: return the id plus a small view type of your own.
3. **Provider side.** Reuse a method the provider's `Service` already has if its signature matches. If not, add a use case to the provider (its own file, entity method for any rule) rather than reaching into its storage.
4. **Wire** in `internal/bootstrap/wire_<consumer>.go`: pass the provider's `*Service`, or write a small adapter type in `internal/bootstrap/adapters.go` that maps the provider's types to the port. Build the provider first.
5. **Subscriber**, in `internal/<consumer>/worker/`: `events.Subscribe` to the provider's versioned event (import only `<provider>/events`) and call a use case of the consumer. The handler must be **idempotent**: a repeated event changes nothing. Never change an existing subscriber name or event name.
6. Register the subscriber from the consumer's `worker.Register(...)` (copy `internal/features/identity/adapters/worker`).
7. **Test with the real provider**: build the provider's `Service` over the same `testutil.NewDB(t)` pool and pass it (or the adapter) to the consumer. Do not hand-write a fake of a port another feature satisfies: the architecture test fails on one. Fakes are for third parties only.
8. `make check`. If a rule or ADR changed, record it (`/write-adr`).

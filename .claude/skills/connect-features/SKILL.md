---
name: connect-features
description: Let one feature use another feature's logic or data, or react to what it does, without importing it (outbound port, bootstrap adapter, event subscriber, test). Use when a feature needs something from another feature.
allowed-tools: Bash(make gen) Bash(make test-unit) Bash(make test) Bash(make docs-check) Bash(make check)
---

# Connect two features

A feature imports another feature only through its `events` package. Everything else goes through a consumer-side interface declared in `app/command/` or `app/query/`, or an integration event. The full table is "Features working together" in `docs/architecture.md`; read it first.

1. **Choose.** Name the consumer (needs something) and the provider (has it). Then decide:
   - the consumer needs an answer **during its own request or job** (is this user verified? what is this author's name?) -> an **outbound port** (steps 2–4);
   - the consumer should **react after something happened** (a user registered -> create a welcome note) -> an **event subscriber** (steps 5–6);
   - both features must change in **one transaction** -> stop: they are one feature (merge them or make sub-features, ADR 0014). Do not pass a `pgx.Tx` through a port.
   - the need goes **both ways** -> one direction is a port, the other an event.
2. **Interface**, in `internal/features/<consumer>/app/command/` or `app/query/`: the smallest interface that answers the question, in the consumer's words, using only the consumer's own or standard-library types. For lists use a batch method (`Xs(ctx, ids []ids.ID) (map[ids.ID]X, error)`), never one call per row. Keep the other feature's struct out of it: return the id plus a small view type of your own.
3. **Provider side.** Reuse an inbound query/command port the provider already exposes if its contract fits. If not, add a focused query or command handler to the provider rather than reaching into its `adapters/postgres`.
4. **Wire** in `internal/bootstrap/wire_<consumer>.go`: pass a small adapter type in `internal/bootstrap/adapters.go` that delegates to the provider's inbound port and maps types to the consumer's port. Build the provider first.
5. **Subscriber**, in `internal/features/<consumer>/adapters/worker/`: `events.Subscribe` to the provider's versioned event (import only `internal/features/<provider>/events`) and call an inbound command port of the consumer. The handler must be **idempotent**: a repeated event changes nothing. Never change an existing subscriber name or event name.
6. Register the subscriber from the consumer's `worker.Register(...)` (see `internal/features/notes/adapters/worker`).
7. **Test:** unit-test the consumer's command/query handler with a narrow fake in `app/`, and add a real-DB end-to-end test in `internal/bootstrap` wiring both real features together.
8. `make check`. If a rule or ADR changed, record it (`/write-adr`).

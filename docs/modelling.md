# Modelling guide: practical domain-driven design

This page is for when a feature's logic stops fitting in one small entity. It names the few patterns that help, says when to reach for each, and says what we deliberately do not use ([ADR 0016](decisions/0016-practical-ddd-patterns.md)). The folder layout does not change: the rules below live in `internal/features/<m>/domain`, the use cases and consumer-side interfaces in `app/{command,query}` (grouped in `app/app.go`), inbound entry points in `ports/{httpapi,worker}`, and outbound persistence in `adapters/postgres` ([ADR 0025](decisions/0025-application-facade-and-colocated-cqrs.md)).

## The words, and where they already are

| DDD word | In this template |
| --- | --- |
| Bounded context | A feature (`internal/features/<m>`). Features talk through events and ports, never by sharing code ([playbook](architecture.md#features-working-together)). |
| Entity / aggregate root | A struct with `ID` and `Version` and its rules as methods (`domain/note.go`). |
| Aggregate | What one `tx.Manager.WithinTx` locks and saves in a single transaction. |
| Domain event | A versioned payload in `events/`, raised via `PullEvents()` and saved with the change through the outbox. |
| Repository | Segregated write/read interfaces in `ports/`, implemented in `adapters/postgres/`. |
| Anti-corruption layer | A consumer-side interface in `app/command/` or `app/query/` plus an adapter (`internal/infra/<p>` or `internal/bootstrap/adapters.go`). |
| Ubiquitous language | The "Language" section of the feature README. |

## Value objects

**Use one as soon as a plain `string` or `int` carries a rule**: money, a quantity, a status that can only move forward, an email address. It is immutable, compared by value, and cannot exist in an invalid state. One file in `domain/`; it does no I/O.

```go
// internal/billing/domain/money.go
package domain

import "example.com/go-backend/internal/platform/errs"

// Money is an amount in the smallest unit of a currency (cents).
type Money struct {
	cents    int64
	currency string
}

// NewMoney rejects negative amounts and unknown currencies, so every Money in
// the system is valid.
func NewMoney(cents int64, currency string) (Money, error) {
	if cents < 0 || len(currency) != 3 {
		return Money{}, errs.Invalid(CodeInvalidMoney, "amount must not be negative and the currency must be a 3-letter code")
	}
	return Money{cents: cents, currency: currency}, nil
}

// Add refuses to mix currencies: that rule lives with the type, not in callers.
func (m Money) Add(o Money) (Money, error) {
	if m.currency != o.currency {
		return Money{}, errs.Invalid(CodeCurrencyMismatch, "cannot add different currencies")
	}
	return Money{cents: m.cents + o.cents, currency: m.currency}, nil
}
```

The repository stores `cents` and `currency` as two columns and rebuilds the value in `postgres/mapping.go` with `NewMoney` (or a small `LoadMoney` when old rows must keep loading).

## Aggregates with children

An order and its lines are one aggregate: they must be consistent together, so they change together. Rules:

- The aggregate root keeps its **child collection unexported**. Nothing outside `domain` can reach in and set `o.lines[0].qty`; the architecture test also rejects writes to an entity's (or its children's) exported fields outside `domain`.
- Children change only through methods on the root, which enforce the aggregate's rules (a closed order takes no new lines).
- One `tx.Manager.WithinTx` covers one aggregate per transaction. The lines are saved in `adapters/postgres/` in the same transaction as the order.
- Other aggregates are referenced **by id**, never by holding the other struct.
- `adapters/postgres/mapping.go` rebuilds the aggregate from rows with a `Rehydrate<Entity>(<Entity>Snapshot)` function that lives in the entity file (so it can set the unexported fields) and is mechanical: no validation, rows are trusted.

```go
// internal/orders/domain/order.go
package domain

type Order struct {
	ID      ids.ID
	OwnerID ids.ID
	Status  Status
	Version int
	lines   []Line // unexported: only the methods below change it
}

// AddLine is the only way to add a line, so "closed orders are read-only" is
// enforced in exactly one place.
func (o *Order) AddLine(actor ids.ID, sku string, qty int) error {
	if o.OwnerID != actor {
		return errs.ErrNotFound
	}
	if o.Status != StatusOpen {
		return ErrOrderClosed
	}
	if qty < 1 {
		return errs.Invalid(CodeInvalidQuantity, "quantity must be at least 1")
	}
	o.lines = append(o.lines, Line{SKU: sku, Qty: qty})
	return nil
}

// Lines returns a copy, so callers cannot change the aggregate through it.
func (o *Order) Lines() []Line { return slices.Clone(o.lines) }

// LoadOrder rebuilds an order from storage; postgres/mapping.go calls it.
func LoadOrder(id, owner ids.ID, status Status, version int, lines []Line) *Order {
	return &Order{ID: id, OwnerID: owner, Status: status, Version: version, lines: lines}
}
```

If two things need to change in one transaction but are different aggregates, ask first whether they really are: if they must be consistent at every instant, they are one aggregate. If a short delay is acceptable, use an event ([playbook](architecture.md#features-working-together)).

## Domain services

**Use one for a rule that spans two entities of the same feature** and belongs to neither. It is a plain function in `domain/`, pure: values in, value out, no I/O, no clock.

```go
// internal/orders/domain/shipping.go
// ShippingFee depends on the order's lines and the destination zone, so it is
// neither an Order method nor a Zone method.
func ShippingFee(o *Order, z Zone) Money { /* pure arithmetic */ }
```

If it needs the database or another feature, it is not a domain service: it is a command or query handler in `app/` with a port in `ports/outbound.go`.

## Policies

**Use one when a rule varies by plan, tenant or country.** Define a small interface next to the entity and pass an implementation into the entity method, so the rule is still decided in the entity and still testable without a database.

```go
// internal/orders/domain/discount.go
type DiscountPolicy interface{ DiscountFor(o *Order) Money }

func (o *Order) ApplyDiscount(p DiscountPolicy) (Money, error) { /* uses p, enforces limits */ }
```

The use case picks the policy (from configuration, or from a port that asks another feature for the customer's plan).

## Ubiquitous language

Each feature's `README.md` has a **Language** table: the words the business uses, each with one meaning. Use exactly those words for types, methods, error codes, API fields and docs. When a word means two things, you have found two features (or two aggregates).

## When a feature grows

Add files, not layers. When one feature holds several aggregates with separate languages, or passes about 3,000 non-test lines, split it into sub-features with the same shape ([ADR 0014](decisions/0014-measurable-feature-split-rule.md)).

## What we do not use, and why

- **Separate `application/`, `domain/` and `infrastructure/` folders.** The three-way split is exactly what ADR 0015 removed: more places to look, no extra checks.
- **A CQRS or command bus.** Not needed until reads and writes genuinely diverge; the read-model recipe in [extending.md](extending.md) covers that case inside one feature.
- **Event sourcing.** Events here are integration messages, not the source of truth.
- **Generic repositories.** Each feature's `Repository` lists exactly what its use cases need.

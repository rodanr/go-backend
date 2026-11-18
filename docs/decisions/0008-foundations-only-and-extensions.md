# 0008 Foundations only; everything else is an extension recipe

- Status: accepted
- Date: 2026-11-18

## Context

A template that ships everything becomes heavy to maintain and carries code every project must delete.

## Decision

The template contains only what every project needs on day one. Optional capabilities (OpenTelemetry, idempotency keys, Stripe/LlamaParse/Inngest adapters, OAuth, cookie sessions, tenancy, release workflows) are documented in `docs/extending.md` with the exact place they plug in. Free and open-source tools are preferred; nothing requires a paid service. `tools/rename` and the `start-project` skill turn the template into a project.

## Consequences

Projects add extensions deliberately and own them. Multi-tenancy is the costliest to retrofit, so `start-project` asks about it up front.

## Alternatives considered

A batteries-included starter (saas-starter): faster for SaaS, wrong for a general template.

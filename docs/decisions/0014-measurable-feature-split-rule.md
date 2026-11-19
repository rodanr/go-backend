# 0014 The feature split trigger is 3,000 non-test lines, not a file count

- Status: accepted (amends the scale rule in [0010](0010-package-by-feature-handler-service-repository.md) and the deferral in [0011](0011-layer-subpackages.md))
- Date: 2026-11-19

## Context

ADR 0010 says a feature "past roughly 15 files or 3,000 lines" is split into sub-features. Nobody could say how to count, and the two limits disagree. Counting every Go file under `internal/identity` (tests included) gives 41 files and about 3.8k lines, which looks like a breach. Counting only non-test code gives 33 files and 2,163 lines: over the file limit, well under the line limit. ADR 0011 already decided not to split `identity` because one entity is shared by every use case, but the rule it deferred to was ambiguous enough to read as a violation.

The file limit is the weak half. The template asks for one use case per file in `service`, so file count grows with the number of use cases whether or not the feature is hard to hold in your head. Test files are the same: more tests should not force a split.

## Decision

- Measure a feature as the non-test `.go` lines under `internal/<m>/` (all its sub-packages). `notes` is about 700, `identity` about 2,200.
- The trigger to consider a split is passing **3,000** of those lines. The number alone does not force a split: the question is whether the feature holds distinct aggregates with their own invariants. One cohesive aggregate (as in `identity`) can stay whole above the line; a feature with two independent aggregates should split below it.
- Drop the file-count limit.
- The first split is also the moment to extend `internal/archtest` to nested features (`billing/invoices`, each with the same layers). It is not built ahead of need.
- `docs/architecture.md` states the rule in these terms.

## Consequences

The rule is checkable with one command (`find internal/<m> -name '*.go' ! -name '*_test.go' | xargs cat | wc -l`) and no longer penalises the one-use-case-per-file convention or well-tested code. `identity` is within the rule and stays one feature. The cost is that "distinct aggregates" is a judgment call, so a split still needs a short ADR. Revisit when a feature first crosses 3,000 lines.

## Alternatives considered

- **Keep "15 files or 3,000 lines"**: ambiguous, and the file half mis-fires on this template's own conventions.
- **Enforce the line count in `archtest`**: a hard failure for a heuristic invites padding or arbitrary splits; the number is a prompt for a decision, not a rule.
- **Split `identity` now (auth / sessions / accounts)**: rejected again, for the reason in 0011. These share the user aggregate, and nested-feature architecture rules would be built with no real second consumer.

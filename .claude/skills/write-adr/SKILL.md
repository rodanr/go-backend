---
name: write-adr
description: Record an architectural decision as an ADR in docs/decisions, or supersede an earlier one. Use when a convention changes, a library or tool is chosen, or the code deliberately deviates from an existing ADR.
allowed-tools: Bash(ls docs/decisions)
---

# Write an ADR

1. Read `docs/decisions/README.md`. The next number is the highest + 1. A decision is never edited away: a change is a new ADR that supersedes the old one (mark the old file `Status: superseded by NNNN` and update the index).
2. Create `docs/decisions/NNNN-short-title.md` with: Status, Date, **Context** (the problem and constraints), **Decision** (what we do, concretely), **Consequences** (what gets easier, what gets harder, what to revisit), **Alternatives considered** (and why not).
3. Add the row to the index table in `docs/decisions/README.md` (`make docs-check` fails if an ADR is missing from the index).
4. Keep it short and specific: someone should understand the decision and its trade-offs in two minutes. Link to code paths rather than copying code.
5. Commit it in the same change as the code that needed it.

## What and why

<!-- One or two sentences. Link the issue or ADR. -->

## Checklist

- [ ] `make check` passes locally (real output, not "should pass")
- [ ] New behaviour has tests that failed first
- [ ] Spec/SQL changes regenerated (`make gen`) and committed
- [ ] Migrations are new files, forward-only, lock-safe
- [ ] A decision changed? ADR added or superseded in `docs/decisions/`
- [ ] Commit messages are Conventional Commits with no AI attribution

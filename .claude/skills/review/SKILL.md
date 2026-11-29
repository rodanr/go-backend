---
name: review
description: Review the repository or a change for correctness, security, reliability and test quality, in passes, with evidence. Use for a full review, before a release, or when asked to audit an area.
allowed-tools: Read Grep Glob Bash(make test-unit) Bash(make check) Bash(make test) Bash(git diff *) Bash(git log *) Bash(go test *)
---

# Review

Read-only unless the user asks for fixes. The goal is defects and honest trade-offs, not praise.

1. **Read the rules first:** `AGENTS.md`, `.claude/rules/security.md`, `docs/architecture.md`, `docs/security.md`. Their checklists are the classes of bug already found here; look for new members of each class, and for new classes.
2. **Work in passes** (one answer per pass unless told otherwise): runtime correctness of `internal/platform`, `cmd`, `internal/bootstrap`; the features (`identity`, `notes`: domain, use cases, SQL, handlers, jobs); security; database and API contract; tests, tooling, docs, readiness.
3. **Read the code, not the docs.** Every claim in `docs/security.md` is checked against the code, and against its bracketed `tests:` list: does the named test fail if the claim stopped being true?
4. **Run what can be run** (`make test-unit`, `make check`) and say what could not be and why.
5. **Evidence rule:** a finding that is a claim about runtime behaviour (what a library does, what a middleware sees, what the database accepts) is proved with a small failing test or a minimal program before it is reported as fact. Say "unverified, N% sure" when you did not. When two reviewers disagree, write the test that decides it.
6. **Look for what the tests do not cover**, not only what is wrong: a test that passes for the wrong reason (fakes that always succeed, a middleware tested alone), a sleep standing in for a signal, a guarantee with no test, a failure path never exercised.
7. **Every finding** has a file and line, a severity (critical, high, medium, low, nit), what is wrong, a concrete failure scenario, and a concrete fix. No vague findings. Say what you checked and found sound, what you would do differently (with the trade-off), and what you could not verify.

Report with `make check` output quoted, never "should pass".

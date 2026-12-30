#!/usr/bin/env bash
# Stop: run the fast, Docker-free loop (make test-unit, make docs-check) when Go,
# SQL, API or Markdown files changed since the last check. Never runs the slow suite: that is `make check`.
set -u
input="$(cat)"
# Do not loop: if a previous Stop hook already blocked this turn, let it end.
[ "$(printf '%s' "$input" | jq -r '.stop_hook_active // false')" = "true" ] && exit 0

root="${CLAUDE_PROJECT_DIR:-$(pwd)}"
cd "$root" || exit 0
git rev-parse --git-dir >/dev/null 2>&1 || exit 0

files="$(git ls-files -m -o --exclude-standard -- '*.go' '*.sql' '*.md' 'api/*.yaml' 'api/**/*.yaml' 2>/dev/null | sort -u)"
[ -z "$files" ] && exit 0

stamp="$(printf '%s\n' "$files" | while read -r f; do [ -f "$f" ] && git hash-object "$f"; done | shasum | cut -d' ' -f1)"
stampfile=".claude/.stop-stamp"
[ -f "$stampfile" ] && [ "$(cat "$stampfile")" = "$stamp" ] && exit 0

block() {
  jq -n --arg reason "$1" '{decision: "block", reason: $reason}'
  exit 0
}

# Spec or SQL changed but generated code did not: nudge before running tests.
if grep -q '^gen:' Makefile 2>/dev/null; then
  if printf '%s\n' "$files" | grep -Eq '^(api/.*\.yaml|internal/features/[^/]+/adapters/postgres/.*\.sql)$' \
     && ! printf '%s\n' "$files" | grep -q '^internal/gen/'; then
    block "api/ or *.sql changed but internal/gen/ was not regenerated. Run 'make gen', then fix any compile errors."
  fi
fi

out="$(make test-unit 2>&1)"
status=$?
echo "$stamp" > "$stampfile"
if [ $status -ne 0 ]; then
  block "make test-unit failed. Fix before finishing:
$(printf '%s' "$out" | tail -40)"
fi

# Docs, rules and skills must point at things that exist (links, paths, make targets).
docs="$(make docs-check 2>&1)"
if [ $? -ne 0 ]; then
  block "make docs-check failed. Fix the stale references before finishing:
$(printf '%s' "$docs" | tail -40)"
fi
exit 0

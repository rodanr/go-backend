#!/usr/bin/env bash
# Fails when a change modifies, deletes or renames a migration that already exists
# in the base revision. Migrations are immutable once merged (AGENTS.md rule 8,
# ADR 0004): fix a mistake with a new migration, never by editing history.
# Adding new migration files is always allowed.
# Usage: scripts/check-migrations-immutable.sh <base-ref>
#        (CI passes the pull request's base SHA)
set -euo pipefail
cd "$(dirname "$0")/.."

base="${1:?usage: scripts/check-migrations-immutable.sh <base-ref>}"
if ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  echo "base revision '$base' not found; fetch full history (fetch-depth: 0)" >&2
  exit 2
fi

# --no-renames reports a rename as a delete plus an add, so the delete is caught.
changed="$(git diff --name-status --no-renames --diff-filter=MD "$base"...HEAD -- 'migrations/*.sql')"
if [ -n "$changed" ]; then
  echo "Merged migrations must not change. These files differ from $base:" >&2
  echo "$changed" | sed 's/^/  /' >&2
  echo "fix: restore them and add a new migration instead ('make migration name=<change>')." >&2
  exit 1
fi
echo "migrations are immutable: no merged migration changed since $base"

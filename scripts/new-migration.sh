#!/usr/bin/env bash
# Creates the next sequentially numbered migration from the project template.
# Usage: scripts/new-migration.sh <snake_case_name>
set -eu

name="${1:-}"
if ! printf '%s' "$name" | grep -Eq '^[a-z][a-z0-9_]*$'; then
  echo "usage: scripts/new-migration.sh <snake_case_name>   (e.g. notes_add_tags: the feature first)" >&2
  exit 1
fi

dir="$(cd "$(dirname "$0")/.." && pwd)/db/migrations"
last="$(find "$dir" -maxdepth 1 -name '[0-9]*_*.sql' | sed -E 's|.*/([0-9]+)_.*|\1|' | sort -n | tail -n1)"
next="$(printf '%05d' $((10#${last:-0} + 1)))"
file="$dir/${next}_${name}.sql"

cat > "$file" <<SQL
-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- Your change here. See .claude/rules/migrations.md for the safe patterns
-- (nullable columns, NOT VALID constraints, CONCURRENTLY indexes, named constraints).

-- +goose StatementEnd

-- +goose Down
-- Forward-only: production never rolls back. This section exists so
-- \`make db-check\` can prove the schema builds from scratch.
SQL
echo "$file"

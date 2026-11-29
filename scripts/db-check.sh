#!/usr/bin/env bash
# Proves the database layer from scratch, in a throwaway PostgreSQL 18:
#   1. roles + schema bootstrap (db/init-roles.sql)
#   2. every migration applies through the real `app migrate` command, then rolls
#      back to zero and applies again (so Down sections cannot rot)
#   3. `sqlc vet` passes with the database analyzer
#   4. squawk finds no unsafe migration patterns
#   5. a schema dump matches the committed db/schema.sql
# Usage: scripts/db-check.sh            (fails on drift)
#        UPDATE=1 scripts/db-check.sh   (rewrites db/schema.sql)
set -euo pipefail
cd "$(dirname "$0")/.."

IMAGE="$(grep -m1 'image: postgres' compose.yaml | sed 's/.*image: //')"
NAME="dbcheck-$$"
cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; }
trap cleanup EXIT

echo "==> starting throwaway $IMAGE"
docker run -d --name "$NAME" \
  -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=app \
  -p 127.0.0.1::5432 \
  -v "$PWD/db/init-roles.sql:/docker-entrypoint-initdb.d/10-init-roles.sql:ro" \
  "$IMAGE" -c fsync=off >/dev/null

for _ in $(seq 1 60); do
  # The image restarts once after init; wait for the final, TCP-ready server.
  if docker exec "$NAME" pg_isready -U postgres -d app -h 127.0.0.1 >/dev/null 2>&1 \
     && docker exec "$NAME" psql -U postgres -d app -Atc "select 1 from pg_roles where rolname='app_ro'" 2>/dev/null | grep -q 1; then
    break
  fi
  sleep 1
done

PORT="$(docker port "$NAME" 5432/tcp | head -n1 | sed 's/.*://')"
export APP_ENV=development
export MIGRATE_DATABASE_URL="postgres://app_owner:app_owner@127.0.0.1:$PORT/app?sslmode=disable"
export DATABASE_URL="postgres://app:app@127.0.0.1:$PORT/app?sslmode=disable"
export SQLC_DATABASE_URL="$MIGRATE_DATABASE_URL"

echo "==> applying migrations with 'app migrate'"
go run ./cmd/app migrate 2>&1 | sed 's/^/    /'

echo "==> every migration rolls back and re-applies cleanly (down to zero, then up)"
go run ./tools/migrateroundtrip

echo "==> verifying the runtime role works against the migrated schema"
docker exec "$NAME" psql -v ON_ERROR_STOP=1 -U app -d app -Atc \
  "select count(*) from app.goose_db_version" >/dev/null

echo "==> sqlc vet"
go tool -modfile=tools.mod sqlc vet

echo "==> squawk (migration safety)"
npm ci --ignore-scripts --no-audit --no-fund --prefix tools/npm >/dev/null
tools/npm/node_modules/.bin/squawk --config .squawk.toml db/migrations/*.sql

echo "==> schema snapshot"
dump="$(docker exec "$NAME" pg_dump -U postgres -d app --schema-only --no-owner --no-privileges \
  -n app --restrict-key=schemasnapshot | grep -v '^\\\(un\)\?restrict ' )"
if [ "${UPDATE:-}" = "1" ]; then
  mkdir -p db && printf '%s\n' "$dump" > db/schema.sql
  echo "    wrote db/schema.sql"
elif ! diff -u db/schema.sql <(printf '%s\n' "$dump"); then
  echo "db/schema.sql is out of date: run 'make db-update' and commit the result." >&2
  exit 1
fi
echo "db-check passed"

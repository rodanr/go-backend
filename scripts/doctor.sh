#!/usr/bin/env bash
# Checks the local toolchain and reports every problem at once.
set -u
cd "$(dirname "$0")/.."

ok=0
pass() { printf '  \033[32mok\033[0m   %s\n' "$1"; }
fail() { printf '  \033[31mFAIL\033[0m %s\n       %s\n' "$1" "$2"; ok=1; }

want_go="$(awk '/^go /{print $2}' go.mod)"
have_go="$(go env GOVERSION 2>/dev/null | sed 's/^go//')"
if [ -z "$have_go" ]; then
  fail "go" "install Go >= ${want_go}"
elif [ "$(printf '%s\n%s\n' "$want_go" "$have_go" | sort -V | head -n1)" != "$want_go" ]; then
  fail "go ${have_go}" "go.mod needs >= ${want_go}"
else
  pass "go ${have_go}"
fi

if docker info >/dev/null 2>&1; then pass "docker"; else fail "docker" "start Docker; tests and 'make up' need it"; fi
if docker compose version >/dev/null 2>&1; then pass "docker compose v2"; else fail "docker compose" "install the Compose v2 plugin"; fi
if command -v git >/dev/null; then pass "git"; else fail "git" "install git"; fi
if command -v jq >/dev/null; then pass "jq (used by Claude Code hooks)"; else fail "jq" "install jq: brew install jq"; fi
if command -v node >/dev/null; then pass "node (OpenAPI and migration tooling, installed from tools/npm)"; else fail "node" "install Node.js >= 20"; fi

for tool in golangci-lint lefthook; do
  if [ -x "bin/$tool" ]; then pass "bin/$tool"; else fail "bin/$tool" "run: make setup"; fi
done

for port in 5432 8080; do
  if lsof -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
    printf '  \033[33mwarn\033[0m port %s is in use (fine if it is this project'"'"'s own service)\n' "$port"
  else
    pass "port ${port} free"
  fi
done

[ -f .env ] && pass ".env present" || fail ".env" "run: make setup (copies .env.example)"
exit "$ok"

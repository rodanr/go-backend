#!/usr/bin/env bash
# Fuzzes every parser of untrusted input for a short time. Seeds and past
# findings live in testdata/fuzz next to each test and run in every `go test`.
# FUZZTIME sets the time per target (default 20s).
set -euo pipefail
cd "$(dirname "$0")/.."

targets=(
  "./internal/identity/domain FuzzParseEmail"
  "./internal/platform/page FuzzDecodeCursor"
  "./internal/platform/httpx FuzzParseIfMatch"
  "./internal/platform/password FuzzVerifyStoredHash"
  "./internal/platform/webhook FuzzVerify"
)
for target in "${targets[@]}"; do
  read -r pkg name <<<"$target"
  echo "==> $name"
  go test -run='^$' -fuzz="^${name}\$" -fuzztime="${FUZZTIME:-20s}" "$pkg"
done

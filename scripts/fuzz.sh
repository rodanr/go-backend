#!/usr/bin/env bash
# Fuzzes every parser of untrusted input for a short time. Seeds and past
# findings live in testdata/fuzz next to each test and run in every `go test`.
# FUZZTIME sets the time per target (default 10s); FUZZ_CPUS how many cores it may
# use (default 2). Fuzzing uses every core it is given for the whole run, so the
# defaults are deliberately gentle: raise them on a machine you are not using
# (CI sets both).
set -euo pipefail
cd "$(dirname "$0")/.."

targets=(
  "./internal/features/identity/domain FuzzParseEmail"
  "./internal/platform/idempotency FuzzParseKey"
  "./internal/platform/page FuzzDecodeCursor"
  "./internal/platform/httpx FuzzParseIfMatch"
  "./internal/platform/password FuzzVerifyStoredHash"
  "./internal/platform/webhook FuzzVerify"
)
for target in "${targets[@]}"; do
  read -r pkg name <<<"$target"
  echo "==> $name"
  GOMAXPROCS="${FUZZ_CPUS:-2}" nice -n 19 go test -run='^$' -fuzz="^${name}\$" -fuzztime="${FUZZTIME:-10s}" -parallel "${FUZZ_CPUS:-2}" "$pkg"
done

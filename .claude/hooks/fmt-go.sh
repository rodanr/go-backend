#!/usr/bin/env bash
# PostToolUse (Edit|Write): format edited Go files so diffs stay clean.
set -u
input="$(cat)"
file="$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty')"
case "$file" in
  */internal/gen/*) exit 0 ;;
  *.go) ;;
  *) exit 0 ;;
esac
[ -f "$file" ] || exit 0

root="${CLAUDE_PROJECT_DIR:-$(pwd)}"
if [ -x "$root/bin/golangci-lint" ]; then
  (cd "$root" && ./bin/golangci-lint fmt "$file" >/dev/null 2>&1) || true
else
  gofmt -w "$file" 2>/dev/null || true
fi
exit 0

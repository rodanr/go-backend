#!/usr/bin/env bash
# PreToolUse (Edit|Write): block edits to generated code and to migrations that
# are already committed. Exit 2 blocks the tool call and feeds stderr to Claude.
set -u
input="$(cat)"
file="$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty')"
[ -z "$file" ] && exit 0

root="${CLAUDE_PROJECT_DIR:-$(pwd)}"
rel="${file#"$root"/}"

case "$rel" in
  internal/gen/*|api/bundled.yaml)
    echo "Generated file: do not edit it. Change api/*.yaml or the feature's *.sql, then run 'make gen'." >&2
    exit 2 ;;
  db/migrations/*.sql)
    if git -C "$root" cat-file -e "HEAD:$rel" 2>/dev/null; then
      echo "Migration $rel is already committed and migrations are immutable. Add a new one with 'make migration name=<change>'." >&2
      exit 2
    fi ;;
esac
exit 0

#!/usr/bin/env bash
# Enforces Conventional Commits and forbids AI attribution lines.
# Usage: check-commit-msg.sh <commit-message-file>
set -eu

file="$1"
subject="$(head -n1 "$file")"

# Merge, revert and fixup commits created by git itself are exempt.
case "$subject" in
  "Merge "*|"Revert "*|"fixup! "*|"squash! "*) exit 0 ;;
esac

pattern='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-z0-9._/-]+\))?!?: .+'
if ! printf '%s' "$subject" | grep -Eq "$pattern"; then
  cat >&2 <<MSG
Commit message must follow Conventional Commits:
  <type>(<scope>): <subject>
  types: feat fix docs style refactor perf test build ci chore revert
  scope: optional, usually the feature (identity, notes) or area (platform, ci)
  example: feat(notes): add archive endpoint
Got: $subject
MSG
  exit 1
fi

if [ "${#subject}" -gt 72 ]; then
  echo "Subject is ${#subject} characters; keep it at 72 or fewer." >&2
  exit 1
fi

if grep -Eqi '^(co-authored-by:|claude-session:)|generated with|🤖' "$file"; then
  echo "Commit messages must not carry AI attribution or co-author trailers." >&2
  exit 1
fi

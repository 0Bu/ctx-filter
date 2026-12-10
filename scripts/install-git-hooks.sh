#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

chmod +x .githooks/pre-commit .githooks/pre-push
git config core.hooksPath .githooks

OLD_HOOK_PATH="$(git rev-parse --path-format=absolute --git-path hooks/pre-push)"
OLD_HOOK_CONTENT='#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
exec "$REPO_ROOT/scripts/check-agent-sync.sh"'

if [[ -f "$OLD_HOOK_PATH" && ! -L "$OLD_HOOK_PATH" ]] &&
  cmp -s "$OLD_HOOK_PATH" <(printf '%s\n' "$OLD_HOOK_CONTENT"); then
  rm -f "$OLD_HOOK_PATH"
  echo "Removed legacy generated hook at $OLD_HOOK_PATH"
fi

echo "Git hooks configured: core.hooksPath=.githooks (.githooks/pre-commit, .githooks/pre-push)"

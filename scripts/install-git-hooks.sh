#!/usr/bin/env bash
set -euo pipefail

HOOK_PATH="$(git rev-parse --path-format=absolute --git-path hooks/pre-push)"
HOOK_CONTENT='#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
exec "$REPO_ROOT/scripts/check-agent-sync.sh"'

mkdir -p "$(dirname "$HOOK_PATH")"
if [[ -e "$HOOK_PATH" || -L "$HOOK_PATH" ]]; then
  if [[ -f "$HOOK_PATH" && ! -L "$HOOK_PATH" && -x "$HOOK_PATH" ]] &&
    cmp -s "$HOOK_PATH" <(printf '%s\n' "$HOOK_CONTENT"); then
    echo "Git pre-push hook already installed at $HOOK_PATH"
    exit 0
  fi
  echo "Existing pre-push hook at $HOOK_PATH. Add scripts/check-agent-sync.sh to it manually." >&2
  exit 1
fi

(set -o noclobber; printf '%s\n' "$HOOK_CONTENT" >"$HOOK_PATH")
chmod +x "$HOOK_PATH"
echo "Installed git pre-push hook at $HOOK_PATH"

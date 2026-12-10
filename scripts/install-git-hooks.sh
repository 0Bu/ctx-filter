#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

configured="$(git config --path --get core.hooksPath || true)"
active_pre_push="$(git rev-parse --path-format=absolute --git-path hooks/pre-push)"
if [[ -n "$configured" && "$active_pre_push" != "$REPO_ROOT/.githooks/pre-push" ]]; then
  echo "Existing core.hooksPath ($configured). Integrate .githooks/pre-commit and .githooks/pre-push there manually." >&2
  exit 1
fi

if [[ -z "$configured" ]]; then
  LEGACY_PRE_PUSH='#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
exec "$REPO_ROOT/scripts/check-agent-sync.sh"'
  for hook in "$(dirname "$active_pre_push")"/*; do
    [[ -f "$hook" && -x "$hook" && "$hook" != *.sample ]] || continue
    if [[ "$hook" == "$active_pre_push" && ! -L "$hook" ]] &&
      cmp -s "$hook" <(printf '%s\n' "$LEGACY_PRE_PUSH"); then
      continue
    fi
    echo "Existing Git hook at $hook. Integrate the repository hooks manually before switching hook paths." >&2
    exit 1
  done
fi

chmod +x .githooks/pre-commit .githooks/pre-push
if [[ -z "$configured" ]]; then
  git config --local core.hooksPath .githooks
fi
echo "Git hooks configured: .githooks/pre-commit and .githooks/pre-push"

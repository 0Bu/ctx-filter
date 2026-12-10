#!/usr/bin/env bash
set -euo pipefail

CI_MODE=0
if [[ "${1:-}" == "--ci" ]]; then
  CI_MODE=1
elif [[ -n "${1:-}" ]]; then
  echo "Usage: $0 [--ci]" >&2
  exit 2
fi

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(git -C "$SCRIPT_DIR/.." rev-parse --show-toplevel 2>/dev/null || (cd "$SCRIPT_DIR/.." && pwd))"
cd "$REPO_ROOT"

echo "==> [1/7] Whitespace & conflict markers"
git diff --check

echo "==> [2/7] Publication privacy (index + unpushed history)"
python3 scripts/check-publication.py --index --show-paths
if git rev-parse --verify --quiet origin/main >/dev/null 2>&1; then
  ahead_count="$(git rev-list --count origin/main..HEAD)"
  if [[ "$ahead_count" -gt 0 ]]; then
    python3 scripts/check-publication.py --history HEAD --exclude origin/main --show-paths
  fi
fi

echo "==> [3/7] Formatting & module tidy"
unformatted="$(gofmt -l .)"
if [[ -n "$unformatted" ]]; then
  echo "Unformatted Go files (run gofmt -w .): $unformatted" >&2
  exit 1
fi
go mod tidy -diff

echo "==> [4/7] Go vet"
go vet ./...

echo "==> [5/7] Go tests (-race)"
go test -race -count=1 ./...

echo "==> [6/7] Agent docs & setup sync"
if [[ "$CI_MODE" -eq 1 ]]; then
  ./scripts/check-agent-sync.sh --ci
else
  ./scripts/check-agent-sync.sh
fi

echo "==> [7/7] Hook & publication self-tests"
python3 scripts/agent-hook.py --self-test
python3 scripts/check-publication.py --self-test

echo "[ctx check-local] OK"

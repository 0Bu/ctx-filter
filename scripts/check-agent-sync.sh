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

errors=()
add_err() {
  errors+=("$1")
}

# 1. Formatting & Go docs-parity contract (always enforced)
unformatted="$(gofmt -l .)"
if [[ -n "$unformatted" ]]; then
  add_err "Unformatted Go files (run gofmt -w .): $(echo "$unformatted" | tr '\n' ' ')"
fi

if ! go test -count=1 ./internal/filter -run '^TestAgent(DocsParity|Setup)Contract$' >/dev/null; then
  add_err "TestAgentDocsParityContract or TestAgentSetupContract failed (check UsageText, AGENTS.md, .agents/, docs/AGENTS.md, docs/REFERENCE.md, README.md)"
fi

# 2. Check repository AGENTS.md, .agents/, & docs for removed binary invocations
check_files=(AGENTS.md docs/AGENTS.md docs/COMPARISON.md README.md)
while IFS= read -r extra_file; do
  [[ -n "$extra_file" ]] && check_files+=("$extra_file")
done < <(find .agents/skills .agents/agents -maxdepth 2 -type f \( -name 'SKILL.md' -o -name '*.md' \) 2>/dev/null | sort || true)
for bad_bin in agy-filter ai-filter openai-filter deepseek-filter; do
  if grep -qE "(^|[[:space:]/])${bad_bin}([[:space:]]|$)" "${check_files[@]}"; then
    add_err "Removed binary name '${bad_bin}' found in AGENTS.md, .agents/, docs/AGENTS.md, docs/COMPARISON.md, or README.md"
  fi
done

# 3. Workstation parity checks (skipped in --ci mode)
if [[ "$CI_MODE" -eq 0 ]]; then
  GLOBAL_AGENTS="$HOME/.gemini/config/AGENTS.md"
  GLOBAL_HOOKS="$HOME/.gemini/config/hooks.json"
  INSTALLED_CTX="$HOME/.local/bin/ctx"
  REPO_VERSION="$(sed -nE 's/^[[:space:]]*Version[[:space:]]*=[[:space:]]*"([^"]+)".*/\1/p' internal/filter/config.go | head -n 1)"

  if [[ -f "$GLOBAL_AGENTS" ]]; then
    for stale in "--backend deepseek" "DEEPSEEK_API_KEY" "CTX_DEEPSEEK_" "DeepSeek \`deepseek-flash\`"; do
      if grep -Fq -- "$stale" "$GLOBAL_AGENTS"; then
        add_err "Global $GLOBAL_AGENTS still references stale DeepSeek config: $stale"
      fi
    done

    for req in \
      "openrouter" \
      "OPENROUTER_API_KEY" \
      "CTX_OPENROUTER_FALLBACK_MODELS" \
      "CTX_FILTER_FALLBACK=1" \
      "--local-only" \
      "--report-json" \
      "CTX_FILTER_CAPTURE_BYTES" \
      "CTX_FILTER_STATS" \
      "--backend flex" \
      "ctx tee list" \
      "ctx tee search" \
      "Roh-Log-Anker" \
      "ctx rewrite" \
      "ctx-rewrite" \
      "CTX_FILTER_NO_REWRITE" \
      "CTX_FILTER_NO_READ_GUARD"
    do
      if ! grep -Fq -- "$req" "$GLOBAL_AGENTS"; then
        add_err "Global $GLOBAL_AGENTS is missing documented feature/rule: $req"
      fi
    done
  fi

  if [[ -f "$GLOBAL_HOOKS" ]]; then
    if ! /usr/bin/python3 - "$GLOBAL_HOOKS" <<'PY'
import json, os, sys
p = sys.argv[1]
with open(p, "r", encoding="utf-8") as fh:
    data = json.load(fh)
group = data.get("ctx-rewrite")
if not isinstance(group, dict):
    sys.stderr.write("missing ctx-rewrite group in hooks.json\n")
    sys.exit(1)
pre = group.get("PreToolUse")
if not isinstance(pre, list) or not pre:
    sys.stderr.write("ctx-rewrite missing PreToolUse list\n")
    sys.exit(1)
cmds = []
has_read_matcher = False
for entry in pre:
    matcher = str(entry.get("matcher") or "")
    entry_cmds = []
    for hk in entry.get("hooks", []):
        if isinstance(hk, dict) and hk.get("command"):
            c = str(hk["command"])
            cmds.append(c)
            entry_cmds.append(c)
    if any("ctx hook pre-tool" in c for c in entry_cmds) and "read_file" in matcher:
        has_read_matcher = True
if not any("ctx hook pre-tool" in c for c in cmds):
    sys.stderr.write("ctx-rewrite does not invoke 'ctx hook pre-tool'\n")
    sys.exit(1)
if not has_read_matcher:
    sys.stderr.write("ctx-rewrite PreToolUse matcher missing 'read_file'\n")
    sys.exit(1)
for c in cmds:
    if "ctx hook pre-tool" in c:
        bin_path = c.split()[0]
        if os.path.isabs(bin_path) and not os.access(bin_path, os.X_OK):
            sys.stderr.write(f"hook binary not executable: {bin_path}\n")
            sys.exit(1)
PY
    then
      add_err "Global $GLOBAL_HOOKS missing valid active 'ctx-rewrite' PreToolUse hook"
    fi
  fi

  if [[ -x "$INSTALLED_CTX" && -n "$REPO_VERSION" ]]; then
    installed_ver="$("$INSTALLED_CTX" --version 2>/dev/null || true)"
    expected_ver="ctx ${REPO_VERSION}"
    if [[ "$installed_ver" != "$expected_ver" ]]; then
      add_err "Installed $INSTALLED_CTX reports '$installed_ver', expected '$expected_ver' (rebuild atomically before push)"
    fi
  fi

  if [[ -d "$HOME/Projects" ]]; then
    while IFS= read -r agfile; do
      [[ -n "$agfile" ]] || continue
      if [[ "$agfile" == "$REPO_ROOT/"* ]]; then
        continue
      fi
      if grep -nE '/\.(local/bin)/(agy-filter|ai-filter|openai-filter|deepseek-filter)\b|\b(agy-filter|ai-filter|openai-filter|deepseek-filter) run\b' "$agfile" >/dev/null 2>&1; then
        hit="$(grep -nE '/\.(local/bin)/(agy-filter|ai-filter|openai-filter|deepseek-filter)\b|\b(agy-filter|ai-filter|openai-filter|deepseek-filter) run\b' "$agfile" | head -n 1)"
        add_err "Sibling repo $agfile contains removed binary invocation: $hit"
      fi
    done < <(find "$HOME/Projects" -maxdepth 3 -name 'AGENTS.md' 2>/dev/null || true)
  fi
fi

if [[ "${#errors[@]}" -gt 0 ]]; then
  echo "[ctx check-agent-sync] FAILED (${#errors[@]} issue(s)):" >&2
  for e in "${errors[@]}"; do
    echo "  - $e" >&2
  done
  exit 1
fi

if [[ "$CI_MODE" -eq 1 ]]; then
  echo "[ctx check-agent-sync] OK (ci mode)"
else
  echo "[ctx check-agent-sync] OK (repo + global agent rules + hooks + binary synced)"
fi

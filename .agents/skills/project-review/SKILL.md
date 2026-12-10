---
name: project-review
description: >-
  Independent read-only review of ctx-filter diffs for correctness, security/redaction,
  test coverage, and documentation parity before committing or pushing.
---

# Project Review

Perform a strictly **read-only** review of current changes (`git diff`, `git diff --cached`, or `git diff main...HEAD`). Never edit files, commit, or push during this skill.

## Steps

1. Inspect the exact scope with `git status -sb` and `git diff --stat` (plus `git log --oneline origin/main..HEAD` when commits are ahead).
2. Check correctness, security, and documentation parity:
   - Delegate to `doc_drift_checker` (`tools: [read_file]`) when CLI commands, flags, env vars, `AGENTS.md`, or `docs/` changed, passing exact changed paths.
   - Delegate to `security_redaction_reviewer` (`tools: [read_file]`) when redaction, `prestrip`, `tee`, `cache`, `rewrite`, `repair-lock`, or hook scripts changed.
   - Verify package boundaries (`cmd/ctx`, `internal/filter`, `internal/data`, `internal/ui`) and regression tests for changed behavior.
3. Verify local gates (`./scripts/check-local.sh`, including `go vet ./...`, `go test -race -count=1 ./...`, and `./scripts/check-agent-sync.sh`).
4. Report prioritized findings (`P1`/`P2`/`P3`) with path, line, cause, impact, and remediation, or confirm clean status with verified evidence.

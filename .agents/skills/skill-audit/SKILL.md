---
name: skill-audit
description: >-
  Verify AGENTS.md, .agents/ hooks/skills/reviewers, .githooks/, and parity scripts against
  the current ctx-filter repository and run the setup contract and hook self-tests.
---

# Skill Audit

Read-only verification that the Antigravity setup stays concise, accurate, and synchronized.

## Steps

1. Inspect `AGENTS.md`, `.agents/hooks.json`, `.agents/agents/*.md`, `.agents/skills/*/SKILL.md`, `.githooks/`, and `scripts/check-local.sh`.
2. Verify all referenced script paths, subcommands, flags, and reviewer names match the current repository and contain no retired runner configs (`.claude/`, `.codex/`) or legacy binary names.
3. Run the verification checks:
   - `python3 scripts/agent-hook.py --self-test`
   - `python3 scripts/check-publication.py --self-test`
   - `go test -count=1 ./internal/filter -run '^TestAgent(DocsParity|Setup)Contract$'`
   - `./scripts/check-agent-sync.sh`
4. Report any stale instructions, broken hook targets, or failing contract tests.

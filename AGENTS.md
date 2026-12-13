# ctx-filter (`ctx`)

Go CLI and Bubble Tea TUI pre-filter for AI coding agents. Compresses verbose build logs, test output, diffs, and large files via OpenAI (`gpt-6-luna` default/Flex) with opt-in OpenRouter fallback (`deepseek/deepseek-v4.1-flash-1017`). Note: `AGENTS.md` defines repository development rules; [`docs/AGENTS.md`](docs/AGENTS.md) is the separate copy-paste ruleset for end users running `ctx`.

## Authorization and safety boundaries

- Treat analysis, review, and audit requests as strictly **read-only**: inspect and run tests, then report without editing files, committing, or pushing.
- Implementation requests authorize scoped repository edits, atomic installation of `~/.local/bin/ctx` (keeping `Version` and `~/.gemini/config/AGENTS.md` in sync when behavior/rules change), local verification (`./scripts/check-local.sh`), and — once verification passes — committing and pushing directly to `main` without extra confirmation; PR creation/merges still require explicit user authorization.
- Never read, print, copy, or commit `.env*` (except `.env.example`), `*.pem`, `*.key`, `*.p12`, `*.pfx`, `~/.dsh/.credentials.yaml`, `~/.zprofile`, `.netrc`, or `.git-credentials`. Check API key presence only (`test -n`), never print values.
- Preserve existing dirty worktree changes unless provenance proves they belong to the current task.

## Architecture and invariants

- Package boundaries: `cmd/ctx` (CLI/TUI entry point), `internal/filter` (filtering, `prestrip`, caching, `tee`, `rewrite`, `repair-lock`, stats/audit), `internal/data` (stats/audit types and store), and `internal/ui` (Bubble Tea TUI).
- Preserve secret redaction across logs, cache entries, tee archives, and stats; keep user-facing paths and raw credentials out of committed code and docs.
- Never wrap `ctx` inside itself or wrap guarded `git push` / `gh pr create` / `gh pr merge` / signing commands inside `ctx run`.

## Local-first verification and agent-sync

- Run `./scripts/check-local.sh` before committing or pushing (`git diff --check`, privacy scan, `gofmt`, `go mod tidy -diff`, `go vet ./...`, `go test -race -count=1 ./...`, `./scripts/check-agent-sync.sh`, and hook/publication self-tests). Pass `--ci` in headless CI without workstation `$HOME` config.
- Direct pushes to `main` remain allowed (no PR or SHA-stamp overhead); `.githooks/pre-commit` and `.githooks/pre-push` (enabled via `./scripts/install-git-hooks.sh`) check privacy and sync locally.
- Whenever CLI subcommands, flags, backends, env vars, `prestrip`/`cache`/`tee` behavior, `heavyCommandRules`, or hook rules change, update `docs/AGENTS.md`, `docs/REFERENCE.md`, and `README.md`, keep `Version` in `internal/filter/config.go` in sync with `~/.local/bin/ctx` and `~/.gemini/config/AGENTS.md`, and verify `./scripts/check-agent-sync.sh` passes.

## Antigravity layout and skills

- Native customizations live under `.agents/` (`skills/`, `agents/`, `hooks.json`). Use read-only reviewers `doc_drift_checker` and `security_redaction_reviewer` (`tools: [read_file]`) for focused independent reviews; keep concurrency within 3 subagents.
- `.agents/hooks.json` enforces `safety-guards` and `pre-push-sync` (`PreToolUse`, fail-closed) plus `go-format` (`PostToolUse` `gofmt -w` on edited `.go` files) via `scripts/agent-hook.py`.

| Skill | Purpose |
|---|---|
| `$project-review` | Independent read-only review of diff, tests, security/redaction, and doc parity |
| `$pr-hygiene` | Privacy, secret-leak, and English-prose check across diffs, commits, and docs |
| `$skill-audit` | Verify `AGENTS.md`, `.agents/`, hooks, and Go contract/parity tests |

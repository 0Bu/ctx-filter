# ctx-filter (`ctx`)

Single-binary Go pre-filter CLI and Bubble Tea TUI for AI coding agents. Compresses verbose build logs, test output, diffs, and large files before they enter the context window, using OpenAI (`gpt-6-luna`) by default with automatic fallback to OpenRouter (`deepseek/deepseek-v4.1-flash-1017`) and an optional `--backend flex` tier.

## Install

Requires Go 1.24.2+ and a Unix-like system. CI runs on Linux. Windows users can build and run it inside WSL.

```bash
go build -o ~/.local/bin/ctx ./cmd/ctx
# or
go install github.com/0Bu/ctx-filter/v3/cmd/ctx@latest
```

## Setup with an AI Agent

Paste this prompt into any coding agent (Claude Code, Codex CLI, Antigravity, OpenCode, Pi, Cursor, etc.):

```text
Install and set up ctx-filter globally on this machine:
1. Check Go 1.24.2+, run `go install github.com/0Bu/ctx-filter/v3/cmd/ctx@latest`, and ensure `ctx` is on `PATH` (or use its full path in the rules).
2. Fetch `https://raw.githubusercontent.com/0Bu/ctx-filter/main/docs/AGENTS.md` and merge or update the rules below its divider in my global agent instructions file (e.g. `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`) without overwriting unrelated rules.
3. Check whether `OPENAI_API_KEY` or `OPENROUTER_API_KEY` is configured (only check presence — never print or log secret values) and tell me if a key is missing.
4. Verify with `ctx --version` and `ctx run echo ok`, then summarize what you changed.
```

## Quickstart

```bash
ctx                              # launch interactive TUI
ctx run go test -v ./...         # filter command output (preserves exit code)
ctx --backend flex run pytest -q # optional 50% cheaper Flex tier for batch/background runs
ctx map ./internal               # zero-token symbol map
ctx read -q "Why did this fail?" build.log
ctx tee list                     # list archived raw-log tee files
ctx tee search latest "error:"   # search archived tee log locally (0 API tokens)
ctx rewrite "go test ./..."      # check/rewrite single heavy shell command
ctx diff                         # summarize working-tree diff
ctx hygiene --staged             # screen staged changes for secrets/bugs
ctx commit                       # draft Conventional Commit message
ctx stats --audit                # inspect savings, anomalies & agent usage
```

Run `ctx stats --audit` separately from `--reset`, `--clear-cooldown`, and `--drain-spool` (combining them exits with code 2). Use `git show -s --oneline HEAD` for metadata only; omitting `-s` includes the patch.

Use `git diff --patch --no-color | ctx hygiene` to review piped changes. Review binary files separately. Use `ctx diff --` to select the working-tree diff when stdin is connected to a pipe. Command and log capture is bounded. Oversized binary command output fails with a diagnostic.

When enabled via `ctx hook pre-tool`, the rewriter wraps single heavy commands (including trailing `2>&1`) and a simple leading `cd <dir> &&`, wraps `git show --oneline` because Git still prints the patch, and guards oversized direct `read_file` calls (`CTX_FILTER_NO_READ_GUARD=1` opts out). CLI and TUI messages follow the system locale automatically (German on German locales, English otherwise; override with `CTX_FILTER_LANG=de|en|auto`). Cached replies and archived logs use best-effort secret masking. Keep credentials out of commands, prompts, and input files. See the [reference](docs/REFERENCE.md) for file limits, cache keys, and stats maintenance.

## Documentation

- [Agent Instructions (`docs/AGENTS.md`)](docs/AGENTS.md) — ready-to-paste ruleset for coding agents (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`)
- [Reference (`docs/REFERENCE.md`)](docs/REFERENCE.md) — architecture, state layout, environment variables & TUI keybindings
- [Comparison (`docs/COMPARISON.md`)](docs/COMPARISON.md) — comparison with peer CLI pre-filters, MCP/wire-proxy layers, and native coding-agent harnesses

## License

[MIT](LICENSE)

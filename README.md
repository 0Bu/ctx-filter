# ctx-filter (`ctx`)

A Go CLI and Bubble Tea TUI for coding agents. Reduce build logs, test output and CI noise locally. Use an approved model for summaries, questions, patch reviews and commit drafts. OpenAI is the default model provider. Cross-provider fallback is opt-in as of 3.5.0.

## Install

Requires Go 1.24.2+ and a Unix-like system. CI runs on Linux. Windows users can build and run it inside WSL.

```bash
go build -o ~/.local/bin/ctx ./cmd/ctx
# or
go install github.com/0Bu/ctx-filter/v3/cmd/ctx@latest
```

## Set up a project

Start with `ctx --local-only run go test -v ./...`. Review the [agent instructions](docs/AGENTS.md) before enabling hooks for a project. No key is required for local excerpts. For model calls, configure the selected provider and ensure the data is approved for that route. See [storage and network settings](docs/REFERENCE.md).

## Quickstart

```bash
ctx                              # launch interactive TUI
ctx --local-only run go test -v ./...  # local filtering, preserves child exit code
ctx --local-only log --report-json build.log  # diagnostics and line references
ctx --backend flex run pytest -q # optional Flex tier for batch runs
ctx map ./internal               # zero-token symbol map
ctx read -q "Why did this fail?" build.log
ctx tee list                     # list archived raw-log tee files
ctx tee search latest "error:"   # search archived tee log locally (0 API tokens)
ctx rewrite "go test ./..."      # check/rewrite single heavy shell command
ctx diff                         # summarize working-tree diff
ctx hygiene --staged             # screen staged changes for secrets/bugs
ctx commit                       # draft Conventional Commit message
ctx stats --audit                # estimates, anomalies and agent usage
```

Run `ctx stats --audit` separately from `--reset`, `--clear-cooldown`, and `--drain-spool` (combining them exits with code 2). Use `git show -s --oneline HEAD` for metadata only; omitting `-s` includes the patch.

## Changes in 3.5.0

- `--local-only` or `CTX_FILTER_LOCAL_ONLY=1` disables model and balance calls from ctx. Child commands and the calling agent keep their own network permissions. Provider failover now requires `CTX_FILTER_FALLBACK=1`.
- Text output is masked on local and model paths. The cache uses exact sanitized model input. Keep secrets out of commands, prompts and files. Disable new records with `CTX_FILTER_STATS=0 CTX_FILTER_TEE=0 CTX_FILTER_CACHE=0`.
- Logs retain the beginning and end if they exceed 2 MiB. `CTX_FILTER_CAPTURE_BYTES` can raise this to 8 MiB. Keep complete original logs for verification. Native JSON commands should run directly.
- `diff`, `commit` and `hygiene` keep generated changes and lockfiles and reject oversized patches. Use `git diff --patch --no-color | ctx hygiene` for piped input. Exit 3 means findings or a non-clean answer, 1 means incomplete review. Review binary changes separately. Use `ctx diff --` for the working tree when stdin is piped.
- For token counts and a paired evaluation protocol see the [offline benchmark](scripts/benchmark.md). The TUI and CLI show estimates. Set `CTX_FILTER_TARGET_INPUT_PER_M` to your effective main-model price in USD per million input tokens.

CLI and TUI language follows the system locale. Override with `CTX_FILTER_LANG=de|en|auto`.

## Documentation

- [Agent Instructions (`docs/AGENTS.md`)](docs/AGENTS.md) — ready-to-paste ruleset for coding agents (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`)
- [Reference (`docs/REFERENCE.md`)](docs/REFERENCE.md) — architecture, state layout, environment variables & TUI keybindings
- [Comparison (`docs/COMPARISON.md`)](docs/COMPARISON.md) — comparison with peer CLI pre-filters, MCP/wire-proxy layers, and native coding-agent harnesses

## License

[MIT](LICENSE)

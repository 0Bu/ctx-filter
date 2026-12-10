# ctx-filter (`ctx`)

Single-binary Go pre-filter CLI and Bubble Tea TUI for AI coding agents. Compresses verbose build logs, test output, diffs, and large files before they enter the context window, using OpenAI (`gpt-6-luna`) by default with automatic fallback to OpenRouter (`deepseek/deepseek-v4.1-flash-1017`) and an optional `--backend flex` tier.

## Install

Requires Go 1.24.2+:

```bash
go build -o ~/.local/bin/ctx ./cmd/ctx
# or
go install github.com/0Bu/ctx-filter/cmd/ctx@latest
```

## Quickstart

```bash
ctx                              # launch interactive TUI
ctx run go test -v ./...         # filter command output (preserves exit code)
ctx --backend flex run pytest -q # use 50% cheaper Flex tier with standard fallback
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

## Documentation

- [Agent Instructions (`docs/AGENTS.md`)](docs/AGENTS.md) — ready-to-paste ruleset for coding agents (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`)
- [Reference (`docs/REFERENCE.md`)](docs/REFERENCE.md) — architecture, state layout, environment variables & TUI keybindings

## License

[MIT](LICENSE)

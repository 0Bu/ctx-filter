# ctx-filter (`ctx`)

Single-binary Go pre-filter CLI and Bubble Tea TUI for AI coding agents. Compresses verbose build logs, test output, diffs, and large files locally or via OpenAI (`gpt-6-luna`) with optional OpenRouter fallback.

## Install

Requires Go 1.24.2+ on Unix-like systems (or WSL on Windows).

```bash
go build -o ~/.local/bin/ctx ./cmd/ctx
# or
go install github.com/0Bu/ctx-filter/v3/cmd/ctx@latest
```

## Quickstart

```bash
ctx                              # launch interactive TUI
ctx --local-only run go test ./...  # local filtering (no API calls)
ctx run go test -v ./...         # filter command output (preserves exit code)
ctx map ./internal               # zero-token symbol map
ctx read -q "Why did this fail?" build.log
ctx tee list                     # list archived raw-log tee files
ctx tee search latest "error:"   # search archived tee log locally
ctx rewrite "go test ./..."      # check/rewrite heavy command(s) in simple chains
ctx diff                         # summarize working-tree diff
ctx hygiene --staged             # screen staged changes for secrets/bugs
ctx commit                       # draft Conventional Commit message
ctx stats --audit                # inspect estimates, anomalies & agent usage
```

## Documentation

- [Agent Instructions (`docs/AGENTS.md`)](docs/AGENTS.md) — ready-to-paste ruleset for coding agents
- [Reference (`docs/REFERENCE.md`)](docs/REFERENCE.md) — configuration, providers, limits, environment variables & TUI keybindings
- [Comparison (`docs/COMPARISON.md`)](docs/COMPARISON.md) — comparison with peer CLI pre-filters, proxies, and agent harnesses

## License

[MIT](LICENSE)

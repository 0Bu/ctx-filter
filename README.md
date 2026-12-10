# ctx-filter (`ctx`)

Single-binary Go pre-filter CLI and interactive Bubble Tea terminal UI (`htop` / `k9s`-style) for AI coding agents. It compresses noisy build logs, test output, diffs, and large files before they enter an agent's context window, while enforcing secret redaction, raw-log archiving, and local zero-token shortcuts.

- **Default backend:** OpenAI (`gpt-6-luna` standard tier) with automatic fallback to DeepSeek (`deepseek-flash`)
- **Flex tier option:** `--backend flex` (or `CTX_OPENAI_SERVICE_TIER=flex`) uses the 50% lower Flex tier with automatic 1× fallback to standard Luna on transient errors (`429`/`503`/`504`/timeout)

## Architecture & Key Features

- **Single Go binary (`ctx`):** Combines all filter modes (`run`, `read`, `map`, `log`, `diff`, `hygiene`, `commit`, `ask`), statistics/audit management (`stats`), cross-session coordination (`repair-lock`), and the interactive TUI (`tui` / `watch`, or `ctx` with no arguments in a terminal) in-process.
- **Local pre-filtering (`prestrip` & `passthrough`):** Strips ANSI codes, compiler/Ninja/CMake/Docker/APT/esptool/ESP-IDF noise, passing test lines, repetitive log templates (Drain folding), and generated diff hunks (lockfiles, `.pb.go`, `.snap`, `.svg`). Compact outputs (`<= 120` lines and `<= 6000` bytes) pass through locally with zero API calls.
- **Zero-token symbol map (`map`):** Extracts top-level declarations and line ranges across files/directories without calling any remote LLM.
- **Response cache:** Local SHA-256 response cache (`~/.local/state/ctx-filter/cache/`, default TTL 20 minutes) for idempotent pre-filter requests (`run`, `read`, `diff`, `hygiene`, `log`, `commit`).
- **Raw-log `tee` ringbuffer:** Archives sanitized, secret-redacted raw output under `~/.local/state/ctx-filter/tee/` on failed `run` commands (`exit != 0`) or truncated outputs (`>= 16 KB`) and prints `[Roh-Log: <path>]`.
- **Secret redaction & guards:** Redacts private keys, API keys, tokens, JWTs, URL credentials, and Bearer headers before upload/archiving; blocks sensitive file paths (`.pem`, `.key`, `.env*`, credentials, NVS dumps) and hook-guarded commands (`espsecure`, `gh pr`, `git push`).
- **Auditing (`stats --audit`):** Records `cmd_slug` in `~/.local/state/ctx-filter/stats/{openai,deepseek,local}.jsonl` and provides daily/window trends, top cost drivers, outlier detection (`>60k` post-prestrip tokens, `<20%` savings, `>20s`, duplicate suspicion), `tee` files, and 24h agent usage compliance metrics.
- **Repair lock (`repair-lock`):** Built-in file-locked cross-session coordinator (`acquire`, `heartbeat`, `release`, `wait`, `status`, `clear-cache`) under `/tmp/ctx-filter-repair-<uid>`.

## Build & Install

Requires Go 1.24.2 or newer.

```bash
go test -race ./...
go build -o ~/.local/bin/ctx ./cmd/ctx
```

Or install via `go install`:

```bash
go install github.com/0Bu/ctx-filter/cmd/ctx@latest
```

## CLI Usage

```bash
# Launch interactive TUI (when run in a terminal without arguments)
ctx

# Run a command and filter noisy output (preserves original exit code)
ctx run go test -v ./...
ctx --backend flex run pytest -q

# Local symbol map (0 API tokens)
ctx map ./internal

# Read large logs, diffs, or files with an optional focused question
ctx read -q "Which test failed and why?" build.log
ctx log -q "Summarize errors" app.log
some-command | ctx log

# Summarize working-tree diff, run privacy/bug hygiene screening, or draft commit message
ctx diff
ctx hygiene --staged
ctx commit

# Statistics and audit reports
ctx stats
ctx stats --audit --days 7 --json

# Cross-session repair-lock coordinator
ctx repair-lock status
```

## Environment Variables

API keys are resolved from `OPENAI_API_KEY` / `DEEPSEEK_API_KEY` environment variables, a `zsh -lc` login-shell fallback, or `~/.dsh/.credentials.yaml` (overridable via `CTX_FILTER_CREDS_PATH`).

| Variable | Default | Description |
| --- | --- | --- |
| `OPENAI_API_KEY` | — | OpenAI API key |
| `DEEPSEEK_API_KEY` | — | DeepSeek API key |
| `OPENAI_BASE_URL` | `https://api.openai.com/v1` | Custom OpenAI-compatible base URL |
| `DEEPSEEK_BASE_URL` | `https://api.deepseek.com` | Custom DeepSeek-compatible base URL |
| `CTX_FILTER_BACKEND` | `openai` | Default backend (`openai`, `flex`, `luna`, `deepseek`) |
| `CTX_FILTER_FALLBACK` | `1` | Set `0` to disable fallback to secondary provider |
| `CTX_OPENAI_MODEL` | `gpt-6-luna` | OpenAI model name |
| `CTX_DEEPSEEK_MODEL` | `deepseek-flash` | DeepSeek model name |
| `CTX_OPENAI_SERVICE_TIER` | `default` | OpenAI `service_tier` (`default`, `flex`, `auto`, `priority`) |
| `CTX_OPENAI_FLEX_FALLBACK` | `1` | Fallback from `flex` to `default` tier on transient failure (`0` disables) |
| `CTX_OPENAI_REASONING` | mode-dependent | Override `reasoning_effort` (`none` for `run`/`log`/`diff`/`commit`/`read`, `low` for `hygiene`/`ask`) |
| `CTX_FILTER_TIMEOUT_S` | `90` (`120` >= 64 KB) | HTTP API timeout in seconds |
| `CTX_FILTER_CMD_TIMEOUT_S` | `900` | `run` command process-group timeout in seconds (`0` disables, exit `124`) |
| `CTX_FILTER_HEARTBEAT_S` | `20` | Progress heartbeat interval on `stderr` in seconds (`0` disables) |
| `CTX_FILTER_QUOTA_COOLDOWN_S` | `1800` | Cooldown duration after quota exhaustion errors |
| `CTX_FILTER_CACHE` | `1` | Set `0` to disable local SHA-256 response cache |
| `CTX_FILTER_CACHE_TTL_S` | `1200` | Response cache TTL in seconds (`0` disables) |
| `CTX_FILTER_TEE` | `1` | Set `0` to disable raw-log `tee` archiving |
| `CTX_FILTER_TEE_MAX_FILES` | `20` | Max raw-log files kept in `tee` ringbuffer |
| `CTX_FILTER_STATE_DIR` | `~/.local/state/ctx-filter` | Override root directory for stats, cache, tee, and spool |
| `CTX_FILTER_CONFIG_DIR` | `~/.local/state/ctx-filter` | Override config/stats root directory |
| `CTX_FILTER_SPOOL_DIR` | `<state>/spool` | Override spool directory |
| `CTX_FILTER_REPAIR_DIR` | `/tmp/ctx-filter-repair-<uid>` | Override repair-lock directory |
| `CTX_FILTER_TRANSCRIPTS_DIR` | `~/.gemini/antigravity/brain` | Override transcript directory scanned by `stats --audit` |
| `CTX_FILTER_CREDS_PATH` | `~/.dsh/.credentials.yaml` | Override YAML credentials fallback path |

## TUI Keybindings (`ctx` / `ctx tui` / `ctx watch`)

- `1`–`4` or `Tab` / `Shift+Tab`: Switch tabs (*Overview*, *Calls*, *Audit & Trends*, *Workspaces & Health*)
- `j` / `k`, `↑` / `↓`, `PgUp` / `PgDn`, `g` / `G`: Navigate lists (mouse wheel and clicks supported)
- `Space` / `R`: Pause or resume auto-refresh / force reload
- `t`: Toggle timeframe in *Overview* (`All` / `7d` / `Today`) or window in *Audit* (`7d` / `14d` / `30d`)
- `i`: Toggle split-pane call inspector in *Calls* (when width >= 96 columns)
- `h` / `l` (`←` / `→`): Switch section in *Audit* or focus between *Workspaces* and *Health*
- `m`: Toggle mouse reporting (disable for native terminal text selection)
- `p`: Toggle `pass-direct` entries visibility
- `b` / `o` / `w` / `f` / `s` / `S` / `/`: Filter by backend / mode / workspace / repo, change sort column & direction, incremental search
- `Enter`: Open call details, jump to cost driver in *Calls*, or filter *Calls* by selected workspace
- `r` / `d` / `c` / `x`: Refresh balance / drain spool / clear cooldown (with confirmation) / clear repair-lock `unfixable` cache (with confirmation)
- `?` / `q` / `Ctrl+C`: Help / Quit

## License

[MIT](LICENSE)

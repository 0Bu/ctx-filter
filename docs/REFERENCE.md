# Reference

## Architecture & Capabilities

- **Single Go binary (`ctx`):** Combines all filter modes (`run`, `read`, `map`, `log`, `diff`, `hygiene`, `commit`, `ask`), statistics/audit commands (`stats`), cross-session coordination (`repair-lock`), and the Bubble Tea TUI (`tui` / `watch`, or `ctx` without arguments in a terminal) in-process.
- **Backends & fallback:**
  - Default primary: OpenAI (`gpt-6-luna`, `default` tier) with automatic fallback to DeepSeek (`deepseek-flash`).
  - Flex tier (`--backend flex` or `CTX_OPENAI_SERVICE_TIER=flex`): 50% lower API pricing with automatic 1× fallback to `default` Luna on `429`/`503`/`504`, timeouts, or `service_tier` `400` errors before falling back to DeepSeek.
  - API keys are resolved in order from: process environment (`OPENAI_API_KEY` / `DEEPSEEK_API_KEY`), a `zsh -lc` login-shell lookup, or `~/.dsh/.credentials.yaml` (`CTX_FILTER_CREDS_PATH`).
- **Local pre-filtering (`prestrip` & `passthrough`):**
  - Strips ANSI sequences, verbose compiler lines, Ninja/CMake/Docker/APT/esptool/ESP-IDF `NOTICE` noise, passing Go/pytest/CTest/unittest/Playwright/Unity test lines, and collapses repetitive log templates (Drain folding).
  - Diff pre-stripping drops lockfiles (`go.sum`, `package-lock.json`, `uv.lock`, `bun.lock*`, `flake.lock`, etc.), generated files (`.pb.go`, `.snap`, `.svg`, `sdkconfig`), skips sensitive files, and caps oversized per-file hunks.
  - Compact payloads (`<= 120` lines and `<= 6000` bytes) pass through locally with zero API calls (`pass-direct` / `pass-strip`).
- **Zero-token symbol map (`map`):** Scans source/doc files and extracts function/type/class/heading symbols with line numbers locally.
- **Response cache:** Local SHA-256 cache (`max 128 entries`, default TTL `1200s`) for `run`, `read`, `diff`, `hygiene`, `log`, and `commit`. Normalizes ephemeral temp paths in `run` payloads to improve cache hit rates.
- **Raw-log `tee` ringbuffer:** Archives sanitized, secret-redacted raw logs when `run` fails (`exit != 0`) or output exceeds `16384` bytes (`max 20 files`, `2 MB` per file cap) and prints `[Roh-Log: <path>]`.
- **Secret redaction & guards:**
  - Redacts PEM private keys, OpenAI/GitHub/Google/AWS/Slack tokens, JWTs, URL credentials, and Bearer tokens before cloud upload or `tee` archiving.
  - Blocks reading sensitive files (`.pem`, `.key`, `.p12`, `.pfx`, `.kdbx`, `.env*`, `*credentials*`, `sdkconfig.local`, `id_rsa*`, `id_ed25519*`, `id_ecdsa*`, `wake-capture-*`, `*nvs*.bin`).
  - Refuses to wrap hook-guarded commands (`espsecure`, `gh pr create`, `gh pr merge`, `git push`).
- **Auditing (`stats --audit`):** Records `cmd_slug`, tokens, latency, tier, and savings in JSONL stats; computes 24h and multi-day trends, top cost drivers, anomalies (`>60k` post-prestrip tokens, `<20%` savings, `>20s`, duplicate suspicion), `tee` files, and 24h agent usage compliance.
- **Repair lock (`repair-lock`):** File-locked (`flock`, `0700` dir, `O_NOFOLLOW`) coordinator supporting `acquire`, `heartbeat`, `release`, `wait`, `status`, and `clear-cache`.

## State & Data Layout

- Primary state root: `~/.local/state/ctx-filter/` (automatic fallback to `/tmp/ctx-filter-state-<uid>` if home state is not writable)
  - `stats/{openai,deepseek,local}.jsonl` — per-call metrics
  - `cache/` — SHA-256 response cache entries
  - `tee/` — raw-log ringbuffer archives
  - `spool/` — offline stats spool drained on demand or in TUI
- Cross-session repair lock state: `/tmp/ctx-filter-repair-<uid>/`

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `OPENAI_API_KEY` | — | OpenAI API key |
| `DEEPSEEK_API_KEY` | — | DeepSeek API key |
| `OPENAI_BASE_URL` | `https://api.openai.com/v1` | Custom OpenAI-compatible base URL |
| `DEEPSEEK_BASE_URL` | `https://api.deepseek.com` | Custom DeepSeek-compatible base URL |
| `SSL_CERT_FILE` | — | Additional root CA PEM bundle path |
| `CTX_FILTER_BACKEND` | `openai` | Default backend (`openai`, `flex`, `openai-flex`, `luna`, `openai-std`, `deepseek`) |
| `CTX_FILTER_FALLBACK` | `1` | Set `0` to disable fallback to secondary provider |
| `CTX_OPENAI_MODEL` | `gpt-6-luna` | OpenAI model name |
| `CTX_DEEPSEEK_MODEL` | `deepseek-flash` | DeepSeek model name |
| `CTX_OPENAI_SERVICE_TIER` | `default` | OpenAI `service_tier` (`default`, `flex`, `auto`, `priority`) |
| `CTX_OPENAI_FLEX_FALLBACK` | `1` | Auto-fallback from `flex` to `default` tier on transient errors (`0` disables) |
| `CTX_OPENAI_REASONING` | mode-dependent | Override `reasoning_effort` (`none` for `run`/`log`/`diff`/`commit`/`read`, `low` for `hygiene`/`ask`) |
| `CTX_FILTER_TIMEOUT_S` | `90` (`120` >= 64 KB) | HTTP API timeout in seconds |
| `CTX_FILTER_CMD_TIMEOUT_S` | `900` | Process-group timeout for `run` in seconds (`0` disables, exit `124`) |
| `CTX_FILTER_HEARTBEAT_S` | `20` | Progress heartbeat interval on `stderr` in seconds (`0` disables) |
| `CTX_FILTER_QUOTA_COOLDOWN_S` | `1800` | Provider cooldown duration in seconds after quota exhaustion |
| `CTX_FILTER_CACHE` | `1` | Set `0` to disable local SHA-256 response cache |
| `CTX_FILTER_CACHE_TTL_S` | `1200` | Local response cache TTL in seconds (`0` disables) |
| `CTX_FILTER_TEE` | `1` | Set `0` to disable raw-log `tee` archiving |
| `CTX_FILTER_TEE_MAX_FILES` | `20` | Maximum raw-log files kept in `tee` ringbuffer (`<= 0` disables) |
| `CTX_FILTER_STATE_DIR` | `~/.local/state/ctx-filter` | Override root directory for stats, cache, tee, and spool |
| `CTX_FILTER_CONFIG_DIR` | `~/.local/state/ctx-filter` | Override config/stats root directory |
| `CTX_FILTER_SPOOL_DIR` | `<state>/spool` | Override spool directory |
| `CTX_FILTER_REPAIR_DIR` | `/tmp/ctx-filter-repair-<uid>` | Override repair-lock directory |
| `CTX_FILTER_TRANSCRIPTS_DIR` | `~/.gemini/antigravity/brain` | Override transcript directory scanned by `stats --audit` |
| `CTX_FILTER_CREDS_PATH` | `~/.dsh/.credentials.yaml` | Override YAML credentials fallback path |
| `NO_COLOR` | — | Disable ANSI colors in `stats` text output |

## TUI Keybindings (`ctx` / `ctx tui` / `ctx watch`)

- `1`–`4` or `Tab` / `Shift+Tab`: Switch tabs (*Overview*, *Calls*, *Audit & Trends*, *Workspaces & Health*)
- `j` / `k`, `↑` / `↓`, `PgUp` / `PgDn`, `g` / `G`: Navigate lists (mouse wheel & clicks supported)
- `Space` / `R`: Pause or resume auto-refresh / force reload
- `t`: Toggle timeframe in *Overview* (`All` / `7d` / `Today`) or window in *Audit* (`7d` / `14d` / `30d`)
- `i`: Toggle split-pane call inspector in *Calls* (width >= 96 columns)
- `h` / `l` (`←` / `→`): Switch section in *Audit* or focus between *Workspaces* and *Health*
- `m`: Toggle mouse reporting (disable for native terminal text selection)
- `p`: Toggle `pass-direct` entries visibility
- `b` / `o` / `w` / `f`: Cycle backend / mode / workspace / repo filter
- `s` / `S` / `/`: Cycle sort column / toggle sort direction / incremental search (includes `cmd_slug`)
- `Enter`: Open call details, jump from cost driver to *Calls*, or filter *Calls* by selected workspace
- `r` / `d` / `c` / `x`: Refresh balance / drain spool / clear cooldown (with confirmation) / clear repair-lock `unfixable` cache (with confirmation)
- `?` / `q` / `Ctrl+C`: Toggle help / Quit

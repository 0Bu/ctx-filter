# Reference

## Architecture & Capabilities

- **Single Go binary (`ctx`):** Combines all filter modes (`run`, `read`, `map`, `log`, `diff`, `hygiene`, `commit`, `ask`), raw-log inspection (`tee list`, `tee search`), transparent PreToolUse command rewriting (`rewrite`, `hook pre-tool|antigravity|claude`), statistics/audit commands (`stats`), cross-session coordination (`repair-lock`), and the Bubble Tea TUI (`tui` / `watch`, or `ctx` without arguments in a terminal) in-process.
- **Backends & fallback:**
  - Default primary: OpenAI (`gpt-6-luna`, `default` tier) with automatic fallback to OpenRouter (`deepseek/deepseek-v4.1-flash-1017`).
  - Flex tier (`--backend flex` or `CTX_OPENAI_SERVICE_TIER=flex`): 50% lower API pricing with a 3-stage fallback: `openai (flex) → openai (std) → openrouter` (`CTX_OPENAI_FLEX_FALLBACK=1`, or directly `openai (flex) → openrouter` on quota/auth errors or when `CTX_OPENAI_FLEX_FALLBACK=0`).
  - OpenRouter backend (`--backend openrouter` or `--backend or`): uses OpenRouter's OpenAI-compatible Chat Completions API with exact `usage.cost` accounting, mode-aware `reasoning.effort` defaults (`none` for `run`/`log`/`diff`/`commit`/`read`, `low` for `hygiene`/`ask`, with 1× auto-retry without `reasoning` if a model rejects it), optional server-side fallback model array (`CTX_OPENROUTER_FALLBACK_MODELS` → request `models: [...]`), optional provider routing (`provider` object omitted by default), and fallback to OpenAI.
  - Balance & usage (`ctx stats --balance-only` / TUI `[r]`): queries `GET /api/v1/key` with `OPENROUTER_API_KEY` (`key_limit` if a spending cap is set, otherwise `key_usage`), or `GET /api/v1/credits` when `OPENROUTER_MANAGEMENT_KEY` is configured.
  - API keys are resolved in order from: process environment (`OPENAI_API_KEY`, `OPENROUTER_API_KEY`, `OPENROUTER_MANAGEMENT_KEY`), a `zsh -lc` login-shell lookup, or `~/.dsh/.credentials.yaml` (`CTX_FILTER_CREDS_PATH`).
- **Local pre-filtering (`prestrip` & `passthrough`):**
  - Parses GitHub Actions `gh run view --log` streams (strips `<job>\t<step>\t<ISO-Z>` prefixes, emits lazy `=== <job> / <step> ===` headers, drops `Set up job` / `actions/checkout` / runner boilerplate groups unless containing a signal).
  - Strips ANSI escapes, verbose compiler lines, Ninja/GN/CMake/esptool (`c++`/`cc`/`ar`/`ld`/`LINK`/`SOLINK`/`ACTION`, case-insensitive `Creating/Successfully created esp32* image...`, `Merged N ELF sections`, `-> Preprocessing .in script:`, container CMake/safe.directory noise)/Docker/APT/ESP-IDF `NOTICE` and Kconfig deprecation/choice/multi-location noise, git-fetch `[new tag]` lines, passing Go/pytest/CTest/unittest/Playwright/Node `node --test`/Unity/`PASS:`/`PASS  `/`CASE ... PASS`/`ok:`/negative-control/selftest lines (including TAP `# Subtest:` + timing YAML blocks and passing `▶` suites, while guarding non-zero fail summaries and failing `ok: false` lines), excludes benign zero-valued counters (`error=0`, `fail=0`) from signal protection, and collapses repetitive timestamp/`key=value` log templates across both single runs and repeated multi-run blocks (Drain folding; `>= 10x` for non-critical repetitive error templates) while preserving `==> ` section headers.
  - Diff pre-stripping drops lockfiles (`go.sum`, `package-lock.json`, `uv.lock`, `bun.lock*`, `flake.lock`, etc.), generated files (`.pb.go`, `.snap`, `.svg`, `sdkconfig`), skips sensitive files, and caps oversized per-file hunks in diff summaries and commit drafts.
  - `ctx run` forwards piped or redirected stdin to the child process.
  - Oversized binary command output, binary piped logs, and file samples containing NUL bytes are rejected. Text captured before a cancelled run can be archived with a hint on stderr.
  - Command output and piped logs retain the most recent 2 MiB. File reads use bounded samples. Git diffs over 2 MiB fail explicitly. Hygiene requests patch output from Git and requires a plain-text patch for every file. Bare headers, colored input, and binary patches fail locally. Mode changes, renames, and copies can be reviewed without text hunks. It keeps all retained hunks and fails when the filtered diff exceeds the 450,000-byte review limit or when file changes are withheld for local review. Use `ctx diff --` to select the working tree explicitly when stdin is piped.
  - Compact payloads (`<= 120` lines and `<= 6000` bytes) pass through locally with zero API calls (`pass-direct` / `pass-strip`) for `run`, `diff`, unqueried `log`, and unqueried single-file `read`. Use `-q` to disambiguate questions that look like paths. A missing trailing path such as `missing.go` is an error.
- **Zero-token symbol map (`map`):** Scans C, C++, Go, Python, Rust, JavaScript, and TypeScript source for declarations with line numbers. Only regular, non-sensitive source files up to 2 MiB are scanned. The positive `--max-lines` limit includes the omission notice.
- **Response cache:** Local SHA-256 cache (`max 128 entries`, default TTL `1200s`) for `run`, `read`, `diff`, `hygiene`, `log`, and `commit`. Keyed by canonical provider (`openai` Standard/Flex share one cache key; OpenRouter includes `OpenRouterRoutingCacheTag()`), API endpoint, fallback routing, model, reasoning effort, prompt, and sanitized input. Normalizes timestamps, durations, and PIDs in `run` and `log` output while keeping the sanitized question intact, and additionally normalizes ephemeral temp paths in passing `run` (`exit == 0`) and `log` payloads while preserving exact temp paths in failing `run` diagnostics.
- **Raw-log `tee` ringbuffer & local search:** Archives sanitized, secret-redacted raw logs from stripped/filtered/truncated/timed-out/cancelled failed `run` commands (skipping verbatim `pass-direct` outputs) or from runs and piped logs with at least `16384` bytes of text output, including failed backend attempts (`max 20 files`, 2 MiB of text plus an optional truncation banner), prints `[Raw-Log: <path>]` (`[Roh-Log: <path>]` on German locales) plus error/signal line-range anchors (`[Raw-Log-Anchor: L12-L18 | Search: ctx tee search latest "<pattern>"]` / `[Roh-Log-Anker: L12-L18 | Suche: ctx tee search latest "<muster>"]`), with short failure hints on stderr, and provides `ctx tee list` and `ctx tee search [-C N] [-i] [-m MAX] [<file>|latest] <pattern>` (0 API tokens). Archive listings skip symlinks, non-regular files, and oversized entries.
- **PreToolUse command rewriter & read guard (`rewrite` / `hook`, group `ctx-rewrite`):** `ctx rewrite [--check]` and `ctx hook <pre-tool|antigravity|claude>` transparently rewrite single unchained heavy commands, simple `cd <dir> && <single-heavy-cmd>`, and safe trailing `2>&1` calls (e.g. `go test`, `pytest`, `check-local.sh`, `gh run view --log`, `git show`) into `ctx run ...`, while strictly refusing arbitrary chained/piped/redirected commands, already-wrapped calls, metadata-only `git show` (use `-s` with `--oneline` to suppress the patch; blob revspecs `rev:path` still output file contents)/`gh run view --json`, hook-guarded commands (`espsecure`, `gh pr create`, `gh pr merge`, `git push`), signing-key hints, and commands inside `ctx-filter`. A standalone `git show --oneline` still prints a patch. The rewriter checks the invoked command and preserves other Claude tool inputs. When `read_file`/`view_file`/`Read` is included in the hook matcher, `ctx hook` also guards oversized direct file reads (`> 200` lines for `.log`/`.diff`/`.patch`/`.map`/`output.txt`/`review_bundle*`/`budgets.json`, `> 300` lines for code/docs; fails open on missing/binary/sensitive/excluded files; `CTX_FILTER_NO_READ_GUARD=1` opts out).
- **Secret redaction & guards:**
  - Redacts PEM private keys, OpenAI/GitHub/Google/AWS/Slack tokens, JWTs, URL credentials, and Bearer tokens before cloud upload or `tee` archiving. The same masking applies to command slugs and cached replies. Redaction is best effort and cannot identify all partial or unrecognized secrets.
  - Blocks reading sensitive files (`.pem`, `.key`, `.p12`, `.pfx`, `.kdbx`, `.env*`, `.netrc`, `.zprofile`, `*credentials*`, `sdkconfig.local`, `id_rsa*`, `id_ed25519*`, `id_ecdsa*`, `wake-capture-*`, `*nvs*.bin`).
  - Refuses to wrap hook-guarded commands (`espsecure`, `gh pr create`, `gh pr merge`, `git push`).
- **Auditing (`stats --audit`):** Rejects `--reset`, `--clear-cooldown`, and `--drain-spool` with exit code 2 before changing state. Records `cmd_slug`, tokens, latency, tier, and savings in JSONL stats; computes 24h and multi-day trends (including separate OpenAI Standard vs Flex latency metrics), top cost drivers, anomalies (`>60k` post-prestrip tokens, `<20%` savings, `>20s`, duplicate suspicion), `tee` files, and 24h agent usage compliance (command-position heavy-command matching with heredoc stripping, hook-rewritten `GENERIC` confirmation, bounded `git show` extractor pipes, `ctx tee search latest`, sandbox-retry & normalized command-signature `tee_ignored_reruns` precision, `budgets.json` classification, and edits before re-runs).
- **Stats maintenance** checks options before modifying files. Use `ctx stats --reset local` for local calls or `ctx stats --reset all` for every provider. Bare `--reset` still means all providers. Report options such as `--days` and `--limit` cannot be used with `--reset`. `--reset` and `--clear-cooldown` return a failure if removal fails. Audits leave expired cooldowns untouched.
- **Repair lock (`repair-lock`):** File-locked (`flock`, `0700` dir, `O_NOFOLLOW`) coordinator supporting `acquire`, `heartbeat`, `release`, `wait`, `status`, and `clear-cache`. Clearing the negative cache preserves successful results. Waiting after an aborted repair returns `no_result` (exit 12).

## State & Data Layout

- Primary state root: `~/.local/state/ctx-filter/` (automatic fallback to `/tmp/ctx-filter-state-<uid>` if home state is not writable)
  - `stats/{openai,openrouter,local}.jsonl` — per-call metrics (historical `deepseek.jsonl` entries remain readable read-only in totals, call lists, and audits)
  - `cache/` — SHA-256 response cache entries
  - `tee/` — raw-log ringbuffer archives
  - `spool/` — offline stats spool drained on demand or in TUI
- Cross-session repair lock state: `/tmp/ctx-filter-repair-<uid>/`

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `OPENAI_API_KEY` | — | OpenAI API key |
| `OPENROUTER_API_KEY` | — | OpenRouter API key |
| `OPENROUTER_MANAGEMENT_KEY` | — | Optional OpenRouter management key for `/api/v1/credits` account balance |
| `OPENAI_BASE_URL` | `https://api.openai.com/v1` | Custom OpenAI-compatible base URL |
| `OPENROUTER_BASE_URL` | `https://openrouter.ai/api/v1` | Custom OpenRouter-compatible base URL |
| `SSL_CERT_FILE` | — | Additional root CA PEM bundle path |
| `CTX_FILTER_BACKEND` | `openai` | Default backend (`openai`, `flex`, `openai-flex`, `luna`, `openai-std`, `openrouter`, `or`) |
| `CTX_FILTER_FALLBACK` | `1` | Set `0` to disable fallback to secondary provider |
| `CTX_OPENAI_MODEL` | `gpt-6-luna` | OpenAI model name |
| `CTX_OPENROUTER_MODEL` | `deepseek/deepseek-v4.1-flash-1017` | OpenRouter model slug |
| `CTX_OPENROUTER_FALLBACK_MODELS` | — | Optional comma-separated server-side OpenRouter fallback model slugs (`models: [...]`) |
| `CTX_FILTER_NO_REWRITE` | `0` | Set `1` to disable command rewriting in `ctx rewrite` / `ctx hook` |
| `CTX_FILTER_NO_READ_GUARD` | `0` | Set `1` to disable PreToolUse `read_file` size/line guard in `ctx hook` |
| `CTX_FILTER_LANG` | `auto` | Output language (`auto`, `de`, or `en`; `auto` checks POSIX `LC_ALL`/`LC_MESSAGES`/`LANGUAGE`/`LANG` + macOS `AppleLanguages` → `de` on German locales, `en` otherwise) |
| `CTX_OPENAI_SERVICE_TIER` | `default` | OpenAI `service_tier` (`default`, `flex`, `auto`, `priority`) |
| `CTX_OPENAI_FLEX_FALLBACK` | `1` | Auto-fallback from `flex` to `default` tier on transient errors (`0` disables) |
| `CTX_OPENAI_REASONING` | mode-dependent | Override OpenAI `reasoning_effort` (`none` for `run`/`log`/`diff`/`commit`/`read`, `low` for `hygiene`/`ask`) |
| `CTX_OPENROUTER_REASONING` | mode-dependent | Override OpenRouter `reasoning.effort` (`none`/`low`/etc., or `off`/`omit` to omit `reasoning`) |
| `CTX_OPENROUTER_ZDR` | — | Optional OpenRouter Zero Data Retention routing (`1`/`true` or `0`/`false`) |
| `CTX_OPENROUTER_DATA_COLLECTION` | — | Optional OpenRouter `provider.data_collection` (`allow` or `deny`) |
| `CTX_OPENROUTER_PROVIDER_SORT` | — | Optional OpenRouter `provider.sort` (`price`, `latency`, `throughput`) |
| `CTX_OPENROUTER_PROVIDER_ORDER` | — | Optional comma-separated OpenRouter `provider.order` slugs |
| `CTX_OPENROUTER_PROVIDER_ONLY` | — | Optional comma-separated OpenRouter `provider.only` allowlist slugs |
| `CTX_FILTER_TIMEOUT_S` | `90` (`120` >= 64 KB) | HTTP API timeout in seconds. With a ready fallback the default attempt timeout is 60 s (90 s at 64 KiB or more). An explicit override applies to both. |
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

An explicit `ctx tui --limit 0` hides recent calls. The default is 500. The overview computes calls per day over the entire selected calendar window, including days with no calls.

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

# Reference

## Architecture & Capabilities

- **Single Go binary (`ctx`):** Combines all filter modes (`run`, `read`, `map`, `log`, `diff`, `hygiene`, `commit`, `ask`), raw-log inspection (`tee list`, `tee search`), transparent PreToolUse command rewriting (`rewrite`, `hook pre-tool|antigravity|claude`), statistics/audit commands (`stats`), cross-session coordination (`repair-lock`), and the Bubble Tea TUI (`tui` / `watch`, or `ctx` without arguments in a terminal) in-process.
## Project configuration

Use an explicit environment for each project. No repository-local configuration file is automatically executed. For a sensitive workspace, scope these exports to its own shell.

```sh
export CTX_FILTER_LOCAL_ONLY=1
export CTX_FILTER_STATS=0 CTX_FILTER_CACHE=0 CTX_FILTER_TEE=0
ctx run go test -v ./...
```

For a project with an approved backend, set `CTX_FILTER_STATE_DIR` to a private per-project directory outside the checkout, choose a backend and keep `CTX_FILTER_FALLBACK=0` unless both providers are approved. Environment variables take effect per invocation.

`ctx --local-only` skips the response cache, credential lookup, model calls and balance requests. It supports `run`, `log`, `diff`, and `read` with local output. Questions, `ask`, `commit`, `hygiene`, and balance-only requests exit 2. `map`, `tee`, `stats`, `repair-lock`, `rewrite` and `hook` remain available. Rewritten commands and read guard suggestions preserve the local-only flag. Local stats report the local backend and show remote keys as unavailable without inspecting credentials. The child process and calling agent retain their own network access.

## Providers

- OpenAI uses `gpt-6-luna` by default. Select OpenRouter with `--backend openrouter` or `--backend or`. Its default model is `deepseek/deepseek-v4.1-flash-1017`.
- `CTX_FILTER_FALLBACK=1` opts into retries on the other provider, if configured. For `--backend flex`, this can include a standard-tier retry before switching providers. `--no-fallback` disables the retry chain. OpenRouter's own routing settings still apply.
- OpenRouter uses Chat Completions, optional `CTX_OPENROUTER_FALLBACK_MODELS`, provider settings, and mode-aware reasoning. It can retry without reasoning when a model rejects it.
- `ctx stats --balance-only` and TUI balance refresh use OpenRouter's key or credits endpoint. Use `--no-balance` or `--local-only` to avoid balance requests.
- API keys are resolved from the process environment, a `zsh -lc` login shell, or `~/.dsh/.credentials.yaml` (`CTX_FILTER_CREDS_PATH`). An explicitly empty variable stops further lookup for that key.

## Filtering and limits

- Small outputs up to 120 lines **and** 6,000 bytes take the local path for `run`, `diff`, unqueried `log`, and unqueried single-file `read`. Text goes through best-effort masking. JSON documents and JSON object streams in unqueried `run` and `log` skip summarization when fully captured. Keep machine pipelines outside ctx because `run` combines stdout and stderr.
- Local prestrip removes progress, passing tests, environment activation banners, empty disassembly address lines, Kubernetes CRD `openAPIV3Schema` bodies (preserving resource headers, non-CRD manifests per document, and explicit errors), and repeated non-diagnostic text. It preserves distinct codes, IDs, numeric values and diagnostic context. Model-bound JSON framing avoids HTML escaping of `<`, `>`, and `&`. `log -q` skips noise removal. Explicit questions can therefore send more input to a backend.
- Text capture keeps up to 2 MiB by default. Set `CTX_FILTER_CAPTURE_BYTES=4194304` for 4 MiB. On overflow, the first quarter and last three quarters of the budget retain complete lines. A banner marks the missing middle. A single oversized line can be dropped entirely. The model receives up to 450,000 source bytes plus message framing and task. Oversized log samples retain both ends and up to 16 KiB of selected diagnostic lines from the retained middle. The original source is required to recover omitted content.
- `run` forwards redirected stdin and preserves child status, including when a model fails. Timeout returns 124. Small binary command output passes through as bytes. Binary piped logs, oversized binary command output and binary file samples fail locally. `run` and unqueried `log` can display a bounded excerpt on model failure. Check `FILTER_FAILED` separately. Use `log -q` or `read -q` for explicit questions. File reads share a bounded budget across files.
- `diff`, `commit` and `hygiene` retain generated changes, lockfiles and complete hunks. Diffs exceeding 2 MiB at capture or 450,000 bytes of retained patch are rejected. Split them by file. Sensitive or unidentifiable changes are withheld for local review. Use `ctx diff --` for the working tree when stdin is piped.
- `hygiene` requests uncolored patches. Review binary changes separately. Bare or invalid headers, colored input, withheld files and oversized patches fail locally. Renames and mode-only changes are supported. Exit 0 means an explicit `CLEAN` response or no Git changes. Exit 1 means incomplete review, including empty piped input. Exit 2 indicates local-only mode. Exit 3 flags a possible credential detected locally or any completed response other than `CLEAN`, including a cached answer. Treat the assessment as advisory.
- `ctx run --report-json <command...>` and `ctx log --report-json [file]` emit one JSON document for text results. `exit_code` is the command status for run and the filter status for log. `filter` identifies the result tier or failure. `text` contains the local output or summary. `truncated` flags a capture or input-size cut. `signal_count` and `evidence` are computed locally before noise removal. Up to 40 signal excerpts reference 1-based lines of the sanitized capture. They may include warnings. `raw_log_path` is present when an archive was written. These fields cannot establish completeness or model accuracy. Check stderr and the process status for errors before a result is available.

## Local tools

- **Zero-token symbol map (`map`):** Scans C, C++, Go, Python, Rust, JavaScript, and TypeScript source for declarations with line numbers. Only regular, non-sensitive source files up to 2 MiB are scanned. The positive `--max-lines` limit includes the omission notice.
- **Response cache.** Up to 128 entries with a default TTL of 1,200 seconds. The key includes mode, endpoint, provider and fallback routing, model, effort, localized prompt and exact sanitized model input. Standard and Flex share entries. Durations, timestamps, PIDs, questions and paths remain significant. A TTL governs reuse. Expired files can remain on disk until lookup or pruning.
- **Log archive.** Failed filtered runs, interrupted runs and filtered runs or piped logs at least 16,384 bytes are eligible. Direct passthrough and file-based logs do not create duplicate archives. A ring holds 20 masked captures by default. A larger capture remains readable after lowering the limit. Use `ctx tee list` and `ctx tee search [-C N] [-i] [-m MAX] latest "pattern"`. The anchor prefix is `[Raw-Log-Anchor:` or `[Roh-Log-Anker:`. Archive listings ignore symlinks, non-regular files and oversized entries.
- **PreToolUse command rewriter & read guard (`rewrite` / `hook`, group `ctx-rewrite`):** `ctx rewrite [--check]` and `ctx hook <pre-tool|antigravity|claude>` transparently rewrite single heavy commands, safe standalone heavy segments inside `&&`, `||`, and `;` chains (tracking literal `cd <dir>` targets across `&&`/`;`), and safe trailing `2>&1` calls (e.g. `go test`, `pytest`, `check-local.sh`, `gh run view --log`, `git show`) into `ctx run ...`, while strictly leaving pipelines (`|`) and redirections (other than trailing `2>&1`) untouched and failing closed on compound shell keywords/brace groups, subshells, command substitutions, newlines, background/`&>` operators, non-simple `cd` (or `cd` after `||`), in-chain `CTX_FILTER_*` mutations, `env CTX_FILTER_NO_REWRITE=1`, already-wrapped calls, structured JSON flags, syntax-check/dry-run invocations (`bash -n`/`--noexec`, `make -n`/`-q`/`--dry-run`/`--question`), metadata-only `git show` (use `-s` with `--oneline` to suppress the patch; blob revspecs `rev:path` still output file contents)/`gh run view --json`, hook-guarded commands (`espsecure`, `gh pr create`, `gh pr merge`, `git push`), signing-key hints, and commands inside `ctx-filter`. A standalone `git show --oneline` still prints a patch. The rewriter checks the invoked command and preserves other Claude tool inputs. When `read_file`/`view_file`/`Read` is included in the hook matcher, `ctx hook` also guards oversized direct file reads (`> 200` lines for `.log`/`.diff`/`.patch`/`.map`/`output.txt`/`review_bundle*`/`budgets.json`, `> 300` lines for code/docs; fails open on missing/binary/sensitive/excluded files; `CTX_FILTER_NO_READ_GUARD=1` opts out).
- **Secret redaction & guards:**
  - Redacts PEM private keys, OpenAI/GitHub/Google/AWS/Slack tokens, JWTs, URL credentials, and Bearer tokens before cloud upload or `tee` archiving. The same masking applies to command slugs and cached replies. Redaction is best effort and cannot identify all partial or unrecognized secrets.
  - Blocks reading sensitive files (`.pem`, `.key`, `.p12`, `.pfx`, `.kdbx`, `.env*`, `.netrc`, `.zprofile`, `*credentials*`, `sdkconfig.local`, `id_rsa*`, `id_ed25519*`, `id_ecdsa*`, `wake-capture-*`, `*nvs*.bin`).
  - Refuses to wrap hook-guarded commands (`espsecure`, `gh pr create`, `gh pr merge`, `git push`).
- **Auditing.** `ctx stats --audit` reports local estimates, anomalies and 24 hours of agent activity. The default transcript root covers Antigravity. Explicitly pointing `CTX_FILTER_TRANSCRIPTS_DIR` at a trusted transcript directory also scans regular JSONL files recursively for Codex shell calls and Claude Code Bash tool uses. Other tools and outputs from those formats are excluded. Results depend on recorded events, timestamps and file availability. When an active `ctx-rewrite` PreToolUse hook is configured, hook-rewritten `pass-direct` and non-timer background runs are credited as `run`. Independently, bounded local extractor pipes on read-only inspections (`git show`, `nm`, `objdump`) are exempted from unwrapped heavy warnings. `IsSensitivePath` files are excluded from `large_read_file_calls` (matching the read guard), and tee coaching signals trigger only on `tee_ignored_reruns > 0`. Large-payload anomalies separate prestrip-eligible `run` and unqueried `log` calls (`>60k` post-prestrip tokens) from deliberately unprestripped modes (`read`, `hygiene`, `diff`, `commit`, `ask`, `log -q`) and report anonymized research-subagent categories.
- **Estimates.** Local sizes use UTF-8 bytes divided by four. Provider usage is used where available. CLI and TUI estimate one use of the reduced input at `CTX_FILTER_TARGET_INPUT_PER_M` USD per million tokens. JSON retains a hypothetical five-use scenario for compatibility. Prices, existing tool truncation, prompt caching and follow-up calls affect actual costs. See the [benchmark protocol](../scripts/benchmark.md).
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
| `CTX_FILTER_LOCAL_ONLY` | `0` | Set `1` to disable model and balance calls. Equivalent to `--local-only` |
| `CTX_FILTER_FALLBACK` | `0` | `CTX_FILTER_FALLBACK=1` enables the provider retry chain |
| `CTX_FILTER_CAPTURE_BYTES` | `2097152` | Log capture and archive size. Range 2–8 MiB |
| `CTX_FILTER_STATS` | `1` | Set `0` to stop writing new metrics and automatic spool draining |
| `CTX_FILTER_TARGET_INPUT_PER_M` | `3` | Assumed price in USD per million main-model input tokens |
| `CTX_OPENAI_MODEL` | `gpt-6-luna` | OpenAI model name |
| `CTX_OPENROUTER_MODEL` | `deepseek/deepseek-v4.1-flash-1017` | OpenRouter model slug |
| `CTX_OPENROUTER_FALLBACK_MODELS` | — | Optional comma-separated server-side OpenRouter fallback model slugs (`models: [...]`) |
| `CTX_FILTER_NO_REWRITE` | `0` | Set `1` to disable command rewriting in `ctx rewrite` / `ctx hook` |
| `CTX_FILTER_NO_READ_GUARD` | `0` | Set `1` to disable PreToolUse `read_file` size/line guard in `ctx hook` |
| `CTX_FILTER_LANG` | `auto` | Output language (`auto`, `de`, or `en`; `auto` checks POSIX `LC_ALL`/`LC_MESSAGES`/`LANGUAGE`/`LANG` + macOS `AppleLanguages` → `de` on German locales, `en` otherwise) |
| `CTX_OPENAI_SERVICE_TIER` | `default` | OpenAI `service_tier` (`default`, `flex`, `auto`, `priority`) |
| `CTX_OPENAI_FLEX_FALLBACK` | `1` | When the retry chain is enabled, fallback from `flex` to `default` tier on transient errors (`0` disables) |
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

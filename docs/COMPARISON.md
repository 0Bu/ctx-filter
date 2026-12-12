# Comparison: `ctx-filter` vs. Context Tools & Agent Harnesses

*Status: `ctx-filter` `v3.4.0` (December 2026)*

Tools for reducing token usage and managing LLM context windows in AI coding workflows rarely compete on the same layer. They intervene at **three distinct architectural boundaries** before, between, and inside the agent loop. This guide compares `ctx-filter` (`ctx`) with peer CLI pre-filters, MCP/wire-proxy layers, code-navigation engines, output-style skills, and native coding-agent harnesses.

---

## 1. The Three Layers of Context Engineering

```mermaid
flowchart LR
    SRC_SH["Shell / Builds / CI Logs"] --> E1
    SRC_FS["Files / Diffs / Codebase"] --> E2
    SRC_MCP["MCP Tools / Web / JSON"] --> E2

    subgraph E1["Layer 1: CLI Output Pre-Filters (Pre-Entry)"]
        CTX["ctx-filter (Hybrid: Prestrip + LLM)"]
        RTK["RTK (Deterministic, Rust)"]
        TOKF["tokf (Deterministic, TOML/Luau)"]
    end

    subgraph E2["Layer 2: MCP Engines, Wire Proxies, Code Maps & Skills"]
        CMODE["context-mode (MCP + SQLite FTS5)"]
        HEAD["Headroom (HTTP/Wire Proxy + CCR)"]
        CODE["Serena (LSP/MCP) & Aider Repo-Map (Tree-sitter + PageRank)"]
        CAVE["Caveman (Output Prose Compression)"]
    end

    subgraph E3["Layer 3: Native Agent Harnesses (Lifecycle & Compaction)"]
        CLAUDE["Claude Code"]
        CODEX["Codex CLI"]
        OPENCODE["OpenCode"]
        PI["Pi"]
        AGY["Antigravity"]
    end

    E1 --> E3
    E2 --> E3
    E3 --> LLM["Upstream Frontier LLM & KV/Prompt Cache"]
```

- **Layer 1 (Pre-Entry CLI Pre-Filters):** Intercept verbose shell commands, build logs, test runs, and diffs *before* they enter the conversation context (`ctx-filter`, `RTK`, `tokf`). Because they act pre-entry, they keep the prior conversation prefix untouched and preserve provider prompt caching.
- **Layer 2 (MCP Engines, Wire Proxies, Code Maps & Output Skills):** Address surfaces that shell-command hooks cannot see — native file reads, structured MCP/JSON payloads, semantic symbol navigation, wire-level API traffic, or model output verbosity (`context-mode`, `Headroom`, `Serena`, `Aider Repo-Map`, `Caveman`).
- **Layer 3 (Native Agent Harnesses):** Manage the full session lifecycle, subagent isolation, tool spill-to-disk, and history compaction (`Claude Code`, `Codex CLI`, `OpenCode`, `Pi`, `Antigravity`).

These layers are primarily **complementary**: a Layer-1 pre-filter does not replace a Layer-3 harness, but it prevents a single 150k-token build or CI log from pushing the harness into premature, lossy auto-compaction.

---

## 2. Master Comparison Matrix (13 Tools & Harnesses across 3 Layers)

| Tool / Harness | Layer | Language & License | Approach (Det. / Hybrid / LLM) | Scope Covered | Latency & Extra Cost | Prompt-Cache Impact | Data-Loss Protection | Security / Redaction | Observability |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **`ctx-filter` (`ctx` `v3.4.0`)** | Layer 1 (CLI Pre-Filter) | Go (Single Binary + TUI), MIT | Hybrid: local `prestrip` (GH Actions, Ninja/GN/CMake, Docker/APT, passing tests, Drain folding) + passthrough (`<=120` lines / `6 KB`), else cheap LLM (`gpt-6-luna` Std/Flex + OpenRouter fallback) | Shell `run`, `log`, `read`, `diff`, `hygiene`, `commit`, `map` (Regex) | Local `<5 ms` / `$0`; Cloud `~4–10 s` (`run`) to `25–40 s` (`read`/`hygiene` Flex), low API cost (`~$0.10–$0.50/M`, Flex `-50%`) | Positive/Neutral (pre-entry, never mutates history prefix; shared Std/Flex SHA-256 cache) | Strong: redacted `tee` ringbuffer + error-signal anchors + `ctx tee search` (`0` tokens) | Very strong: 10 secret-redaction classes before cloud upload & `tee`, sensitive-file blocklist, hook guards (signing, `git push`, `gh pr`), `repair-lock` | Very strong: 4-tab Bubble Tea TUI, `stats --audit`, anomaly detection, 24h transcript compliance |
| **`RTK` (`rtk-ai/rtk`)** | Layer 1 (CLI Pre-Filter) | Rust (Single Binary), Apache-2.0 (Core) / BUSL-1.1 (RTK Pro) | Purely deterministic (100+ built-in command handlers: filter, group, dedup, truncate) | Shell/Bash commands via `PreToolUse` hook (`rtk init`); optional `rtk-proxy` | `<10 ms`, `$0` | Positive/Neutral (pre-entry) | Moderate: `[tee]` option for raw fallback on failure; truncation risk on unknown logs | Limited in OSS core (community discussions around command-history persistence; policy shield partly in RTK Pro) | Good: `rtk gain` / `--graph` CLI stats |
| **`tokf` (`mpecan/tokf`)** | Layer 1 (CLI Pre-Filter) | Rust, MIT | Purely deterministic, declarative (TOML filter pipelines + optional Luau scripts, 20+ built-ins, `tokf verify`) | Shell/Bash commands via `PreToolUse` hook + agent skill to author new TOML filters | `<10–20 ms`, `$0` | Positive/Neutral (pre-entry) | Moderate–Good: tee-style raw access + testable filters (`tokf verify`) | Basic (no built-in multi-pattern secret-redaction or hook-guard framework) | Good: `tokf gain` / `--by-filter` |
| **`context-mode` (`mksglu/context-mode`)** | Layer 2 (MCP Context Engine) | TypeScript / Node.js (`>=24.15`), ELv2 (Source-Available) | Deterministic / Retrieval (local SQLite FTS5 with BM25 + Porter stemming, no filter LLM) | Shell loops (`ctx_execute`), large files, WebFetch, browser snapshots, session continuity across compaction | Local (`ms`–hundreds of `ms`), `$0` | Positive/Neutral (pre-entry + on-demand retrieval) | Very strong: raw payloads indexed locally and searchable via `ctx_search` | Local/offline (`0` telemetry), but `ctx_execute` is explicitly **not an OS security sandbox** (runs with host permissions) | Basic (SQLite status / session continuity) |
| **`Headroom` (`headroomlabs-ai/headroom`)** | Layer 2 (Wire/API Proxy & MCP/SDK) | Python, Apache-2.0 | Multi-layer (`SmartCrusher` JSON, AST `CodeCompressor`, `Kompress` prose, BM25/scoring) | Full LLM API traffic (`headroom wrap claude\|codex\|aider\|cursor`): Bash, file reads, MCP, JSON, history | Local CPU overhead (net TTFT win on large JSON/logs, slight overhead on small turns), `$0` API | Explicitly addressed: `CacheAligner` protects prefix; history mutation remains cache-sensitive | Very strong: **CCR (Compress-Cache-Retrieve)** in local SQLite + `headroom_retrieve` tool (bounded by TTL/LRU) | Local; routing through a custom `BASE_URL` proxy can interact with harness limits (e.g., reported 200k-window caps in `wrap claude`) | Good (proxy metrics & CCR store) |
| **`Caveman` (`JuliusBrussee/caveman`)** | Layer 2 (Output Prose Skill + Proxy) | Markdown skill / proxy, Open Source (MIT/Apache-2.0 by module) | Prompt steering (terse telegraphic assistant replies) + *Read Less* trimming | Primarily **output tokens** (assistant prose), plus optional log/diff/doc trimming | `~0 ms`, `$0` | Neutral (stable system-prompt prefix) | Moderate: code stays exact, though extreme brevity can drop nuance on complex reasoning | Minimal (anonymous local counters) | Basic (command/token counters) |
| **`Serena` (`oraios/serena`)** | Layer 2 (LSP Code Navigation via MCP) | Python + local Language Servers, Open Source (MCP core; some IDE add-ons dual-licensed) | Deterministic semantic analysis (LSP: `find_symbol`, `find_references`, symbolic edits) | Source-code navigation & refactoring (30–40+ languages), **not** build/CI logs | LSP queries (`ms`–seconds on cold start), `$0` | Positive (avoids full-file reads) | Very high for symbols; blind to fuzzy matches in comments/strings (still needs `grep`) | Local | No token-savings TUI |
| **`Aider Repo-Map`** | Layer 2 (Code Context Graph) | Python (part of Aider), Apache-2.0 | Deterministic (Tree-sitter AST + Personalized PageRank biased to active chat context + token budget) | Repository overview / symbol signatures (not shell logs) | Local (fast Tree-sitter cache), `$0` | High (stable budgeted map) | High for structural overview (signatures without bodies) | Local | Aider token display |
| **`Claude Code`** | Layer 3 (Agent Harness) | Proprietary (Anthropic) | Reactive hybrid: tool truncation + spill-to-disk + 3-tier `/compact` (`~95%`, 9-section LLM summary + disk re-read of `CLAUDE.md` & last 5 files) | Full agent session, subagents, MCP, `PreToolUse`/`PostToolUse`/`PreCompact` hooks | Built-in (compaction consumes an LLM turn) | Very high (native prompt caching) | Moderate: spill-to-disk preserves raw output, though mid-task auto-compaction can cause drift | Permission model + hooks (no automatic secret redaction for log uploads) | Session cost / context gauge |
| **`Codex CLI`** | Layer 3 (Agent Harness) | Rust, Apache-2.0 (OpenAI/OSS) | Dual: native OpenAI **server-side compaction** (opaque encrypted artifact) vs. local sliding summary (`~20k` tail); tool limits (`~256` lines/`10 KiB` historically) → spill-to-disk | Full agent session, sandbox-first execution, `PreToolUse` hooks, MCP | Built-in | High (server-side caching) | Moderate–Weak on opaque server compaction (not locally auditable) & head+tail cuts | Strong OS sandbox + guardian checks | Basic session metrics |
| **`OpenCode`** | Layer 3 (Agent Harness) | TypeScript, MIT | "Stepped governance": non-destructive timestamp hiding + 5-heading LLM summary, plan/build separation | Full session, 75+ model providers, MCP, plugins/hooks | Built-in | Provider-dependent | Good (plan files & explicit rules remain intact) | Configurable permissions | Session metrics |
| **`Pi`** | Layer 3 (Agent Harness) | TypeScript, MIT (minimal core) | Rolling in-place summary (`~183k/200k`) + strict **20k verbatim tail**; agent-driven self-compaction via extensions (`pi-context-tools`) | Full session, 15+ providers (mid-session switching), highly extensible in TS | Built-in | High (transparent verbatim tail) | High for recent turns (`20k` raw) | Minimal core (via extensions) | Fully inspectable |
| **`Antigravity`** | Layer 3 (Agent Harness: IDE / App 2.0 / CLI `agy`) | Proprietary (Google) | Proactive model tiering (plan/execute split, subagents `flash_lite`/`flash`/`pro`), auto spill-to-disk (`.system_generated/steps/*/output.txt`), `read_file` cap (`800` lines/`46 KB`), `/compact`, lazy-loaded MCP | Full session, Desktop/IDE/CLI, sandbox, rules/skills, `PreToolUse` hooks (`hooks.json`), MCP | Built-in | High (native caching + subagent isolation) | Moderate on large shell outputs (head/tail preview cuts middle, requiring follow-up reads) | Strong terminal sandbox, workspace/network allowlists, hooks | Task/artifact/transcript logs (no filter ROI dashboard) |

---

## 3. Per-Layer Deep Dives

### Layer 1: CLI Output Pre-Filters (`ctx-filter` vs. `RTK` vs. `tokf`)

| Criterion | `ctx-filter` (`ctx`) | `RTK` (`rtk-ai/rtk`) | `tokf` (`mpecan/tokf`) |
| :--- | :--- | :--- | :--- |
| **Filtering Strategy** | **2-stage hybrid:** deterministic local `prestrip` (CI log streams, GN/Ninja/CMake/Docker/APT progress, passing tests including `PASS:`, benign `error=0` exclusion, Drain template folding including high-frequency `>=10x` error bursts) → passthrough up to `120` lines/`6 KB`, else cheap LLM with fallback | **100% deterministic:** compiled-in Rust parsers (filtering, grouping, deduplication, truncation) | **100% deterministic, declarative:** TOML filter pipelines + optional Luau scripting |
| **Unstructured / Custom Logs** | Very strong (LLM understands arbitrary wrapper scripts, unfamiliar compiler traces, and multi-job CI logs) | Weak without a dedicated handler; falls back to generic truncation | Adaptable, though each new tool format requires authoring (or generating) a TOML filter |
| **Maintenance Effort** | Low for new log formats; Go edits only needed to optimize `prestrip` rules | High (100+ command handlers maintained inside the Rust binary) | Low (declarative TOML files without recompilation + `tokf verify` test suite) |
| **Capabilities Beyond `run`** | `read`, `log`, `diff`, `hygiene` (privacy/bug scan), `commit`, `map`, `repair-lock`, 4-tab TUI | Focused on shell commands + `rtk gain` / `rtk-proxy` | Shell commands + `tokf gain` + `tokf verify` |
| **Failure Safety (`tee`)** | Automatic on `exit != 0` or `>= 16 KB` (`20`-file ringbuffer, secret-redacted) + error anchors (`L...`) + `ctx tee search` (`0` tokens) | Optional `[tee]` setting in config | Built-in raw access to unfiltered output |
| **Secret Redaction & Hook Guards** | 10 secret classes redacted before cloud upload & `tee`, sensitive-file blocklist, hook guards (signing tools, `git push`, `gh pr`), rewriter skips pipes and chains except a simple leading `cd <dir> &&` | Limited in OSS core (command-history DB logging drew scrutiny; policy controls partly in RTK Pro) | No dedicated multi-pattern secret-redaction or hook-guard framework |

**Layer-1 Takeaway:** `RTK` and `tokf` win on **zero API cost and `<10 ms` latency** for standardized developer commands (`git`, `cargo`, `pytest`, `npm`). `ctx-filter` shines when outputs are **unstructured, very large (`50k–250k` tokens), or security-sensitive** — especially mixed container/compiler/CI logs, diff hygiene checks, and strict pre-upload secret redaction.

---

### Layer 2: MCP Engines, Wire Proxies, Code Maps & Output Skills

| Criterion | `context-mode` | `Headroom` | `Caveman` | `Serena` | `Aider Repo-Map` |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Which Layer-1 Gap Does It Close?** | Large MCP, WebFetch, and browser-snapshot payloads, file exploration, and continuity across compaction | Full API payloads (JSON arrays, history, file reads) transparently at the wire layer | **Output tokens** (assistant prose typically costs 3–5× more per token than input) | True semantic code symbols, cross-file references, and symbolic edits | Global architectural orientation across large repositories |
| **Core Mechanism** | Local SQLite FTS5 indexing (`ctx_execute`, `ctx_index`, `ctx_search`) | Content router (`SmartCrusher`, `CodeCompressor`, `Kompress`) + CCR (`headroom_retrieve`) | System-prompt style ("talk like a caveman") + *Read Less* trimming | MCP bridge to 30–40+ local Language Servers (LSP) | Tree-sitter AST + Personalized PageRank within a token budget |
| **Key Trade-off / Limitation** | **ELv2** source-available license; `ctx_execute` is not an OS security sandbox; requires Node `>=24.15` | Custom `BASE_URL` proxying can clash with closed IDE/desktop harnesses (e.g., reported `200k` context caps); CCR retrieval expires via TTL/LRU | Extreme brevity can degrade nuance on complex architectural or safety-critical reasoning | LSP cold-start overhead; misses occurrences in comments/strings; can add round-trip overhead on simple lookups with frontier models | Static signature map without runtime call/data semantics; not designed for logs |

**Layer-2 Takeaway:** No single Layer-2 tool covers every workflow. `Serena` (or `Aider Repo-Map`) solves **code navigation** far better than any regex mapper; `context-mode` excels at **browser/web/MCP payload indexing**; `Headroom` targets **structured JSON/API streams** with reversible CCR; `Caveman` optimizes the **assistant output side** orthogonally.

---

### Layer 3: Native Agent Harnesses (`Claude Code`, `Codex CLI`, `OpenCode`, `Pi`, `Antigravity`)

| Dimension | `Claude Code` | `Codex CLI` | `OpenCode` | `Pi` | `Antigravity` |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Large Tool Outputs** | Truncation + spill-to-disk | Truncation (`~256` lines / `10 KiB` historically) + spill-to-disk | Truncation / lifecycle management | Verbatim in recent tail, extensible via TS | Auto spill-to-disk (`output.txt`), `read_file` cap (`800` lines / `46 KB`) |
| **Compaction Strategy** | 3-tier (`/compact`, `~95%`): trim + cache optimization + 9-section summary + disk re-read | Dual: OpenAI server-side compaction (opaque) vs. local sliding summary (`~20k` tail) | "Stepped governance": timestamp hiding + 5-heading summary | Rolling in-place summary (`~183k/200k`) + `20k` verbatim tail; self-compaction extensions | Subagent isolation (`flash_lite`/`flash`/`pro`), plan/execute split, `/compact` |
| **Why It Still Leaves a Gap** | A single 150k-token log immediately consumes ~75% of a 200k window and forces expensive compaction/re-reads | Opaque server compaction & head/tail cuts drop mid-log diagnostics | Cleaner structure, yet raw CI logs still inflate every turn up to the threshold | Transparent, yet huge unstripped logs evict the `20k` verbatim tail quickly | Head/tail preview on spill forces follow-up `read_file`/`grep` turns to locate middle errors |

**Layer-3 Takeaway:** Modern harnesses prevent hard context-overflow crashes via **spill-to-disk** and **compaction**. However, they do **not** prevent huge logs from bloating turns prior to compaction, do not enforce secret redaction before sending log context upstream, and often cut the relevant middle of a failure trace in head/tail previews.

---

## 4. Honest Trade-offs & Limitations of `ctx-filter`

To evaluate `ctx-filter` fairly against pure local tools and native harnesses, consider its real trade-offs:

1. **Cloud Latency on Large Payloads:** When an output exceeds `prestrip` and the passthrough threshold (`120` lines / `6 KB`), invoking the filter LLM adds `~3–10 s` for `run` and can take `25–40 s` for large `read` or `hygiene` payloads on slower/flex tiers. Purely deterministic tools (`RTK`, `tokf`) finish in `<20 ms`.
2. **External API & Network Dependency:** Non-passthrough compression requires reachable OpenAI or OpenRouter endpoints and valid API keys. If all configured backends fail (e.g., quota exhaustion or offline network), `ctx-filter` surfaces `[ctx: FILTER_FAILED ...]` and relies on `ctx repair-lock` coordination rather than silently falling back to naive truncation.
3. **Shell & File-Read Hook Scope:** Like `RTK` and `tokf`, `ctx rewrite` / `ctx hook` wraps single shell commands (including trailing `2>&1` and simple leading `cd <dir> &&`), and `ctx hook` additionally guards oversized direct `read_file`/`view_file`/`Read` calls when configured (`> 200` lines for logs/diffs, `> 300` lines for code/docs). Other native tools (`grep`, MCP server calls) remain outside hook scope unless the agent invokes `ctx` explicitly.
4. **Regex-Based `ctx map`:** `ctx map` is intentionally a zero-dependency regex symbol scanner for quick outlines — it does not perform full AST/type resolution like `Serena` (LSP) or graph centrality ranking like `Aider Repo-Map`.
5. **Fixed LLM Input Cap (`450 KB`):** Very large raw inputs are trimmed to `450 KB` after `prestrip` before reaching the filter LLM. Raw logs `>= 16 KB` or failing `run` calls are still archived in the secret-redacted `tee/` ringbuffer with line-range anchors so diagnostics can be inspected locally via `ctx tee search` (`0` tokens).

---

## 5. Economics, Prompt Caching & Independent Benchmarks

### 1. Why Prompt Caching Determines Net Savings

Modern LLM providers discount and accelerate repeated prefixes via **prefix KV caching**, which requires the start of the prompt sequence to remain **byte-identical** across turns:

- **Pre-Entry Compression (`ctx`, `RTK`, `tokf`, `context-mode`):** Compresses the *new* tool result before it is appended to chat history. Every earlier turn stays **100% byte-identical**, so the provider KV cache stays hot and subsequent turns only carry the compact summary.
- **Mid-History Rewriting (naive wire proxies or retrospective pruning):** Mutating earlier messages invalidates the cached prefix unless carefully aligned (such as `Headroom CacheAligner`). A single cache miss on `100k` frontier tokens can wipe out the savings of many compressed shell runs.

### 2. The JetBrains Benchmark Lesson (`SkillsBench`, July 2026)

In July 2026, **JetBrains** evaluated `RTK` on **SkillsBench** across end-to-end coding tasks:

- **Raw Output Compression vs. End-to-End Task Cost:** While CLI filters routinely cut isolated command output by `60–90%`, full-task bills with `RTK` were **`+7.6%` higher** at low reasoning effort (`p = 0.004`) and **`±0%`** at high reasoning effort, with unchanged task quality.
- **Why?**
  1. **Bash-Only Share:** In typical code-editing tasks, most tokens come from file reads, system instructions, diffs, and multi-turn reasoning rather than `git status` or short test runs.
  2. **Retry & Format Variance:** If deterministic truncation strips unexpected lines or alters formatting, the agent may spend extra turns re-running commands or searching files.
- **Practical Conclusion:** CLI pre-filters do **not** automatically save money on tiny shell outputs (which should pass through untouched). They pay off decisively when workloads repeatedly produce **large logs (`20k–250k+` tokens)** — container builds, multi-job CI logs, long test suites, and large diffs — preventing context rot and premature auto-compaction.

### 3. Cost Trade-off: Deterministic (`$0`) vs. Hybrid (`ctx-filter`)

- **Deterministic (`RTK`, `tokf`, `ctx prestrip`):** Unbeatable for compact or well-known tool outputs (`<10–20 ms`, `$0`). Below the passthrough threshold, no filter LLM should ever run.
- **Hybrid (`ctx-filter`):** Spending `~$0.002–$0.025` on a fast filter model (`~$0.10–$0.50/M` tokens, `-50%` on Flex) to condense a `100k–200k` token raw log down to `300–1,500` tokens pays for itself as soon as it avoids even one extra frontier turn or one destructive compaction cycle.

---

## 6. Stacking & Compatibility Matrix

| Combination with `ctx-filter` | Compatibility | Recommended Role Split & Risks |
| :--- | :--- | :--- |
| **`ctx-filter` + Native Harnesses** (`Claude Code`, `Codex`, `OpenCode`, `Pi`, `Antigravity`) | **High (Synergy)** | Wire `ctx` via `PreToolUse` hooks for heavy build/test/CI commands plus `hygiene`/`diff`; let the harness manage editing, subagents, sandboxing, and compaction. |
| **`ctx-filter` + `Serena` / `Aider Repo-Map`** | **High (Orthogonal)** | Use `Serena` (LSP) or `Aider Repo-Map` for accurate cross-file code navigation and symbol references; use `ctx` for shell logs, diffs, and hygiene scans. |
| **`ctx-filter` + `Caveman`** | **Good (Orthogonal)** | `ctx` compresses verbose input logs/diffs; `Caveman` trims assistant output prose. Disable terse output styles for security-critical or subtle architectural reasoning. |
| **`ctx-filter` + `context-mode`** | **Partial (Overlap)** | Both target oversized tool outputs. Only combine with strict separation of duties (e.g., `context-mode` for WebFetch/browser/MCP payloads, `ctx` for CI/build logs & `hygiene`) to avoid double interception. |
| **`ctx-filter` + `RTK` / `tokf`** | **Conflicting (Hook Collision)** | Running two `PreToolUse` shell rewriters causes nested or competing command rewrites. Pick one shell pre-filter or partition commands explicitly. |
| **`ctx-filter` + `Headroom`** | **Redundant / High Friction** | Wire proxies cannot easily hook into closed IDE/desktop harnesses via `BASE_URL`, and stacking a wire proxy behind a CLI pre-filter adds latency and double-compression risk. |

---

## 7. References

- **`ctx-filter`:** https://github.com/0Bu/ctx-filter (`README.md`, `docs/AGENTS.md`, `docs/REFERENCE.md`)
- **`RTK` (Rust Token Killer):** https://github.com/rtk-ai/rtk & JetBrains Blog SkillsBench evaluation (July 2026)
- **`tokf`:** https://github.com/mpecan/tokf
- **`context-mode`:** https://github.com/mksglu/context-mode
- **`Headroom`:** https://github.com/headroomlabs-ai/headroom
- **`Caveman`:** https://github.com/JuliusBrussee/caveman
- **`Serena`:** https://github.com/oraios/serena
- **`Aider`:** https://github.com/Aider-AI/aider
- **Agent Harnesses:**
  - OpenAI Codex CLI: https://github.com/openai/codex
  - OpenCode: https://github.com/anomalyco/opencode
  - Pi Coding Agent: https://github.com/mariozechner/pi-coding-agent
  - Google Antigravity: https://antigravity.google
  - Anthropic Claude Code

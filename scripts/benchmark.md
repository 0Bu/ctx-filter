# Measuring pre-filter quality

Build the binary and run the offline regression cases from the repository root with Node.js 18+.

```sh
go build -o ./ctx ./cmd/ctx
node scripts/benchmark.cjs ./ctx
# Optional, with js-tiktoken 1.0.21 already installed locally
node scripts/benchmark.cjs ./ctx --tokens
```

The script generates synthetic logs in a temporary directory, starts `ctx --local-only log` with an isolated home and state directory, and compares input against all of stdout. The default counts UTF-8 bytes. The optional tokenizer counts `o200k_base` tokens offline. Neither mode estimates billing.

A run fails if a command fails, a diagnostic line is missing, concise or machine-readable JSON output changes, or a noise-heavy log fails to shrink in bytes. Each distinct error code must survive as a complete line, even if this prevents compression. The oversized case checks an early cause and a final failure across the default capture limit. These fixtures probe selected regressions. They do not measure cloud summaries, overall diagnostic recall or task success.

## Paired agent evaluation

Use the same tasks, checkout, prompts, model, reasoning level and tool limits for every variant. Include successful commands, multiple independent failures, large logs, a timing regression and a task requiring a second read. Record the expected causes and file locations before running. Start fresh sessions, rotate variant order, repeat trials and keep cache conditions comparable. Only use approved data and providers for cloud trials.

| Task / trial | Variant | Solved | Causes found / expected | Wrong locations | Extra reads / reruns | Wall time (s) | Agent USD | Filter USD |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| | Native agent | | | | | | | 0 |
| | Local only | | | | | | | 0 |
| | Hybrid | | | | | | | |

Use the native agent's actual truncation and prompt cache behavior as the baseline. Take costs from usage records and include retries, failed tasks, context compaction and cached rates. Compare solution rate, missed causes, median and p95 latency, and total cost divided by solved tasks. Report zero successes separately. Treat an unmetered subscription as a separate scenario.

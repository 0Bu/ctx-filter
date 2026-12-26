# Agent instructions for ctx

Select the rules appropriate to each project and its approved providers. Review the [reference](REFERENCE.md) before enabling hooks.

---

## Context pre-filter

- Prefer concise native commands. Use `ctx --local-only run <command...>` or `ctx --local-only log build.log` for verbose builds, tests and CI output. Keep complete original logs separately when investigating failures.
- Use `ctx map <path>` to find symbols, then read the relevant source lines directly. Use `ctx --local-only read file.go` for local excerpts. Check exact dates, durations, diagnostics and source edits in the original.
- Use `ctx run --report-json <command...>` or `ctx log --report-json build.log` for machine-readable diagnostics. Check the filter status separately from the child exit code. The evidence list contains up to 40 signal lines from the sanitized capture. It can miss relevant lines.
- Search archived captures before rerunning expensive commands. Use `ctx tee list` and `ctx tee search -C 5 latest "error:"` or the explicit path when sessions overlap. Follow `[Raw-Log-Anchor:` or `[Roh-Log-Anker:` references. A capture can have a gap. Increase `CTX_FILTER_CAPTURE_BYTES` for future runs if needed.
- Keep machine-readable JSON, pipelines, redirects, compound shell syntax, and subshells outside automatic rewriting; safe standalone heavy segments inside `&&`, `||`, and `;` chains are rewritten automatically (still leaving any piped or redirected segments untouched). For exact queries use local tools such as `rg` and `jq`, or bounded local pipes (`| head`/`rg`/`sed -n`/`tail`) on read-only symbol/disassembly inspections (`git show`, `nm`, `objdump`). Avoid wrapping interactive commands, signing, `git push`, `gh pr create`, `gh pr merge` or `ctx` itself.
- Optional `ctx-rewrite` hooks use `ctx --local-only hook pre-tool` or `ctx --local-only hook claude`. Inspect the result with `ctx --local-only rewrite "go test ./..."`. Reserve `CTX_FILTER_NO_REWRITE=1` and `CTX_FILTER_NO_READ_GUARD=1` for rare exceptions—for compact or local-only heavy commands, prefer `ctx --local-only run` or normal `ctx run` so `pass-direct` and capture bounds still protect the context window.

## External filtering and storage

- Only use model-assisted commands on approved data. Without `--local-only`, requests default to OpenAI. An explicit `--backend openrouter` uses `OPENROUTER_API_KEY`. Switching providers requires `CTX_FILTER_FALLBACK=1`. Only configure `CTX_OPENROUTER_FALLBACK_MODELS` for approved routes. Use `--backend flex` for approved batch work.
- Never send credentials, key material, sensitive configuration or private dumps to the filter. Masking is best effort. To avoid recording new state, combine `CTX_FILTER_STATS=0`, `CTX_FILTER_CACHE=0` and `CTX_FILTER_TEE=0`.
- Use `ctx log -q "question" file.log` for a specific question. This bypasses local noise removal and may send more data. Use `ctx read -q "question" path` for targeted file questions.
- Use `ctx diff` and `ctx commit` for overviews or drafts. Verify source changes against the full patch. Run `ctx hygiene --staged` only with an approved backend. Exit 3 flags a possible finding, 1 means incomplete review and 2 means incompatible local-only use. Investigate these separately. Keep deterministic checks in CI.
- Review estimates with `ctx --local-only stats --audit`. Distinguish tool compression from actual total cost per solved task.
- On `FILTER_FAILED`, inspect retained output or switch to bounded local excerpts where permitted. Do not repair tools, change provider settings, or publish changes as a side effect of filtering. Use `ctx repair-lock` only when explicitly coordinating maintenance.

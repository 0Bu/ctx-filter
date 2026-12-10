---
name: pr-hygiene
description: >-
  Screen ctx-filter diffs, commit messages, and documentation for accidental secret leaks,
  private paths/IPs/emails, and non-English prose in public repository artifacts.
---

# PR Hygiene

Read-only privacy and language check for diffs, staged files, unpushed commits, and documentation.

## Checks

1. Run the publication scanner:
   - `python3 scripts/check-publication.py --index --show-paths`
   - `python3 scripts/check-publication.py --history HEAD --exclude origin/main --show-paths` (when unpushed commits exist)
2. Inspect commit messages and public documentation (`AGENTS.md`, `README.md`, `docs/*.md`):
   - Public repository docs, comments, commit messages, and tests must be in English (note: intentional German UI/anchor tokens explicitly covered by `TestAgentDocsParityContract` such as `[Roh-Log-Anker:` remain allowed).
   - Reject real API keys, PEM/key files, `.env*` files (except `.env.example`), personal `/Users/<name>/` or `/home/<name>/` paths, private LAN IPs, real emails, and URL credentials.
3. Report any finding with file, line, and redaction fix before committing or pushing.

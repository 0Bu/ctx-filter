# Security Policy

## Supported Versions

Security fixes are provided for the latest release on the `v3.x` / `main` line:

| Version | Supported |
|---|---|
| `v3.4.x` / `main` | Yes |
| `< v3.4.0` | No |

## Reporting a Vulnerability

Please report security vulnerabilities **privately** rather than opening a public GitHub issue:

- Use GitHub Private Vulnerability Reporting: <https://github.com/0Bu/ctx-filter/security/advisories/new>
- Include reproduction steps, affected command/flag or hook path, and potential impact.

## Secret Redaction & Operational Caveats

`ctx` applies local secret redaction before sending inputs to external LLM backends or writing response cache entries, tee archives, or local statistics logs. However:

- Treat redaction as defense-in-depth, not a guarantee against arbitrary custom token formats.
- Never pass raw private keys, NVS dumps, `.env` files, or credential files (`*.pem`, `*.key`, `~/.netrc`, etc.) to external filtering backends.
- Hook guards (`ctx hook` / `ctx-rewrite`) intentionally refuse to wrap signing tools, `git push`, `gh pr create`, or `gh pr merge`, and block oversized direct `read_file` operations when active.

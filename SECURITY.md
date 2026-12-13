# Security Policy

## Supported Versions

Security fixes are provided for the latest release on the `v3.x` / `main` line:

| Version | Supported |
|---|---|
| `v3.4.x` / `v3.5.x` / `main` | Yes |
| `< v3.4.0` | No |

## Reporting a Vulnerability

Please report security vulnerabilities **privately** rather than opening a public GitHub issue:

- Use GitHub Private Vulnerability Reporting: <https://github.com/0Bu/ctx-filter/security/advisories/new>
- Include reproduction steps, affected command/flag or hook path, and potential impact.

## Secret Redaction & Operational Caveats

`ctx` applies local secret redaction before displaying filtered text, calling model backends or writing cached replies and tee archives. However:

- Treat redaction as defense-in-depth, not a guarantee against arbitrary custom token formats.
- Never pass raw private keys, NVS dumps, `.env` files, or credential files (`*.pem`, `*.key`, `~/.netrc`, etc.) to external filtering backends.
- Hook guards (`ctx hook` / `ctx-rewrite`) intentionally refuse to wrap signing tools, `git push`, `gh pr create`, or `gh pr merge`, and block oversized direct `read_file` operations when active.


Use `--local-only` to disable model and balance requests in ctx. The wrapped program and the calling agent still have their own permissions. The command can inherit environment variables. Provider failover requires `CTX_FILTER_FALLBACK=1`. A selected router can still route to its configured providers. Limit routes at the network boundary when required.

Local statistics can contain a working directory and command slug. Disable new statistics, response caching, and log archives with `CTX_FILTER_STATS=0`, `CTX_FILTER_CACHE=0`, and `CTX_FILTER_TEE=0`. These settings leave existing files intact. Treat model output as untrusted advice and verify findings against source material.

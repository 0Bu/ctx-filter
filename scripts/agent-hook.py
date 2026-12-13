#!/usr/bin/env python3
"""Unified Antigravity/Claude lifecycle hooks for ctx-filter: safety-guards, pre-push, post-format."""

from __future__ import annotations

import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from typing import Callable

FILE_TOOLS = {
    "read_file",
    "view_file",
    "edit_file",
    "write_file",
    "replace_file_content",
    "multi_replace_file_content",
    "write_to_file",
    "read",
    "edit",
    "multiedit",
    "write",
}

EDIT_TOOLS = {
    "edit_file",
    "write_file",
    "replace_file_content",
    "multi_replace_file_content",
    "write_to_file",
    "edit",
    "multiedit",
    "write",
}

SHELL_TOOLS = {
    "run_command",
    "bash",
    "exec_command",
    "functions.exec_command",
    "shell",
    "shell_command",
}

_SHELL_CHUNK_SPLIT_RE = re.compile(r"[;&|()><\r\n`]+|\$\(")
_GIT_GLOBAL_VALUE_FLAGS = {
    "-C",
    "-c",
    "--git-dir",
    "--work-tree",
    "--namespace",
    "--super-prefix",
    "--config-env",
}

SECRET_PATH_RE = re.compile(
    r"(?:^|/)(?:"
    r"\.env[^/\s'\"`]*|"
    r"[^/\s'\"`]+\.(?:pem|key|p12|pfx)|"
    r"\.dsh/\.credentials\.yaml|"
    r"\.zprofile|"
    r"\.netrc|"
    r"\.git-credentials|"
    r"(?:id_rsa|id_ed25519|id_ecdsa|id_dsa)(?:\.[^/\s'\"`]+)?"
    r")$",
    re.IGNORECASE,
)

SECRET_ENV_VAR_RE = re.compile(r"\b(?:OPENAI_API_KEY|OPENROUTER_API_KEY|OPENROUTER_MANAGEMENT_KEY)\b")
PRINT_CMD_RE = re.compile(r"(?:^|[\s/])(?:echo|printf|printenv)\b")
ENV_DUMP_PIPE_RE = re.compile(
    r"(?:^|[\s;|&(])(?:env|printenv)\b[^|\n]*\|[^|\n]*(?:grep|rg|awk|sed)\b[^\n]*(?:API_KEY|OPENAI|OPENROUTER)",
    re.IGNORECASE,
)


def repo_root() -> Path:
    return Path(__file__).resolve().parent.parent


def is_secret_path(raw_path: str) -> bool:
    norm = raw_path.strip().strip("'\"").replace("\\", "/")
    if not norm or norm.startswith(("*.", "\\.")) or any(ch in norm for ch in "*?[]()"):
        return False
    name = Path(norm).name.lower()
    if name == ".env.example":
        return False
    return bool(SECRET_PATH_RE.search(norm))


def tool_args(name: str, raw: object) -> dict:
    if name == "apply_patch" and isinstance(raw, str):
        return {"patch": raw}
    return raw if isinstance(raw, dict) else {}


def extract_tool_info(payload: dict) -> tuple[str, dict, bool]:
    """Return (tool_name, args_dict, is_claude_schema)."""
    if "tool_name" in payload:
        name = str(payload.get("tool_name") or "")
        inp = payload.get("tool_input")
        return name, tool_args(name, inp), True
    tc = payload.get("toolCall")
    if isinstance(tc, dict):
        name = str(tc.get("name") or "")
        args = tc.get("args")
        return name, tool_args(name, args), False
    return "", {}, False


def extract_file_path(args: dict) -> str:
    for key in ("TargetFile", "Path", "file_path", "path", "AbsolutePath"):
        val = args.get(key)
        if isinstance(val, str) and val.strip():
            return val.strip()
    return ""


def extract_shell_command(args: dict) -> str:
    for key in ("CommandLine", "command", "cmd"):
        val = args.get(key)
        if isinstance(val, str):
            return val
    return ""


def emit_allow(is_claude: bool) -> int:
    print("{}" if is_claude else '{"decision":"allow"}')
    return 0


def emit_deny(reason: str, is_claude: bool) -> int:
    if is_claude:
        out = {
            "hookSpecificOutput": {
                "hookEventName": "PreToolUse",
                "permissionDecision": "deny",
                "permissionDecisionReason": reason,
            }
        }
    else:
        out = {"decision": "deny", "reason": reason}
    print(json.dumps(out, ensure_ascii=False))
    return 0


def _contains_pr_gate_command(text: str) -> bool:
    """Linear-time scan for direct or chained `git push` or `gh pr create|merge`."""
    for chunk in _SHELL_CHUNK_SPLIT_RE.split(text):
        tokens = [tok.strip("'\"") for tok in chunk.split()]
        tokens = [tok for tok in tokens if tok]
        visited_git: set[int] = set()
        visited_gh: set[tuple[int, int]] = set()
        for idx, raw_tok in enumerate(tokens):
            name = Path(raw_tok).name
            if name == "git":
                j = idx + 1
                while j < len(tokens) and j not in visited_git:
                    visited_git.add(j)
                    tok = tokens[j]
                    if tok in _GIT_GLOBAL_VALUE_FLAGS:
                        j += 2
                        continue
                    if tok == "--":
                        break
                    if tok.startswith("-"):
                        j += 1
                        continue
                    if tok == "push":
                        return True
                    break
            elif name == "gh":
                j = idx + 1
                seen_pr = 0
                while j < len(tokens) and (j, seen_pr) not in visited_gh:
                    visited_gh.add((j, seen_pr))
                    tok = tokens[j]
                    if tok in {"-R", "--repo", "--hostname"}:
                        j += 2
                        continue
                    if tok.startswith("-"):
                        j += 1
                        continue
                    if seen_pr == 0:
                        if tok != "pr":
                            break
                        seen_pr = 1
                        j += 1
                        continue
                    if tok in {"create", "merge"}:
                        return True
                    break
    return False


def _shell_exposes_secret_env(cmd: str) -> bool:
    if ENV_DUMP_PIPE_RE.search(cmd):
        return True
    for chunk in _SHELL_CHUNK_SPLIT_RE.split(cmd):
        if not SECRET_ENV_VAR_RE.search(chunk):
            continue
        stripped = chunk.strip()
        if not stripped:
            continue
        # Allow presence checks like: test -n "${OPENAI_API_KEY:-}" or [ -n "$OPENROUTER_API_KEY" ]
        if stripped.startswith(("test ", "[ ", "[[ ")):
            continue
        if PRINT_CMD_RE.search(stripped):
            return True
    return False


def handle_safety_guards(payload: dict) -> tuple[str, bool]:
    name, args, is_claude = extract_tool_info(payload)
    lname = name.strip().lower()

    if not lname:
        return ("deny:Missing tool name.", is_claude)

    if lname == "apply_patch":
        patch = args.get("patch") or args.get("input")
        if not isinstance(patch, str):
            return ("deny:Missing patch input.", is_claude)
        targets = re.findall(r"^\*\*\* (?:(?:Add|Delete|Update) File|Move to):[ \t]*(.+)$", patch, re.M)
        if not targets or any(is_secret_path(path) for path in targets):
            return ("deny:Unsafe or missing patch target.", is_claude)
        return ("allow", is_claude)

    if lname in FILE_TOOLS:
        target = extract_file_path(args)
        if not target:
            return ("deny:Missing file path.", is_claude)
        if is_secret_path(target):
            return (
                f"deny:Blocked access to secret/credential file '{target}' by safety-guards.",
                is_claude,
            )
        return ("allow", is_claude)

    if lname in SHELL_TOOLS:
        cmd = extract_shell_command(args)
        if not cmd.strip():
            return ("deny:Missing shell command.", is_claude)
        if _shell_exposes_secret_env(cmd):
            return (
                "deny:Blocked command that prints API key environment variables (use presence-only checks like `test -n`).",
                is_claude,
            )
        for chunk in _SHELL_CHUNK_SPLIT_RE.split(cmd):
            for raw_tok in chunk.split():
                tok = raw_tok.strip("'\"`,;")
                if "=" in tok:
                    rhs = tok.split("=", 1)[1].strip("'\"")
                    if rhs and is_secret_path(rhs):
                        return (
                            f"deny:Blocked shell reference to secret/credential file '{rhs}' by safety-guards.",
                            is_claude,
                        )
                    if not tok.startswith("-"):
                        tok = rhs
                if tok and is_secret_path(tok):
                    return (
                        f"deny:Blocked shell reference to secret/credential file '{tok}' by safety-guards.",
                        is_claude,
                    )
        return ("allow", is_claude)

    return ("allow", is_claude)


def _run_default_pre_push_checks(root: Path) -> tuple[int, str]:
    sync_script = root / "scripts" / "check-agent-sync.sh"
    pub_script = root / "scripts" / "check-publication.py"

    proc = subprocess.run(
        [str(sync_script)],
        cwd=str(root),
        capture_output=True,
        text=True,
        timeout=60,
    )
    if proc.returncode != 0:
        detail = (proc.stderr or proc.stdout or "").strip()
        return proc.returncode, detail

    pub_proc = subprocess.run(
        [sys.executable, str(pub_script), "--index", "--show-paths"],
        cwd=str(root),
        capture_output=True,
        text=True,
        timeout=30,
    )
    if pub_proc.returncode != 0:
        detail = (pub_proc.stderr or pub_proc.stdout or "").strip()
        return pub_proc.returncode, detail

    has_origin_main = subprocess.run(
        ["git", "-C", str(root), "rev-parse", "--verify", "--quiet", "origin/main"],
        capture_output=True,
        text=True,
    ).returncode == 0
    if has_origin_main:
        ahead_proc = subprocess.run(
            ["git", "-C", str(root), "rev-list", "--count", "origin/main..HEAD"],
            capture_output=True,
            text=True,
        )
        if ahead_proc.returncode == 0 and ahead_proc.stdout.strip().isdigit() and int(ahead_proc.stdout.strip()) > 0:
            hist_proc = subprocess.run(
                [
                    sys.executable,
                    str(pub_script),
                    "--history",
                    "HEAD",
                    "--exclude",
                    "origin/main",
                    "--show-paths",
                ],
                cwd=str(root),
                capture_output=True,
                text=True,
                timeout=30,
            )
            if hist_proc.returncode != 0:
                detail = (hist_proc.stderr or hist_proc.stdout or "").strip()
                return hist_proc.returncode, detail

    return 0, ""


def handle_pre_push(
    payload: dict,
    runner: Callable[[Path], tuple[int, str]] | None = None,
    root: Path | None = None,
) -> tuple[str, bool]:
    name, args, is_claude = extract_tool_info(payload)
    lname = name.strip().lower()
    if not lname:
        return ("deny:Missing tool name.", is_claude)
    if lname not in SHELL_TOOLS:
        return ("allow", is_claude)

    cmd = extract_shell_command(args)
    if not cmd.strip():
        return ("deny:Missing shell command.", is_claude)
    if not _contains_pr_gate_command(cmd):
        return ("allow", is_claude)

    proj_root = root or repo_root()
    check_fn = runner or _run_default_pre_push_checks
    try:
        rc, detail = check_fn(proj_root)
    except Exception as exc:
        return (
            f"deny:pre-push check failed to run ({exc}); run ./scripts/check-local.sh manually.",
            is_claude,
        )

    if rc == 0:
        return ("allow", is_claude)

    trimmed = detail.strip()
    if len(trimmed) > 600:
        trimmed = trimmed[:600] + "..."
    return (
        f"deny:Push/PR blocked by ctx-filter pre-push check. Run ./scripts/check-local.sh and sync docs/AGENTS.md, ~/.gemini/config/AGENTS.md, and ~/.local/bin/ctx first:\n{trimmed}",
        is_claude,
    )


def handle_post_format(payload: dict, root: Path | None = None) -> int:
    name, args, _is_claude = extract_tool_info(payload)
    if name.strip().lower() not in EDIT_TOOLS:
        print("{}")
        return 0

    raw_path = extract_file_path(args)
    if not raw_path or not raw_path.endswith(".go"):
        print("{}")
        return 0

    proj_root = (root or repo_root()).resolve()
    candidate = Path(raw_path)
    if not candidate.is_absolute():
        candidate = proj_root / candidate
    try:
        resolved = candidate.resolve()
        resolved.relative_to(proj_root)
    except Exception:
        print("{}")
        return 0

    if resolved.is_file() and shutil.which("gofmt"):
        subprocess.run(
            ["gofmt", "-w", str(resolved)],
            cwd=str(proj_root),
            capture_output=True,
            text=True,
            timeout=15,
        )

    print("{}")
    return 0


def run_self_test() -> int:
    # 1. safety-guards tests (file + shell, allow + deny, Antigravity + Claude)
    assert handle_safety_guards(
        {"toolCall": {"name": "read_file", "args": {"Path": ".env.local"}}}
    )[0].startswith("deny:")
    assert handle_safety_guards(
        {"tool_name": "Read", "tool_input": {"file_path": "/tmp/id_ed25519"}}
    ) == ("deny:Blocked access to secret/credential file '/tmp/id_ed25519' by safety-guards.", True)
    assert handle_safety_guards(
        {"toolCall": {"name": "read_file", "args": {"Path": ".env.example"}}}
    )[0] == "allow"
    assert handle_safety_guards(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "cat ~/.zprofile"}}}
    )[0].startswith("deny:")
    assert handle_safety_guards(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "echo $OPENAI_API_KEY"}}}
    )[0].startswith("deny:")
    assert handle_safety_guards(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": 'test -n "${OPENAI_API_KEY:-}" && echo ok'}}}
    )[0] == "allow"
    assert handle_safety_guards(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "go test -race ./..."}}}
    )[0] == "allow"

    for tool in ("safety-guards", "pre-push"):
        for raw in ("", "invalid", "[]", "{}"):
            proc = subprocess.run(
                [sys.executable, __file__, tool], input=raw, capture_output=True, text=True, check=True
            )
            assert json.loads(proc.stdout)["decision"] == "deny"
    for patch in ("*** Update File: .envrc", "*** Add File: a.go\n*** Move to: .netrc", ""):
        assert handle_safety_guards(
            {"toolCall": {"name": "apply_patch", "args": {"input": patch}}}
        )[0].startswith("deny:")
    assert handle_safety_guards(
        {"tool_name": "apply_patch", "tool_input": "*** Update File: foo.go\n+// hi"}
    ) == ("allow", True)
    assert handle_safety_guards(
        {"tool_name": "Bash", "tool_input": {"command": "printenv OPENROUTER_MANAGEMENT_KEY"}}
    )[0].startswith("deny:")

    # 2. pre-push tests (direct, chained, bypassed non-push, Claude schema)
    fail_runner = lambda _r: (1, "missing doc entry")
    ok_runner = lambda _r: (0, "")

    assert handle_pre_push(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "go test ./..."}}},
        runner=fail_runner,
    )[0] == "allow"
    assert handle_pre_push(
        {"toolCall": {"name": "read_file", "args": {"Path": "README.md"}}},
        runner=fail_runner,
    )[0] == "allow"
    assert handle_pre_push(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "git push origin main"}}},
        runner=ok_runner,
    )[0] == "allow"
    chained_verdict, _ = handle_pre_push(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "echo hi && git -C . push origin main"}}},
        runner=fail_runner,
    )
    assert chained_verdict.startswith("deny:") and "missing doc entry" in chained_verdict
    assert handle_safety_guards(
        {"tool_name": "Read", "tool_input": {"file_path": "/tmp/id_ecdsa"}}
    )[0].startswith("deny:")
    assert handle_safety_guards(
        {"tool_name": "Read", "tool_input": {"file_path": "/tmp/id_dsa"}}
    )[0].startswith("deny:")
    assert handle_safety_guards(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "tool --config=.env"}}}
    )[0].startswith("deny:")
    assert handle_safety_guards(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "tool --key=/tmp/server.pem"}}}
    )[0].startswith("deny:")
    pr_verdict, is_claude = handle_pre_push(
        {"tool_name": "Bash", "tool_input": {"command": "gh pr create --fill"}},
        runner=fail_runner,
    )
    assert pr_verdict.startswith("deny:") and is_claude
    host_pr_verdict, _ = handle_pre_push(
        {"toolCall": {"name": "run_command", "args": {"CommandLine": "gh --hostname enterprise.local pr merge 1"}}},
        runner=fail_runner,
    )
    assert host_pr_verdict.startswith("deny:")

    # 3. post-format test inside temporary directory
    with tempfile.TemporaryDirectory() as tmp:
        tmp_root = Path(tmp)
        sample = tmp_root / "sample.go"
        sample.write_text("package main\nfunc main(){\nprintln(1)\n}\n", encoding="utf-8")
        handle_post_format(
            {"toolCall": {"name": "edit_file", "args": {"TargetFile": str(sample)}}},
            root=tmp_root,
        )
        if shutil.which("gofmt"):
            formatted = sample.read_text(encoding="utf-8")
            assert "func main() {\n\tprintln(1)\n}" in formatted, f"unexpected gofmt output: {formatted!r}"

    print("agent-hook self-test: PASS")
    return 0


def main() -> int:
    if len(sys.argv) < 2:
        print("Usage: agent-hook.py <safety-guards|pre-push|post-format|--self-test>", file=sys.stderr)
        return 2

    mode = sys.argv[1]
    if mode == "--self-test":
        return run_self_test()

    raw = sys.stdin.read()
    try:
        payload = json.loads(raw) if raw.strip() else {}
    except Exception:
        payload = {}
    if not isinstance(payload, dict):
        payload = {}

    if mode == "safety-guards":
        verdict, is_claude = handle_safety_guards(payload)
        if verdict == "allow":
            return emit_allow(is_claude)
        return emit_deny(verdict.removeprefix("deny:"), is_claude)

    if mode == "pre-push":
        verdict, is_claude = handle_pre_push(payload)
        if verdict == "allow":
            return emit_allow(is_claude)
        return emit_deny(verdict.removeprefix("deny:"), is_claude)

    if mode == "post-format":
        return handle_post_format(payload)

    print(f"Unknown mode: {mode}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    raise SystemExit(main())

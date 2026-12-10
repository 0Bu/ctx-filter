#!/usr/bin/env python3
"""PreToolUse hook for ctx-filter: verifies agent docs/rules/binary sync before git push or gh pr create/merge."""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
from pathlib import Path

SHELL_TOOLS = {
    "run_command",
    "bash",
    "exec_command",
    "functions.exec_command",
    "shell",
    "shell_command",
}

RE_INTERCEPTED_CMD = re.compile(
    r"(?:\bgit\s+(?:-\S+(?:\s+\S+)?\s+)*push\b|\bgh\s+(?:\S+\s+)*pr\s+(?:create|merge)\b)"
)


def repo_root() -> Path:
    return Path(__file__).resolve().parent.parent


def extract_tool_command(payload: dict) -> tuple[str, str, bool]:
    """Return (tool_name, command_line, is_claude_schema)."""
    if "tool_name" in payload:
        name = str(payload.get("tool_name") or "")
        inp = payload.get("tool_input") or {}
        cmd = str(inp.get("command") or inp.get("CommandLine") or inp.get("cmd") or "") if isinstance(inp, dict) else ""
        return name, cmd, True
    tc = payload.get("toolCall") or {}
    if isinstance(tc, dict):
        name = str(tc.get("name") or "")
        args = tc.get("args") or {}
        cmd = ""
        if isinstance(args, dict):
            for key in ("CommandLine", "command", "cmd"):
                val = args.get(key)
                if isinstance(val, str):
                    cmd = val
                    break
        return name, cmd, False
    return "", "", False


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


def handle_payload(payload: dict, sync_script: Path | None = None) -> tuple[str, str]:
    name, cmd, is_claude = extract_tool_command(payload)
    if name.strip().lower() not in SHELL_TOOLS or not RE_INTERCEPTED_CMD.search(cmd):
        return ("allow", "claude" if is_claude else "antigravity")

    script = sync_script or (repo_root() / "scripts" / "check-agent-sync.sh")
    try:
        proc = subprocess.run(
            [str(script)],
            cwd=str(repo_root()),
            capture_output=True,
            text=True,
            timeout=60,
        )
    except Exception as exc:
        return (f"deny:pre-push agent-sync check failed to run ({exc}); run ./scripts/check-agent-sync.sh manually.", "claude" if is_claude else "antigravity")

    if proc.returncode == 0:
        return ("allow", "claude" if is_claude else "antigravity")

    detail = (proc.stderr or proc.stdout or "").strip()
    if len(detail) > 600:
        detail = detail[:600] + "..."
    return (
        f"deny:Push/PR blocked by ctx-filter pre-push agent-sync check. Update docs/AGENTS.md, ~/.gemini/config/AGENTS.md, and rebuild ~/.local/bin/ctx first:\n{detail}",
        "claude" if is_claude else "antigravity",
    )


def run_self_test() -> int:
    import tempfile

    with tempfile.TemporaryDirectory() as tmp:
        ok_script = Path(tmp) / "ok.sh"
        ok_script.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
        ok_script.chmod(0o755)

        bad_script = Path(tmp) / "bad.sh"
        bad_script.write_text("#!/bin/sh\necho 'missing doc entry' >&2\nexit 1\n", encoding="utf-8")
        bad_script.chmod(0o755)

        non_push = {"toolCall": {"name": "run_command", "args": {"CommandLine": "go test ./..."}}}
        verdict, _ = handle_payload(non_push, sync_script=bad_script)
        assert verdict == "allow", f"non-push should bypass sync check, got {verdict}"

        non_shell = {"toolCall": {"name": "read_file", "args": {"Path": "README.md"}}}
        verdict, _ = handle_payload(non_shell, sync_script=bad_script)
        assert verdict == "allow", f"non-shell should allow, got {verdict}"

        push_ok = {"toolCall": {"name": "run_command", "args": {"CommandLine": "git push origin main"}}}
        verdict, _ = handle_payload(push_ok, sync_script=ok_script)
        assert verdict == "allow", f"synced push should allow, got {verdict}"

        pr_bad = {"tool_name": "Bash", "tool_input": {"command": "gh pr create --fill"}}
        verdict, schema = handle_payload(pr_bad, sync_script=bad_script)
        assert verdict.startswith("deny:") and "missing doc entry" in verdict and schema == "claude", f"unsynced PR should deny, got {verdict} ({schema})"

    print("pre-push-hook self-test: PASS (4/4)")
    return 0


def main() -> int:
    if len(sys.argv) > 1 and sys.argv[1] == "--self-test":
        return run_self_test()

    raw = sys.stdin.read()
    if not raw.strip():
        return emit_allow(False)
    try:
        payload = json.loads(raw)
    except Exception:
        return emit_allow(False)
    if not isinstance(payload, dict):
        return emit_allow(False)

    verdict, schema = handle_payload(payload)
    is_claude = schema == "claude"
    if verdict == "allow":
        return emit_allow(is_claude)
    return emit_deny(verdict.removeprefix("deny:"), is_claude)


if __name__ == "__main__":
    raise SystemExit(main())

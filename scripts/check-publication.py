#!/usr/bin/env python3
"""Reject private data, credentials, and local artifacts in staged files and Git history."""

from __future__ import annotations

import argparse
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys

LIMIT = 2 * 1024 * 1024

RULES: dict[str, re.Pattern[bytes]] = {
    "local-path": re.compile(
        rb"(?i)(?:/(?:Users|home)/[a-z0-9._-]+/|" + b"file:" + b"///)"
    ),
    "private-ipv4": re.compile(
        rb"(?<![\d.])(?:10\.\d{1,3}|192\.168|172\.(?:1[6-9]|2\d|3[01]))\.\d{1,3}\.\d{1,3}(?!\d)"
    ),
    "private-ipv6": re.compile(
        rb"(?i)(?<![0-9a-f:])(?:f[cd][0-9a-f]{2}|fe[89ab][0-9a-f]):(?=[0-9a-f:]*:)[0-9a-f:]+"
    ),
    "email": re.compile(rb"[a-zA-Z0-9_.%+\-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}"),
    "private-key": re.compile(
        b"-----BEGIN " + rb"(?:[A-Z0-9]+ )*PRIVATE KEY-----"
    ),
    "access-token": re.compile(
        rb"(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|(?:AKIA|ASIA)[A-Z0-9]{16}|xox[baprs]-[A-Za-z0-9-]{12,}|sk-(?:proj-|or-v1-)?[A-Za-z0-9_-]{20,}|AIza[A-Za-z0-9_-]{35})"
    ),
    "url-credentials": re.compile(
        rb"(?i)(?:https?|mqtts?)://[^/\s:@\"']+:[^/\s@\"']+@"
    ),
}

BLOCKED_DIRS = {".claude", ".codex", ".idea", ".vscode"}
BLOCKED_SUFFIXES = {".pem", ".key", ".p12", ".pfx"}
BLOCKED_NAMES = {".ds_store", ".git-credentials", ".netrc", ".zprofile", ".credentials.yaml"}

GITHUB_COMMITTER = re.compile(
    rb"(?m)^committer [^\n]* <noreply@github\.com> [0-9]+ [+-][0-9]{4}$"
)
DEPENDABOT_SIGNOFF = re.compile(
    rb"(?m)^Signed-off-by: dependabot\[bot\] <support@github\.com>$"
)

ALLOWED_EMAIL_DOMAINS = {
    b"users.noreply.github.com",
    b"example.com",
    b"example.invalid",
    b"example.test",
    b"api.test",
}

ALLOWED_TEST_TOKENS = {
    b"sk-" + b"abcdefghijklmnopqrstuvwxyz1234",
    b"sk-" + b"testsecret12345678901234567890",
    b"ghp_" + b"123456789012345678901234",
    b"ghp_" + b"abcdefghijklmnopqrstuvwx",
    b"github_pat_" + b"123456789012345678901234",
    b"AKIA" + b"IOSFODNN7EXAMPLE",
    b"xoxb-" + b"1234567890-1234567890",
}

ALLOWED_RSA_HEADER = b"-----BEGIN " + b"RSA PRIVATE KEY-----"


def approved(kind: str, value: bytes, path: str) -> bool:
    norm = value.lower()
    if kind == "email":
        domain = norm.split(b"@", 1)[1]
        return domain in ALLOWED_EMAIL_DOMAINS
    if kind == "local-path" and path.endswith("_test.go"):
        return norm in {b"/home/" + b"user/", b"/users/" + b"user/"}
    if kind == "url-credentials" and path.endswith("_test.go"):
        return norm == b"https://user:" + b"secretpass@"
    if kind == "private-key" and path == "internal/filter/filter_test.go":
        return value == ALLOWED_RSA_HEADER
    if kind == "access-token" and path == "internal/filter/filter_test.go":
        return value in ALLOWED_TEST_TOKENS
    return False


def findings(data: bytes, path: str = ""):
    for rule, pattern in RULES.items():
        for match in pattern.finditer(data):
            if not approved(rule, match.group(), path):
                line = data.count(b"\n", 0, match.start()) + 1
                yield rule, line


def git(*args: str) -> bytes:
    return subprocess.check_output(["git", *args], stderr=subprocess.DEVNULL)


class Audit:
    def __init__(self, show_paths: bool) -> None:
        self.show_paths = show_paths
        self.errors: set[tuple[str, str, int]] = set()
        self.scanned: set[str] = set()

    def report(self, path: str, rule: str, line: int = 0) -> None:
        self.errors.add((path, rule, line))

    def check_path(self, path: str) -> bool:
        parts = PurePosixPath(path.lower()).parts
        name = parts[-1] if parts else ""
        if (
            set(parts) & BLOCKED_DIRS
            or PurePosixPath(name).suffix in BLOCKED_SUFFIXES
            or (name.startswith(".env") and name != ".env.example")
            or name.startswith(("id_rsa", "id_ed25519"))
            or name in BLOCKED_NAMES
        ):
            self.report(path, "blocked-artifact")
            return False
        for rule, _ in findings(os.fsencode(path), path):
            self.report(path, rule)
        return True

    def check(self, path: str, data: bytes) -> None:
        self.scanned.add(path)
        if len(data) > LIMIT or b"\0" in data:
            self.report(path, "binary-or-oversize")
            return
        try:
            data.decode("utf-8")
        except UnicodeDecodeError:
            self.report(path, "non-utf8")
            return
        for rule, line in findings(data, path):
            self.report(path, rule, line)

    def scan_index(self) -> None:
        for entry in git("ls-files", "-s", "-z").split(b"\0"):
            if not entry:
                continue
            meta, raw_path = entry.split(b"\t", 1)
            mode, oid, _stage = meta.decode("ascii").split()
            path = os.fsdecode(raw_path)
            if self.check_path(path) and mode != "160000":
                self.check(path, git("cat-file", "blob", oid))

    def scan_history(self, revs: list[str], excludes: list[str]) -> None:
        cmd = ["rev-list", *revs]
        if excludes:
            cmd.extend(["--not", *excludes])
        # rev-list --objects lists a blob only once. Inspect each changed path
        # so a rename or a second name for the same blob cannot evade policy.
        seen: set[tuple[str, str]] = set()
        for oid in git(*cmd).decode("ascii").splitlines():
            raw_commit = git("cat-file", "commit", oid)
            sanitized_commit = DEPENDABOT_SIGNOFF.sub(b"", GITHUB_COMMITTER.sub(b"", raw_commit))
            self.check(f"commit:{oid[:12]}", sanitized_commit)
            raw = git("diff-tree", "--root", "-m", "-r", "--raw", "--no-commit-id",
                      "--no-renames", "--diff-filter=AMT", "-z", oid)
            fields = iter(raw.split(b"\0"))
            for meta in fields:
                if not meta:
                    continue
                path = os.fsdecode(next(fields))
                _, mode, _, blob, _ = meta.decode("ascii").split()
                if (path, blob) in seen:
                    continue
                seen.add((path, blob))
                if self.check_path(path) and mode != "160000":
                    self.check(path, git("cat-file", "blob", blob))

    def emit(self) -> int:
        if not self.errors:
            return 0
        for path, rule, line in sorted(self.errors):
            if self.show_paths:
                loc = f"{path}:{line}" if line > 0 else path
                print(f"BLOCKED by check-publication: {loc}: {rule}", file=sys.stderr)
            else:
                loc = f"line {line}: " if line > 0 else ""
                print(f"BLOCKED by check-publication: {loc}{rule}", file=sys.stderr)
        return 1


def run_self_test() -> int:
    a = Audit(show_paths=True)
    # 1. Real catches
    a.check("notes.md", ("token=" + "sk-" + "real12345678901234567890").encode())
    a.check("key.txt", ("-----BEGIN " + "OPENSSH PRIVATE KEY-----").encode())
    a.check("debug.txt", ("/Users/" + "alice/project/").encode())
    a.check("net.txt", ("host=192." + "168.1.50").encode())
    a.check("mail.txt", ("dev" + "@company.org").encode())
    a.check_path(".env.local")
    a.check_path("creds.pem")
    expected_rules = {
        ("notes.md", "access-token", 1),
        ("key.txt", "private-key", 1),
        ("debug.txt", "local-path", 1),
        ("net.txt", "private-ipv4", 1),
        ("mail.txt", "email", 1),
        (".env.local", "blocked-artifact", 0),
        ("creds.pem", "blocked-artifact", 0),
    }
    assert a.errors == expected_rules, f"unexpected self-test errors: {a.errors}"

    for path in (".envrc", ".zprofile", ".dsh/.credentials.yaml", "src/ü/key.pem"):
        assert not a.check_path(path)
        assert (path, "blocked-artifact", 0) in a.errors

    # 2. Approved fixtures must pass cleanly
    b = Audit(show_paths=True)
    b.check_path(".env.example")
    b.check(
        "internal/filter/filter_test.go",
        (
            "/home/" + "user/work/\n"
            "https://user:" + "secretpass@" + "example.com\n"
            + ("-----BEGIN " + "RSA PRIVATE KEY-----\n")
            + ("sk-" + "abcdefghijklmnopqrstuvwxyz1234\n")
            + ("ghp_" + "123456789012345678901234\n")
        ).encode(),
    )
    b.check("docs/README.md", ("author@example.com\n127.0.0.1\n").encode())
    b.check(
        "commit:abcdef123456",
        DEPENDABOT_SIGNOFF.sub(b"", b"Signed-off-by: dependabot[bot] <support@" + b"github.com>\n"),
    )
    assert not b.errors, f"approved fixtures flagged: {b.errors}"

    # 3. Same token outside filter_test.go (or support email in regular files) must be caught
    c = Audit(show_paths=True)
    c.check("README.md", ("sk-" + "abcdefghijklmnopqrstuvwxyz1234").encode())
    c.check("notes.md", b"contact: support@" + b"github.com\n")
    assert ("README.md", "access-token", 1) in c.errors
    assert ("notes.md", "email", 1) in c.errors

    print("check-publication self-test: PASS (3/3)")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description="Scan Git index or history for privacy leaks.")
    parser.add_argument("--index", action="store_true", help="Scan staged files in the Git index.")
    parser.add_argument("--history", nargs="+", metavar="REV", help="Scan commits/blobs reachable from REV.")
    parser.add_argument("--exclude", action="append", default=[], metavar="REV", help="Exclude commits reachable from REV.")
    parser.add_argument("--show-paths", action="store_true", help="Include file paths in diagnostics.")
    parser.add_argument("--self-test", action="store_true", help="Run built-in self-tests.")
    args = parser.parse_args()

    if args.self_test:
        return run_self_test()

    if not args.index and not args.history:
        parser.error("specify --index, --history, or --self-test")

    audit = Audit(show_paths=args.show_paths)
    if args.index:
        audit.scan_index()
    if args.history:
        audit.scan_history(args.history, args.exclude)
    return audit.emit()


if __name__ == "__main__":
    raise SystemExit(main())

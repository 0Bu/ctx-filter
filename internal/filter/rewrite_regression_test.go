package filter

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRewriteTargetsCommandOnly(t *testing.T) {
	for _, cmd := range []string{`"git show"`, `echo "go test ./..."`, `printf '%s' pytest`, `git commit -m "go test"`, `ls ./scripts/check-local.sh`, `go test "unterminated`, `cd /work/ctx-filter/internal && pytest`, `CTX_FILTER_NO_REWRITE="1" go test`} {
		if _, changed := RewriteCommand(cmd, "/work/demo", "ctx"); changed {
			t.Errorf("unexpected rewrite of %q", cmd)
		}
	}
	for _, cmd := range []string{"python3 -m pytest -q", "bash scripts/check-local.sh", "go test ./...", "git show --stat -p HEAD", "git show HEAD -- --stat", "git show --oneline HEAD"} {
		got, changed := RewriteCommand(cmd, "/work/Projects/ctx-filter-extra", "/opt/my tools/ctx")
		if !changed || got != "'/opt/my tools/ctx' run "+cmd {
			t.Errorf("rewrite %q: %q", cmd, got)
		}
	}
}

func TestHookRespectsWorkdirAndOtherToolInputs(t *testing.T) {
	var out, stderr bytes.Buffer
	for _, tc := range []struct {
		dir     string
		changed bool
	}{{"/work/ctx-filter/internal", false}, {"/work/sample", true}} {
		out.Reset()
		payload := `{"cwd":"/work","tool_name":"Bash","tool_input":{"workdir":"` + tc.dir + `","command":"go test","timeout":1200,"description":"suite"}}`
		if RunHookCLI([]string{"claude", "--bin", "ctx"}, strings.NewReader(payload), &out, &stderr) != 0 {
			t.Fatal(stderr.String())
		}
		if !tc.changed {
			if strings.TrimSpace(out.String()) != "{}" {
				t.Errorf("rewrote inside own project: %s", out.String())
			}
			continue
		}
		var result struct {
			HookSpecificOutput struct {
				UpdatedInput struct {
					Command, Workdir, Description string
					Timeout                       int
				}
			}
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		input := result.HookSpecificOutput.UpdatedInput
		if input.Command != "ctx run go test" || input.Workdir != tc.dir || input.Description != "suite" || input.Timeout != 1200 {
			t.Errorf("lost input fields: %+v", input)
		}
	}
}

func TestAuditTeeSearchUsesCLIDefaults(t *testing.T) {
	for _, args := range [][]string{{"search", "error"}, {"search", "--max-matches", "3", "latest", "error"}, {"grep", "-i", "--", "-pattern"}} {
		events := []*teeEvent{{path: "older"}, {path: "newer"}}
		if markTeeOpenedBySearch(args, events) != 1 || !events[1].opened || markTeeOpenedBySearch(args, events) != 0 || events[0].opened {
			t.Errorf("wrong archive for %v", args)
		}
	}
}

func TestReadFileGuardFailsOpenOnFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if reason := EvaluateReadFileGuard(map[string]any{"Path": fifo}, dir, "ctx"); reason != "" {
		t.Fatalf("expected FIFO to fail open, got %q", reason)
	}
}

func TestRewriteCommandChainsAndEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		cwd  string
		want string
		ok   bool
	}{
		{
			name: "multi && chain with heavy scripts",
			cmd:  "cd /repo && ./scripts/check-local.sh && ./scripts/ci-build-all.sh && git status -sb",
			cwd:  "/tmp",
			want: "cd /repo && ctx run ./scripts/check-local.sh && ctx run ./scripts/ci-build-all.sh && git status -sb",
			ok:   true,
		},
		{
			name: "semicolon chain with trailing semicolon",
			cmd:  "echo start; make check; ./scripts/repo-lint.sh;",
			cwd:  "/tmp/demo",
			want: "echo start; ctx run make check; ctx run ./scripts/repo-lint.sh;",
			ok:   true,
		},
		{
			name: "chain preserves piped segment untouched",
			cmd:  "cd /repo && ./scripts/check-local.sh && ./scripts/run-sanitizer-tests.sh | tail -n 20",
			cwd:  "/tmp",
			want: "cd /repo && ctx run ./scripts/check-local.sh && ./scripts/run-sanitizer-tests.sh | tail -n 20",
			ok:   true,
		},
		{
			name: "chain preserves redirected segment untouched",
			cmd:  "git status && ./scripts/check-local.sh > out.log && make check",
			cwd:  "/tmp/demo",
			want: "git status && ./scripts/check-local.sh > out.log && ctx run make check",
			ok:   true,
		},
		{
			name: "chain strips trailing 2>&1 on heavy segment only",
			cmd:  "echo hi 2>&1 && make check 2>&1 && echo done",
			cwd:  "/tmp/demo",
			want: "echo hi 2>&1 && ctx run make check && echo done",
			ok:   true,
		},
		{
			name: "cd before || allowed",
			cmd:  "cd /repo && make check || echo failed",
			cwd:  "/tmp",
			want: "cd /repo && ctx run make check || echo failed",
			ok:   true,
		},
		{
			name: "already wrapped segment skipped while heavy sibling rewritten",
			cmd:  "ctx run pytest -q && make -j check",
			cwd:  "/tmp/demo",
			want: "ctx run pytest -q && ctx run make -j check",
			ok:   true,
		},
		{
			name: "quoted separators stay intact",
			cmd:  `echo "a && b; c" && make -j 4 check`,
			cwd:  "/tmp/demo",
			want: `echo "a && b; c" && ctx run make -j 4 check`,
			ok:   true,
		},
		{
			name: "env opt-out skipped",
			cmd:  "env CTX_FILTER_NO_REWRITE=1 make check",
			cwd:  "/tmp/demo",
			want: "env CTX_FILTER_NO_REWRITE=1 make check",
			ok:   false,
		},
		{
			name: "cd after || fails closed",
			cmd:  "true || cd /repo && make check",
			cwd:  "/tmp",
			want: "true || cd /repo && make check",
			ok:   false,
		},
		{
			name: "non-simple cd in chain fails closed",
			cmd:  `cd "$DIR" && make check && echo done`,
			cwd:  "/tmp",
			want: `cd "$DIR" && make check && echo done`,
			ok:   false,
		},
		{
			name: "cd in pipeline fails closed",
			cmd:  "true | cd /repo && make check",
			cwd:  "/tmp",
			want: "true | cd /repo && make check",
			ok:   false,
		},
		{
			name: "export CTX_FILTER_NO_REWRITE fails closed",
			cmd:  "export CTX_FILTER_NO_REWRITE=1 && make check",
			cwd:  "/tmp/demo",
			want: "export CTX_FILTER_NO_REWRITE=1 && make check",
			ok:   false,
		},
		{
			name: "guarded git push anywhere in chain fails closed",
			cmd:  "make check && git push origin main",
			cwd:  "/tmp/demo",
			want: "make check && git push origin main",
			ok:   false,
		},
		{
			name: "signing hint anywhere in chain fails closed",
			cmd:  "make check && echo key.pem",
			cwd:  "/tmp/demo",
			want: "make check && echo key.pem",
			ok:   false,
		},
		{
			name: "compound if/then/fi fails closed",
			cmd:  "if make check; then echo ok; fi",
			cwd:  "/tmp/demo",
			want: "if make check; then echo ok; fi",
			ok:   false,
		},
		{
			name: "brace group fails closed",
			cmd:  "{ make check; echo ok; }",
			cwd:  "/tmp/demo",
			want: "{ make check; echo ok; }",
			ok:   false,
		},
		{
			name: "subshell fails closed",
			cmd:  "(cd /repo && make check) && echo ok",
			cwd:  "/tmp",
			want: "(cd /repo && make check) && echo ok",
			ok:   false,
		},
		{
			name: "background operator fails closed",
			cmd:  "make check & echo started",
			cwd:  "/tmp/demo",
			want: "make check & echo started",
			ok:   false,
		},
		{
			name: "mixed &> redirect fails closed",
			cmd:  "echo hi &> /dev/null && make check",
			cwd:  "/tmp/demo",
			want: "echo hi &> /dev/null && make check",
			ok:   false,
		},
		{
			name: "cd into relative ctx-filter fails closed",
			cmd:  "cd ctx-filter && make check && echo done",
			cwd:  "/tmp/Projects",
			want: "cd ctx-filter && make check && echo done",
			ok:   false,
		},
		{
			name: "bash -n syntax check not rewritten",
			cmd:  "bash -n scripts/check-local.sh && echo ok",
			cwd:  "/tmp/demo",
			want: "bash -n scripts/check-local.sh && echo ok",
			ok:   false,
		},
		{
			name: "make dry-run not rewritten",
			cmd:  "make -n check && make --question check",
			cwd:  "/tmp/demo",
			want: "make -n check && make --question check",
			ok:   false,
		},
		{
			name: "json stream inside chain left untouched",
			cmd:  "go test -json ./... && echo done",
			cwd:  "/tmp/demo",
			want: "go test -json ./... && echo done",
			ok:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := RewriteCommand(tc.cmd, tc.cwd, "ctx")
			if changed != tc.ok || got != tc.want {
				t.Fatalf("RewriteCommand(%q, %q) = (%q, %v), want (%q, %v)", tc.cmd, tc.cwd, got, changed, tc.want, tc.ok)
			}
		})
	}
}

func TestMatchHeavyEdgeCasesBashNoExecAndMakeFlags(t *testing.T) {
	nonHeavy := []string{
		"bash -n scripts/check-local.sh",
		"sh -en scripts/check-local.sh",
		"bash --noexec scripts/check-local.sh",
		"make -n check",
		"make -rn check",
		"make -q check",
		"make --dry-run check",
		"make --just-print check",
		"make --question check",
		"make check -n",
	}
	for _, cmd := range nonHeavy {
		if got := detectUnwrappedHeavyPattern(cmd); got != "" {
			t.Errorf("detectUnwrappedHeavyPattern(%q) = %q, want empty", cmd, got)
		}
	}

	heavy := []struct {
		cmd  string
		want string
	}{
		{"bash -o nounset scripts/check-local.sh", "check-local.sh"},
		{"bash -onounset scripts/check-local.sh", "check-local.sh"},
		{"bash +n scripts/check-local.sh", "check-local.sh"},
		{"make -j check", "make check"},
		{"make -j 4 check", "make check"},
		{"make -C n check", "make check"},
		{"make -Cn check", "make check"},
		{"make -l 2.5 check", "make check"},
	}
	for _, tc := range heavy {
		if got := detectUnwrappedHeavyPattern(tc.cmd); got != tc.want {
			t.Errorf("detectUnwrappedHeavyPattern(%q) = %q, want %q", tc.cmd, got, tc.want)
		}
	}
}

func TestAgentAuditPartialChainHookRewrite(t *testing.T) {
	setupIsolatedFilterEnv(t)
	hooksPath := filepath.Join(HomeDir(), ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	hooksJSON := `{
		"ctx-rewrite": {
			"PreToolUse": [{
				"matcher": "run_command|read_file",
				"hooks": [{"type": "command", "command": "/usr/local/bin/ctx hook pre-tool"}]
			}]
		}
	}`
	if err := os.WriteFile(hooksPath, []byte(hooksJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	lines := []string{
		func() string {
			b, _ := json.Marshal(map[string]any{
				"type":       "PLANNER_RESPONSE",
				"created_at": now,
				"tool_calls": []map[string]any{
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ./scripts/check-local.sh && ./scripts/run-sanitizer-tests.sh | tail -n 20")}},
				},
			})
			return string(b)
		}(),
		func() string {
			b, _ := json.Marshal(map[string]any{
				"type":       "GENERIC",
				"created_at": now,
				"content":    "Command exited with code 0.\nok\n[ctx: openai/gpt-6-luna | Saved: 100 Tok]",
			})
			return string(b)
		}(),
	}
	dir := filepath.Join(TranscriptsDir(), "conv-partial-chain", ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	au := BuildAgentUsageAudit(24)
	if au.FilterByMode["run"] != 1 {
		t.Fatalf("expected 1 hook-rewritten run call, got %+v", au.FilterByMode)
	}
	if au.UnwrappedHeavyCommands != 1 || len(au.UnwrappedHeavyPatterns) != 1 || au.UnwrappedHeavyPatterns[0].Pattern != "run-sanitizer-tests" {
		t.Fatalf("expected 1 unwrapped run-sanitizer-tests, got %d (%+v)", au.UnwrappedHeavyCommands, au.UnwrappedHeavyPatterns)
	}
}

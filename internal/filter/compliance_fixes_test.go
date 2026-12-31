package filter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDetectUnwrappedHeavyPatternCommandPosition(t *testing.T) {
	// False positives: heavy names appearing only as arguments, grep patterns, flags, or inline python -c.
	nonHeavy := []string{
		"git log -- scripts/check-local.sh",
		"git diff -- scripts/ci-build-all.sh",
		`grep -rn "git show" internal/`,
		`rg -n "pytest" .`,
		`python3 -c 'print("nm foo")'`,
		`gh pr comment --body "run local-ci.sh"`,
		"command -v pytest",
		"git show -s --format=%s HEAD",
		"git show --no-patch --pretty=%H HEAD",
		"gh run view 12345 --json status,conclusion",
		"echo hello",
	}
	for _, cmd := range nonHeavy {
		if got := detectUnwrappedHeavyPattern(cmd); got != "" {
			t.Fatalf("expected %q NOT to match heavy pattern, got %q", cmd, got)
		}
	}

	// Heredoc body mentioning heavy commands MUST NOT produce fake command segments.
	heredocCmd := "python3 - <<'PY'\nnm build/app.elf\ngit show HEAD\npytest -q\nPY"
	for _, seg := range splitCommandLists(heredocCmd) {
		if got := detectUnwrappedHeavyPattern(seg); got != "" {
			t.Fatalf("expected heredoc segment %q NOT to match heavy pattern, got %q", seg, got)
		}
	}

	// True positives at command position (direct, launcher-wrapped, interpreter, cross-tool).
	heavy := []struct {
		cmd  string
		want string
	}{
		{"./scripts/check-local.sh", "check-local.sh"},
		{"bash scripts/matter-docker.sh", "matter-docker.sh"},
		{"python3 -m pytest -q", "pytest"},
		{"nm build/app.elf", "nm"},
		{"xtensa-esp32s3-elf-nm build/app.elf", "nm"},
		{"xtensa-esp32s3-elf-objdump -d build/app.elf", "objdump"},
		{"git -C /repo show HEAD", "git show"},
		{"git show --format=%s HEAD", "git show"},
		{"make -C /repo check", "make check"},
		{"env FOO=1 go test ./...", "go test"},
		{"timeout 30 uv run pytest -q", "pytest"},
	}
	for _, tc := range heavy {
		if got := detectUnwrappedHeavyPattern(tc.cmd); got != tc.want {
			t.Fatalf("detectUnwrappedHeavyPattern(%q) = %q, want %q", tc.cmd, got, tc.want)
		}
	}
}

func TestRewriteCommandTrailingMergeStderr(t *testing.T) {
	cases := []struct {
		name     string
		cmd      string
		want     string
		wantChgd bool
	}{
		{"direct 2>&1", "./scripts/check-local.sh 2>&1", "ctx run ./scripts/check-local.sh", true},
		{"cd and 2>&1", "cd /repo && pytest -q 2>&1", "cd /repo && ctx run pytest -q", true},
		{"non-heavy 2>&1 unchanged", "echo hi 2>&1", "echo hi 2>&1", false},
		{"quoted 2>&1 unchanged", `echo "check-local.sh 2>&1"`, `echo "check-local.sh 2>&1"`, false},
		{"redirect unchanged", "./scripts/check-local.sh > out.log", "./scripts/check-local.sh > out.log", false},
		{"pipe after 2>&1 unchanged", "./scripts/check-local.sh 2>&1 | tail -n 20", "./scripts/check-local.sh 2>&1 | tail -n 20", false},
		{"git show metadata 2>&1 unchanged", "git show -s --format=%s HEAD 2>&1", "git show -s --format=%s HEAD 2>&1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, chgd := RewriteCommand(tc.cmd, "/tmp/proj", "ctx")
			if chgd != tc.wantChgd || got != tc.want {
				t.Fatalf("RewriteCommand(%q) = (%q, %v), want (%q, %v)", tc.cmd, got, chgd, tc.want, tc.wantChgd)
			}
		})
	}
}

func TestRunHookCLIReadFileGuard(t *testing.T) {
	tmpDir := t.TempDir()
	projDir := filepath.Join(tmpDir, "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	makeLines := func(n int) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		return b.String()
	}

	bigGo := filepath.Join(projDir, "big.go")
	smallGo := filepath.Join(projDir, "small.go")
	bigLog := filepath.Join(projDir, "build.log")
	budgetsFile := filepath.Join(projDir, "budgets.json")
	teeDir := filepath.Join(tmpDir, "tee")
	if err := os.MkdirAll(teeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	teeLog := filepath.Join(teeDir, "20261212-0001-check-local_sh.log")
	skillFile := filepath.Join(projDir, "SKILL.md")
	envFile := filepath.Join(projDir, ".env")
	binFile := filepath.Join(projDir, "blob.dat")
	brainDir := filepath.Join(tmpDir, ".gemini", "antigravity", "brain", "conv-1")
	if err := os.MkdirAll(brainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	brainMD := filepath.Join(brainDir, "walkthrough.md")

	if err := os.WriteFile(bigGo, []byte(makeLines(350)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(smallGo, []byte(makeLines(120)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bigLog, []byte(makeLines(250)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(budgetsFile, []byte(makeLines(240)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(teeLog, []byte(makeLines(250)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillFile, []byte(makeLines(450)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envFile, []byte(makeLines(350)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binFile, append([]byte{0x7f, 'E', 'L', 'F', 0x00}, []byte(makeLines(400))...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brainMD, []byte(makeLines(450)), 0o644); err != nil {
		t.Fatal(err)
	}

	callHook := func(format string, payload map[string]any) map[string]any {
		raw, _ := json.Marshal(payload)
		var out, errBuf bytes.Buffer
		rc := RunHookCLI([]string{format, "--bin", "ctx"}, bytes.NewReader(raw), &out, &errBuf)
		if rc != 0 {
			t.Fatalf("RunHookCLI(%s) rc=%d stderr=%q", format, rc, errBuf.String())
		}
		var parsed map[string]any
		if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
			t.Fatalf("invalid JSON %q: %v", out.String(), err)
		}
		return parsed
	}

	// 1. Unbounded large .go -> deny mentioning ctx map / ctx read (Antigravity)
	resp := callHook("pre-tool", map[string]any{
		"cwd": projDir,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": bigGo},
		},
	})
	if resp["decision"] != "deny" || !strings.Contains(fmt.Sprint(resp["reason"]), "ctx map") {
		t.Fatalf("expected deny with ctx map hint for big.go, got %+v", resp)
	}

	// 2. Bounded .go (StartLine: 1, EndLine: 150) -> allow
	resp = callHook("pre-tool", map[string]any{
		"cwd": projDir,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": bigGo, "StartLine": 1, "EndLine": 150},
		},
	})
	if resp["decision"] != "allow" {
		t.Fatalf("expected allow for bounded big.go, got %+v", resp)
	}

	// 3. Small .go unbounded -> allow
	resp = callHook("pre-tool", map[string]any{
		"cwd": projDir,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": smallGo},
		},
	})
	if resp["decision"] != "allow" {
		t.Fatalf("expected allow for small.go, got %+v", resp)
	}

	// 4. Claude format: unbounded .log (>200) -> deny; budgets.json (>200) -> deny
	cResp := callHook("claude", map[string]any{
		"cwd":        projDir,
		"tool_name":  "Read",
		"tool_input": map[string]any{"file_path": bigLog},
	})
	hso, _ := cResp["hookSpecificOutput"].(map[string]any)
	if hso == nil || hso["permissionDecision"] != "deny" || !strings.Contains(fmt.Sprint(hso["permissionDecisionReason"]), "ctx read") {
		t.Fatalf("expected Claude deny for build.log, got %+v", cResp)
	}

	resp = callHook("pre-tool", map[string]any{
		"cwd": projDir,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": budgetsFile},
		},
	})
	if resp["decision"] != "deny" {
		t.Fatalf("expected deny for unbounded budgets.json (>200), got %+v", resp)
	}

	// 5. Tee log unbounded -> deny with tee search hint; bounded -> allow
	resp = callHook("pre-tool", map[string]any{
		"cwd": projDir,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": teeLog},
		},
	})
	if resp["decision"] != "deny" || !strings.Contains(fmt.Sprint(resp["reason"]), "tee search") {
		t.Fatalf("expected deny with tee search hint for teeLog, got %+v", resp)
	}
	resp = callHook("pre-tool", map[string]any{
		"cwd": projDir,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": teeLog, "StartLine": 1, "EndLine": 120},
		},
	})
	if resp["decision"] != "allow" {
		t.Fatalf("expected allow for bounded teeLog, got %+v", resp)
	}

	// 6. Excluded files / binary / self-repo / opt-out -> allow
	for _, allowPath := range []string{skillFile, envFile, binFile, brainMD} {
		resp = callHook("pre-tool", map[string]any{
			"cwd": projDir,
			"toolCall": map[string]any{
				"name": "read_file",
				"args": map[string]any{"Path": allowPath},
			},
		})
		if resp["decision"] != "allow" {
			t.Fatalf("expected allow for excluded/sensitive/binary %s, got %+v", allowPath, resp)
		}
	}
	resp = callHook("pre-tool", map[string]any{
		"cwd": "/tmp/Projects/ctx-filter",
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": bigGo},
		},
	})
	if resp["decision"] != "allow" {
		t.Fatalf("expected allow inside self-repo ctx-filter, got %+v", resp)
	}

	t.Setenv("CTX_FILTER_NO_READ_GUARD", "1")
	resp = callHook("pre-tool", map[string]any{
		"cwd": projDir,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": bigGo},
		},
	})
	if resp["decision"] != "allow" {
		t.Fatalf("expected allow with CTX_FILTER_NO_READ_GUARD=1, got %+v", resp)
	}
}

func TestAgentUsageAuditPrecisionFixes(t *testing.T) {
	tmpRoot := t.TempDir()
	tRoot := filepath.Join(tmpRoot, "brain")
	t.Setenv("CTX_FILTER_TRANSCRIPTS_DIR", tRoot)
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	makeLine := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}

	// Session 1: sandbox retry, diff-args same-slug rerun, identical rerun, hook-rewritten command, heredoc, budgets.json
	conv1 := filepath.Join(tRoot, "conv-precision-1", ".system_generated", "logs")
	if err := os.MkdirAll(conv1, 0o755); err != nil {
		t.Fatal(err)
	}
	lines1 := []string{
		// Hook-rewritten heavy command (CommandLine has no `ctx`, GENERIC output has [ctx: ...])
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("./scripts/check-local.sh")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\n[ctx: openai/gpt-6-luna (std/none) | 2.1s | Roh: 10,000 -> Filter: 100 Tok | Gespart: 9,900 Tok (99.0%) | Cost: $0.0010]",
		}),
		// Sandbox escalation retry on same command -> MUST NOT count as TeeIgnoredReruns
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"BypassSandbox": false, "CommandLine": quoteArg("ctx run gh api /repos/o/r/pulls")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/10-gh_api.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"BypassSandbox": true, "CommandLine": quoteArg("ctx run gh api /repos/o/r/pulls")}},
			},
		}),
		// Different args with same 2-token slug (`gh api`) -> MUST NOT count as TeeIgnoredReruns
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run gh api /repos/o/r/issues/1")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/11-gh_api.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run gh api /repos/o/r/issues/2")}},
			},
		}),
		// Identical command rerun without opening tee or editing -> MUST count 1 TeeIgnoredReruns
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q tests/a.py")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/12-pytest_-q.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q tests/a.py")}},
			},
		}),
		// Multiline heredoc mentioning `nm` & `git show` -> 0 UnwrappedHeavyCommands
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("python3 - <<'PY'\nnm build/app.elf\ngit show HEAD\nPY")}},
			},
		}),
		// budgets.json > 200 lines -> counted in LargeReadFileCalls
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/repo/budgets.json")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Created At: 2026-12-12T10:00:00Z\nCompleted At: 2026-12-12T10:00:01Z\nShowing lines 1-220 of 220",
		}),
	}
	if err := os.WriteFile(filepath.Join(conv1, "transcript.jsonl"), []byte(strings.Join(lines1, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Session 2: Self-repo session (only touches /Projects/ctx-filter files, run_command has no Cwd) -> 0 UnwrappedHeavyCommands
	conv2 := filepath.Join(tRoot, "conv-self-repo", ".system_generated", "logs")
	if err := os.MkdirAll(conv2, 0o755); err != nil {
		t.Fatal(err)
	}
	lines2 := []string{
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/Projects/ctx-filter/internal/filter/cli.go")}},
			},
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("./scripts/check-local.sh")}},
			},
		}),
	}
	if err := os.WriteFile(filepath.Join(conv2, "transcript.jsonl"), []byte(strings.Join(lines2, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	au := BuildAgentUsageAudit(24)
	if au.UnwrappedHeavyCommands != 0 {
		t.Fatalf("expected 0 UnwrappedHeavyCommands (hook-rewritten + heredoc + self-repo excluded), got %d (%+v)", au.UnwrappedHeavyCommands, au.UnwrappedHeavyPatterns)
	}
	if au.FilterByMode["run"] != 7 {
		t.Fatalf("expected 7 ctx run counts (6 explicit + 1 hook-rewritten), got %+v", au.FilterByMode)
	}
	if au.TeeEmitted != 3 || au.TeeIgnoredReruns != 1 {
		t.Fatalf("expected TeeEmitted=3 and TeeIgnoredReruns=1 (only identical non-sandbox rerun), got emitted=%d ignored=%d", au.TeeEmitted, au.TeeIgnoredReruns)
	}
	if au.LargeReadFileCalls != 1 {
		t.Fatalf("expected LargeReadFileCalls=1 for budgets.json (>200 lines), got %d (%+v)", au.LargeReadFileCalls, au.LargeReadCategories)
	}
}

func TestPrestripKconfigAndContainerDiagnostics(t *testing.T) {
	lines := []string{
		`-- Component directory /opt/espressif/esp-idf/components/esp_blockdev does not contain a CMakeLists.txt file. No component will be added`,
		`[1/3] Building before git`,
		`[2/3] Building before git`,
		`-- git rev-parse returned 'fatal: detected dubious ownership in repository at '/opt/espressif/esp-idf'`,
		`To add an exception for this directory, call:`,
		``,
		`	git config --global --add safe.directory /opt/espressif/esp-idf'`,
		`fatal: detected dubious ownership in repository at '/opt/espressif/esp-idf'`,
		`To add an exception for this directory, call:`,
		``,
		`	git config --global --add safe.directory /opt/espressif/esp-idf`,
		`-- git rev-parse returned 'fatal: not a git repository (or any parent up to mount point /)` + ``,
		`Stopping at filesystem boundary (GIT_DISCOVERY_ACROSS_FILESYSTEM not set).`,
		`warning: default on the choice symbol SEC_CERT_DAC_PROVIDER (defined at /opt/espressif/esp-matter/Kconfig:903) will have no effect`,
		`warning: the choice symbol SEC_CERT_DAC_PROVIDER (defined at /opt/espressif/esp-matter/Kconfig:903) is defined with a prompt outside the choice`,
		`info: INFO: Symbol SEC_CERT_DAC_PROVIDER defined in multiple locations (see below). Please check if this is a correct behavior or a random name match:`,
		`    /opt/espressif/esp-matter/connectedhomeip/Kconfig:903`,
		`    /opt/espressif/esp-matter/components/esp_matter/Kconfig:48`,
		`[1/100] Building C object foo.c.obj`,
		`[2/100] Building C object bar.c.obj`,
		`[3/100] Building C object baz.c.obj`,
		`[4/100] Building C object qux.c.obj`,
		`[5/100] Building C object quux.c.obj`,
		`main/app_main.cpp:42:10: error: undefined reference to 'foo'`,
		`fatal: real user repo failure in /workspace/repo`,
		`[6/100] Linking CXX executable app.elf`,
		`[7/100] Building C object a.c.obj`,
		`[8/100] Building C object b.c.obj`,
		`[9/100] Building C object c.c.obj`,
		`[10/100] Building C object d.c.obj`,
	}
	out := string(PrestripBuildLog([]byte(strings.Join(lines, "\n"))))
	for _, unwanted := range []string{
		"defined in multiple locations",
		"does not contain a CMakeLists.txt",
		"/opt/espressif/esp-matter/connectedhomeip/Kconfig:903",
	} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("expected noise %q stripped, got:\n%s", unwanted, out)
		}
	}
	for _, wanted := range []string{
		"dubious ownership in repository at '/opt/",
		"not a git repository",
		"GIT_DISCOVERY_ACROSS_FILESYSTEM",
		"safe.directory /opt/",
		"warning: default on the choice symbol SEC_CERT_DAC_PROVIDER",
		"warning: the choice symbol SEC_CERT_DAC_PROVIDER",
		"main/app_main.cpp:42:10: error: undefined reference to 'foo'",
		"fatal: real user repo failure in /workspace/repo",
	} {
		if !strings.Contains(out, wanted) {
			t.Fatalf("expected real signal %q preserved, got:\n%s", wanted, out)
		}
	}
}

func TestAuditSubagentAndReadParityFixes(t *testing.T) {
	tmpRoot := t.TempDir()
	tRoot := filepath.Join(tmpRoot, "brain")
	t.Setenv("CTX_FILTER_TRANSCRIPTS_DIR", tRoot)
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	makeLine := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}

	// Session 1: external repo -> test subagent exclusions + positive detections + read exemptions vs real large reads
	convExt := filepath.Join(tRoot, "conv-ext", ".system_generated", "logs")
	if err := os.MkdirAll(convExt, 0o755); err != nil {
		t.Fatal(err)
	}
	extLines := []string{
		// Excluded review/audit/safety/checker/crypto subagents even with TypeName="research" and Model="inherit" -> 0
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Heap Safety Reviewer"), "Model": quoteArg("inherit")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Vehicle Command Auditor"), "Model": quoteArg("inherit")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Doc Drift Checker"), "Model": quoteArg("inherit")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Crypto BLE Researcher"), "Model": quoteArg("inherit")}},
				// Pure research/survey/log subagents without flash -> 2
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Shard A Plan Researcher"), "Model": quoteArg("inherit")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Log Survey"), "Model": quoteArg("")}},
			},
		}),
		// Large read_file calls:
		// 1) brain/*.md -> exempt
		// 2) self-repo ctx-filter file -> exempt
		// 3) external repo .hpp (>300 lines) -> counted
		// 4) external output.txt (>200 lines) -> counted
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/.gemini/antigravity/brain/conv-ext/plan.md")}},
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/Projects/ctx-filter/internal/filter/cli.go")}},
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/Projects/other-repo/include/device.hpp")}},
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/Projects/other-repo/output.txt")}},
			},
		}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-420 of 420"}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-350 of 800"}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-397 of 397"}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-240 of 240"}),
	}
	if err := os.WriteFile(filepath.Join(convExt, "transcript.jsonl"), []byte(strings.Join(extLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Session 2: self-repo session reading its own .system_generated step output -> exempt
	convSelf := filepath.Join(tRoot, "conv-self", ".system_generated", "logs")
	if err := os.MkdirAll(convSelf, 0o755); err != nil {
		t.Fatal(err)
	}
	selfLines := []string{
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/Projects/ctx-filter/internal/filter/audit.go")}},
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/.gemini/antigravity/brain/conv-self/.system_generated/steps/1/output.txt")}},
			},
		}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-420 of 530"}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-243 of 243"}),
	}
	if err := os.WriteFile(filepath.Join(convSelf, "transcript.jsonl"), []byte(strings.Join(selfLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	au := BuildAgentUsageAudit(24)
	if au.ResearchNonFlashSub != 2 {
		t.Fatalf("expected ResearchNonFlashSub=2 (excluding review/audit/safety/checker/crypto), got %d", au.ResearchNonFlashSub)
	}
	if len(au.ResearchNonFlashCategories) != 2 ||
		au.ResearchNonFlashCategories[0].Count != 1 ||
		au.ResearchNonFlashCategories[1].Count != 1 {
		t.Fatalf("expected 2 anonymized research_non_flash_categories, got %+v", au.ResearchNonFlashCategories)
	}
	if au.LargeReadFileCalls != 2 {
		t.Fatalf("expected LargeReadFileCalls=2 (excluding ctx-filter, brain/*.md, self-repo step output), got %d (%+v)", au.LargeReadFileCalls, au.LargeReadCategories)
	}
}

func TestReadPromptBoundsAndCustomQuestion(t *testing.T) {
	setupIsolatedFilterEnv(t)
	if !strings.Contains(SystemPromptDE, "25-40 Zeilen") {
		t.Fatalf("expected SystemPromptDE to include 25-40 line cap for read")
	}
	if !strings.Contains(SystemPromptEN, "25-40 lines") {
		t.Fatalf("expected SystemPromptEN to include 25-40 line cap for read")
	}

	tmp := t.TempDir()
	bigFile := filepath.Join(tmp, "large.go")
	var sb strings.Builder
	sb.WriteString("package p\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&sb, "func Fn%d() int { return %d }\n", i, i)
	}
	if err := os.WriteFile(bigFile, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	_, defQ, passOK, err := BuildReadPayload([]string{bigFile}, MaxInputBytes)
	if err != nil || passOK {
		t.Fatalf("expected large file non-passthrough read, got passOK=%v err=%v", passOK, err)
	}
	if !strings.Contains(defQ, "25-40") {
		t.Fatalf("expected default read prompt to include 25-40 line bound, got %q", defQ)
	}

	custom := "Welche Funktion liefert 42?"
	_, gotQ, _, err := BuildReadPayload([]string{"-q", custom, bigFile}, MaxInputBytes)
	if err != nil || gotQ != custom {
		t.Fatalf("expected custom -q question preserved verbatim (%q), got %q (err=%v)", custom, gotQ, err)
	}
}

func TestAgentUsageAuditHookPassDirectAndInspectionPipes(t *testing.T) {
	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	makeLine := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}

	writeTranscript := func(t *testing.T, root, conv string, lines []string) {
		t.Helper()
		dir := filepath.Join(root, conv, ".system_generated", "logs")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("with active ctx-rewrite hook", func(t *testing.T) {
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

		lines := []string{
			// 1. Hook-rewritten pass-direct (no [ctx:] marker) -> credited as run, 0 unwrapped
			makeLine(map[string]any{
				"type": "PLANNER_RESPONSE",
				"tool_calls": []map[string]any{
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ./scripts/idf-docker.sh --elf")}},
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("git show HEAD")}},
				},
			}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\nok"}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\ncommit abc123"}),
			// 2. Background task with local-only ctx in Task Description -> credited as run
			makeLine(map[string]any{
				"type": "PLANNER_RESPONSE",
				"tool_calls": []map[string]any{
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ./scripts/idf-docker.sh --with-host-tests")}},
				},
			}),
			makeLine(map[string]any{
				"type":    "GENERIC",
				"content": "Tool is running as a background task with task id: t1\nTask Description: cd /repo && /home/user/.local/bin/ctx --local-only run ./scripts/idf-docker.sh --with-host-tests",
			}),
			// 3. Schedule Timer response MUST NOT consume pending run_command response
			makeLine(map[string]any{
				"type": "PLANNER_RESPONSE",
				"tool_calls": []map[string]any{
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("go test ./...")}},
				},
			}),
			makeLine(map[string]any{
				"type":    "GENERIC",
				"content": "Tool is running as a background task with task id: timer-1\nTask Description: Timer: 5m, Prompt: Watchdog for /ctx run go test",
			}),
			makeLine(map[string]any{
				"type":    "GENERIC",
				"content": "Command exited with code 0.\nok\n[ctx: openai/gpt-6-luna | Saved: 100 Tok]",
			}),
			// 4. Local extractor pipes on nm, objdump, and docker-wrapped objdump -> 0 unwrapped
			makeLine(map[string]any{
				"type": "PLANNER_RESPONSE",
				"tool_calls": []map[string]any{
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("nm build/app.elf | rg app_main")}},
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("xtensa-esp32s3-elf-objdump -d build/app.elf | head -n 30")}},
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ./scripts/idf-docker.sh xtensa-esp32s3-elf-objdump -d build/app.elf | grep -n foo")}},
				},
			}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\nok"}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\nok"}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\nok"}),
			// 5. Explicit opt-out (CTX_FILTER_NO_REWRITE=1) and arbitrary docker bash | tail -> 2 unwrapped
			makeLine(map[string]any{
				"type": "PLANNER_RESPONSE",
				"tool_calls": []map[string]any{
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && CTX_FILTER_NO_REWRITE=1 ./scripts/idf-docker.sh python3 -c 'print(1)'")}},
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ./scripts/idf-docker.sh bash -c 'idf.py build' | tail -n 20")}},
				},
			}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\n1"}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\ndone"}),
		}
		writeTranscript(t, TranscriptsDir(), "conv-hook-active", lines)

		au := BuildAgentUsageAudit(24)
		if au.UnwrappedHeavyCommands != 2 {
			t.Fatalf("expected 2 unwrapped heavy commands (NO_REWRITE opt-out + docker bash|tail), got %d (%+v)", au.UnwrappedHeavyCommands, au.UnwrappedHeavyPatterns)
		}
		if au.FilterByMode["run"] != 4 {
			t.Fatalf("expected 4 FilterByMode[run] (2 hook pass-direct + 1 local-only bg + 1 timer-safe ctx), got %+v", au.FilterByMode)
		}
	})

	t.Run("without active ctx-rewrite hook", func(t *testing.T) {
		setupIsolatedFilterEnv(t)
		lines := []string{
			makeLine(map[string]any{
				"type": "PLANNER_RESPONSE",
				"tool_calls": []map[string]any{
					{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ./scripts/idf-docker.sh --elf")}},
				},
			}),
			makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\nok"}),
		}
		writeTranscript(t, TranscriptsDir(), "conv-no-hook", lines)

		au := BuildAgentUsageAudit(24)
		if au.UnwrappedHeavyCommands != 1 {
			t.Fatalf("expected 1 unwrapped heavy command when hooks.json is absent, got %d (%+v)", au.UnwrappedHeavyCommands, au.UnwrappedHeavyPatterns)
		}
	})

	t.Run("disabled or mismatched hooks.json does not credit unwrapped runs", func(t *testing.T) {
		setupIsolatedFilterEnv(t)
		hooksPath := filepath.Join(HomeDir(), ".gemini", "config", "hooks.json")
		if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
			t.Fatal(err)
		}
		hooksJSON := `{
			"ctx-rewrite": {
				"PreToolUse": [
					{"matcher": "not_run_command", "hooks": [{"type": "command", "command": "/usr/local/bin/ctx hook pre-tool"}]},
					{"matcher": "run_command", "hooks": [{"type": "command", "command": "CTX_FILTER_NO_REWRITE=1 /usr/local/bin/ctx hook pre-tool"}]},
					{"matcher": "run_command", "hooks": [{"type": "command", "command": "/usr/local/bin/ctx --bin pre-tool stats"}]}
				]
			}
		}`
		if err := os.WriteFile(hooksPath, []byte(hooksJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		if hasActiveCtxRewriteHook() {
			t.Fatal("expected hasActiveCtxRewriteHook() == false for mismatched/disabled hook entries")
		}
	})
}

func TestAuditSubagentWordBoundariesAndCategories(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tRoot := TranscriptsDir()
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	makeLine := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}

	convDir := filepath.Join(tRoot, "conv-word-bounds", ".system_generated", "logs")
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				// Word-boundary false positives for "log" and specialized non-research types -> 0
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Syslog Domain Routing"), "Model": quoteArg("")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("browser"), "Role": quoteArg("Syslog Dashboard"), "Model": quoteArg("")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("browser"), "Role": quoteArg("Web Research"), "Model": quoteArg("")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("image-generator"), "Role": quoteArg("Diagram Survey"), "Model": quoteArg("")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Catalog Sync"), "Model": quoteArg("inherit")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Logic Tracer"), "Model": quoteArg("pro")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Dialog Handler"), "Model": quoteArg("")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Topology Mapper"), "Model": quoteArg("")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("security_redaction_reviewer"), "Role": quoteArg("Inspect Logs"), "Model": quoteArg("inherit")}},
				// Flash / flash_lite research subagents -> 0
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Codebase Researcher"), "Model": quoteArg("flash")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Log Survey"), "Model": quoteArg("flash_lite")}},
				// Substring-exclusion false negatives (table/quota/prefix/credit must NOT exclude) + real log/research hits -> 4
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Table SecretMarkerAlpha Survey"), "Model": quoteArg("inherit")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Quota Log Reader"), "Model": quoteArg("pro")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Prefix Researcher"), "Model": quoteArg("")}},
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("self"), "Role": quoteArg("Credit Research"), "Model": quoteArg("inherit")}},
			},
		}),
	}
	if err := os.WriteFile(filepath.Join(convDir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	au := BuildAgentUsageAudit(24)
	if au.SubagentInvocations != 15 {
		t.Fatalf("expected SubagentInvocations=15, got %d", au.SubagentInvocations)
	}
	if au.ResearchNonFlashSub != 4 {
		t.Fatalf("expected ResearchNonFlashSub=4, got %d (categories=%+v)", au.ResearchNonFlashSub, au.ResearchNonFlashCategories)
	}

	wantCats := map[string]int{
		"role:survey/type=self/model=inherit":   1,
		"role:log/type=self/model=pro":          1,
		"type:research/model=unset":             1,
		"role:research/type=self/model=inherit": 1,
	}
	gotCats := make(map[string]int)
	for _, cat := range au.ResearchNonFlashCategories {
		gotCats[cat.Pattern] = cat.Count
		if strings.Contains(cat.Pattern, "SecretMarkerAlpha") || strings.Contains(cat.Pattern, "Table") || strings.Contains(cat.Pattern, "Quota") || strings.Contains(cat.Pattern, "Prefix") || strings.Contains(cat.Pattern, "Credit") {
			t.Fatalf("raw role leaked into anonymized category: %q", cat.Pattern)
		}
	}
	if len(gotCats) != len(wantCats) {
		t.Fatalf("unexpected category count: got %+v, want %+v", gotCats, wantCats)
	}
	for k, wantV := range wantCats {
		if gotCats[k] != wantV {
			t.Fatalf("category %q count=%d, want %d (all=%+v)", k, gotCats[k], wantV, gotCats)
		}
	}
	for _, sig := range au.CoachingSignals {
		if strings.Contains(sig, "SecretMarkerAlpha") {
			t.Fatalf("raw role leaked into coaching signal: %q", sig)
		}
	}
}

func TestAgentUsageAuditFlushAndFalsePositiveFixes(t *testing.T) {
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

	tRoot := TranscriptsDir()
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	makeLine := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	writeTranscript := func(conv string, lines []string) {
		t.Helper()
		dir := filepath.Join(tRoot, conv, ".system_generated", "logs")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Session 1: hook-rewritten heavy commands flushed on PLANNER_RESPONSE and EOF without GENERIC response,
	// plus signing-key hint on unchained git show, formatter-based edit before rerun, and grep doc false positive.
	writeTranscript("conv-flush-and-fp", []string{
		// Hook-rewritten command left pending when next PLANNER_RESPONSE arrives -> must NOT count as unwrapped.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("git show HEAD")}},
			},
		}),
		// Signing-key hint command refused by rewrite.go -> must NOT count as unwrapped.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("git -C /repo show origin/main:scripts/sign-ota.sh")}},
			},
		}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\n#!/usr/bin/env bash"}),
		// Format check failure -> tee emitted -> clang-format -i via run_command -> rerun -> 0 ignored reruns.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ctx run scripts/run-format-check.sh")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/20-run-format-check_sh.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && /opt/homebrew/bin/clang-format -i main/app.cpp")}},
			},
		}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0."}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ctx run scripts/run-format-check.sh")}},
			},
		}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0.\nclang-format18: ok"}),
		// grep output quoting [ctx] FILTER NICHT VERFÜGBAR mid-line -> 0 FilterFailureEvents.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg(`grep -n -C 2 "Subagent-Tiering" /home/user/.gemini/config/AGENTS.md`)}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nCommand output:\n27-  6. **Single-Agent-Reparatur**: Wenn ctx fehlschlägt (`[ctx] FILTER NICHT VERFÜGBAR` / `[ctx: FILTER_FAILED]`), stoppen.",
		}),
		// Hook-rewritten command left pending at EOF -> must NOT count as unwrapped.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("cd /repo && ./scripts/check-local.sh")}},
			},
		}),
	})

	// Session 2: read-only diagnostic before tee rerun MUST still count TeeIgnoredReruns=1,
	// chained unwrapped heavy command left at flushPendingRuns MUST count UnwrappedHeavyCommands=1,
	// and real line-leading filter failure markers MUST still count.
	writeTranscript("conv-real-signals", []string{
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/21-pytest_q.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("which pytest && git status --short")}},
			},
		}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Command exited with code 0."}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\n[ctx: FILTER_FAILED — HTTP 500]",
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "[ctx] FILTER UNAVAILABLE (API error): timeout",
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "[ctx] No log file given and stdin is a terminal (PTY).",
		}),
		// Piped unwrapped heavy command left pending at EOF (hookRewritten=false) -> UnwrappedHeavyCommands=1.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("go test ./... | tail -n 20")}},
			},
		}),
	})

	au := BuildAgentUsageAudit(24)
	if au.UnwrappedHeavyCommands != 1 {
		t.Fatalf("expected UnwrappedHeavyCommands=1 (only unhooked chained go test at EOF), got %d (%+v)", au.UnwrappedHeavyCommands, au.UnwrappedHeavyPatterns)
	}
	if au.FilterByMode["run"] != 6 {
		t.Fatalf("expected 6 run calls (4 explicit + 2 flushed hook-rewritten), got %+v", au.FilterByMode)
	}
	if au.TeeIgnoredReruns != 1 {
		t.Fatalf("expected TeeIgnoredReruns=1 (clang-format -i exempted, read-only check still counted), got %d", au.TeeIgnoredReruns)
	}
	if au.FilterFailureEvents != 3 {
		t.Fatalf("expected FilterFailureEvents=3 (real markers only, grep doc excluded), got %d", au.FilterFailureEvents)
	}
}

func TestAgentAuditSensitiveReadAndTeeCoaching(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tRoot := TranscriptsDir()
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	makeLine := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}

	dir := filepath.Join(tRoot, "conv-sensitive-tee", ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		// Sensitive filename (>300 lines) -> exempted to match EvaluateReadFileGuard.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/work/repo/tools/helper-credentials.sh")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Showing lines 1-613 of 613",
		}),
		// Regular code file (>300 lines) -> MUST still count in LargeReadFileCalls.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/work/repo/tools/helper.sh")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Showing lines 1-350 of 350",
		}),
		// Two successful runs emitting tee logs that are neither opened nor re-run.
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run make check")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/10-make_check.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run git diff")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/11-git_diff.log]",
		}),
	}
	if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	au := BuildAgentUsageAudit(24)
	if au.LargeReadFileCalls != 1 {
		t.Fatalf("expected LargeReadFileCalls=1 (sensitive helper-credentials.sh exempted), got %d (%+v)", au.LargeReadFileCalls, au.LargeReadCategories)
	}
	if au.TeeEmitted != 2 || au.TeeOpenedByAgent != 0 || au.TeeIgnoredReruns != 0 {
		t.Fatalf("unexpected tee stats: emitted=%d opened=%d ignored=%d", au.TeeEmitted, au.TeeOpenedByAgent, au.TeeIgnoredReruns)
	}
	for _, sig := range au.CoachingSignals {
		if strings.Contains(sig, "Roh-Log") || strings.Contains(sig, "Raw-Log") {
			t.Fatalf("unexpected tee coaching signal with 0 ignored reruns: %q", sig)
		}
	}

	if sigs := buildCoachingSignals(AgentUsageAudit{TeeEmitted: 3, TeeOpenedByAgent: 0, TeeIgnoredReruns: 0}); len(sigs) != 0 {
		t.Fatalf("expected 0 coaching signals for unopened tee logs without reruns, got %+v", sigs)
	}
	sigs := buildCoachingSignals(AgentUsageAudit{TeeEmitted: 3, TeeOpenedByAgent: 0, TeeIgnoredReruns: 1})
	if len(sigs) != 1 || (!strings.Contains(sigs[0], "Raw-Log") && !strings.Contains(sigs[0], "Roh-Log")) {
		t.Fatalf("expected 1 tee coaching signal when TeeIgnoredReruns=1, got %+v", sigs)
	}
}

func TestAgentAuditPerLineCreatedAtCutoff(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tRoot := TranscriptsDir()
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	writeConv := func(name string, lines []any) {
		t.Helper()
		dir := filepath.Join(tRoot, name, ".system_generated", "logs")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		encoded := make([]string, 0, len(lines))
		for _, ln := range lines {
			b, err := json.Marshal(ln)
			if err != nil {
				t.Fatal(err)
			}
			encoded = append(encoded, string(b))
		}
		if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(strings.Join(encoded, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now().UTC()
	oldTS := now.Add(-40 * time.Hour).Format(time.RFC3339)
	straddleOldTS := now.Add(-24*time.Hour - 2*time.Minute).Format(time.RFC3339Nano)
	inWinTS := now.Add(-2 * time.Hour).Format(time.RFC3339)
	inWinOffsetTS := now.Add(-1 * time.Hour).In(time.FixedZone("CET", 3600)).Format(time.RFC3339)

	// 1. Multi-day session: old heavy/legacy/read/subagent/tee/failure lines excluded;
	//    in-window ctx run and missing-created_at line included.
	writeConv("conv-multiday", []any{
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("local-ci.sh && echo a && echo b")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": oldTS, "content": "Command exited with code 0."},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ai-filter run pytest -q")}},
			},
		},
		map[string]any{
			"type":       "GENERIC",
			"created_at": oldTS,
			"content":    "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/1-pytest.log]\n[ctx: FILTER_FAILED — HTTP 500]",
		},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/work/other-repo/big.go")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": oldTS, "content": "Showing lines 1-450 of 450"},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "invoke_subagent", "args": map[string]any{"TypeName": quoteArg("research"), "Role": quoteArg("Survey"), "Model": quoteArg("inherit")}},
			},
		},
		// In-window run (RFC3339 UTC).
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": inWinTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run local-ci.sh")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": inWinTS, "content": "Command exited with code 0."},
		// Missing created_at stays in-window for backwards compatibility.
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx map .")}},
			},
		},
	})

	// 2. Multi-day self-repo session: pre-cutoff read in ctx-filter keeps sessionInSelfRepo=true.
	writeConv("conv-self-multiday", []any{
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/work/ctx-filter/internal/filter/agent_audit.go")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": oldTS, "content": "Showing lines 1-40 of 100"},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": inWinOffsetTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("go test ./... && echo done")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": inWinOffsetTS, "content": "Command exited with code 0."},
	})

	// 3. Pre-cutoff tee opened in-window via `latest`: does not exceed TeeEmitted.
	writeConv("conv-tee-open-old", []any{
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run make check")}},
			},
		},
		map[string]any{
			"type":       "GENERIC",
			"created_at": oldTS,
			"content":    "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/10-make_check.log]",
		},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": inWinTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg(`ctx tee search latest "FAIL"`)}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": inWinTS, "content": "Command exited with code 0."},
	})

	// 4. Pre-cutoff tee followed 40h later by same command: no false TeeIgnoredReruns.
	writeConv("conv-tee-rerun-old", []any{
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run make lint")}},
			},
		},
		map[string]any{
			"type":       "GENERIC",
			"created_at": oldTS,
			"content":    "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/11-make_lint.log]",
		},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": inWinTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run make lint")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": inWinTS, "content": "Command exited with code 0."},
	})

	// 5. Cutoff-straddling run/read: call started before cutoff, result arrived in-window.
	writeConv("conv-straddle", []any{
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": straddleOldTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q")}},
			},
		},
		map[string]any{
			"type":       "GENERIC",
			"created_at": inWinTS,
			"content":    "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/12-pytest.log]\n[ctx: FILTER_FAILED — HTTP 500]",
		},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": inWinTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": inWinTS, "content": "Command exited with code 0."},
		// Pre-cutoff read_file whose response arrives in-window must not count or misalign pendingReads.
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": straddleOldTS,
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/work/other-repo/old.go")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": inWinTS, "content": "Showing lines 1-420 of 420"},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": inWinTS,
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/work/other-repo/build.log")}},
			},
		},
		map[string]any{"type": "GENERIC", "created_at": inWinTS, "content": "Showing lines 1-250 of 250"},
	})

	// 6. All lines strictly before cutoff (even with recent mtime): skipped from SessionsScanned.
	writeConv("conv-all-old", []any{
		map[string]any{"type": "USER_INPUT", "created_at": oldTS, "content": "old prompt"},
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("pytest -q")}},
			},
		},
	})

	// 7. Old tool calls + in-window USER_INPUT: session scanned, no filter/commands counted.
	writeConv("conv-user-only-inwin", []any{
		map[string]any{
			"type":       "PLANNER_RESPONSE",
			"created_at": oldTS,
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q")}},
			},
		},
		map[string]any{"type": "USER_INPUT", "created_at": inWinTS, "content": "follow-up"},
	})

	au := BuildAgentUsageAudit(24)
	if !au.Readable {
		t.Fatalf("expected readable audit, got unreadable=%q", au.UnreadablePath)
	}
	// Sessions: multiday, self-multiday, tee-open-old, tee-rerun-old, straddle, user-only-inwin (conv-all-old skipped).
	if au.SessionsScanned != 6 || au.SessionsUsingFilter != 4 {
		t.Fatalf("unexpected sessions: scanned=%d using=%d (want 6/4)", au.SessionsScanned, au.SessionsUsingFilter)
	}
	if au.TotalRunCommands != 6 {
		t.Fatalf("expected TotalRunCommands=6 (2 multiday + 1 self + 1 tee-open + 1 tee-rerun + 1 straddle), got %d", au.TotalRunCommands)
	}
	if au.FilterInvocations != 5 || au.FilterByMode["run"] != 3 || au.FilterByMode["map"] != 1 || au.FilterByMode["tee"] != 1 {
		t.Fatalf("unexpected filter counts: total=%d modes=%+v", au.FilterInvocations, au.FilterByMode)
	}
	if au.UnwrappedHeavyCommands != 0 || au.LegacyNameCalls != 0 || au.SubagentInvocations != 0 || au.ResearchNonFlashSub != 0 {
		t.Fatalf("pre-cutoff events leaked into audit: %+v", au)
	}
	if au.TotalReadFileCalls != 1 || au.LargeReadFileCalls != 1 {
		t.Fatalf("expected TotalReadFileCalls=1 LargeReadFileCalls=1, got total=%d large=%d cats=%+v", au.TotalReadFileCalls, au.LargeReadFileCalls, au.LargeReadCategories)
	}
	if len(au.LargeReadCategories) != 1 || !strings.Contains(au.LargeReadCategories[0].Pattern, "log") {
		t.Fatalf("expected pendingReads to stay aligned with build.log, got %+v", au.LargeReadCategories)
	}
	if au.TeeEmitted != 1 || au.TeeOpenedByAgent != 0 || au.TeeIgnoredReruns != 1 {
		t.Fatalf("unexpected tee counts: emitted=%d opened=%d ignored=%d (want 1/0/1)", au.TeeEmitted, au.TeeOpenedByAgent, au.TeeIgnoredReruns)
	}
	if au.FilterFailureEvents != 1 {
		t.Fatalf("expected FilterFailureEvents=1 (in-window straddle only), got %d", au.FilterFailureEvents)
	}
}

func TestAgentAuditManageTaskAndTeeAttribution(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tRoot := TranscriptsDir()
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	writeConv := func(name string, lines []any) {
		t.Helper()
		dir := filepath.Join(tRoot, name, ".system_generated", "logs")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		encoded := make([]string, 0, len(lines))
		for _, ln := range lines {
			b, err := json.Marshal(ln)
			if err != nil {
				t.Fatal(err)
			}
			encoded = append(encoded, string(b))
		}
		if err := os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(strings.Join(encoded, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Untracked manage_task status output carrying [Roh-Log: ...] after an unrelated
	//    heavy command must NOT attribute the tee to that command or trigger TeeIgnoredReruns,
	//    must deduplicate repeated polls, and must NOT double-count FilterFailureEvents or FilterInvocations.
	writeConv("conv-manage-task-untracked", []any{
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("make check")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "manage_task", "args": map[string]any{"Action": quoteArg("status"), "TaskId": quoteArg("bg-unknown")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Created At: 2026-12-31T04:06:50Z\nCompleted At: 2026-12-31T04:06:50Z\nTask: bg-unknown\nCommand exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/20261231-040650-001-bash_-ec.log]\n[ctx: FILTER_FAILED — HTTP 500]",
		},
		// Repeated status poll for the exact same task/path must not inflate TeeEmitted.
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "manage_task", "args": map[string]any{"Action": quoteArg("status"), "TaskId": quoteArg("bg-unknown")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Task: bg-unknown\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/20261231-040650-001-bash_-ec.log]",
		},
		// Re-running the unrelated command must NOT be flagged as TeeIgnoredReruns.
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("make check")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
	})

	// 2. Tracked background task polled in parallel with a foreground run_command:
	//    - manage_task response must NOT consume pendingRuns for the sibling run_command
	//    - tee path is attributed to the background task (not the sibling), so re-running
	//      the sibling is clean while re-running the actual background command counts as ignored.
	writeConv("conv-manage-task-tracked", []any{
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q tests/bg.py")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Tool is running as a background task with task id: bg-1\nTask Description: ctx run pytest -q tests/bg.py",
		},
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "manage_task", "args": map[string]any{"Action": quoteArg("status"), "TaskId": quoteArg("bg-1")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("make lint")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Task: bg-1\nCommand exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/20261231-040700-002-pytest_-q.log]",
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
		// Re-running unrelated sibling make lint must NOT count as TeeIgnoredReruns.
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("make lint")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
		// Re-running the tracked background task command without opening its tee log MUST count once.
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q tests/bg.py")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\nok",
		},
	})

	// 3. Parallel run_command batch: sibling #2 must NOT overwrite sibling #1's slug.
	writeConv("conv-parallel-runs", []any{
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run go test ./pkg/a")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("echo ok")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 1.\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/20261231-040800-003-go_test.log]",
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run go test ./pkg/a")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
	})

	// 4. Orphaned GENERIC tee output without matching pendingRunCmd must NOT attach to previous run_command.
	writeConv("conv-orphaned-tee", []any{
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("make build")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "search_web", "args": map[string]any{"query": quoteArg("ctx tee")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Result references [Roh-Log: /home/user/.local/state/ctx-filter/tee/20261231-040900-004-make_build.log]",
		},
		map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("make build")}},
			},
		},
		map[string]any{
			"type":    "GENERIC",
			"content": "Command exited with code 0.\nok",
		},
	})

	au := BuildAgentUsageAudit(24)
	if !au.Readable {
		t.Fatalf("expected readable audit, got unreadable=%q", au.UnreadablePath)
	}
	if au.TeeEmitted != 4 {
		t.Fatalf("expected TeeEmitted=4 (deduped untracked + tracked bg + parallel + orphaned), got %d", au.TeeEmitted)
	}
	if au.TeeIgnoredReruns != 2 {
		t.Fatalf("expected TeeIgnoredReruns=2 (tracked bg pytest + parallel go test only), got %d", au.TeeIgnoredReruns)
	}
	if au.FilterFailureEvents != 0 {
		t.Fatalf("expected FilterFailureEvents=0 (manage_task status excluded), got %d", au.FilterFailureEvents)
	}
	if au.FilterByMode["run"] != 4 {
		t.Fatalf("expected FilterByMode[run]=4 (2 bg pytest + 2 parallel go test), got %+v", au.FilterByMode)
	}
}

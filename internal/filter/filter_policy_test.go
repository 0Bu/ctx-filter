package filter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func policyCLI(input string, args ...string) (int, string, string) {
	var out, stderr bytes.Buffer
	rc := RunCLI(append([]string{"ctx"}, args...), strings.NewReader(input), false, &out, false, &stderr, nil)
	return rc, out.String(), stderr.String()
}

func policyMock(t *testing.T, response func(*http.Request) (*http.Response, error)) {
	t.Helper()
	t.Setenv("OPENAI_API_KEY", "test-primary")
	t.Setenv("OPENROUTER_API_KEY", "test-secondary")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")
	prev := httpTransport
	httpTransport = roundTripFunc(response)
	t.Cleanup(func() { httpTransport = prev })
}

func TestLocalOnlyModesAndHooks(t *testing.T) {
	setupIsolatedFilterEnv(t)
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected HTTP request to %s", r.URL.Host)
		return nil, nil
	})
	t.Setenv("CTX_FILTER_FALLBACK", "1")
	var input strings.Builder
	for i := 1; i <= 130; i++ {
		fmt.Fprintf(&input, "ERROR code=E%d\n", i)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "messages.txt")
	if err := os.WriteFile(path, []byte(input.String()), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"run", "cat", "-"}, {"log"}, {"diff"}, {"read", path}} {
		rc, out, err := policyCLI(input.String(), append([]string{"--local-only"}, args...)...)
		if rc != 0 || !strings.Contains(out, "ERROR code=E62\n") || strings.Contains(out, "FILTER_FAILED") {
			t.Fatalf("%v: rc=%d, stderr=%q", args, rc, err)
		}
	}
	t.Setenv("CTX_FILTER_LOCAL_ONLY", "1")
	for _, args := range [][]string{{"hygiene"}, {"commit"}, {"ask", "why?"}, {"read", "-q", "why?", path}, {"log", "-q", "why?"}, {"stats", "--balance-only"}} {
		rc, _, err := policyCLI(input.String(), args...)
		if rc != 2 || err == "" {
			t.Errorf("%v should reject model/network operation: %d %q", args, rc, err)
		}
	}
	if rc, _, err := policyCLI("", "stats", "--json"); rc != 0 {
		t.Fatal(err)
	}
	var noBalance bool
	rc := RunCLI([]string{"ctx", "tui"}, nil, true, &bytes.Buffer{}, true, &bytes.Buffer{}, func(cfg TUIConfig) int { noBalance = cfg.NoBalance && cfg.LocalOnly; return 0 })
	if rc != 0 || !noBalance {
		t.Fatal("TUI balance refresh enabled")
	}
	t.Setenv("CTX_FILTER_LOCAL_ONLY", "")
	rc, out, err := policyCLI("", "--local-only", "rewrite", "--cwd", dir, "go test ./...")
	if rc != 0 || !strings.Contains(out, "ctx --local-only run go test") {
		t.Fatalf("rewrite lost policy: %s %s", out, err)
	}
	payload := `{"cwd":"/work/project","tool_name":"Bash","tool_input":{"command":"go test ./..."}}`
	rc, out, err = policyCLI(payload, "--local-only", "hook", "claude", "--bin", "ctx")
	if rc != 0 || !strings.Contains(out, "ctx --local-only run go test") {
		t.Fatalf("hook lost policy: %s %s", out, err)
	}
	logPath := filepath.Join(dir, "project.log")
	if err := os.WriteFile(logPath, []byte(strings.Repeat("data\n", 250)), 0600); err != nil {
		t.Fatal(err)
	}
	payload = fmt.Sprintf(`{"cwd":%q,"tool_name":"Read","tool_input":{"file_path":%q}}`, dir, logPath)
	rc, out, err = policyCLI(payload, "--local-only", "hook", "claude", "--bin", "ctx")
	if rc != 0 || !strings.Contains(out, "ctx --local-only log") || strings.Contains(out, " -q ") {
		t.Fatalf("read guard lost policy: %s %s", out, err)
	}
}

func TestProviderChangeRequiresOptIn(t *testing.T) {
	setupIsolatedFilterEnv(t)
	var hosts []string
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		if r.URL.Host == "api.openai.com" {
			return makeJSONResponse(503, "unavailable"), nil
		}
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"retry ok"}}]}`), nil
	})
	for _, test := range []struct {
		env        string
		noFallback bool
		calls      int
	}{{"", false, 1}, {"1", false, 2}, {"1", true, 1}} {
		t.Setenv("CTX_FILTER_FALLBACK", test.env)
		args := []string{"log", "-q", "why?"}
		if test.noFallback {
			args = append([]string{"--no-fallback"}, args...)
		}
		hosts = nil
		rc, _, _ := policyCLI("example", args...)
		if len(hosts) != test.calls || (rc == 0) != (test.calls == 2) {
			t.Errorf("fallback=%+v hosts=%v rc=%d", test, hosts, rc)
		}
	}
}

func TestReportRetainsEvidenceAndExitStatus(t *testing.T) {
	setupIsolatedFilterEnv(t)
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"Short answer"}}]}`), nil
	})
	input := strings.Repeat("data\n", 2) + "src/file.go:27: error: expected return\n" + strings.Repeat("x", 7000)
	for _, tier := range []string{"std/none", "cache-hit"} {
		rc, out, err := policyCLI(input, "run", "--report-json", "sh", "-c", "cat; exit 7")
		var r logReport
		if json.Unmarshal([]byte(out), &r) != nil || rc != 7 || r.ExitCode != 7 || r.Filter != tier || r.Text != "Short answer" || r.RawLogPath == "" ||
			r.SignalCount != 1 || len(r.Evidence) != 1 || r.Evidence[0].Line != 3 || !strings.Contains(r.Evidence[0].Text, "file.go:27") {
			t.Fatalf("report: rc=%d out=%.500q err=%q", rc, out, err)
		}
	}
	rc, out, err := policyCLI("first error\n"+strings.Repeat("a", MaxCaptureBytes)+"\nlast error\n", "--local-only", "log", "--report-json")
	var r logReport
	if rc != 0 || json.Unmarshal([]byte(out), &r) != nil || !r.Truncated || r.SignalCount != 2 {
		t.Fatalf("gap: rc=%d out=%.500q err=%q", rc, out, err)
	}
	rc, out, err = policyCLI("tests/test_store.py:41: AssertionError: currency mismatch\nValueError: bad input\nNullPointerException: boom\n", "--local-only", "log", "--report-json")
	r = logReport{}
	if rc != 0 || json.Unmarshal([]byte(out), &r) != nil || r.SignalCount != 3 || len(r.Evidence) != 3 {
		t.Fatalf("typed exceptions: rc=%d out=%.500q err=%q", rc, out, err)
	}
}

func TestHygieneRequiresExplicitCleanIncludingCache(t *testing.T) {
	setupIsolatedFilterEnv(t)
	diff := "diff --git a/file.go b/file.go\n@@ -0,0 +1 @@\n+example\r\n"
	for _, tc := range []struct {
		reply, reason string
		code          int
	}{{"CLEAN", "stop", 0}, {"file.go:1 issue", "stop", 3}, {"CLEAN with caveats", "stop", 3}, {"CLEAN", "length", 1}} {
		t.Run(tc.reply+tc.reason, func(t *testing.T) {
			setupIsolatedFilterEnv(t)
			calls := 0
			policyMock(t, func(*http.Request) (*http.Response, error) {
				calls++
				return makeJSONResponse(200, fmt.Sprintf(`{"choices":[{"finish_reason":%q,"message":{"content":%q}}]}`, tc.reason, tc.reply)), nil
			})
			for i := 0; i < 2; i++ {
				rc, out, err := policyCLI(diff, "hygiene")
				if rc != tc.code || tc.code == 1 && strings.Contains(out, "CLEAN") {
					t.Fatalf("got %d %q %q", rc, out, err)
				}
			}
			if tc.code != 1 && calls != 1 {
				t.Errorf("expected 1 call, got %d", calls)
			}
		})
	}
}

func TestRedactLocalAndFailureOutputs(t *testing.T) {
	setupIsolatedFilterEnv(t)
	marker := strings.Repeat("dummy", 6)
	secret := "sk-" + marker
	path := filepath.Join(t.TempDir(), "example.txt")
	if err := os.WriteFile(path, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(filepath.Dir(path), "example.py")
	if err := os.WriteFile(source, []byte("def run(token='"+secret+"'):\n    pass\n"), 0600); err != nil {
		t.Fatal(err)
	}
	patch := "diff --git a/normal b/normal\n@@ -0,0 +1 @@\n+" + secret + "\n"
	for _, tc := range []struct {
		args  []string
		input string
		code  int
	}{
		{[]string{"run", "cat", "-"}, secret, 0},
		{[]string{"log"}, secret, 0},
		{[]string{"diff"}, patch, 0},
		{[]string{"read", path}, "", 0},
		{[]string{"map", source}, "", 0},
		{[]string{"hygiene"}, patch, 3},
		{[]string{"log"}, strings.Repeat("[1/2] Building file\n", 130) + secret, 0},
		{[]string{"run", "--report-json", "cat", "-"}, strings.Repeat("x", 7000) + "\n" + secret, 0},
	} {
		rc, out, err := policyCLI(tc.input, tc.args...)
		if rc != tc.code || strings.Contains(out+err, marker) || tc.code == 0 && !strings.Contains(out, "REDACTED") {
			t.Errorf("unsafe %v rc=%d", tc.args, rc)
		}
	}
	rc, out, _ := policyCLI("diff --git a/.env b/.env\n@@ -0,0 +1 @@\n+VALUE=hidden\n", "diff")
	if rc != 0 || strings.Contains(out, "hidden") {
		t.Fatal("small sensitive patch forwarded")
	}
}

func TestJSONPreservedAndNotRewritten(t *testing.T) {
	setupIsolatedFilterEnv(t)
	policyMock(t, func(*http.Request) (*http.Response, error) { t.Fatal("JSON uploaded"); return nil, nil })
	for _, cmd := range []string{"go test -json ./...", "cargo test --message-format=json", "npm test -- --reporter json", "pytest --json"} {
		if _, changed := RewriteCommand(cmd, "/work/sample", "ctx"); changed {
			t.Errorf("wrapped %q", cmd)
		}
	}
	input := strings.Repeat("{\"Action\":\"pass\",\"Test\":\"test example\"}\n", 200)
	for _, args := range [][]string{{"log"}, {"run", "cat", "-"}} {
		rc, out, _ := policyCLI(input, args...)
		if rc != 0 || out != input {
			t.Errorf("modified %v", args)
		}
	}
}

func TestExplicitQuestionPreservesInputAndDuration(t *testing.T) {
	setupIsolatedFilterEnv(t)
	calls := 0
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		calls++
		var req struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		var in struct{ Source, Task string }
		if json.Unmarshal([]byte(req.Messages[1].Content), &in) != nil || in.Task != "How long?" || !strings.Contains(in.Source, "case51") {
			t.Fatal("task or original input lost")
		}
		return makeJSONResponse(200, fmt.Sprintf(`{"choices":[{"message":{"content":"answer %d"}}]}`, calls)), nil
	})
	var prefix strings.Builder
	for i := 0; i < 130; i++ {
		fmt.Fprintf(&prefix, "[%d/130] Building case%d\n", i, i)
	}
	for i, d := range []string{"12.4ms", "49.8ms", "49.8ms"} {
		rc, out, err := policyCLI(prefix.String()+"elapsed="+d, "log", "-q", "How long?")
		if rc != 0 || calls != min(2, i+1) || !strings.Contains(out, fmt.Sprintf("answer %d", calls)) {
			t.Fatalf("%d: %s %s", i, out, err)
		}
	}
}

func TestLocalOnlyStatsSkipCredentialLookup(t *testing.T) {
	setupIsolatedFilterEnv(t)
	if rc, _, _ := policyCLI("ok\n", "--local-only", "log"); rc != 0 {
		t.Fatal("missing stats fixture")
	}
	for _, key := range []string{"OPENAI_API_KEY", "OPENROUTER_API_KEY"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CTX_FILTER_FALLBACK", "1")
	for _, args := range [][]string{{"stats"}, {"stats", "--json"}, {"watch"}} {
		if rc, _, err := policyCLI("", append([]string{"--local-only"}, args...)...); rc != 0 {
			t.Fatalf("%v: %s", args, err)
		}
	}
	client := NewDirectClient(true)
	snap, err := client.FetchStats(t.Context(), true, 10)
	if err != nil || snap.DefaultBackend != "local" || snap.FallbackEnabled {
		t.Fatal("incorrect local-only backend policy")
	}
	if _, err := client.FetchBalance(t.Context()); err != nil {
		t.Fatal(err)
	}
	loginEnvMu.Lock()
	defer loginEnvMu.Unlock()
	if loginEnvCache != nil {
		t.Fatal("unexpected login shell credential lookup")
	}
}

func TestProviderTokenEstimateMatchesOnCacheHit(t *testing.T) {
	setupIsolatedFilterEnv(t)
	calls := 0
	policyMock(t, func(*http.Request) (*http.Response, error) {
		calls++
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"sample"}}],"usage":{"prompt_tokens":3200,"completion_tokens":12}}`), nil
	})
	// A cache hit must reuse provider usage even when it differs from bytes/4,
	// as happens with clipped requests and variable token density.
	input := strings.Repeat("message\n", 1000)
	for i := 0; i < 2; i++ {
		rc, _, err := policyCLI(input, "log", "-q", "summarize")
		if rc != 0 {
			t.Fatalf("log query failed: %d %q", rc, err)
		}
	}
	entries := LoadAllStats()
	if calls != 1 || len(entries) != 2 || entries[0].RawTokens <= int64(len(input)/4) || entries[0].RawTokens != entries[1].RawTokens {
		t.Fatal("inconsistent stats for the same request")
	}
}

func TestLocalOnlyEnvTruthyAndPostSubcommandFlags(t *testing.T) {
	setupIsolatedFilterEnv(t)
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected HTTP request to %s", r.URL.Host)
		return nil, nil
	})

	diff := "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-old\n+new\n"
	for _, val := range []string{"1", "true", "TRUE", "yes", "on"} {
		t.Setenv("CTX_FILTER_LOCAL_ONLY", val)
		if rc, _, err := policyCLI(diff, "hygiene"); rc != 2 || err == "" {
			t.Errorf("CTX_FILTER_LOCAL_ONLY=%q did not block hygiene: rc=%d err=%q", val, rc, err)
		}
	}
	t.Setenv("CTX_FILTER_LOCAL_ONLY", "")

	dir := t.TempDir()
	rc, out, err := policyCLI("", "rewrite", "--local-only", "--cwd", dir, "go test ./...")
	if rc != 0 || !strings.Contains(out, "ctx --local-only run go test") {
		t.Fatalf("rewrite --local-only lost policy: rc=%d out=%q err=%q", rc, out, err)
	}

	payload := `{"cwd":"/work/project","toolCall":{"name":"run_command","args":{"CommandLine":"go test ./..."}}}`
	rc, out, err = policyCLI(payload, "hook", "pre-tool", "--local-only", "--bin", "ctx")
	if rc != 0 || !strings.Contains(out, "ctx --local-only run go test") {
		t.Fatalf("hook pre-tool --local-only lost policy: rc=%d out=%q err=%q", rc, out, err)
	}

	// -- separator and query rejection before disk I/O in --local-only read
	bigPath := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(bigPath, []byte(strings.Repeat("line\n", 2000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if rc, out, err := policyCLI("", "--local-only", "read", "--", bigPath); rc != 0 || !strings.Contains(out, "2000: line") {
		t.Fatalf("read -- failed: rc=%d err=%q", rc, err)
	}
	if rc, _, err := policyCLI("", "--local-only", "read", "-q", "why?", filepath.Join(dir, "nonexistent.txt")); rc != 2 || err == "" {
		t.Fatalf("expected exit 2 on --local-only read -q nonexistent, got rc=%d err=%q", rc, err)
	}

	// --local-only stats --audit --json reflects local default backend
	rc, out, err = policyCLI("", "--local-only", "stats", "--audit", "--json")
	var rep AuditReport
	if rc != 0 || json.Unmarshal([]byte(out), &rep) != nil || rep.DefaultBackend != "local" {
		t.Fatalf("audit --local-only backend mismatch: rc=%d backend=%q err=%q", rc, rep.DefaultBackend, err)
	}
}

func TestReadLargeFilePreservesTailWithoutDoubleTruncation(t *testing.T) {
	setupIsolatedFilterEnv(t)
	dir := t.TempDir()

	// 1 MiB file: readFilterFile excerpts head + middle gap + tail; cli must not chop off the tail.
	largePath := filepath.Join(dir, "large.txt")
	content := "FIRST_MARKER\n" + strings.Repeat(strings.Repeat("a", 80)+"\n", 12_000) + "LAST_IMPORTANT_MARKER\n"
	if err := os.WriteFile(largePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, out, errOut := policyCLI("", "--local-only", "read", largePath)
	if rc != 0 || len(out) > MaxInputBytes || !strings.Contains(out, "FIRST_MARKER") ||
		!strings.Contains(out, "LAST_IMPORTANT_MARKER") || strings.Contains(out, "trimmed from end") || errOut != "" {
		t.Fatalf("large read double-truncated: rc=%d len=%d hasLast=%v err=%q tail=%q",
			rc, len(out), strings.Contains(out, "LAST_IMPORTANT_MARKER"), errOut, out[max(0, len(out)-160):])
	}

	// ~400 KiB of short lines where line-number prefixes push encoded size past MaxInputBytes.
	numberedPath := filepath.Join(dir, "numbered.txt")
	shortLines := "HEAD_NUM\n" + strings.Repeat("x\n", 7500) + "TAIL_NUM\n"
	if err := os.WriteFile(numberedPath, []byte(shortLines), 0o600); err != nil {
		t.Fatal(err)
	}
	payload, _, _, err := BuildReadPayload([]string{numberedPath}, 20_000)
	if err != nil || len(payload) > 20_000 || !strings.Contains(string(payload), "HEAD_NUM") || !strings.Contains(string(payload), "TAIL_NUM") {
		t.Fatalf("numbered trim overflowed budget: len=%d err=%v", len(payload), err)
	}
}

func TestReportJSONHandlesBinaryTimeoutAndCancellation(t *testing.T) {
	const subprocess = "CTX_TEST_REPORT_JSON_CANCEL"
	_, stateDir, _ := setupIsolatedFilterEnv(t)
	if os.Getenv(subprocess) == "1" {
		var out, stderr bytes.Buffer
		rc := RunCLI(
			[]string{"ctx", "--local-only", "run", "--report-json", "sh", "-c", `printf 'error: cancelled failure\n'; kill -INT "$PPID"; exec sleep 15`},
			nil, false, &out, false, &stderr, nil,
		)
		var r logReport
		if rc != 130 || json.Unmarshal(out.Bytes(), &r) != nil || r.ExitCode != 130 || r.Filter != "cancelled" ||
			r.SignalCount != 1 || len(r.Evidence) != 1 || r.RawLogPath == "" || !strings.HasPrefix(r.RawLogPath, filepath.Join(stateDir, "tee")) {
			t.Fatalf("cancel report mismatch: rc=%d out=%q stderr=%q report=%+v", rc, out.String(), stderr.String(), r)
		}
		return
	}

	// Binary timeout must reject JSON report cleanly instead of emitting NUL bytes and null evidence.
	t.Setenv("CTX_FILTER_CMD_TIMEOUT_S", "0.3")
	rc, out, errOut := policyCLI("", "--local-only", "run", "--report-json", "sh", "-c", `printf 'abc\000def'; sleep 5`)
	if rc != 124 || out != "" || !strings.Contains(errOut, "JSON reports require text") {
		t.Fatalf("binary timeout --report-json: rc=%d out=%q err=%q", rc, out, errOut)
	}

	// Subprocess SIGINT cancellation test for --report-json.
	cmd := exec.Command(os.Args[0], "-test.run=^TestReportJSONHandlesBinaryTimeoutAndCancellation$")
	cmd.Env = append(os.Environ(), subprocess+"=1")
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cancel --report-json subprocess failed: %v\n%s", err, combined)
	}
}

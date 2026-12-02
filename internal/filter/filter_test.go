package filter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"ai-filter/internal/data"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func makeJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func setupIsolatedFilterEnv(t *testing.T) (cfgDir, stateDir, repairDir string) {
	t.Helper()
	tmp := t.TempDir()
	homeDir := filepath.Join(tmp, "home")
	cfgDir = filepath.Join(tmp, "config")
	stateDir = filepath.Join(tmp, "state")
	repairDir = filepath.Join(tmp, "repair")
	credsFile := filepath.Join(tmp, "creds.yaml")
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("AI_FILTER_CONFIG_DIR", "")
	t.Setenv("AGY_FILTER_CONFIG_DIR", cfgDir)
	t.Setenv("AI_FILTER_STATE_DIR", "")
	t.Setenv("AGY_FILTER_STATE_DIR", stateDir)
	t.Setenv("AI_FILTER_SPOOL_DIR", "")
	t.Setenv("AGY_FILTER_SPOOL_DIR", "")
	t.Setenv("AI_FILTER_REPAIR_DIR", "")
	t.Setenv("AGY_FILTER_REPAIR_DIR", repairDir)
	t.Setenv("AI_FILTER_CREDS_PATH", "")
	t.Setenv("AGY_FILTER_CREDS_PATH", credsFile)
	t.Setenv("AI_FILTER_BACKEND", "")
	t.Setenv("AGY_FILTER_BACKEND", "")
	t.Setenv("AI_FILTER_FALLBACK", "")
	t.Setenv("AGY_FILTER_FALLBACK", "")
	t.Setenv("AI_FILTER_TIMEOUT_S", "")
	t.Setenv("AGY_FILTER_TIMEOUT_S", "")
	t.Setenv("AI_FILTER_CMD_TIMEOUT_S", "")
	t.Setenv("AGY_FILTER_CMD_TIMEOUT_S", "")
	t.Setenv("AI_FILTER_HEARTBEAT_S", "")
	t.Setenv("AGY_FILTER_HEARTBEAT_S", "")
	t.Setenv("AI_FILTER_QUOTA_COOLDOWN_S", "")
	t.Setenv("AGY_FILTER_QUOTA_COOLDOWN_S", "")
	t.Setenv("AI_OPENAI_MODEL", "")
	t.Setenv("AGY_OPENAI_MODEL", "")
	t.Setenv("AI_OPENAI_REASONING", "")
	t.Setenv("AGY_OPENAI_REASONING", "")
	t.Setenv("AI_DEEPSEEK_MODEL", "")
	t.Setenv("AGY_DEEPSEEK_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("NO_COLOR", "1")

	prev := disableLoginEnvFallback
	disableLoginEnvFallback = true
	ResetLoginEnvCache()
	t.Cleanup(func() {
		disableLoginEnvFallback = prev
		ResetLoginEnvCache()
	})
	return cfgDir, stateDir, repairDir
}

func TestParseGlobalOptions(t *testing.T) {
	setupIsolatedFilterEnv(t)

	b, fb, rest, err := ParseGlobalOptions([]string{"/usr/local/bin/ai-filter", "run", "echo", "hi"})
	if err != nil || b != "deepseek" || !fb || len(rest) != 3 || rest[0] != "run" {
		t.Fatalf("unexpected default parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"/Users/user/.local/bin/agy-openai", "stats", "--no-balance"})
	if err != nil || b != "openai" || !fb || len(rest) != 2 {
		t.Fatalf("unexpected agy-openai parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"agy-deepseek", "map", "."})
	if err != nil || b != "deepseek" || !fb || len(rest) != 2 {
		t.Fatalf("unexpected agy-deepseek parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ai-filter", "--backend=openai", "diff"})
	if err != nil || b != "openai" || !fb || len(rest) != 1 || rest[0] != "diff" {
		t.Fatalf("expected --backend to keep fallback enabled: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ai-filter", "--backend=openai", "--no-fallback", "diff"})
	if err != nil || b != "openai" || fb || len(rest) != 1 || rest[0] != "diff" {
		t.Fatalf("unexpected --no-fallback parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	// Post-mode flag extraction for non-run modes keeps fallback unless --no-fallback is passed
	b, fb, rest, err = ParseGlobalOptions([]string{"ai-filter", "ask", "-b", "openai", "frage"})
	if err != nil || b != "openai" || !fb || len(rest) != 2 || rest[1] != "frage" {
		t.Fatalf("unexpected post-mode parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ai-filter", "ask", "-b", "openai", "--no-fallback", "frage"})
	if err != nil || b != "openai" || fb || len(rest) != 2 || rest[1] != "frage" {
		t.Fatalf("unexpected post-mode --no-fallback parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	// `run` must NOT strip flags meant for the wrapped command
	b, fb, rest, err = ParseGlobalOptions([]string{"ai-filter", "run", "mycmd", "--backend", "custom"})
	if err != nil || b != "deepseek" || !fb || len(rest) != 4 || rest[2] != "--backend" {
		t.Fatalf("run flags hijacked: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	if _, _, _, err := ParseGlobalOptions([]string{"ai-filter", "-b", "anthropic", "ask"}); err == nil {
		t.Fatal("expected error for invalid backend")
	}

	// AI_FILTER_* takes precedence over AGY_FILTER_*
	t.Setenv("AGY_FILTER_BACKEND", "deepseek")
	t.Setenv("AI_FILTER_BACKEND", "openai")
	t.Setenv("AGY_FILTER_FALLBACK", "1")
	t.Setenv("AI_FILTER_FALLBACK", "0")
	b, fb, _, err = ParseGlobalOptions([]string{"ai-filter", "diff"})
	if err != nil || b != "openai" || fb {
		t.Fatalf("expected AI_FILTER_* precedence over AGY_FILTER_*, got b=%q fb=%v err=%v", b, fb, err)
	}
}

func TestRedactSecretsAndGuards(t *testing.T) {
	raw := strings.Join([]string{
		"-----BEGIN RSA PRIVATE KEY-----\nABC\n-----END RSA PRIVATE KEY-----",
		"OPENAI=sk-abcdefghijklmnopqrstuvwxyz1234",
		"GH=ghp_123456789012345678901234",
		"PAT=github_pat_123456789012345678901234",
		"GOOG=AIzaSyDummyKeyValue123456789012345",
		"AWS=AKIAIOSFODNN7EXAMPLE",
		"SLACK=xoxb-1234567890-1234567890",
		"JWT=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.sig123",
		"URL=https://user:secretpass@example.com/repo",
		"AUTH=Bearer tok_1234567890123456789012",
	}, "\n")
	red := RedactSecrets(raw)
	for _, leaked := range []string{"ABC", "abcdefghijklmnopqrstuvwxyz", "secretpass", "eyJhbGci", "tok_1234567890"} {
		if strings.Contains(red, leaked) {
			t.Fatalf("secret leaked after RedactSecrets: %q in %s", leaked, red)
		}
	}

	if !IsSensitivePath("/tmp/daikin_ota_signing_key.pem") || !IsSensitivePath(".env.local") || !IsSensitivePath("nvs_dump.bin") {
		t.Fatal("expected sensitive paths to be flagged")
	}
	if IsSensitivePath("cmd/agy-filter/main.go") {
		t.Fatal("normal Go source should not be flagged as sensitive")
	}

	for _, cmd := range [][]string{
		{"espsecure.py", "sign_data"},
		{"gh", "pr", "merge", "--squash"},
		{"gh", "pr", "create", "--fill"},
		{"git", "push", "origin", "master"},
	} {
		if !IsHookGuardedCommand(cmd) {
			t.Fatalf("expected hook guard for %v", cmd)
		}
	}
	if IsHookGuardedCommand([]string{"git", "status"}) {
		t.Fatal("git status should not be hook-guarded")
	}
}

func TestPrestripBuildLogAndDiff(t *testing.T) {
	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, "[1/40] Building C object foo.c.obj")
	}
	lines = append(lines, "\x1b[31msrc/main.c:42:5: error: undeclared identifier 'x'\x1b[0m")
	lines = append(lines, "ninja: build stopped: subcommand failed.")
	out := string(PrestripBuildLog([]byte(strings.Join(lines, "\n"))))
	if !strings.Contains(out, "Fortschritts-/Noise-Zeilen lokal entfernt") {
		t.Fatalf("expected prestrip header, got:\n%s", out)
	}
	if !strings.Contains(out, "src/main.c:42:5: error:") {
		t.Fatalf("expected error line preserved, got:\n%s", out)
	}

	var lockHunk []string
	lockHunk = append(lockHunk, "diff --git a/package-lock.json b/package-lock.json", "--- a/package-lock.json", "+++ b/package-lock.json", "@@ -1,3 +1,3 @@")
	for i := 0; i < 25; i++ {
		lockHunk = append(lockHunk, "+  \"dep\": \"1.0.0\",")
	}
	diffInput := strings.Join(lockHunk, "\n") + "\n" +
		"diff --git a/.env b/.env\n--- a/.env\n+++ b/.env\n@@ -1 +1 @@\n+SECRET=123\n" +
		"diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n+func hello() {}\n"

	stripped, hadSens := PrestripDiff([]byte(diffInput), true)
	s := string(stripped)
	if !hadSens {
		t.Fatal("expected hadSensitive=true")
	}
	if strings.Contains(s, "SECRET=123") || strings.Contains(s, "\"dep\": \"1.0.0\"") {
		t.Fatalf("expected sensitive and lockfile hunks stripped, got:\n%s", s)
	}
	if !strings.Contains(s, "func hello() {}") || !HasRemainingDiffHunks(stripped) {
		t.Fatalf("expected main.go hunk preserved, got:\n%s", s)
	}
}

func TestBuildReadPayloadAndMapMode(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tmp := t.TempDir()
	goFile := filepath.Join(tmp, "sample.go")
	if err := os.WriteFile(goFile, []byte("package sample\n\nfunc Hello(name string) string {\n\treturn name\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pemFile := filepath.Join(tmp, "secret.pem")
	if err := os.WriteFile(pemFile, []byte("PRIVATE"), 0o644); err != nil {
		t.Fatal(err)
	}

	raw, _, passOK, err := BuildReadPayload([]string{goFile}, MaxInputBytes)
	if err != nil || !passOK || !strings.Contains(string(raw), "func Hello") {
		t.Fatalf("expected small single file passthrough, got passOK=%v err=%v", passOK, err)
	}

	payload, q, passOK, err := BuildReadPayload([]string{goFile, "Was macht Hello?"}, MaxInputBytes)
	if err != nil || passOK || q != "Was macht Hello?" || !strings.Contains(string(payload), "3: func Hello") {
		t.Fatalf("unexpected trailing-question read: passOK=%v q=%q err=%v", passOK, q, err)
	}

	if _, _, _, err := BuildReadPayload([]string{pemFile}, MaxInputBytes); err == nil {
		t.Fatal("expected sensitive file error")
	}

	var out, errBuf bytes.Buffer
	code := RunMapMode([]string{tmp}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "L3: func Hello(name string) string") {
		t.Fatalf("unexpected map output (code=%d, err=%s):\n%s", code, errBuf.String(), out.String())
	}
}

func TestSpoolDrainDeduplicationAndStatsSnapshot(t *testing.T) {
	cfgDir, _, _ := setupIsolatedFilterEnv(t)

	// Force spool fallback by making primary stats dir a regular file temporarily
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(cfgDir, "agy-deepseek")
	if err := os.WriteFile(blocker, []byte("block"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	RecordStats("run", CallResult{
		Provider:         "deepseek",
		Backend:          "deepseek-flash",
		Tier:             "Off-Peak",
		ElapsedS:         1.2,
		RawTokens:        1000,
		FilteredTokens:   200,
		PromptTokens:     1050,
		CompletionTokens: 200,
		CostUSD:          0.0005,
	}, 100, "/tmp/ws-alpha", &stderr)

	entries, meta := LoadAllStatsWithMeta(false)
	if len(entries) != 1 || meta.Pending != 1 || meta.ByProvider["deepseek"] != 1 || !entries[0].fromSpool {
		t.Fatalf("expected 1 spooled entry, got entries=%d meta=%+v", len(entries), meta)
	}

	// Remove blocker and drain spool
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	drainRes := DrainSpoolReport()
	if !drainRes.OK || drainRes.Drained != 1 || drainRes.SpoolPending != 0 {
		t.Fatalf("unexpected drain result: %+v", drainRes)
	}

	// Verify snapshot JSON decodes cleanly into data.Snapshot
	snap := BuildStatsSnapshot(context.Background(), false, true, 50)
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var decoded data.Snapshot
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("snapshot unmarshal error: %v", err)
	}
	if decoded.SchemaVersion != 1 || decoded.Totals.DeepSeek.Calls != 1 || len(decoded.Recent) != 1 {
		t.Fatalf("unexpected snapshot: %+v", decoded)
	}
	if decoded.Recent[0].RawTokens != 1100 || decoded.Recent[0].SavedTokens != 900 {
		t.Fatalf("unexpected raw/saved tokens in recent: %+v", decoded.Recent[0])
	}
}

func TestCooldownAndRepairCache(t *testing.T) {
	_, _, repairDir := setupIsolatedFilterEnv(t)

	RecordQuotaCooldown("deepseek", "http_402_insufficient_balance")
	cd := GetQuotaCooldown("deepseek")
	if cd == nil || cd.Reason != "http_402_insufficient_balance" {
		t.Fatalf("expected active deepseek cooldown, got %+v", cd)
	}

	if err := os.MkdirAll(repairDir, 0o700); err != nil {
		t.Fatal(err)
	}
	resPath := filepath.Join(repairDir, "last_result.json")
	if err := os.WriteFile(resPath, []byte(`{"status":"unfixable","summary":"quota"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ClearUnfixableRepairCache()
	if _, err := os.Stat(resPath); !os.IsNotExist(err) {
		t.Fatalf("expected unfixable cache to be removed, stat err=%v", err)
	}

	res, code := ClearCooldownReport("deepseek")
	if code != 0 || !res.OK || GetQuotaCooldown("deepseek") != nil {
		t.Fatalf("expected cooldown cleared, res=%+v code=%d", res, code)
	}
}

func TestBackendsAndFallbackWithHTTPTest(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("DEEPSEEK_API_KEY", "ds-test-key")
	t.Setenv("OPENAI_API_KEY", "oa-test-key")

	var dsCalls, oaCalls atomic.Int32
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "deepseek.test" {
			if r.URL.Path == "/user/balance" {
				return makeJSONResponse(http.StatusOK, `{"balance_infos":[{"currency":"USD","total_balance":"4.20","topped_up_balance":"4.00","granted_balance":"0.20"}]}`), nil
			}
			dsCalls.Add(1)
			return makeJSONResponse(http.StatusPaymentRequired, `{"error":{"message":"Insufficient Balance"}}`), nil
		}
		if r.URL.Host == "openai.test" {
			oaCalls.Add(1)
			return makeJSONResponse(http.StatusOK, `{
				"choices":[{"message":{"content":"Kompakte Zusammenfassung"}}],
				"usage":{"prompt_tokens":500,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":100}}
			}`), nil
		}
		return makeJSONResponse(http.StatusNotFound, `{}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	t.Setenv("DEEPSEEK_BASE_URL", "https://deepseek.test")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")

	bal := FetchDeepSeekBalanceDetailed(context.Background(), 3*time.Second)
	if !bal.OK || bal.Total == nil || *bal.Total != "4.20" {
		errText := ""
		if bal.Error != nil {
			errText = *bal.Error
		}
		t.Fatalf("unexpected balance response: %+v (err=%q)", bal, errText)
	}

	var stderr bytes.Buffer
	res, reason := InvokeWithFallback(context.Background(), "deepseek", true, "großer text", 50, "run", &stderr)
	if res == nil || reason != "" {
		t.Fatalf("expected fallback to succeed, got res=%v reason=%q stderr=%s", res, reason, stderr.String())
	}
	if res.Provider != "openai" || res.Content != "Kompakte Zusammenfassung" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if dsCalls.Load() != 1 || oaCalls.Load() != 1 {
		t.Fatalf("expected 1 ds call and 1 oa call, got ds=%d oa=%d", dsCalls.Load(), oaCalls.Load())
	}
	if GetQuotaCooldown("deepseek") == nil {
		t.Fatal("expected deepseek quota cooldown recorded after 402")
	}

	// Put OpenAI in cooldown too -> immediate failure with 0 HTTP calls
	RecordQuotaCooldown("openai", "insufficient_quota")
	beforeOA := oaCalls.Load()
	res2, reason2 := InvokeWithFallback(context.Background(), "deepseek", true, "noch ein text", 50, "run", &stderr)
	if res2 != nil || !strings.Contains(reason2, "Beide Backends im Quota-/Budget-Cooldown") || oaCalls.Load() != beforeOA {
		t.Fatalf("expected immediate dual-cooldown abort, got res=%v reason=%q", res2, reason2)
	}
}

func TestRunCLIModesAndTUIHandoff(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// --version
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ai-filter", "--version"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || strings.TrimSpace(out.String()) != "ai-filter "+Version {
		t.Fatalf("unexpected --version output: code=%d out=%q", code, out.String())
	}

	// run passthrough preserves non-zero exit code
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ai-filter", "run", "sh", "-c", "echo line1; exit 7"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 7 || strings.TrimSpace(out.String()) != "line1" {
		t.Fatalf("expected exit 7 passthrough, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// hook guard returns exit 2
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ai-filter", "run", "git", "push", "origin", "master"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 2 {
		t.Fatalf("expected exit 2 for hook-guarded command, got %d", code)
	}

	// run with >120 lines and both keys missing -> FILTER_FAILED tail-80 fallback preserving exit code
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ai-filter", "run", "sh", "-c", "i=1; while [ $i -le 135 ]; do echo row_$i; i=$((i+1)); done; exit 3"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 3 || !strings.Contains(out.String(), "FILTER_FAILED") || !strings.Contains(out.String(), "row_135") {
		t.Fatalf("expected FILTER_FAILED tail fallback with exit 3, got code=%d out=%q", code, out.String())
	}

	// stats --json
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ai-filter", "stats", "--json", "--no-balance", "--all"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("stats --json failed: %d %s", code, errBuf.String())
	}
	var snap data.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("invalid stats JSON: %v\n%s", err, out.String())
	}

	// Non-TTY watch falls back cleanly to RenderStats without invoking TUI
	out.Reset()
	errBuf.Reset()
	tuiCalled := false
	code = RunCLI([]string{"openai-filter", "watch"}, strings.NewReader(""), false, &out, false, &errBuf, func(cfg TUIConfig) int {
		tuiCalled = true
		return 0
	})
	if code != 0 || tuiCalled || out.Len() == 0 {
		t.Fatalf("expected non-TTY watch fallback, code=%d tuiCalled=%v out=%q", code, tuiCalled, out.String())
	}

	// TTY no-args launches Bubble Tea TUI callback with parsed config
	var gotCfg TUIConfig
	code = RunCLI([]string{"ai-filter", "--no-balance"}, strings.NewReader(""), true, &out, true, &errBuf, nil)
	if code != 0 {
		t.Fatalf("unexpected code with nil launchTUI: %d", code)
	}
	code = RunCLI([]string{"ai-filter", "tui", "--all", "--no-balance", "--interval", "500ms", "--limit", "42"}, strings.NewReader(""), true, &out, true, &errBuf, func(cfg TUIConfig) int {
		gotCfg = cfg
		return 0
	})
	if code != 0 || !gotCfg.ShowPassDirect || !gotCfg.NoBalance || gotCfg.Interval != 500*time.Millisecond || gotCfg.Limit != 42 {
		t.Fatalf("unexpected TUI config: code=%d cfg=%+v", code, gotCfg)
	}
}

func TestPEMRootCAsTransport(t *testing.T) {
	if _, err := os.Stat("/etc/ssl/cert.pem"); err != nil {
		t.Skip("/etc/ssl/cert.pem not present")
	}
	pool := loadPEMRootCAs()
	if pool == nil {
		t.Fatal("expected loadPEMRootCAs() to return non-nil *x509.CertPool")
	}
	tr, ok := getDefaultHTTPTransport().(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport, got %T", getDefaultHTTPTransport())
	}
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs == nil || tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("unexpected TLSClientConfig: %+v", tr.TLSClientConfig)
	}
}

type blockingReader struct{}

func (blockingReader) Read([]byte) (int, error) {
	select {}
}

func TestLogModeFilesAndPTYFailFast(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tmp := t.TempDir()
	logFile := filepath.Join(tmp, "build.log")
	if err := os.WriteFile(logFile, []byte("step 1 ok\nerror: boom at main.c:12\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pemFile := filepath.Join(tmp, "secret.pem")
	if err := os.WriteFile(pemFile, []byte("PRIVATE"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. PTY stdin with no file fails fast (exit 2) without calling stdin.Read
	done := make(chan int, 1)
	var out, errBuf bytes.Buffer
	go func() {
		done <- RunCLI([]string{"ai-filter", "log"}, blockingReader{}, true, &out, false, &errBuf, nil)
	}()
	select {
	case code := <-done:
		if code != 2 || !strings.Contains(errBuf.String(), "Terminal (PTY)") {
			t.Fatalf("expected exit 2 PTY usage hint, got code=%d stderr=%q", code, errBuf.String())
		}
	case <-time.After(1 * time.Second):
		t.Fatal("log mode hung on TTY stdin without file argument")
	}

	// 2. Small log file without -q passes through locally
	out.Reset()
	errBuf.Reset()
	code := RunCLI([]string{"ai-filter", "log", logFile}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), "error: boom at main.c:12") {
		t.Fatalf("expected passthrough of logFile, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 3. Missing file with -q returns exit 1 cleanly
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ai-filter", "log", "-q", "Fehler?", filepath.Join(tmp, "missing.log")}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 1 || !strings.Contains(errBuf.String(), "Datei nicht gefunden") {
		t.Fatalf("expected exit 1 for missing log file, got code=%d stderr=%q", code, errBuf.String())
	}

	// 4. Sensitive file is blocked
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ai-filter", "log", pemFile}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 1 || !strings.Contains(errBuf.String(), "blockiert") {
		t.Fatalf("expected exit 1 for sensitive file, got code=%d stderr=%q", code, errBuf.String())
	}

	// 5. File + -q calls backend cleanly
	t.Setenv("DEEPSEEK_API_KEY", "ds-test-key")
	t.Setenv("DEEPSEEK_BASE_URL", "https://deepseek.test")
	prevTransport := httpTransport
	var capturedPrompt string
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rawBody, _ := io.ReadAll(r.Body)
		capturedPrompt = string(rawBody)
		return makeJSONResponse(http.StatusOK, `{
			"choices":[{"message":{"content":"Gefundener Fehler in main.c:12"}}],
			"usage":{"prompt_tokens":100,"completion_tokens":10}
		}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ai-filter", "log", "-q", "Welcher Fehler?", logFile}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), "main.c:12") || !strings.Contains(capturedPrompt, "Welcher Fehler?") {
		t.Fatalf("expected log -q API response, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 6. Piped stdin without file args preserves backwards compatibility
	out.Reset()
	errBuf.Reset()
	capturedPrompt = ""
	code = RunCLI([]string{"ai-filter", "log", "Warum fehlgeschlagen?"}, strings.NewReader("trace line 1\nfatal error here\n"), false, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(capturedPrompt, "Warum fehlgeschlagen?") || !strings.Contains(capturedPrompt, "fatal error here") {
		t.Fatalf("expected piped stdin log with positional question, got code=%d out=%q err=%q prompt=%q", code, out.String(), errBuf.String(), capturedPrompt)
	}
}

func TestRunModeTimeoutAndProcessGroupKill(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("AI_FILTER_CMD_TIMEOUT_S", "0.3")
	t.Setenv("AI_FILTER_HEARTBEAT_S", "0")

	var out, errBuf bytes.Buffer
	t0 := time.Now()
	code := RunCLI([]string{"ai-filter", "run", "sh", "-c", "echo before_timeout; sleep 30 & wait"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	elapsed := time.Since(t0)

	if code != 124 {
		t.Fatalf("expected exit 124 on timeout, got %d (out=%q err=%q)", code, out.String(), errBuf.String())
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timeout took too long (possible orphan child holding pipe): %v", elapsed)
	}
	if !strings.Contains(out.String(), "before_timeout") || !strings.Contains(out.String(), "COMMAND_TIMEOUT") {
		t.Fatalf("expected captured output and timeout banner on stdout, got %q", out.String())
	}
	if !strings.Contains(errBuf.String(), "TIMEOUT") {
		t.Fatalf("expected timeout notice on stderr, got %q", errBuf.String())
	}
}

func TestRunModeProgressHeartbeat(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("AI_FILTER_CMD_TIMEOUT_S", "10")
	t.Setenv("AI_FILTER_HEARTBEAT_S", "0.2")

	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ai-filter", "run", "sh", "-c", "echo hello; sleep 0.55; echo done"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (err=%q)", code, errBuf.String())
	}
	if out.String() != "hello\ndone\n" {
		t.Fatalf("expected clean stdout without heartbeat pollution, got %q", out.String())
	}
	if !strings.Contains(errBuf.String(), "[ai-filter] aktiv: Befehl läuft seit") {
		t.Fatalf("expected progress heartbeat on stderr, got %q", errBuf.String())
	}
}

func TestPrimaryTimeoutTriggersFallback(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("DEEPSEEK_API_KEY", "ds-test-key")
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("AI_FILTER_TIMEOUT_S", "0.15")
	t.Setenv("AI_FILTER_HEARTBEAT_S", "0")
	t.Setenv("DEEPSEEK_BASE_URL", "https://deepseek.test")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")

	var dsCalls, oaCalls atomic.Int32
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "deepseek.test" {
			dsCalls.Add(1)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		if r.URL.Host == "openai.test" {
			oaCalls.Add(1)
			return makeJSONResponse(http.StatusOK, `{
				"choices":[{"message":{"content":"OpenAI Fallback Erfolg"}}],
				"usage":{"prompt_tokens":120,"completion_tokens":12}
			}`), nil
		}
		return makeJSONResponse(http.StatusNotFound, `{}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	var stderr bytes.Buffer
	t0 := time.Now()
	res, reason := InvokeWithFallback(context.Background(), "deepseek", true, "großer input", 40, "run", &stderr)
	elapsed := time.Since(t0)

	if res == nil || reason != "" {
		t.Fatalf("expected fallback to succeed after primary timeout, got res=%v reason=%q stderr=%q", res, reason, stderr.String())
	}
	if res.Provider != "openai" || res.Content != "OpenAI Fallback Erfolg" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if dsCalls.Load() != 1 || oaCalls.Load() != 1 || elapsed > 2*time.Second {
		t.Fatalf("unexpected calls/elapsed: ds=%d oa=%d elapsed=%v", dsCalls.Load(), oaCalls.Load(), elapsed)
	}
}

func TestRecordStatsSilencesPermissionErrors(t *testing.T) {
	setupIsolatedFilterEnv(t)
	if !isPermissionError(os.ErrPermission) || !isPermissionError(syscall.EPERM) || !isPermissionError(syscall.EROFS) {
		t.Fatal("expected permission/EROFS errors to be detected")
	}

	roBase := filepath.Join(t.TempDir(), "ro")
	roCfg := filepath.Join(roBase, "cfg")
	roSpool := filepath.Join(roBase, "spool")
	if err := os.MkdirAll(roCfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(roSpool, 0o700); err != nil {
		t.Fatal(err)
	}
	// Make primary config dir & spool dir read-only; restore permissions in Cleanup so TempDir removal works.
	if err := os.Chmod(roCfg, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roSpool, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(roCfg, 0o700)
		_ = os.Chmod(roSpool, 0o700)
	})
	t.Setenv("AGY_FILTER_CONFIG_DIR", roCfg)
	t.Setenv("AGY_FILTER_SPOOL_DIR", roSpool)

	var stderr bytes.Buffer
	RecordLocalStats("map", 400, 120, 0.01, "map-local", "/tmp/ws", &stderr)
	if strings.Contains(stderr.String(), "Konnte Statistik nicht schreiben") {
		t.Fatalf("expected permission error warning to be silenced, got %q", stderr.String())
	}
}

func TestStripANSIPreservesCRLFAndTrailingCR(t *testing.T) {
	got := StripANSI("\x1b[32mline1\x1b[0m\r\nerror: boom\r\n10%\r50%\r100%\r\n")
	want := "line1\nerror: boom\n100%\n"
	if got != want {
		t.Fatalf("StripANSI CRLF mismatch:\ngot:  %q\nwant: %q", got, want)
	}

	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, "[1/40] Building C object foo.c.obj\r")
	}
	lines = append(lines, "audit X failed with exit 1\r")
	lines = append(lines, "Local release checks failed\r")
	raw := []byte(strings.Join(lines, "\n") + "\n")
	stripped := string(PrestripBuildLog(raw))
	if !strings.Contains(stripped, "audit X failed with exit 1") || !strings.Contains(stripped, "Local release checks failed") {
		t.Fatalf("expected PrestripBuildLog on CRLF input to preserve signal lines, got:\n%s", stripped)
	}
}

package filter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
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
	t.Setenv("CTX_FILTER_CONFIG_DIR", cfgDir)
	t.Setenv("CTX_FILTER_STATE_DIR", stateDir)
	t.Setenv("CTX_FILTER_SPOOL_DIR", "")
	t.Setenv("CTX_FILTER_REPAIR_DIR", repairDir)
	t.Setenv("CTX_FILTER_CREDS_PATH", credsFile)
	t.Setenv("CTX_FILTER_TRANSCRIPTS_DIR", filepath.Join(tmp, "transcripts"))
	t.Setenv("CTX_FILTER_BACKEND", "")
	t.Setenv("CTX_FILTER_FALLBACK", "")
	t.Setenv("CTX_FILTER_TIMEOUT_S", "")
	t.Setenv("CTX_FILTER_CMD_TIMEOUT_S", "")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "")
	t.Setenv("CTX_FILTER_QUOTA_COOLDOWN_S", "")
	t.Setenv("CTX_FILTER_CACHE", "")
	t.Setenv("CTX_FILTER_CACHE_TTL_S", "")
	t.Setenv("CTX_FILTER_TEE", "")
	t.Setenv("CTX_FILTER_TEE_MAX_FILES", "")
	t.Setenv("CTX_OPENAI_MODEL", "")
	t.Setenv("CTX_OPENAI_REASONING", "")
	t.Setenv("CTX_OPENAI_SERVICE_TIER", "")
	t.Setenv("CTX_OPENAI_FLEX_FALLBACK", "")
	t.Setenv("CTX_OPENROUTER_MODEL", "")
	t.Setenv("CTX_OPENROUTER_REASONING", "")
	t.Setenv("CTX_OPENROUTER_ZDR", "")
	t.Setenv("CTX_OPENROUTER_DATA_COLLECTION", "")
	t.Setenv("CTX_OPENROUTER_PROVIDER_SORT", "")
	t.Setenv("CTX_OPENROUTER_PROVIDER_ORDER", "")
	t.Setenv("CTX_OPENROUTER_PROVIDER_ONLY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("OPENROUTER_MANAGEMENT_KEY", "")
	t.Setenv("OPENROUTER_BASE_URL", "")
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

	b, fb, rest, err := ParseGlobalOptions([]string{"/usr/local/bin/ctx", "run", "echo", "hi"})
	if err != nil || b != "openai" || !fb || len(rest) != 3 || rest[0] != "run" {
		t.Fatalf("unexpected default parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"/home/user/.local/bin/ctx", "--backend=openrouter", "map", "."})
	if err != nil || b != "openrouter" || !fb || len(rest) != 2 || rest[0] != "map" {
		t.Fatalf("unexpected --backend=openrouter parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"/home/user/.local/bin/ctx", "--backend=or", "map", "."})
	if err != nil || b != "openrouter" || !fb || len(rest) != 2 || rest[0] != "map" {
		t.Fatalf("unexpected --backend=or parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	if _, _, _, err := ParseGlobalOptions([]string{"ctx", "--backend=deepseek", "ask"}); err == nil || !strings.Contains(err.Error(), "openrouter") {
		t.Fatalf("expected migration error for --backend=deepseek, got %v", err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ctx", "--backend=openai", "diff"})
	if err != nil || b != "openai" || !fb || len(rest) != 1 || rest[0] != "diff" {
		t.Fatalf("expected --backend to keep fallback enabled: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ctx", "--backend=openai", "--no-fallback", "diff"})
	if err != nil || b != "openai" || fb || len(rest) != 1 || rest[0] != "diff" {
		t.Fatalf("unexpected --no-fallback parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	// Post-mode flag extraction for non-run modes keeps fallback unless --no-fallback is passed
	b, fb, rest, err = ParseGlobalOptions([]string{"ctx", "ask", "-b", "openai", "frage"})
	if err != nil || b != "openai" || !fb || len(rest) != 2 || rest[1] != "frage" {
		t.Fatalf("unexpected post-mode parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ctx", "ask", "-b", "openai", "--no-fallback", "frage"})
	if err != nil || b != "openai" || fb || len(rest) != 2 || rest[1] != "frage" {
		t.Fatalf("unexpected post-mode --no-fallback parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ctx", "--backend=flex", "diff"})
	if err != nil || b != "flex" || !fb || len(rest) != 1 || rest[0] != "diff" {
		t.Fatalf("expected --backend=flex parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	b, fb, rest, err = ParseGlobalOptions([]string{"ctx", "--backend=luna", "diff"})
	if err != nil || b != "luna" || !fb || len(rest) != 1 || rest[0] != "diff" {
		t.Fatalf("expected --backend=luna parse: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	// `run` must NOT strip flags meant for the wrapped command
	b, fb, rest, err = ParseGlobalOptions([]string{"ctx", "run", "mycmd", "--backend", "custom"})
	if err != nil || b != "openai" || !fb || len(rest) != 4 || rest[2] != "--backend" {
		t.Fatalf("run flags hijacked: b=%q fb=%v rest=%v err=%v", b, fb, rest, err)
	}

	if _, _, _, err := ParseGlobalOptions([]string{"ctx", "-b", "anthropic", "ask"}); err == nil {
		t.Fatal("expected error for invalid backend")
	}

	// CTX_FILTER_BACKEND / CTX_FILTER_FALLBACK env overrides work cleanly
	t.Setenv("CTX_FILTER_BACKEND", "openrouter")
	t.Setenv("CTX_FILTER_FALLBACK", "0")
	b, fb, _, err = ParseGlobalOptions([]string{"ctx", "diff"})
	if err != nil || b != "openrouter" || fb {
		t.Fatalf("expected CTX_FILTER_* env override, got b=%q fb=%v err=%v", b, fb, err)
	}

	t.Setenv("CTX_FILTER_BACKEND", "or")
	b, _, _, err = ParseGlobalOptions([]string{"ctx", "diff"})
	if err != nil || b != "openrouter" {
		t.Fatalf("expected CTX_FILTER_BACKEND=or normalized to openrouter, got b=%q err=%v", b, err)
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

	if !IsSensitivePath("/tmp/device_ota_signing_key.pem") || !IsSensitivePath(".env.local") || !IsSensitivePath("nvs_dump.bin") {
		t.Fatal("expected sensitive paths to be flagged")
	}
	if IsSensitivePath("cmd/ctx/main.go") {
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
	if !strings.Contains(out, "progress/noise lines stripped locally") {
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
	blocker := filepath.Join(cfgDir, "stats")
	if err := os.WriteFile(blocker, []byte("block"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	RecordStats("run", CallResult{
		Provider:         "openrouter",
		Backend:          "deepseek/deepseek-v4.1-flash-1017",
		Tier:             "DeepInfra/none",
		ElapsedS:         1.2,
		RawTokens:        1000,
		FilteredTokens:   200,
		PromptTokens:     1050,
		CompletionTokens: 200,
		CostUSD:          0.0005,
	}, 100, "/tmp/ws-alpha", &stderr)

	entries, meta := LoadAllStatsWithMeta(false)
	if len(entries) != 1 || meta.Pending != 1 || meta.ByProvider["openrouter"] != 1 || !entries[0].fromSpool {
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
	if decoded.SchemaVersion != 1 || decoded.Totals.OpenRouter.Calls != 1 || len(decoded.Recent) != 1 {
		t.Fatalf("unexpected snapshot: %+v", decoded)
	}
	if decoded.Recent[0].RawTokens != 1100 || decoded.Recent[0].SavedTokens != 900 {
		t.Fatalf("unexpected raw/saved tokens in recent: %+v", decoded.Recent[0])
	}
}

func TestCooldownAndRepairCache(t *testing.T) {
	_, _, repairDir := setupIsolatedFilterEnv(t)

	RecordQuotaCooldown("openrouter", "http_402_insufficient_balance")
	cd := GetQuotaCooldown("openrouter")
	if cd == nil || cd.Reason != "http_402_insufficient_balance" {
		t.Fatalf("expected active openrouter cooldown, got %+v", cd)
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

	res, code := ClearCooldownReport("openrouter")
	if code != 0 || !res.OK || GetQuotaCooldown("openrouter") != nil {
		t.Fatalf("expected cooldown cleared, res=%+v code=%d", res, code)
	}
}

func TestBackendsAndFallbackWithHTTPTest(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	t.Setenv("OPENAI_API_KEY", "oa-test-key")

	var orCalls, oaCalls atomic.Int32
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "openrouter.test" {
			if r.URL.Path == "/api/v1/key" {
				return makeJSONResponse(http.StatusOK, `{"data":{"limit":10.0,"limit_remaining":4.20,"usage":5.80,"usage_daily":0.15,"is_free_tier":false}}`), nil
			}
			orCalls.Add(1)
			return makeJSONResponse(http.StatusPaymentRequired, `{"error":{"message":"Insufficient credits"}}`), nil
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

	t.Setenv("OPENROUTER_BASE_URL", "https://openrouter.test/api/v1")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")

	bal := FetchOpenRouterBalanceDetailed(context.Background(), 3*time.Second)
	if !bal.OK || bal.Mode != "key_limit" || bal.Total == nil || *bal.Total != "4.20" {
		errText := ""
		if bal.Error != nil {
			errText = *bal.Error
		}
		t.Fatalf("unexpected balance response: %+v (err=%q)", bal, errText)
	}

	var stderr bytes.Buffer
	res, reason := InvokeWithFallback(context.Background(), "openrouter", true, "großer text", 50, "run", &stderr)
	if res == nil || reason != "" {
		t.Fatalf("expected fallback to succeed, got res=%v reason=%q stderr=%s", res, reason, stderr.String())
	}
	if res.Provider != "openai" || res.Content != "Kompakte Zusammenfassung" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if orCalls.Load() != 1 || oaCalls.Load() != 1 {
		t.Fatalf("expected 1 or call and 1 oa call, got or=%d oa=%d", orCalls.Load(), oaCalls.Load())
	}
	if GetQuotaCooldown("openrouter") == nil {
		t.Fatal("expected openrouter quota cooldown recorded after 402")
	}

	// Put OpenAI in cooldown too -> immediate failure with 0 HTTP calls
	RecordQuotaCooldown("openai", "insufficient_quota")
	beforeOA := oaCalls.Load()
	res2, reason2 := InvokeWithFallback(context.Background(), "openrouter", true, "noch ein text", 50, "run", &stderr)
	if res2 != nil || !strings.Contains(reason2, "Both backends in quota/budget cooldown") || oaCalls.Load() != beforeOA {
		t.Fatalf("expected immediate dual-cooldown abort, got res=%v reason=%q", res2, reason2)
	}
}

func TestRunCLIModesAndTUIHandoff(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// --version
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "--version"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || strings.TrimSpace(out.String()) != "ctx "+Version {
		t.Fatalf("unexpected --version output: code=%d out=%q", code, out.String())
	}

	// run passthrough preserves non-zero exit code
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", "echo line1; exit 7"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 7 || strings.TrimSpace(out.String()) != "line1" {
		t.Fatalf("expected exit 7 passthrough, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// hook guard returns exit 2
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "git", "push", "origin", "master"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 2 {
		t.Fatalf("expected exit 2 for hook-guarded command, got %d", code)
	}

	// run with >120 lines and both keys missing -> FILTER_FAILED tail-80 fallback preserving exit code
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", "i=1; while [ $i -le 135 ]; do echo row_$i; i=$((i+1)); done; exit 3"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 3 || !strings.Contains(out.String(), "FILTER_FAILED") || !strings.Contains(out.String(), "row_135") {
		t.Fatalf("expected FILTER_FAILED tail fallback with exit 3, got code=%d out=%q", code, out.String())
	}

	// stats --json
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "stats", "--json", "--no-balance", "--all"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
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
	code = RunCLI([]string{"ctx", "watch"}, strings.NewReader(""), false, &out, false, &errBuf, func(cfg TUIConfig) int {
		tuiCalled = true
		return 0
	})
	if code != 0 || tuiCalled || out.Len() == 0 {
		t.Fatalf("expected non-TTY watch fallback, code=%d tuiCalled=%v out=%q", code, tuiCalled, out.String())
	}

	// TTY no-args launches Bubble Tea TUI callback with parsed config
	var gotCfg TUIConfig
	code = RunCLI([]string{"ctx", "--no-balance"}, strings.NewReader(""), true, &out, true, &errBuf, nil)
	if code != 0 {
		t.Fatalf("unexpected code with nil launchTUI: %d", code)
	}
	code = RunCLI([]string{"ctx", "tui", "--all", "--no-balance", "--interval", "500ms", "--limit", "42"}, strings.NewReader(""), true, &out, true, &errBuf, func(cfg TUIConfig) int {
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
		done <- RunCLI([]string{"ctx", "log"}, blockingReader{}, true, &out, false, &errBuf, nil)
	}()
	select {
	case code := <-done:
		if code != 2 || !strings.Contains(errBuf.String(), "terminal (PTY)") {
			t.Fatalf("expected exit 2 PTY usage hint, got code=%d stderr=%q", code, errBuf.String())
		}
	case <-time.After(1 * time.Second):
		t.Fatal("log mode hung on TTY stdin without file argument")
	}

	// 2. Small log file without -q passes through locally
	out.Reset()
	errBuf.Reset()
	code := RunCLI([]string{"ctx", "log", logFile}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), "error: boom at main.c:12") {
		t.Fatalf("expected passthrough of logFile, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 3. Missing file with -q returns exit 1 cleanly
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "log", "-q", "Fehler?", filepath.Join(tmp, "missing.log")}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 1 || !strings.Contains(errBuf.String(), "File not found") {
		t.Fatalf("expected exit 1 for missing log file, got code=%d stderr=%q", code, errBuf.String())
	}

	// 4. Sensitive file is blocked
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "log", pemFile}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 1 || !strings.Contains(errBuf.String(), "blocked") {
		t.Fatalf("expected exit 1 for sensitive file, got code=%d stderr=%q", code, errBuf.String())
	}

	// 5. File + -q calls backend cleanly
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	t.Setenv("OPENROUTER_BASE_URL", "https://openrouter.test/api/v1")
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
	code = RunCLI([]string{"ctx", "log", "-q", "Welcher Fehler?", logFile}, blockingReader{}, true, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), "main.c:12") || !strings.Contains(capturedPrompt, "Welcher Fehler?") {
		t.Fatalf("expected log -q API response, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 6. Piped stdin without file args preserves backwards compatibility
	out.Reset()
	errBuf.Reset()
	capturedPrompt = ""
	code = RunCLI([]string{"ctx", "log", "Warum fehlgeschlagen?"}, strings.NewReader("trace line 1\nfatal error here\n"), false, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(capturedPrompt, "Warum fehlgeschlagen?") || !strings.Contains(capturedPrompt, "fatal error here") {
		t.Fatalf("expected piped stdin log with positional question, got code=%d out=%q err=%q prompt=%q", code, out.String(), errBuf.String(), capturedPrompt)
	}
}

func TestRunModeTimeoutAndProcessGroupKill(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("CTX_FILTER_CMD_TIMEOUT_S", "0.3")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	var out, errBuf bytes.Buffer
	t0 := time.Now()
	code := RunCLI([]string{"ctx", "run", "sh", "-c", "echo before_timeout; sleep 30 & wait"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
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
	t.Setenv("CTX_FILTER_CMD_TIMEOUT_S", "10")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0.2")

	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "run", "sh", "-c", "echo hello; sleep 0.55; echo done"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (err=%q)", code, errBuf.String())
	}
	if out.String() != "hello\ndone\n" {
		t.Fatalf("expected clean stdout without heartbeat pollution, got %q", out.String())
	}
	if !strings.Contains(errBuf.String(), "[ctx] active: command running for") {
		t.Fatalf("expected progress heartbeat on stderr, got %q", errBuf.String())
	}
}

func TestPrimaryTimeoutTriggersFallback(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("CTX_FILTER_TIMEOUT_S", "0.15")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")
	t.Setenv("OPENROUTER_BASE_URL", "https://openrouter.test/api/v1")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")

	var orCalls, oaCalls atomic.Int32
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "openrouter.test" {
			orCalls.Add(1)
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
	res, reason := InvokeWithFallback(context.Background(), "openrouter", true, "großer input", 40, "run", &stderr)
	elapsed := time.Since(t0)

	if res == nil || reason != "" {
		t.Fatalf("expected fallback to succeed after primary timeout, got res=%v reason=%q stderr=%s", res, reason, stderr.String())
	}
	if res.Provider != "openai" || res.Content != "OpenAI Fallback Erfolg" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if orCalls.Load() != 1 || oaCalls.Load() != 1 || elapsed > 2*time.Second {
		t.Fatalf("unexpected calls/elapsed: or=%d oa=%d elapsed=%v", orCalls.Load(), oaCalls.Load(), elapsed)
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
	t.Setenv("CTX_FILTER_CONFIG_DIR", roCfg)
	t.Setenv("CTX_FILTER_SPOOL_DIR", roSpool)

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

func TestOpenAIFlexServiceTierAndFallback(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")

	assertCostClose := func(got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-12 {
			t.Fatalf("cost mismatch: got=%.12f want=%.12f", got, want)
		}
	}

	var calls atomic.Int32
	var seenServiceTiers []any
	var handler func(r *http.Request, body map[string]any) (*http.Response, error)

	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if v, ok := body["service_tier"]; ok {
			seenServiceTiers = append(seenServiceTiers, v)
		} else {
			seenServiceTiers = append(seenServiceTiers, nil)
		}
		return handler(r, body)
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	resetReqLog := func() {
		calls.Store(0)
		seenServiceTiers = nil
	}

	// 0. Unset CTX_OPENAI_SERVICE_TIER defaults to "default" ("FLAT")
	if tier := ResolveOpenAIServiceTier(); tier != "default" {
		t.Fatalf("expected default service tier 'default', got %q", tier)
	}
	if lbl := OpenAIBadgeLabel(); lbl != "FLAT" {
		t.Fatalf("expected default badge FLAT, got %q", lbl)
	}

	// 1. With CTX_OPENAI_SERVICE_TIER=flex: sends service_tier="flex", echoes "flex" -> 50% cost, Tier="flex/none", badge="FLEX (50%)"
	t.Setenv("CTX_OPENAI_SERVICE_TIER", "flex")
	if lbl := OpenAIBadgeLabel(); lbl != "FLEX (50%)" {
		t.Fatalf("expected badge FLEX (50%%), got %q", lbl)
	}
	resetReqLog()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"flex",
			"choices":[{"message":{"content":"Flex OK"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	res, err := CallOpenAI(context.Background(), "hello", 0, "run")
	if err != nil {
		t.Fatalf("CallOpenAI flex failed: %v", err)
	}
	if calls.Load() != 1 || len(seenServiceTiers) != 1 || seenServiceTiers[0] != "flex" {
		t.Fatalf("expected 1 call with service_tier=flex, got calls=%d tiers=%v", calls.Load(), seenServiceTiers)
	}
	if res.Tier != "flex/none" {
		t.Fatalf("expected Tier=flex/none, got %q", res.Tier)
	}
	// 800k miss * 0.10 + 200k hit * 0.01 + 100k out * 0.50 = 0.08 + 0.002 + 0.05 = 0.132; * 0.5 = 0.066
	assertCostClose(res.CostUSD, 0.066)

	// 2. Requested flex, response echoes service_tier="default" -> 1.0x cost, Tier="std/none"
	resetReqLog()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"default",
			"choices":[{"message":{"content":"Default echoed"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	res, err = CallOpenAI(context.Background(), "hello", 0, "run")
	if err != nil {
		t.Fatalf("CallOpenAI default-echo failed: %v", err)
	}
	if res.Tier != "std/none" {
		t.Fatalf("expected Tier=std/none, got %q", res.Tier)
	}
	assertCostClose(res.CostUSD, 0.132)

	// 3. Flex capacity 429 (flex_unavailable) retries once without service_tier -> 1.0x cost, Tier="std/low"
	resetReqLog()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		if _, has := body["service_tier"]; has {
			return makeJSONResponse(http.StatusTooManyRequests, `{"error":{"code":"flex_unavailable","message":"Resource unavailable"}}`), nil
		}
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"default",
			"choices":[{"message":{"content":"Standard fallback OK"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	res, err = CallOpenAI(context.Background(), "hello", 0, "hygiene")
	if err != nil {
		t.Fatalf("expected flex capacity fallback to succeed, got %v", err)
	}
	if calls.Load() != 2 || len(seenServiceTiers) != 2 || seenServiceTiers[0] != "flex" || seenServiceTiers[1] != nil {
		t.Fatalf("expected 2 calls [flex, nil], got calls=%d tiers=%v", calls.Load(), seenServiceTiers)
	}
	if res.Tier != "std/low" {
		t.Fatalf("expected Tier=std/low, got %q", res.Tier)
	}
	assertCostClose(res.CostUSD, 0.132)

	// 4. HTTP 400 mentioning service_tier retries once without service_tier
	resetReqLog()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		if _, has := body["service_tier"]; has {
			return makeJSONResponse(http.StatusBadRequest, `{"error":{"message":"Unsupported parameter: service_tier"}}`), nil
		}
		return makeJSONResponse(http.StatusOK, `{
			"choices":[{"message":{"content":"400 fallback OK"}}],
			"usage":{"prompt_tokens":1000,"completion_tokens":100}
		}`), nil
	}
	res, err = CallOpenAI(context.Background(), "hello", 0, "run")
	if err != nil || calls.Load() != 2 || res.Tier != "std/none" {
		t.Fatalf("expected HTTP 400 service_tier fallback, err=%v calls=%d res=%+v", err, calls.Load(), res)
	}

	// 5. Quota errors (429 insufficient_quota and 402) do NOT retry standard & record cooldown via InvokeWithFallback
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"429_quota", http.StatusTooManyRequests, `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`},
		{"402_payment", http.StatusPaymentRequired, `{"error":{"message":"Insufficient balance"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ClearQuotaCooldown("openai")
			resetReqLog()
			handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
				return makeJSONResponse(tc.status, tc.body), nil
			}
			var stderr bytes.Buffer
			got, reason := InvokeWithFallback(context.Background(), "openai", false, "hello", 0, "run", &stderr)
			if got != nil || reason == "" {
				t.Fatalf("expected failure for %s, got res=%v reason=%q", tc.name, got, reason)
			}
			if calls.Load() != 1 {
				t.Fatalf("expected 1 HTTP call (no flex->std retry on quota), got %d", calls.Load())
			}
			if GetQuotaCooldown("openai") == nil {
				t.Fatalf("expected openai quota cooldown recorded for %s", tc.name)
			}
		})
	}
	ClearQuotaCooldown("openai")

	// 6. CTX_OPENAI_FLEX_FALLBACK=0 prevents fallback on flex_unavailable
	t.Setenv("CTX_OPENAI_FLEX_FALLBACK", "0")
	resetReqLog()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusTooManyRequests, `{"error":{"code":"flex_unavailable","message":"Resource unavailable"}}`), nil
	}
	if _, err = CallOpenAI(context.Background(), "hello", 0, "run"); err == nil {
		t.Fatal("expected error when CTX_OPENAI_FLEX_FALLBACK=0")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 call when flex fallback disabled, got %d", calls.Load())
	}
	t.Setenv("CTX_OPENAI_FLEX_FALLBACK", "")

	// 7. CTX_OPENAI_SERVICE_TIER=standard/default/off omits service_tier, 1.0x cost, Tier="std/none", badge="FLAT"
	for _, tierVal := range []string{"standard", "default", "off"} {
		t.Setenv("CTX_OPENAI_SERVICE_TIER", tierVal)
		if lbl := OpenAIBadgeLabel(); lbl != "FLAT" {
			t.Fatalf("tier=%q: expected badge FLAT, got %q", tierVal, lbl)
		}
		resetReqLog()
		handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
			return makeJSONResponse(http.StatusOK, `{
				"choices":[{"message":{"content":"Standard OK"}}],
				"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
			}`), nil
		}
		res, err = CallOpenAI(context.Background(), "hello", 0, "run")
		if err != nil {
			t.Fatalf("tier=%q: CallOpenAI failed: %v", tierVal, err)
		}
		if calls.Load() != 1 || len(seenServiceTiers) != 1 || seenServiceTiers[0] != nil {
			t.Fatalf("tier=%q: expected service_tier omitted, got calls=%d tiers=%v", tierVal, calls.Load(), seenServiceTiers)
		}
		if res.Tier != "std/none" {
			t.Fatalf("tier=%q: expected Tier=std/none, got %q", tierVal, res.Tier)
		}
		assertCostClose(res.CostUSD, 0.132)
	}
}

func TestDefaultFlexPrimaryAndLunaStandardFallback(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("OPENROUTER_BASE_URL", "https://openrouter.test/api/v1")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	assertCostClose := func(got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-12 {
			t.Fatalf("cost mismatch: got=%.12f want=%.12f", got, want)
		}
	}

	var oaCalls, orCalls atomic.Int32
	var seenServiceTiers []any
	var oaHandler func(r *http.Request, body map[string]any) (*http.Response, error)
	var orHandler func(r *http.Request) (*http.Response, error)

	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "openrouter.test" {
			orCalls.Add(1)
			if orHandler != nil {
				return orHandler(r)
			}
			return makeJSONResponse(http.StatusInternalServerError, `{"error":{"message":"should not call openrouter"}}`), nil
		}
		if r.URL.Host == "openai.test" {
			oaCalls.Add(1)
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			if v, ok := body["service_tier"]; ok {
				seenServiceTiers = append(seenServiceTiers, v)
			} else {
				seenServiceTiers = append(seenServiceTiers, nil)
			}
			return oaHandler(r, body)
		}
		return makeJSONResponse(http.StatusNotFound, `{}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	resetLog := func() {
		oaCalls.Store(0)
		orCalls.Store(0)
		seenServiceTiers = nil
	}

	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"default",
			"choices":[{"message":{"content":"Luna Standard Primary OK"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	var stderr bytes.Buffer
	// 1a. Default (DefaultBackend="openai", unset CTX_OPENAI_SERVICE_TIER, allowFallback=true) -> Luna Standard primary, 100% cost, 0 openrouter calls
	resetLog()
	res, reason := InvokeWithFallback(context.Background(), DefaultBackend, true, "hello", 0, "run", &stderr)
	if res == nil || reason != "" {
		t.Fatalf("expected default Luna Standard primary to succeed, got res=%v reason=%q stderr=%s", res, reason, stderr.String())
	}
	if oaCalls.Load() != 1 || orCalls.Load() != 0 || len(seenServiceTiers) != 1 || seenServiceTiers[0] != nil {
		t.Fatalf("unexpected default calls/tiers: oa=%d or=%d tiers=%v", oaCalls.Load(), orCalls.Load(), seenServiceTiers)
	}
	if res.Tier != "std/none" {
		t.Fatalf("expected Tier=std/none, got %q", res.Tier)
	}
	assertCostClose(res.CostUSD, 0.132)

	// 1b. Default Luna Standard HTTP 500 -> falls back to OpenRouter (1 oa call + 1 or call)
	resetLog()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusInternalServerError, `{"error":{"message":"server error"}}`), nil
	}
	orHandler = func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"model":"deepseek/deepseek-v4.1-flash-1017",
			"provider":"DeepInfra",
			"choices":[{"message":{"content":"OpenRouter Fallback OK"}}],
			"usage":{"prompt_tokens":100,"completion_tokens":10,"cost":0.00012}
		}`), nil
	}
	stderr.Reset()
	res, reason = InvokeWithFallback(context.Background(), DefaultBackend, true, "hello", 0, "run", &stderr)
	if res == nil || reason != "" || res.Provider != "openrouter" || oaCalls.Load() != 1 || orCalls.Load() != 1 {
		t.Fatalf("expected OpenAI Standard 500 to fall back to OpenRouter, res=%+v reason=%q oa=%d or=%d", res, reason, oaCalls.Load(), orCalls.Load())
	}
	orHandler = nil

	// 1c. Explicit backend="flex" (allowFallback=true) -> Flex primary, 50% cost, 0 openrouter calls
	resetLog()
	stderr.Reset()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"flex",
			"choices":[{"message":{"content":"Flex Primary OK"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "flex", true, "hello", 0, "run", &stderr)
	if res == nil || reason != "" {
		t.Fatalf("expected flex primary to succeed, got res=%v reason=%q stderr=%s", res, reason, stderr.String())
	}
	if oaCalls.Load() != 1 || orCalls.Load() != 0 || len(seenServiceTiers) != 1 || seenServiceTiers[0] != "flex" {
		t.Fatalf("unexpected calls/tiers: oa=%d or=%d tiers=%v", oaCalls.Load(), orCalls.Load(), seenServiceTiers)
	}
	if res.Tier != "flex/none" {
		t.Fatalf("expected Tier=flex/none, got %q", res.Tier)
	}
	assertCostClose(res.CostUSD, 0.066)

	// 2. Flex HTTP 429 (flex_unavailable) -> falls back to Luna Standard (service_tier omitted), 100% cost
	resetLog()
	stderr.Reset()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		if _, has := body["service_tier"]; has {
			return makeJSONResponse(http.StatusTooManyRequests, `{"error":{"code":"flex_unavailable","message":"Resource unavailable"}}`), nil
		}
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"default",
			"choices":[{"message":{"content":"Luna Fallback OK"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "flex", true, "hello", 0, "run", &stderr)
	if res == nil || reason != "" {
		t.Fatalf("expected flex 429 fallback to succeed, got res=%v reason=%q stderr=%s", res, reason, stderr.String())
	}
	if oaCalls.Load() != 2 || orCalls.Load() != 0 || len(seenServiceTiers) != 2 || seenServiceTiers[0] != "flex" || seenServiceTiers[1] != nil {
		t.Fatalf("expected 2 oa calls [flex, nil], 0 or calls, got oa=%d or=%d tiers=%v", oaCalls.Load(), orCalls.Load(), seenServiceTiers)
	}
	if !strings.Contains(stderr.String(), "falling back to openai (std)") {
		t.Fatalf("expected stderr to mention 'falling back to openai (std)', got %q", stderr.String())
	}
	if res.Tier != "std/none" {
		t.Fatalf("expected Tier=std/none, got %q", res.Tier)
	}
	assertCostClose(res.CostUSD, 0.132)

	// 2b. 3-stage flex fallback: Flex 429 -> Luna Std 500 -> OpenRouter OK
	resetLog()
	stderr.Reset()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		if _, has := body["service_tier"]; has {
			return makeJSONResponse(http.StatusTooManyRequests, `{"error":{"code":"flex_unavailable","message":"Resource unavailable"}}`), nil
		}
		return makeJSONResponse(http.StatusInternalServerError, `{"error":{"message":"std 500"}}`), nil
	}
	orHandler = func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"model":"deepseek/deepseek-v4.1-flash-1017",
			"provider":"DeepSeek",
			"choices":[{"message":{"content":"3-Stage OpenRouter OK"}}],
			"usage":{"prompt_tokens":200,"completion_tokens":20,"cost":0.00002}
		}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "flex", true, "hello", 0, "run", &stderr)
	if res == nil || reason != "" || res.Provider != "openrouter" || oaCalls.Load() != 2 || orCalls.Load() != 1 {
		t.Fatalf("expected 3-stage flex->std->openrouter fallback, res=%+v reason=%q oa=%d or=%d", res, reason, oaCalls.Load(), orCalls.Load())
	}

	// 3. Flex timeout -> falls back to Luna Standard, 100% cost
	orHandler = nil
	t.Setenv("CTX_FILTER_TIMEOUT_S", "0.15")
	resetLog()
	stderr.Reset()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		if _, has := body["service_tier"]; has {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"default",
			"choices":[{"message":{"content":"Luna Timeout Fallback OK"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "flex", true, "hello", 0, "run", &stderr)
	if res == nil || reason != "" {
		t.Fatalf("expected flex timeout fallback to succeed, got res=%v reason=%q stderr=%s", res, reason, stderr.String())
	}
	if oaCalls.Load() != 2 || orCalls.Load() != 0 || res.Tier != "std/none" {
		t.Fatalf("unexpected timeout fallback result: oa=%d or=%d res=%+v", oaCalls.Load(), orCalls.Load(), res)
	}
	assertCostClose(res.CostUSD, 0.132)
	t.Setenv("CTX_FILTER_TIMEOUT_S", "")

	// 4. Flex quota errors (429 insufficient_quota & 402) skip Luna Standard (only 1 oa call) and fall back to OpenRouter
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"429_quota", http.StatusTooManyRequests, `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`},
		{"402_payment", http.StatusPaymentRequired, `{"error":{"message":"Insufficient balance"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ClearQuotaCooldown("openai")
			ClearQuotaCooldown("openrouter")
			resetLog()
			stderr.Reset()
			oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
				return makeJSONResponse(tc.status, tc.body), nil
			}
			orHandler = func(r *http.Request) (*http.Response, error) {
				return makeJSONResponse(http.StatusOK, `{
					"model":"deepseek/deepseek-v4.1-flash-1017",
					"provider":"DeepInfra",
					"choices":[{"message":{"content":"OpenRouter Saved Quota"}}],
					"usage":{"prompt_tokens":100,"completion_tokens":10,"cost":0.00001}
				}`), nil
			}
			got, rsn := InvokeWithFallback(context.Background(), "flex", true, "hello", 0, "run", &stderr)
			if got == nil || rsn != "" || got.Provider != "openrouter" {
				t.Fatalf("%s: expected flex quota to skip std and succeed via openrouter, got res=%v reason=%q", tc.name, got, rsn)
			}
			if oaCalls.Load() != 1 || orCalls.Load() != 1 {
				t.Fatalf("%s: expected 1 oa call (skipped std) & 1 or call, got oa=%d or=%d", tc.name, oaCalls.Load(), orCalls.Load())
			}
			if GetQuotaCooldown("openai") == nil {
				t.Fatalf("%s: expected openai cooldown recorded", tc.name)
			}
			// If OpenRouter is also cooled down, subsequent call aborts with 0 HTTP calls
			RecordQuotaCooldown("openrouter", "http_402")
			beforeOA, beforeOR := oaCalls.Load(), orCalls.Load()
			got2, rsn2 := InvokeWithFallback(context.Background(), "flex", true, "hello", 0, "run", &stderr)
			if got2 != nil || !strings.Contains(rsn2, "quota/budget cooldown") || oaCalls.Load() != beforeOA || orCalls.Load() != beforeOR {
				t.Fatalf("%s: expected dual cooldown abort with 0 HTTP calls, got res=%v reason=%q oa=%d or=%d", tc.name, got2, rsn2, oaCalls.Load(), orCalls.Load())
			}
		})
	}
	ClearQuotaCooldown("openai")
	ClearQuotaCooldown("openrouter")
	orHandler = nil

	// 5. Flex HTTP 401 does NOT retry Luna Standard (skips std; fails in 1 oa call if openrouter disabled)
	t.Setenv("OPENROUTER_API_KEY", "")
	resetLog()
	stderr.Reset()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusUnauthorized, `{"error":{"message":"Invalid API key"}}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "flex", false, "hello", 0, "run", &stderr)
	if res != nil || reason == "" || oaCalls.Load() != 1 || orCalls.Load() != 0 {
		t.Fatalf("expected 401 with --no-fallback to fail in 1 oa call, res=%v reason=%q oa=%d or=%d", res, reason, oaCalls.Load(), orCalls.Load())
	}
	// With fallback enabled, 401 skips std (1 oa call) and tries openrouter
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	resetLog()
	stderr.Reset()
	orHandler = func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"model":"deepseek/deepseek-v4.1-flash-1017",
			"provider":"DeepInfra",
			"choices":[{"message":{"content":"OR on 401"}}],
			"usage":{"prompt_tokens":100,"completion_tokens":10,"cost":0.00001}
		}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "flex", true, "hello", 0, "run", &stderr)
	if res == nil || reason != "" || oaCalls.Load() != 1 || orCalls.Load() != 1 {
		t.Fatalf("expected 401 with fallback to skip std and hit openrouter, res=%+v reason=%q oa=%d or=%d", res, reason, oaCalls.Load(), orCalls.Load())
	}
	orHandler = nil

	// 6. allowFallback=false (--no-fallback) prevents Flex->Luna Standard fallback
	resetLog()
	stderr.Reset()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusTooManyRequests, `{"error":{"code":"flex_unavailable","message":"Resource unavailable"}}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "flex", false, "hello", 0, "run", &stderr)
	if res != nil || reason == "" || oaCalls.Load() != 1 || orCalls.Load() != 0 {
		t.Fatalf("expected --no-fallback to skip std & openrouter retry, res=%v reason=%q oa=%d or=%d", res, reason, oaCalls.Load(), orCalls.Load())
	}

	// 7. backend="luna" with allowFallback=false omits service_tier, returns Tier="std/none", 100% cost
	resetLog()
	stderr.Reset()
	oaHandler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"choices":[{"message":{"content":"Luna Direct OK"}}],
			"usage":{"prompt_tokens":1000000,"completion_tokens":100000,"prompt_tokens_details":{"cached_tokens":200000}}
		}`), nil
	}
	res, reason = InvokeWithFallback(context.Background(), "luna", false, "hello", 0, "run", &stderr)
	if res == nil || reason != "" {
		t.Fatalf("expected luna direct to succeed, got res=%v reason=%q", res, reason)
	}
	if oaCalls.Load() != 1 || orCalls.Load() != 0 || len(seenServiceTiers) != 1 || seenServiceTiers[0] != nil {
		t.Fatalf("expected 1 oa call with service_tier omitted, got oa=%d or=%d tiers=%v", oaCalls.Load(), orCalls.Load(), seenServiceTiers)
	}
	if res.Tier != "std/none" {
		t.Fatalf("expected Tier=std/none, got %q", res.Tier)
	}
	assertCostClose(res.CostUSD, 0.132)

	// 8. BuildStatsSnapshot defaults to DefaultBackend="openai" and Badges.OpenAI="FLAT"
	snap := BuildStatsSnapshot(context.Background(), false, true, 10)
	if snap.DefaultBackend != "openai" || snap.Badges.OpenAI != "FLAT" {
		t.Fatalf("unexpected snapshot defaults: DefaultBackend=%q Badges.OpenAI=%q", snap.DefaultBackend, snap.Badges.OpenAI)
	}
}

func TestPrestripBuildLogTestsDockerAndDrainFolding(t *testing.T) {
	var lines []string
	// Passing Go, pytest, Playwright, Unity lines
	for i := 0; i < 12; i++ {
		lines = append(lines,
			fmt.Sprintf("=== RUN   TestCase%d", i),
			fmt.Sprintf("--- PASS: TestCase%d (0.01s)", i),
			fmt.Sprintf("tests/test_api.py::test_ok_%d PASSED [ 50%%]", i),
			fmt.Sprintf("  ✓ passing spec %d (12ms)", i),
			fmt.Sprintf("test_foo.c:%d:test_case_%d:PASS", 10+i, i),
		)
	}
	// Docker/APT/esptool progress & verbose compiler cmd
	lines = append(lines,
		"#5 1.23 Get:1 http://deb.debian.org/debian bookworm InRelease",
		"Preparing to unpack .../libfoo_1.0_amd64.deb ...",
		"Unpacking libfoo (1.0) ...",
		"Writing at 0x00010000... (100 %)",
		"Hash of data verified.",
		"xtensa-esp32-elf-gcc -I/opt/esp/idf/components/a -I/opt/esp/idf/components/b -I/opt/esp/idf/components/c -DIDF_VER=5.3 -DMBEDTLS_CONFIG_FILE=\\\"m.h\\\" -O2 -Wall -c main.c -o main.c.obj",
		"Compiling src/driver.c ...",
		"Checking types in driver.c ...",
	)
	// Signal error that MUST be preserved (along with its ±2 context lines)
	lines = append(lines, "src/driver.c:88:12: error: invalid conversion in foo()")
	// Repetitive timestamped runtime log lines (500 lines)
	for i := 0; i < 500; i++ {
		lines = append(lines, fmt.Sprintf("2026-12-09T23:00:%02d.%03dZ INFO worker poll tick=%d addr=0x%08x", i%60, i%1000, i, 0x1000+i))
	}
	// Keep tail intact
	lines = append(lines, "SUMMARY: 1 failed, 60 passed")

	raw := []byte(strings.Join(lines, "\n") + "\n")
	stripped := PrestripBuildLog(raw)
	out := string(stripped)

	if !strings.Contains(out, "progress/noise lines stripped locally") {
		t.Fatalf("expected PrestripBuildLog header, got:\n%s", out)
	}
	if !strings.Contains(out, "src/driver.c:88:12: error: invalid conversion in foo()") {
		t.Fatalf("expected error line preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "SUMMARY: 1 failed, 60 passed") {
		t.Fatalf("expected tail line preserved, got:\n%s", out)
	}
	if strings.Contains(out, "--- PASS: TestCase0") || strings.Contains(out, "Writing at 0x00010000") || strings.Contains(out, "xtensa-esp32-elf-gcc") {
		t.Fatalf("expected passing/progress/compiler noise removed, got:\n%s", out)
	}
	if !FitsPassthrough(stripped) {
		t.Fatalf("expected folded/stripped log (%d bytes, %d lines) to fit FitsPassthrough", len(stripped), len(splitLinesLikePython(out)))
	}
}

func TestPrestripDiffExtendedAndPerFileCap(t *testing.T) {
	makeHunk := func(path string, count int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,%d +1,%d @@\n", path, path, path, path, count, count)
		for i := 0; i < count; i++ {
			fmt.Fprintf(&b, "+line_%d_in_%s\n", i, filepath.Base(path))
		}
		return b.String()
	}

	rawDiff := makeHunk("go.sum", 30) +
		makeHunk("proto/msg.pb.go", 30) +
		makeHunk("tests/__snapshots__/ui.snap", 30) +
		makeHunk("assets/logo.svg", 30) +
		makeHunk("big_generated_table.go", 500) +
		"diff --git a/.env.local b/.env.local\n--- a/.env.local\n+++ b/.env.local\n@@ -1 +1 @@\n+API_KEY=secret\n" +
		"diff --git a/internal/app.go b/internal/app.go\n--- a/internal/app.go\n+++ b/internal/app.go\n@@ -1 +1 @@\n-oldCall()\n+newCall()\n"

	stripped, hadSens := PrestripDiff([]byte(rawDiff), false)
	s := string(stripped)
	if !hadSens {
		t.Fatal("expected hadSensitive=true")
	}
	for _, skipped := range []string{"go.sum", "proto/msg.pb.go", "tests/__snapshots__/ui.snap", "assets/logo.svg"} {
		if !strings.Contains(s, "generated/lockfile skipped locally") || strings.Contains(s, "line_0_in_"+filepath.Base(skipped)) {
			t.Fatalf("expected %s hunk skipped, got:\n%s", skipped, s)
		}
	}
	if !strings.Contains(s, "diff lines in big_generated_table.go trimmed locally (504 lines total)") {
		t.Fatalf("expected big_generated_table.go hunk capped, got:\n%s", s)
	}
	if strings.Contains(s, "line_200_in_big_generated_table.go") || !strings.Contains(s, "line_499_in_big_generated_table.go") {
		t.Fatalf("expected middle of capped hunk omitted and tail kept, got:\n%s", s)
	}
	if strings.Contains(s, "API_KEY=secret") || !strings.Contains(s, "+newCall()") {
		t.Fatalf("expected sensitive file redacted and normal diff preserved, got:\n%s", s)
	}
}

func TestDiffModePassthroughAndResponseCache(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	if got := ResolveOpenAIEffort("read"); got != "none" {
		t.Fatalf("expected read effort 'none', got %q", got)
	}
	if got := ResolveOpenAIEffort("hygiene"); got != "low" {
		t.Fatalf("expected hygiene effort 'low', got %q", got)
	}

	var oaCalls atomic.Int32
	var seenQueries []string
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := oaCalls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		seenQueries = append(seenQueries, string(raw))
		return makeJSONResponse(http.StatusOK, fmt.Sprintf(`{
			"service_tier":"default",
			"choices":[{"message":{"content":"Antwort #%d"}}],
			"usage":{"prompt_tokens":2000,"completion_tokens":15}
		}`, n)), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	// 1. Small diff via RunCLI takes pass-direct with 0 HTTP calls
	smallDiff := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "diff"}, strings.NewReader(smallDiff), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 0 || out.String() != smallDiff {
		t.Fatalf("expected small diff passthrough with 0 HTTP calls, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	// 2. Two identical large `read` calls: 1st hits API, 2nd hits SHA-256 cache (0 HTTP calls, $0.0000)
	tmp := t.TempDir()
	bigGo := filepath.Join(tmp, "big.go")
	var src strings.Builder
	src.WriteString("package big\n")
	for i := 0; i < 250; i++ {
		fmt.Fprintf(&src, "func Fn%d() int { return %d }\n", i, i)
	}
	if err := os.WriteFile(bigGo, []byte(src.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "read", "-q", "Was macht big.go?", bigGo}, strings.NewReader(""), true, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "Antwort #1") {
		t.Fatalf("expected 1st read to call API once, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "read", "-q", "Was macht big.go?", bigGo}, strings.NewReader(""), true, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "Antwort #1") || !strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected 2nd identical read to hit cache (0 extra HTTP calls), code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	// Verify local cache-hit recorded with CostUSD == 0
	snap := BuildStatsSnapshot(context.Background(), false, true, 10)
	foundCacheHit := false
	for _, r := range snap.Recent {
		if r.Provider == "local" && r.Tier == "cache-hit" && r.CostUSD == 0 {
			foundCacheHit = true
		}
	}
	if !foundCacheHit {
		t.Fatalf("expected local cache-hit stat with cost 0, recent=%+v", snap.Recent)
	}

	// 3. Different -q question misses cache -> 2nd API call
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "read", "-q", "Wie viele Funktionen?", bigGo}, strings.NewReader(""), true, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 2 || !strings.Contains(out.String(), "Antwort #2") {
		t.Fatalf("expected different -q to miss cache, code=%d oa=%d out=%q", code, oaCalls.Load(), out.String())
	}

	// 4. CTX_FILTER_CACHE=0 bypasses cache -> 3rd API call
	t.Setenv("CTX_FILTER_CACHE", "0")
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "read", "-q", "Was macht big.go?", bigGo}, strings.NewReader(""), true, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 3 || !strings.Contains(out.String(), "Antwort #3") {
		t.Fatalf("expected CTX_FILTER_CACHE=0 to bypass cache, code=%d oa=%d out=%q", code, oaCalls.Load(), out.String())
	}
}

func TestTeeRawLogArchivingRedactionAndRingbuffer(t *testing.T) {
	_, stateDir, _ := setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	extractTeePath := func(outStr string) string {
		for _, ln := range strings.Split(outStr, "\n") {
			for _, prefix := range []string{"[Raw-Log: ", "[Roh-Log: "} {
				if strings.HasPrefix(ln, prefix) && strings.HasSuffix(ln, "]") {
					return strings.TrimSuffix(strings.TrimPrefix(ln, prefix), "]")
				}
			}
		}
		return ""
	}

	// 1. Failed `run` compressed via pass-strip archives redacted raw log & emits [Roh-Log: <path>]
	var out, errBuf bytes.Buffer
	script := `i=1; while [ $i -le 140 ]; do echo "[$i/140] Building C object file_${i}.c.obj"; i=$((i+1)); done; echo "\033[31msrc/main.c:42: error: fail with sk-testsecret12345678901234567890 and ghp_abcdefghijklmnopqrstuvwx\033[0m"; exit 2`
	code := RunCLI([]string{"ctx", "run", "sh", "-c", script}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 2 {
		t.Fatalf("expected exit 2, got %d (out=%q err=%q)", code, out.String(), errBuf.String())
	}
	teePath1 := extractTeePath(out.String())
	if teePath1 == "" || !strings.HasPrefix(teePath1, filepath.Join(stateDir, "tee")+string(filepath.Separator)) {
		t.Fatalf("expected [Raw-Log: ...] in stateDir/tee, got out=%q", out.String())
	}
	info, err := os.Stat(teePath1)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 tee file at %s, err=%v info=%v", teePath1, err, info)
	}
	rawBytes, err := os.ReadFile(teePath1)
	if err != nil {
		t.Fatal(err)
	}
	rawTxt := string(rawBytes)
	if !strings.Contains(rawTxt, "[1/140] Building C object file_1.c.obj") || !strings.Contains(rawTxt, "src/main.c:42: error:") {
		t.Fatalf("expected full raw log preserved in %s, got:\n%s", teePath1, rawTxt)
	}
	if strings.Contains(rawTxt, "sk-testsecret") || strings.Contains(rawTxt, "ghp_abcdefgh") || !strings.Contains(rawTxt, "[REDACTED]") {
		t.Fatalf("expected secrets redacted in tee file, got:\n%s", rawTxt)
	}
	if strings.Contains(rawTxt, "\x1b[31m") {
		t.Fatalf("expected ANSI stripped in tee file, got:\n%s", rawTxt)
	}

	// 2. Failed `run` handled by mocked LLM also archives raw log
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"default",
			"choices":[{"message":{"content":"LLM Fehler-Zusammenfassung"}}],
			"usage":{"prompt_tokens":500,"completion_tokens":20}
		}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	out.Reset()
	errBuf.Reset()
	llmScript := `i=1; while [ $i -le 130 ]; do echo "unique diagnostic line number $i for llm"; i=$((i+1)); done; echo "fatal crash at line 99"; exit 3`
	code = RunCLI([]string{"ctx", "run", "sh", "-c", llmScript}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 3 {
		t.Fatalf("expected exit 3, got %d", code)
	}
	if teePathLLM := extractTeePath(out.String()); teePathLLM == "" {
		t.Fatalf("expected [Roh-Log: ...] after LLM run, got:\n%s", out.String())
	}

	// 3. A short verbatim pass-direct failed run preserves stdout and does NOT pollute tee.
	beforeFiles, _ := os.ReadDir(filepath.Join(stateDir, "tee"))
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", "echo short fail; exit 4"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 4 || out.String() != "short fail\n" || extractTeePath(out.String()) != "" || extractTeePath(errBuf.String()) != "" {
		t.Fatalf("expected short verbatim failed run NOT to emit tee, code=%d out=%q stderr=%q", code, out.String(), errBuf.String())
	}
	afterFiles, _ := os.ReadDir(filepath.Join(stateDir, "tee"))
	if len(afterFiles) != len(beforeFiles) {
		t.Fatalf("expected no tee file created on verbatim pass-direct failure, before=%d after=%d", len(beforeFiles), len(afterFiles))
	}

	// 4. Large piped `log` (>= 16 KB) creates log_stdin tee file; file-based `log <file>` does NOT
	var bigLog strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&bigLog, "2026-12-09T23:00:00Z INFO subsystem component-%d processed batch item payload=%020d\n", i%7, i)
	}
	bigLog.WriteString("panic: runtime failure in piped log\n")
	if bigLog.Len() < TeeMinArchiveBytes {
		t.Fatalf("test setup bug: bigLog %d < %d", bigLog.Len(), TeeMinArchiveBytes)
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "log"}, strings.NewReader(bigLog.String()), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected piped log exit 0, got %d (err=%q)", code, errBuf.String())
	}
	if pipeTee := extractTeePath(out.String()); pipeTee == "" || !strings.Contains(filepath.Base(pipeTee), "log_stdin") {
		t.Fatalf("expected log_stdin tee file for large piped log, got out=%q", out.String())
	}

	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "app.log")
	if err := os.WriteFile(logFile, []byte(bigLog.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "log", logFile}, strings.NewReader(""), true, &out, false, &errBuf, nil)
	if code != 0 || extractTeePath(out.String()) != "" {
		t.Fatalf("expected file-based log NOT to create duplicate tee, code=%d out=%q", code, out.String())
	}

	// 5. Ringbuffer pruning with CTX_FILTER_TEE_MAX_FILES=3
	t.Setenv("CTX_FILTER_TEE_MAX_FILES", "3")
	for i := 0; i < 5; i++ {
		if p := SaveTeeRawLog(fmt.Sprintf("ring_%d", i), []byte(fmt.Sprintf("log payload %d\n", i))); p == "" {
			t.Fatalf("expected SaveTeeRawLog #%d to succeed", i)
		}
	}
	ringEntries, err := os.ReadDir(filepath.Join(stateDir, "tee"))
	if err != nil {
		t.Fatal(err)
	}
	logCount := 0
	for _, ent := range ringEntries {
		if strings.HasSuffix(ent.Name(), ".log") {
			logCount++
		}
	}
	if logCount != 3 {
		t.Fatalf("expected ringbuffer pruned to 3 .log files, got %d", logCount)
	}

	// 6. CTX_FILTER_TEE=0 disables archiving completely
	t.Setenv("CTX_FILTER_TEE", "0")
	if p := SaveTeeRawLog("disabled", []byte("should not save\n")); p != "" {
		t.Fatalf("expected CTX_FILTER_TEE=0 to disable archiving, got %q", p)
	}
}

func TestCmdSlugAndStatsAudit(t *testing.T) {
	_, stateDir, _ := setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"service_tier":"default",
			"choices":[{"message":{"content":"LLM Zusammenfassung"}}],
			"usage":{"prompt_tokens":400,"completion_tokens":20}
		}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	// 1. `run` records cmd_slug for pass-direct, pass-strip, and cloud LLM calls
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "run", "echo", "hello-slug"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected pass-direct run exit 0, got %d (err=%q)", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	stripScript := `i=1; while [ $i -le 130 ]; do echo "unique slug log line $i"; i=$((i+1)); done`
	code = RunCLI([]string{"ctx", "run", "sh", "-c", stripScript}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected pass-strip run exit 0, got %d (err=%q)", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	llmScript := `i=1; while [ $i -le 130 ]; do echo "error: subsystem_${i} failed check_$(($i % 17)) at offset_${i}"; i=$((i+1)); done`
	localEntries := LoadStatsFile(StatsPathFor("local"), "local")
	if len(localEntries) < 2 || localEntries[0].CmdSlug != "echo_hello-slug" || localEntries[1].CmdSlug != "sh_-c" {
		t.Fatalf("expected cmd_slug=echo_hello-slug & sh_-c in local stats, got %+v", localEntries)
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", llmScript}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected llm run exit 0, got %d (err=%q)", code, errBuf.String())
	}
	oaEntries := LoadStatsFile(StatsPathFor("openai"), "openai")
	if len(oaEntries) == 0 || oaEntries[len(oaEntries)-1].CmdSlug != "sh_-c" {
		t.Fatalf("expected cmd_slug=sh_-c in openai stats, got %+v", oaEntries)
	}

	// 2. Populate synthetic multi-day entries + tee file for BuildAuditReport / CLI --audit
	nowLocal := time.Now()
	nowUTC := nowLocal.UTC()
	todayStr := nowLocal.Format("2006-01-02")
	prevDayLocal := nowLocal.AddDate(0, 0, -2)
	prevDayStr := prevDayLocal.Format("2006-01-02")
	ts1 := nowUTC.Add(-2 * time.Hour).Format(time.RFC3339)
	ts2 := nowUTC.Add(-90 * time.Minute).Format(time.RFC3339)
	ts3 := nowUTC.Add(-45 * time.Minute).Format(time.RFC3339)
	ts4 := nowUTC.Add(-35 * time.Minute).Format(time.RFC3339)
	ts5 := nowUTC.Add(-20 * time.Minute).Format(time.RFC3339)
	tsPrev := prevDayLocal.UTC().Format(time.RFC3339)

	cacheTier := "cache-hit"
	stripTier := "pass-strip"
	directTier := "pass-direct"
	stdTier := "standard"

	if err := os.MkdirAll(filepath.Dir(StatsPathFor("openai")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(StatsPathFor("local")), 0o755); err != nil {
		t.Fatal(err)
	}

	synthCloud := []RawEntry{
		{
			TS: tsPrev, Date: prevDayStr, CWD: "/tmp/ws-alpha", Mode: "run", CmdSlug: "idf-docker_sh",
			Backend: "gpt-6-luna", Tier: &stdTier, ElapsedS: 3.0, RawTokens: 5000, FilteredTokens: 500,
			PromptTokens: 4200, CompletionTokens: 100, CostUSD: 0.0020, PrestripSavedTokens: 1000,
		},
		{
			TS: ts1, Date: todayStr, CWD: "/tmp/ws-alpha", Mode: "run", CmdSlug: "idf-docker_sh",
			Backend: "gpt-6-luna", Tier: &stdTier, ElapsedS: 24.5, RawTokens: 90000, FilteredTokens: 1200,
			PromptTokens: 70000, CompletionTokens: 300, CostUSD: 0.0150, PrestripSavedTokens: 20000,
		},
		{
			TS: ts2, Date: todayStr, CWD: "/tmp/ws-alpha", Mode: "diff",
			Backend: "gpt-6-luna", Tier: &stdTier, ElapsedS: 2.0, RawTokens: 1000, FilteredTokens: 1200,
			PromptTokens: 1100, CompletionTokens: 200, CostUSD: 0.0010,
		},
		{
			TS: ts3, Date: todayStr, CWD: "/tmp/ws-beta", Mode: "run", CmdSlug: "pytest",
			Backend: "gpt-6-luna", Tier: &stdTier, ElapsedS: 4.0, RawTokens: 10000, FilteredTokens: 400,
			PromptTokens: 8000, CompletionTokens: 100, CostUSD: 0.0030,
		},
		{
			TS: ts4, Date: todayStr, CWD: "/tmp/ws-beta", Mode: "run", CmdSlug: "pytest",
			Backend: "gpt-6-luna", Tier: &stdTier, ElapsedS: 4.2, RawTokens: 10050, FilteredTokens: 410,
			PromptTokens: 8050, CompletionTokens: 100, CostUSD: 0.0030,
		},
	}
	var oaLines strings.Builder
	for _, e := range synthCloud {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		oaLines.Write(b)
		oaLines.WriteByte('\n')
	}
	if err := os.WriteFile(StatsPathFor("openai"), []byte(oaLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	synthLocal := []RawEntry{
		{
			TS: ts5, Date: todayStr, CWD: "/tmp/ws-beta", Mode: "run", CmdSlug: "pytest",
			Backend: "ctx (local-cache)", Tier: &cacheTier, ElapsedS: 0.01,
			RawTokens: 8000, FilteredTokens: 400, IsLocal: true, CostUSD: 0.0,
		},
		{
			TS: ts5, Date: todayStr, CWD: "/tmp/ws-alpha", Mode: "run", CmdSlug: "go_test",
			Backend: "ctx (local)", Tier: &stripTier, ElapsedS: 0.2,
			RawTokens: 5000, FilteredTokens: 300, IsLocal: true, CostUSD: 0.0,
		},
		{
			TS: ts5, Date: todayStr, CWD: "/tmp/ws-alpha", Mode: "run", CmdSlug: "echo",
			Backend: "ctx (local)", Tier: &directTier, ElapsedS: 0.05,
			RawTokens: 100, FilteredTokens: 100, IsLocal: true, CostUSD: 0.0,
		},
	}
	var locLines strings.Builder
	for _, e := range synthLocal {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		locLines.Write(b)
		locLines.WriteByte('\n')
	}
	if err := os.WriteFile(StatsPathFor("local"), []byte(locLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	teePath := SaveTeeRawLog("idf-docker_sh", []byte("synthetic failing build log\nerror: boom\n"))
	if teePath == "" || !strings.HasPrefix(teePath, filepath.Join(stateDir, "tee")) {
		t.Fatalf("expected SaveTeeRawLog in %s/tee, got %q", stateDir, teePath)
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "stats", "--audit", "--days", "7", "--json"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected stats --audit --json exit 0, got %d (err=%q)", code, errBuf.String())
	}

	var rep AuditReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid audit json: %v\nraw=%s", err, out.String())
	}
	if !rep.StatsReadable || len(rep.UnreadablePaths) != 0 {
		t.Fatalf("expected stats_readable=true, got readable=%v unreadable=%v", rep.StatsReadable, rep.UnreadablePaths)
	}
	if rep.WindowTotal.Calls != 8 || rep.Last24h.Calls != 7 {
		t.Fatalf("unexpected call counts: window=%d last24h=%d", rep.WindowTotal.Calls, rep.Last24h.Calls)
	}
	if rep.Last24h.CacheHits != 1 || rep.Last24h.PassStrip != 1 || rep.Last24h.PassDirectCalls != 1 {
		t.Fatalf("unexpected local breakdown in last24h: %+v", rep.Last24h)
	}
	if len(rep.Daily) != 2 {
		t.Fatalf("expected 2 daily buckets, got %d (%+v)", len(rep.Daily), rep.Daily)
	}
	if len(rep.TopByCost) == 0 || rep.TopByCost[0].Key != "run:idf-docker_sh" {
		t.Fatalf("expected run:idf-docker_sh as top cost driver, got %+v", rep.TopByCost)
	}
	if len(rep.Anomalies24h.LargePayloads) != 1 || rep.Anomalies24h.LargePayloads[0].PostPrestripTokens != 70000 {
		t.Fatalf("expected 1 large payload (70k), got %+v", rep.Anomalies24h.LargePayloads)
	}
	if len(rep.Anomalies24h.SlowCalls) != 1 || rep.Anomalies24h.SlowCalls[0].ElapsedS != 24.5 {
		t.Fatalf("expected 1 slow call (24.5s), got %+v", rep.Anomalies24h.SlowCalls)
	}
	if len(rep.Anomalies24h.LowSavings) != 1 || rep.Anomalies24h.LowSavings[0].Mode != "diff" {
		t.Fatalf("expected 1 low/negative savings diff outlier, got %+v", rep.Anomalies24h.LowSavings)
	}
	if rep.Anomalies24h.DuplicateSuspects != 1 {
		t.Fatalf("expected 1 duplicate suspect, got %d", rep.Anomalies24h.DuplicateSuspects)
	}
	if len(rep.TeeFiles) == 0 || rep.TeeFiles[0].Path != teePath {
		t.Fatalf("expected tee file %q in report, got %+v", teePath, rep.TeeFiles)
	}

	// Verify BuildStatsSnapshot populates CacheHit, Last7d, and CallEntry CmdSlug/token breakdown
	snap := BuildStatsSnapshot(context.Background(), false, true, 50)
	if snap.LocalBreakdown.CacheHit != 1 || snap.Last7d.All.Calls != 8 {
		t.Fatalf("expected CacheHit=1 and Last7d.Calls=8, got lb=%+v last7d=%+v", snap.LocalBreakdown, snap.Last7d.All)
	}
	foundSlug := false
	foundTokens := false
	for _, ce := range snap.Recent {
		if ce.CmdSlug == "idf-docker_sh" {
			foundSlug = true
			if ce.PromptTokens > 0 && ce.CompletionTokens > 0 {
				foundTokens = true
			}
		}
	}
	if !foundSlug || !foundTokens {
		t.Fatalf("expected CmdSlug and Prompt/Completion tokens in snapshot.Recent, got %+v", snap.Recent)
	}

	// 3. Text output and invalid --days handling
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "stats", "--audit", "--no-color"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), "run:idf-docker_sh") || !strings.Contains(out.String(), "ctx-filter Audit") {
		t.Fatalf("unexpected audit text output: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "stats", "--audit", "--days", "0"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 2 {
		t.Fatalf("expected exit 2 for --days 0, got %d", code)
	}
}

func TestStatsDrainAndClearCooldownJSON(t *testing.T) {
	setupIsolatedFilterEnv(t)

	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "stats", "--drain-spool", "--json"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected --drain-spool --json exit 0, got %d (err=%q)", code, errBuf.String())
	}
	if strings.Contains(out.String(), `"stats_readable"`) {
		t.Fatalf("expected DrainResult JSON, got audit output: %s", out.String())
	}
	var drainRes data.DrainResult
	if err := json.Unmarshal(out.Bytes(), &drainRes); err != nil || !drainRes.OK {
		t.Fatalf("unexpected DrainResult JSON: %+v err=%v raw=%s", drainRes, err, out.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "stats", "--clear-cooldown", "all", "--json"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("expected --clear-cooldown all --json exit 0, got %d (err=%q)", code, errBuf.String())
	}
	if strings.Contains(out.String(), `"stats_readable"`) {
		t.Fatalf("expected ClearCooldownResult JSON, got audit output: %s", out.String())
	}
	var clearRes data.ClearCooldownResult
	if err := json.Unmarshal(out.Bytes(), &clearRes); err != nil || !clearRes.OK {
		t.Fatalf("unexpected ClearCooldownResult JSON: %+v err=%v raw=%s", clearRes, err, out.String())
	}
}

func TestRepairLockSubcommand(t *testing.T) {
	setupIsolatedFilterEnv(t)

	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "repair-lock", "status"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("repair-lock status exit %d (err=%q)", code, errBuf.String())
	}
	var st data.RepairLockStatus
	if err := json.Unmarshal(out.Bytes(), &st); err != nil || st.ActiveLock != nil || st.UnfixableCacheActive {
		t.Fatalf("unexpected initial repair-lock status: %+v err=%v", st, err)
	}

	// Acquire lock
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "acquire", "--owner", "sess-1", "--reason", "parse bug"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("repair-lock acquire exit %d (err=%q)", code, errBuf.String())
	}
	var acq struct {
		State string `json:"state"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(out.Bytes(), &acq); err != nil || acq.State != "acquired" || acq.Token == "" {
		t.Fatalf("unexpected acquire payload: %q err=%v", out.String(), err)
	}

	// Second acquire sees locked (exit 10)
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "acquire", "--owner", "sess-2", "--reason", "other"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 10 {
		t.Fatalf("expected exit 10 when locked, got %d (%s)", code, out.String())
	}

	// Heartbeat extends TTL
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "heartbeat", "--token", acq.Token, "--ttl", "120"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), `"extended"`) {
		t.Fatalf("heartbeat failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Release unfixable triggers negative cache (exit 11 on next acquire)
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "release", "--token", acq.Token, "--status", "unfixable", "--summary", "http_402"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), `"released"`) {
		t.Fatalf("release unfixable failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "acquire", "--owner", "sess-2", "--reason", "retry"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 11 || !strings.Contains(out.String(), `"cached_unfixable"`) {
		t.Fatalf("expected exit 11 cached_unfixable, got code=%d out=%q", code, out.String())
	}

	// Status reflects unfixable_cache_active = true, then clear-cache resets it
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "status"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || json.Unmarshal(out.Bytes(), &st) != nil || !st.UnfixableCacheActive {
		t.Fatalf("expected unfixable_cache_active=true, got %+v", st)
	}
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "clear-cache"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), `"cleared"`) {
		t.Fatalf("clear-cache failed: code=%d out=%q", code, out.String())
	}

	// Re-acquire and release as fixed -> wait sees fixed (exit 0)
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "acquire", "--owner", "sess-1", "--reason", "bug"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || json.Unmarshal(out.Bytes(), &acq) != nil {
		t.Fatalf("re-acquire failed: code=%d out=%q", code, out.String())
	}
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "release", "--token", acq.Token, "--status", "fixed", "--summary", "patched"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 {
		t.Fatalf("release fixed failed: code=%d", code)
	}
	out.Reset()
	code = RunCLI([]string{"ctx", "repair-lock", "wait", "--timeout", "1"}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), `"fixed"`) {
		t.Fatalf("wait expected fixed exit 0, got code=%d out=%q", code, out.String())
	}
}

func TestAgentUsageAudit(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tRoot := TranscriptsDir()
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "self-conv-skip")

	makeLine := func(obj any) string {
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}

	// 1. Self session must be skipped
	selfLog := filepath.Join(tRoot, "self-conv-skip", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(selfLog), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(selfLog, []byte(makeLine(map[string]any{
		"type": "PLANNER_RESPONSE",
		"tool_calls": []map[string]any{
			{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("pytest -q")}},
		},
	})+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Session with mixed good & problematic agent patterns
	sess1Log := filepath.Join(tRoot, "conv-1", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(sess1Log), 0o755); err != nil {
		t.Fatal(err)
	}
	sess1Lines := []string{
		// Good ctx run --backend flex
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("/home/user/.local/bin/ctx --backend flex run pytest -q")}},
			},
		}),
		// Emitted tee log #1
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "[Roh-Log: /home/user/.local/state/ctx-filter/tee/1-pytest_q.log]",
		}),
		// Agent reads tee log #1 -> counts tee_opened_by_agent
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/home/user/.local/state/ctx-filter/tee/1-pytest_q.log")}},
			},
		}),
		// Another run with tee log #2, NOT read -> then re-run quickly -> counts tee_ignored_reruns
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("/home/user/.local/bin/ctx run ./scripts/run-mock-tests.sh")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "[Roh-Log: /home/user/.local/state/ctx-filter/tee/2-run-mock-tests_sh.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("/home/user/.local/bin/ctx run ./scripts/run-mock-tests.sh")}},
			},
		}),
		// Legacy agy-filter + ai-filter + redundant --backend openai
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("/home/user/.local/bin/agy-filter --backend openai diff")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("/home/user/.local/bin/ai-filter stats --json")}},
			},
		}),
		// Hook-guard violation (wrapping git push)
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("/home/user/.local/bin/ctx run git push origin main")}},
			},
		}),
		// Unwrapped heavy commands
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("gh run view 12345 --log-failed")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("pytest -q tests/")}},
			},
		}),
		// Self-repo Go test in ctx-filter MUST be excluded from unwrapped_heavy_commands
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("go test -C /home/user/Projects/ctx-filter -v ./...")}},
			},
		}),
		// Large read_file on .log (>200 lines), large code read_file (>300 lines), and excluded SKILL.md (>300 lines)
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/tmp/build.log")}},
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/repo/big.go")}},
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/repo/SKILL.md")}},
			},
		}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-240 of 500"}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-420 of 800"}),
		makeLine(map[string]any{"type": "GENERIC", "content": "Showing lines 1-400 of 400"}),
		// Research subagent with inherit instead of flash
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "invoke_subagent", "args": map[string]any{
					"TypeName": quoteArg("research"),
					"Role":     quoteArg("Codebase Survey"),
					"Model":    quoteArg("inherit"),
				}},
			},
		}),
	}
	if err := os.WriteFile(sess1Log, []byte(strings.Join(sess1Lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	au := BuildAgentUsageAudit(24)
	if !au.Readable {
		t.Fatalf("expected readable=true, got unreadable=%q", au.UnreadablePath)
	}
	if au.SessionsScanned != 1 || au.SessionsUsingFilter != 1 {
		t.Fatalf("expected 1 scanned & 1 using filter, got scanned=%d using=%d", au.SessionsScanned, au.SessionsUsingFilter)
	}
	if au.FilterInvocations != 4 || au.FlexInvocations != 1 || au.LegacyNameCalls != 2 || au.RedundantBackendFlags != 1 {
		t.Fatalf("unexpected filter counts: %+v", au)
	}
	if au.HookGuardViolations != 1 {
		t.Fatalf("expected 1 hook guard violation, got %d", au.HookGuardViolations)
	}
	if au.UnwrappedHeavyCommands != 2 {
		t.Fatalf("expected 2 unwrapped heavy commands (gh run view + pytest, excluding ctx-filter self-test), got %d (%+v)", au.UnwrappedHeavyCommands, au.UnwrappedHeavyPatterns)
	}
	if au.LargeReadFileCalls != 2 {
		t.Fatalf("expected 2 large read_file calls (excluding SKILL.md), got %d (%+v)", au.LargeReadFileCalls, au.LargeReadCategories)
	}
	if au.TeeEmitted != 2 || au.TeeOpenedByAgent != 1 || au.TeeIgnoredReruns != 1 {
		t.Fatalf("unexpected tee stats: emitted=%d opened=%d ignored=%d", au.TeeEmitted, au.TeeOpenedByAgent, au.TeeIgnoredReruns)
	}
	if au.ResearchNonFlashSub != 1 {
		t.Fatalf("expected 1 non-flash research subagent, got %d", au.ResearchNonFlashSub)
	}
	if len(au.CoachingSignals) < 4 {
		t.Fatalf("expected multiple coaching signals, got %+v", au.CoachingSignals)
	}
}

func TestAuditFixesRegressionSuite(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// 1. BuildTeeSlug with single-arg shell string containing '/'
	if got := BuildTeeSlug([]string{"go test ./internal/ui"}); got != "go_test" {
		t.Fatalf("expected BuildTeeSlug single-arg shell string -> go_test, got %q", got)
	}
	if got := BuildTeeSlug([]string{"sh", "-c", "echo hi"}); got != "sh_-c" {
		t.Fatalf("expected BuildTeeSlug multi-arg -> sh_-c, got %q", got)
	}

	// 2. parseTUIConfig rejects unknown flags
	if _, _, err := parseTUIConfig([]string{"--intervall", "5s"}); err == nil {
		t.Fatal("expected parseTUIConfig to reject unknown flag --intervall")
	}
	if _, _, err := parseTUIConfig([]string{"--bogus"}); err == nil {
		t.Fatal("expected parseTUIConfig to reject unknown flag --bogus")
	}

	// 3. stats --help & stats --reset=local
	var out, errBuf bytes.Buffer
	if code := RunCLI([]string{"ctx", "stats", "--help"}, strings.NewReader(""), false, &out, false, &errBuf, nil); code != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("expected stats --help exit 0 with Usage, got code=%d out=%q", code, out.String())
	}
	RecordLocalStats("map", 4000, 400, 0.01, "map (0-API)", "/tmp/ws", &errBuf)
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"ctx", "stats", "--reset=local"}, strings.NewReader(""), false, &out, false, &errBuf, nil); code != 0 || !strings.Contains(out.String(), "Local stats reset") {
		t.Fatalf("expected stats --reset=local to reset local stats, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 4. map --help, --max-lines=N, trailing --max-lines error; read --query=foo & trailing -q error
	out.Reset()
	if code := RunCLI([]string{"ctx", "map", "--help"}, strings.NewReader(""), false, &out, false, &errBuf, nil); code != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("expected map --help exit 0, got code=%d", code)
	}
	td := t.TempDir()
	sampleGo := filepath.Join(td, "sample.go")
	if err := os.WriteFile(sampleGo, []byte("package p\nfunc Hello() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := RunCLI([]string{"ctx", "map", "--max-lines=50", td}, strings.NewReader(""), false, &out, false, &errBuf, nil); code != 0 || !strings.Contains(out.String(), "func Hello") {
		t.Fatalf("expected map --max-lines=50 to succeed, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	if code := RunCLI([]string{"ctx", "map", "--max-lines"}, strings.NewReader(""), false, &out, false, &errBuf, nil); code == 0 {
		t.Fatal("expected error for trailing --max-lines without value")
	}
	if _, q, _, err := BuildReadPayload([]string{"--query=was macht Hello?", sampleGo}, MaxInputBytes); err != nil || q != "was macht Hello?" {
		t.Fatalf("expected BuildReadPayload --query=..., got q=%q err=%v", q, err)
	}
	if _, _, _, err := BuildReadPayload([]string{sampleGo, "-q"}, MaxInputBytes); err == nil {
		t.Fatal("expected BuildReadPayload to fail on trailing -q without value")
	}

	// 5. RenderStats shows cache-hit separately and colors negative Net5x red
	cacheTier := "cache-hit"
	negEntry := RawEntry{
		TS: time.Now().Format(time.RFC3339), Date: time.Now().Format("2006-01-02"),
		CWD: "/tmp/ws", Mode: "run", Backend: "gpt-6-luna", ElapsedS: 1.0,
		RawTokens: 100, FilteredTokens: 200, CostUSD: 1.0,
	}
	cacheEntry := RawEntry{
		TS: time.Now().Format(time.RFC3339), Date: time.Now().Format("2006-01-02"),
		CWD: "/tmp/ws", Mode: "run", Backend: "ctx (local-cache)", Tier: &cacheTier,
		ElapsedS: 0.01, RawTokens: 2000, FilteredTokens: 200, IsLocal: true,
	}
	if !appendPrimaryStats("openai", negEntry) || !appendPrimaryStats("local", cacheEntry) {
		t.Fatal("failed to seed primary stats")
	}
	rendered := RenderStats(true, &data.Balance{OK: true, Mode: "credits", Currency: "USD", Total: strPtr("50.00"), Limit: strPtr("60.00"), Usage: strPtr("10.00")}, true)
	if !strings.Contains(rendered, "cache-hit: 1") {
		t.Fatalf("expected cache-hit: 1 in RenderStats, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "$50.00 USD") || !strings.Contains(rendered, "Credits:") {
		t.Fatalf("expected OpenRouter credits balance in RenderStats, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "\033[1;31m") && !strings.Contains(rendered, "\033[31m") {
		t.Fatalf("expected red ANSI color for negative Net5x in RenderStats")
	}

	// 6. FetchOpenRouterBalanceDetailed handles key_limit, key_usage, and management credits
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v1/key":
			return makeJSONResponse(200, `{"data":{"limit":25.0,"limit_remaining":12.34,"usage":12.66,"usage_daily":0.05,"is_free_tier":false}}`), nil
		case "/api/v1/credits":
			return makeJSONResponse(200, `{"data":{"total_credits":50.0,"total_usage":14.25}}`), nil
		default:
			return makeJSONResponse(404, `{}`), nil
		}
	})
	t.Cleanup(func() { httpTransport = prevTransport })
	t.Setenv("OPENROUTER_BASE_URL", "https://openrouter.test/api/v1")
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	bal := FetchOpenRouterBalanceDetailed(context.Background(), 2*time.Second)
	if !bal.OK || bal.Mode != "key_limit" || bal.Total == nil || *bal.Total != "12.34" {
		t.Fatalf("expected FetchOpenRouterBalanceDetailed key_limit 12.34, got %+v", bal)
	}
	t.Setenv("OPENROUTER_MANAGEMENT_KEY", "or-mgmt-key")
	balMgmt := FetchOpenRouterBalanceDetailed(context.Background(), 2*time.Second)
	if !balMgmt.OK || balMgmt.Mode != "credits" || balMgmt.Total == nil || *balMgmt.Total != "35.75" {
		t.Fatalf("expected FetchOpenRouterBalanceDetailed credits 35.75, got %+v", balMgmt)
	}
	t.Setenv("OPENROUTER_MANAGEMENT_KEY", "")

	// 7. BuildAgentUsageAudit counts PTY stdin failure event
	tRoot := TranscriptsDir()
	convDir := filepath.Join(tRoot, "conv-pty-test", ".system_generated", "logs")
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ptyLine := `{"type":"GENERIC","content":"[ctx] Keine Log-Datei angegeben und stdin ist ein Terminal (PTY)."}`
	if err := os.WriteFile(filepath.Join(convDir, "transcript.jsonl"), []byte(ptyLine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	au2 := BuildAgentUsageAudit(24)
	if au2.FilterFailureEvents != 1 {
		t.Fatalf("expected FilterFailureEvents=1 for PTY stdin message, got %d", au2.FilterFailureEvents)
	}

	// 8. RedactSecrets handles base64 Bearer tokens & BackendHTTPError.Error() redacts leaked secrets
	if red := RedactSecrets("Authorization: Bearer AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+/=="); strings.Contains(red, "AbCdEf") {
		t.Fatalf("expected base64 Bearer token redacted, got %q", red)
	}
	httpErr := &BackendHTTPError{StatusCode: 401, ErrBody: "bad token Bearer AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+/== at https://user:secretpass@api.test"}
	if msg := httpErr.Error(); strings.Contains(msg, "AbCdEf") || strings.Contains(msg, "secretpass") {
		t.Fatalf("expected BackendHTTPError.Error() to redact secrets, got %q", msg)
	}
}

func TestPrestripNinjaParallelCTestUnittestAndIDFNotice(t *testing.T) {
	lines := []string{
		"NOTICE: Skipping optional dependency: espressif/esp_wifi_remote",
		"NOTICE: Following dependencies have new versions available:",
		"NOTICE: Processing 10 dependencies:",
		"NOTICE: [1/10] espressif/cjson (1.7.19~2)",
		"Loading defaults file /project/sdkconfig.defaults...",
		"[ 10%] Built target heap_supervisor_tests",
		"[1019/1122 (8 running)] Building C object esp-idf/console/CMakeFiles/__idf_console.dir/argtable3/arg_rem.c.obj",
		"[1020/1122 (8 running)] Linking C static library esp-idf/console/libconsole.a",
		"Start  1: stack_sample_tests",
		" 1/84 Test  #1: stack_sample_tests ............................................   Passed    0.00 sec",
		"test_agents_md_budget (test_agent_setup.AgentSetupContracts.test_agents_md_budget) ... ok",
		"test_foo (pkg.Test.test_foo) ... ok",
		"== running next suite ==",
		// Keep failing CTest + preceding Start line via ±2 signal context
		"Start  2: broken_tests",
		" 2/84 Test  #2: broken_tests ..................................................***Failed    0.05 sec",
		"test_bar (pkg.Test.test_bar) ... FAIL",
		"src/main.c:42:5: error: undeclared identifier",
		"SUMMARY: 1 failed",
	}
	// Pad with more Ninja parallel lines so total lines > 25
	for i := 1; i <= 25; i++ {
		lines = append([]string{
			fmt.Sprintf("[%d/1122 (8 running)] Building C object esp-idf/mod%d/file_%d.c.obj", i, i, i),
		}, lines...)
	}

	raw := []byte(strings.Join(lines, "\n") + "\n")
	out := string(PrestripBuildLog(raw))

	for _, dropped := range []string{
		"NOTICE: Skipping optional dependency:",
		"NOTICE: Processing 10 dependencies:",
		"NOTICE: [1/10] espressif/cjson",
		"Loading defaults file /project/sdkconfig.defaults",
		"Built target heap_supervisor_tests",
		"[1019/1122 (8 running)] Building C object",
		"[1020/1122 (8 running)] Linking C static library",
		"Start  1: stack_sample_tests",
		"stack_sample_tests ............................................   Passed",
		"test_agents_md_budget (test_agent_setup.AgentSetupContracts.test_agents_md_budget) ... ok",
		"test_foo (pkg.Test.test_foo) ... ok",
	} {
		if strings.Contains(out, dropped) {
			t.Fatalf("expected noise line %q stripped, got:\n%s", dropped, out)
		}
	}

	for _, kept := range []string{
		"Start  2: broken_tests",
		"broken_tests ..................................................***Failed",
		"test_bar (pkg.Test.test_bar) ... FAIL",
		"src/main.c:42:5: error: undeclared identifier",
		"SUMMARY: 1 failed",
	} {
		if !strings.Contains(out, kept) {
			t.Fatalf("expected signal/context line %q preserved, got:\n%s", kept, out)
		}
	}
}

func TestNormalizeCacheKeyContentAndRunCacheHit(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/tmp/app-repro.esp32c6.mikQjd/build-b", "/tmp/app-repro.esp32c6.<TMP>/build-b"},
		{"../tmp/app-repro.esp32c6.mikQjd/build-b", "../tmp/app-repro.esp32c6.<TMP>/build-b"},
		{"/var/folders/k2/b06r7bv52cz0zsxnkgqrh2zw0000gn/T/tmpl3s7hsb9/ota.zip", "/var/folders/k2/b06r7bv52cz0zsxnkgqrh2zw0000gn/T/tmp<TMP>/ota.zip"},
		{"/tmp/identity-recovery-positive-66_aslzw", "/tmp/identity-recovery-positive-<TMP>"},
		{"/tmp/app-f137-ffba7dab1b8d40898123443af5d31c39", "/tmp/app-f137-<TMP>"},
		// Static paths must stay unchanged
		{"/tmp/out-esp32s3", "/tmp/out-esp32s3"},
		{"/tmp/out-esp32c6", "/tmp/out-esp32c6"},
		{"/tmp/build.log", "/tmp/build.log"},
		{"/tmp/my-report.txt", "/tmp/my-report.txt"},
	}
	for _, tc := range cases {
		if got := NormalizeCacheKeyContent(tc.in); got != tc.want {
			t.Fatalf("NormalizeCacheKeyContent(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	var oaCalls atomic.Int32
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := oaCalls.Add(1)
		return makeJSONResponse(http.StatusOK, fmt.Sprintf(`{
			"service_tier":"default",
			"choices":[{"message":{"content":"Run-Antwort #%d"}}],
			"usage":{"prompt_tokens":2000,"completion_tokens":15}
		}`, n)), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	// Build a deterministic >6KB / >120-line output with distinct lines so prestrip keeps it above passthrough.
	makeScript := func(tmpDir string, exitCode int) string {
		var b strings.Builder
		b.WriteString("python3 -c '\n")
		b.WriteString("for i in range(140):\n")
		b.WriteString(fmt.Sprintf("  print(f\"item_{i}_{chr(65 + (i %% 26))}_{chr(97 + ((i * 7) %% 26))}: artifact %s/bin_{i}\")\n", tmpDir))
		b.WriteString(fmt.Sprintf("import sys; sys.exit(%d)\n", exitCode))
		b.WriteString("'")
		return b.String()
	}

	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "run", "sh", "-c", makeScript("/tmp/repro.esp32c6.mikQjd", 0)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "Run-Antwort #1") {
		t.Fatalf("expected 1st passing run to call API once, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", makeScript("/tmp/repro.esp32c6.AbC9xZ", 0)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected 2nd passing run with different mktemp suffix to hit cache, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	// Failing runs (exitCode != 0) must NOT normalize temp paths and must miss cache
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", makeScript("/tmp/fail.esp32c6.mikQjd", 1)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 1 || oaCalls.Load() != 2 {
		t.Fatalf("expected 1st failing run to call API (#2), code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", makeScript("/tmp/fail.esp32c6.AbC9xZ", 1)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 1 || oaCalls.Load() != 3 || strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected 2nd failing run with different mktemp suffix to miss cache (oa=3), code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}
}

func TestDetectUnwrappedHeavyGitShowMetadata(t *testing.T) {
	exempt := []string{
		"git show -s --format=%s HEAD",
		"git show --no-patch --pretty=%H HEAD",
		"git show --name-status HEAD",
		"git show --stat HEAD",
		"git show --stat=120 HEAD",
		"git show --name-only HEAD",
		"git show --oneline -s HEAD",
		"git -C /repo show -s --format=%s HEAD",
	}
	for _, cmd := range exempt {
		if got := detectUnwrappedHeavyPattern(cmd); got != "" {
			t.Fatalf("expected metadata-only %q to be exempt, got %q", cmd, got)
		}
	}

	heavy := []string{
		"git show HEAD",
		"git show --format=%s HEAD",
		"git show HEAD:main.go",
		"git show --stat HEAD:main.go",
		"git show --show-signature HEAD",
		"git show --oneline HEAD",
		"git show --stat -p HEAD",
		"git show --patch --stat HEAD",
		"git show HEAD -- --stat",
	}
	for _, cmd := range heavy {
		if got := detectUnwrappedHeavyPattern(cmd); got != "git show" {
			t.Fatalf("expected patch/file %q to match \"git show\", got %q", cmd, got)
		}
	}
}

func TestOpenRouterBackendRoutingReasoningCostAndBalance(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	t.Setenv("OPENROUTER_BASE_URL", "https://openrouter.test/api/v1")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	var calls atomic.Int32
	var seenHeaders []http.Header
	var seenBodies []map[string]any
	var handler func(r *http.Request, body map[string]any) (*http.Response, error)

	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		seenHeaders = append(seenHeaders, r.Header.Clone())
		var body map[string]any
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &body)
			}
		}
		seenBodies = append(seenBodies, body)
		return handler(r, body)
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	reset := func() {
		calls.Store(0)
		seenHeaders = nil
		seenBodies = nil
	}

	// 1. Default model sends reasoning.effort="none" on run, omits provider, captures exact usage.cost & upstream provider
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"model":"deepseek/deepseek-v4.1-flash-1017",
			"provider":"DeepInfra",
			"choices":[{"message":{"content":"OR Run OK"}}],
			"usage":{
				"prompt_tokens":1000,
				"completion_tokens":100,
				"cost":0.000123,
				"prompt_tokens_details":{"cached_tokens":400},
				"completion_tokens_details":{"reasoning_tokens":10}
			}
		}`), nil
	}
	res, err := CallOpenRouter(context.Background(), "hello log", 20, "run")
	if err != nil {
		t.Fatalf("CallOpenRouter run failed: %v", err)
	}
	if res.Provider != "openrouter" || res.Backend != "deepseek/deepseek-v4.1-flash-1017" || res.Tier != "DeepInfra/none" {
		t.Fatalf("unexpected CallResult metadata: %+v", res)
	}
	if math.Abs(res.CostUSD-0.000123) > 1e-12 || res.CacheHitTokens != 400 || res.ReasoningTokens != 10 {
		t.Fatalf("unexpected cost/tokens: %+v", res)
	}
	if seenHeaders[0].Get("HTTP-Referer") != OpenRouterHTTPReferer || seenHeaders[0].Get("X-Title") != OpenRouterAppTitle {
		t.Fatalf("missing OpenRouter attribution headers: %+v", seenHeaders[0])
	}
	if _, hasProv := seenBodies[0]["provider"]; hasProv {
		t.Fatalf("expected provider object omitted by default, got %+v", seenBodies[0]["provider"])
	}
	rObj, _ := seenBodies[0]["reasoning"].(map[string]any)
	if rObj == nil || rObj["effort"] != "none" {
		t.Fatalf("expected reasoning.effort=none on run, got %+v", seenBodies[0]["reasoning"])
	}

	// 2. hygiene mode sends reasoning.effort="low", and :free / zero cost + cost_details fallback works
	reset()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{
			"model":"qwen/qwen3-coder:free",
			"provider":"Qwen",
			"choices":[{"message":{"content":"CLEAN"}}],
			"usage":{"prompt_tokens":500,"completion_tokens":5,"cost":0}
		}`), nil
	}
	t.Setenv("CTX_OPENROUTER_MODEL", "qwen/qwen3-coder:free")
	res, err = CallOpenRouter(context.Background(), "diff text", 10, "hygiene")
	if err != nil {
		t.Fatalf("CallOpenRouter hygiene failed: %v", err)
	}
	if res.CostUSD != 0 || res.Tier != "Qwen/low" {
		t.Fatalf("expected zero cost and Tier=Qwen/low, got %+v", res)
	}
	rObj, _ = seenBodies[0]["reasoning"].(map[string]any)
	if rObj == nil || rObj["effort"] != "low" {
		t.Fatalf("expected reasoning.effort=low on hygiene, got %+v", seenBodies[0]["reasoning"])
	}

	// 3. Auto-retry once without reasoning on HTTP 400 mentioning reasoning (when CTX_OPENROUTER_REASONING unset)
	reset()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		if _, hasR := body["reasoning"]; hasR {
			return makeJSONResponse(http.StatusBadRequest, `{"error":{"message":"Reasoning is mandatory and effort 'none' is not supported"}}`), nil
		}
		return makeJSONResponse(http.StatusOK, `{
			"model":"deepseek/deepseek-r1",
			"provider":"Fireworks",
			"choices":[{"message":{"content":"Retry OK"}}],
			"usage":{"prompt_tokens":100,"completion_tokens":10,"cost_details":{"upstream_inference_cost":0.00045}}
		}`), nil
	}
	res, err = CallOpenRouter(context.Background(), "log", 0, "run")
	if err != nil || calls.Load() != 2 || res.Tier != "Fireworks" || math.Abs(res.CostUSD-0.00045) > 1e-12 {
		t.Fatalf("expected 1x auto-retry without reasoning and cost_details fallback, err=%v calls=%d res=%+v", err, calls.Load(), res)
	}

	// 4. Explicit CTX_OPENROUTER_REASONING=off omits reasoning from first call; explicit value does NOT auto-retry
	t.Setenv("CTX_OPENROUTER_REASONING", "off")
	reset()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{"choices":[{"message":{"content":"No Reasoning"}}],"usage":{"prompt_tokens":50,"completion_tokens":5,"cost":0.00001}}`), nil
	}
	res, err = CallOpenRouter(context.Background(), "log", 0, "run")
	if err != nil || calls.Load() != 1 {
		t.Fatalf("expected single call when CTX_OPENROUTER_REASONING=off, err=%v calls=%d", err, calls.Load())
	}
	if _, hasR := seenBodies[0]["reasoning"]; hasR {
		t.Fatalf("expected reasoning omitted when CTX_OPENROUTER_REASONING=off, got %+v", seenBodies[0]["reasoning"])
	}

	// 5. Provider routing env vars populate `provider` JSON object and affect cache key
	t.Setenv("CTX_OPENROUTER_ZDR", "1")
	t.Setenv("CTX_OPENROUTER_DATA_COLLECTION", "deny")
	t.Setenv("CTX_OPENROUTER_PROVIDER_SORT", "price")
	t.Setenv("CTX_OPENROUTER_PROVIDER_ORDER", "DeepInfra, Fireworks")
	t.Setenv("CTX_OPENROUTER_PROVIDER_ONLY", "DeepInfra")
	reset()
	res, err = CallOpenRouter(context.Background(), "log", 0, "run")
	if err != nil {
		t.Fatalf("CallOpenRouter with routing env vars failed: %v", err)
	}
	provObj, _ := seenBodies[0]["provider"].(map[string]any)
	if provObj == nil || provObj["zdr"] != true || provObj["data_collection"] != "deny" || provObj["sort"] != "price" {
		t.Fatalf("unexpected provider routing object: %+v", provObj)
	}
	tag1 := OpenRouterRoutingCacheTag()
	t.Setenv("CTX_OPENROUTER_PROVIDER_SORT", "latency")
	tag2 := OpenRouterRoutingCacheTag()
	if tag1 == "" || tag1 == tag2 {
		t.Fatalf("expected routing cache tag to reflect sort change: tag1=%q tag2=%q", tag1, tag2)
	}

	// 6. Unlimited key (/api/v1/key with limit_remaining=null) returns OK:true Mode="key_usage"
	reset()
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{"data":{"limit":null,"limit_remaining":null,"usage":2.5,"usage_daily":0.07,"is_free_tier":false}}`), nil
	}
	bal := FetchOpenRouterBalanceDetailed(context.Background(), 2*time.Second)
	if !bal.OK || bal.Mode != "key_usage" || bal.Total != nil || bal.UsageDaily == nil || *bal.UsageDaily != "0.0700" {
		t.Fatalf("expected key_usage balance with OK=true and Total=nil, got %+v", bal)
	}

	// 7. 429 "Requires more credits" triggers openrouter cooldown
	t.Setenv("OPENAI_API_KEY", "")
	ClearQuotaCooldown("openrouter")
	handler = func(r *http.Request, body map[string]any) (*http.Response, error) {
		return makeJSONResponse(http.StatusTooManyRequests, `{"error":{"message":"Requires more credits. You can only afford 10 tokens."}}`), nil
	}
	var stderr bytes.Buffer
	gotRes, rsn := InvokeWithFallback(context.Background(), "openrouter", false, "hello", 0, "run", &stderr)
	if gotRes != nil || rsn == "" || GetQuotaCooldown("openrouter") == nil {
		t.Fatalf("expected openrouter 429 credit marker to trigger cooldown, res=%v rsn=%q cd=%v", gotRes, rsn, GetQuotaCooldown("openrouter"))
	}
}

func TestLegacyDeepSeekStatsCompatibilityAndReset(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// ClassifyProvider must keep OpenRouter models (even deepseek/* or openai/*) under "openrouter",
	// while classifying legacy deepseek.jsonl entries as "deepseek".
	if p := ClassifyProvider(RawEntry{Backend: "deepseek/deepseek-v4.1-flash-1017"}, "openrouter"); p != "openrouter" {
		t.Fatalf("expected deepseek/* from openrouter classified as openrouter, got %q", p)
	}
	if p := ClassifyProvider(RawEntry{Backend: "openai/gpt-5-mini"}, ""); p != "openrouter" {
		t.Fatalf("expected slash model classified as openrouter, got %q", p)
	}
	if p := ClassifyProvider(RawEntry{Backend: "deepseek-flash"}, "deepseek"); p != "deepseek" {
		t.Fatalf("expected legacy deepseek-flash classified as deepseek, got %q", p)
	}

	today := time.Now().Format("2006-01-02")
	nowTS := time.Now().Format(time.RFC3339)
	legacyTier := "Off-Peak"
	if !appendPrimaryStats("deepseek", RawEntry{
		TS: nowTS, Date: today, CWD: "/tmp/legacy-ws", Mode: "run",
		Backend: "deepseek-flash", Tier: &legacyTier, ElapsedS: 1.5,
		RawTokens: 2000, FilteredTokens: 200, CostUSD: 0.002,
	}) {
		t.Fatal("failed to seed legacy deepseek stats")
	}
	orTier := "DeepInfra/none"
	if !appendPrimaryStats("openrouter", RawEntry{
		TS: nowTS, Date: today, CWD: "/tmp/or-ws", Mode: "diff",
		Backend: "deepseek/deepseek-v4.1-flash-1017", Tier: &orTier, ElapsedS: 1.0,
		RawTokens: 3000, FilteredTokens: 300, CostUSD: 0.001,
	}) {
		t.Fatal("failed to seed openrouter stats")
	}

	snap := BuildStatsSnapshot(context.Background(), false, true, 50)
	if snap.Totals.All.Calls != 2 || snap.Totals.OpenRouter.Calls != 1 || snap.Totals.DeepSeek.Calls != 1 {
		t.Fatalf("expected legacy deepseek counted in All and DeepSeek alongside OpenRouter, got %+v", snap.Totals)
	}
	if len(snap.Recent) != 2 {
		t.Fatalf("expected both entries in Recent, got %d", len(snap.Recent))
	}

	rep := BuildAuditReport(7)
	if rep.WindowTotal.Calls != 2 || rep.WindowTotal.CloudCalls != 2 || rep.WindowTotal.OpenRouterCalls != 1 || rep.WindowTotal.DeepSeekCalls != 1 {
		t.Fatalf("expected audit to count both openrouter and legacy deepseek cloud calls, got %+v", rep.WindowTotal)
	}

	rendered := RenderStats(false, nil, true)
	if strings.Contains(rendered, "deepseek (flash)") {
		t.Fatalf("did not expect separate deepseek overview row in RenderStats, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Model") || !strings.Contains(rendered, "openrouter") || !strings.Contains(rendered, "deepseek-v4.1-flash-1017") || !strings.Contains(rendered, "TOTAL") {
		t.Fatalf("expected Model column, openrouter, full model name, and TOTAL rows in RenderStats, got:\n%s", rendered)
	}

	// ResetStats("deepseek") cleans up legacy deepseek.jsonl
	var out, errBuf bytes.Buffer
	code := ResetStats("deepseek", &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "DeepSeek stats reset") {
		t.Fatalf("expected ResetStats(deepseek) to clean legacy file, code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	if _, err := os.Stat(StatsPathFor("deepseek")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy deepseek.jsonl removed, stat err=%v", err)
	}
}

func TestPrestripGHRunLogAndCheckLocalPassingSignals(t *testing.T) {
	// 1. GitHub Actions `gh run view --log` format with UTF-8 BOM, boilerplate groups, Ninja progress, and real error
	var ghLines []string
	ghLines = append(ghLines,
		"build (esp32s3)\tSet up job\t\ufeff2026-12-10T10:00:00.1234567Z Current runner version: '2.321.0'",
		"build (esp32s3)\tSet up job\t2026-12-10T10:00:00.2234567Z ##[group]Runner Image Provisioner",
		"build (esp32s3)\tSet up job\t2026-12-10T10:00:00.3234567Z Hosted Compute Agent",
		"build (esp32s3)\tSet up job\t2026-12-10T10:00:00.4234567Z ##[endgroup]",
		"build (esp32s3)\tRun actions/checkout@v4\t2026-12-10T10:00:01.0000000Z ##[group]Getting Git version info",
		"build (esp32s3)\tRun actions/checkout@v4\t2026-12-10T10:00:01.1000000Z [command]/usr/bin/git version",
		"build (esp32s3)\tRun actions/checkout@v4\t2026-12-10T10:00:01.2000000Z ##[endgroup]",
		"build (esp32s3)\tRun actions/checkout@v4\t2026-12-10T10:00:01.3000000Z Temporarily overriding HOME='/home/runner'",
	)
	for i := 1; i <= 60; i++ {
		ghLines = append(ghLines, fmt.Sprintf("build (esp32s3)\tBuild firmware\t2026-12-10T10:01:%02d.%03d0000Z [%d/60] Building CXX object main/mod_%d.cpp.obj", i%60, i, i, i))
	}
	ghLines = append(ghLines,
		"build (esp32s3)\tBuild firmware\t2026-12-10T10:01:59.0000000Z [42/60] Building C object esp-idf/mbedtls/error.c.obj",
		"build (esp32s3)\tBuild firmware\t2026-12-10T10:02:00.1000000Z Creating esp32s3 image...",
		"build (esp32s3)\tBuild firmware\t2026-12-10T10:02:00.2000000Z Merged 2 ELF sections",
		"build (esp32s3)\tBuild firmware\t2026-12-10T10:02:00.3000000Z Successfully created esp32s3 image.",
		"build (esp32s3)\tRun tests\t2026-12-10T10:02:05.1000000Z ##[error]main/ota_mgr.c:112: error: undefined symbol foo_bar",
		"build (esp32s3)\tPost Run actions/checkout@v4\t2026-12-10T10:02:06.1000000Z Post job cleanup.",
		"build (esp32s3)\tComplete job\t2026-12-10T10:02:07.1000000Z Cleaning up orphan processes",
	)

	ghOut := string(PrestripBuildLog([]byte(strings.Join(ghLines, "\n"))))
	if !strings.Contains(ghOut, "=== build (esp32s3) / Run tests ===") {
		t.Fatalf("expected active job/step header preserved, got:\n%s", ghOut)
	}
	if !strings.Contains(ghOut, "##[error]main/ota_mgr.c:112: error: undefined symbol foo_bar") {
		t.Fatalf("expected GH error preserved, got:\n%s", ghOut)
	}
	for _, unwanted := range []string{
		"Runner Image Provisioner",
		"Hosted Compute Agent",
		"Building CXX object",
		"error.c.obj",
		"Creating esp32s3 image",
		"Merged 2 ELF sections",
		"Temporarily overriding HOME",
		"Cleaning up orphan processes",
		"=== build (esp32s3) / Set up job ===",
		"=== build (esp32s3) / Run actions/checkout@v4 ===",
	} {
		if strings.Contains(ghOut, unwanted) {
			t.Fatalf("expected boilerplate/noise %q stripped, got:\n%s", unwanted, ghOut)
		}
	}

	// 2. Passing tests containing "error"/"failure"/"failed" must NOT trigger ±2 signal context,
	// and non-consecutive key=value runtime bursts must fold cleanly while keeping ==> headers.
	var clLines []string
	clLines = append(clLines, "==> [Tier 1: 1/4] Node tests")
	for i := 0; i < 10; i++ {
		clLines = append(clLines,
			fmt.Sprintf("debug noise before %d", i),
			fmt.Sprintf("  ✔ a Syslog persistence failure preserves queued error case %d (2.475ms)", i),
			"debug noise after",
			fmt.Sprintf("test_resume_detects_failed_upload_%d (test_ota.Suite) ... ok", i),
		)
	}
	clLines = append(clLines,
		"ℹ tests 20",
		"ℹ suites 2",
		"ℹ pass 20",
		"ℹ fail 0",
		"ℹ duration_ms 42.5",
		"==> [Tier 2: 2/4] Runtime integration tests",
	)
	for i := 0; i < 70; i++ {
		clLines = append(clLines,
			fmt.Sprintf("OTA_HEALTH uptime_ms=%d stage=phase_%d heap=%d", 1000+i, i%4, 24000-i),
			fmt.Sprintf("OTA_MEM stage=step_%d free=%d min=%d", i%3, 18000+i, 12000),
		)
	}
	clLines = append(clLines,
		"  ✖ real broken test error here (1.20ms)",
		"ℹ fail 1",
		"SUMMARY: check-local completed",
	)

	clRaw := []byte(strings.Join(clLines, "\n"))
	clOut := string(PrestripBuildLog(clRaw))
	for _, stripped := range []string{
		"Syslog persistence failure",
		"test_resume_detects_failed_upload_0",
		"ℹ fail 0",
	} {
		if strings.Contains(clOut, stripped) {
			t.Fatalf("expected passing test line %q stripped without triggering signal context, got:\n%s", stripped, clOut)
		}
	}
	for _, kept := range []string{
		"==> [Tier 1: 1/4] Node tests",
		"==> [Tier 2: 2/4] Runtime integration tests",
		"✖ real broken test error here",
		"ℹ fail 1",
		"SUMMARY: check-local completed",
		"recurring log lines",
	} {
		if !strings.Contains(clOut, kept) {
			t.Fatalf("expected %q preserved/folded in output, got:\n%s", kept, clOut)
		}
	}
}

func TestNormalizeCacheKeyVolatileAndLogCacheHit(t *testing.T) {
	a := "2026-12-10T11:42:45.123Z pid=10421 /tmp/repro.esp32c6.mikQjd test ran in 2.475ms and 1.25s at 11:42:45"
	b := "2026-12-10T11:43:19.999Z pid=29881 /tmp/repro.esp32c6.AbC9xZ test ran in 8.910ms and 3.40s at 11:43:19"
	na := NormalizeCacheKeyVolatile(a, true)
	nb := NormalizeCacheKeyVolatile(b, true)
	if na != nb {
		t.Fatalf("expected volatile normalization to match:\nna=%q\nnb=%q", na, nb)
	}

	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	var oaCalls atomic.Int32
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := oaCalls.Add(1)
		return makeJSONResponse(http.StatusOK, fmt.Sprintf(`{
			"service_tier":"default",
			"choices":[{"message":{"content":"Log-Antwort #%d"}}],
			"usage":{"prompt_tokens":1800,"completion_tokens":20}
		}`, n)), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	makeLog := func(sec, pid int, durMs string) string {
		var sb strings.Builder
		for i := 0; i < 140; i++ {
			fmt.Fprintf(&sb, "2026-12-10T11:%02d:%02d.%03dZ [pid %d] component_%d step_%c status=%d elapsed=%s\n",
				sec, i%60, i, pid, i, 'A'+(i%26), i*3, durMs)
		}
		return sb.String()
	}

	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "log"}, strings.NewReader(makeLog(10, 1111, "12.4ms")), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 {
		t.Fatalf("expected 1st log call to hit API once, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "log"}, strings.NewReader(makeLog(25, 2222, "49.8ms")), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected 2nd log call differing only in timestamp/pid/duration to hit cache, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}
}

func TestTeeAnchorsAndTeeCLI(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	// Build raw lines where passing test has "error" in name (should NOT become an anchor),
	// followed by two distinct failing signal clusters.
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("  ✔ handles transient error safely case %d (1.2ms)", i))
	}
	lines = append(lines, "src/net.c:44: error: socket timeout")
	lines = append(lines, "src/net.c:46: fatal: retry exhausted")
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("info progress step %d", i))
	}
	lines = append(lines, "src/ota.c:210: error: signature mismatch")

	cleaned := strings.Join(lines, "\n")
	anchors := ExtractTeeSignalAnchors(cleaned, 5)
	if len(anchors) != 2 || anchors[0] != "L41-L42" || anchors[1] != "L83" {
		t.Fatalf("unexpected extracted tee anchors: %v", anchors)
	}

	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{"service_tier":"default","choices":[{"message":{"content":"Kompakter Fehlerbericht"}}],"usage":{"prompt_tokens":1000,"completion_tokens":12}}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	script := "python3 -c '\nfor i in range(130):\n  print(f\"step_{i}_{chr(65+i%26)}: detail value_{i*7}\")\nprint(\"src/main.c:99: error: boom_marker\")\nimport sys; sys.exit(1)\n'"
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "run", "sh", "-c", script}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 1 {
		t.Fatalf("expected exit 1 from failing run, got %d out=%q err=%q", code, out.String(), errBuf.String())
	}
	outStr := out.String()
	if !strings.Contains(outStr, "[Raw-Log: ") || !strings.Contains(outStr, "[Raw-Log-Anchor: ") {
		t.Fatalf("expected both [Raw-Log: ...] and [Raw-Log-Anchor: ...] lines, got:\n%s", outStr)
	}

	// `ctx tee list`
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"ctx", "tee", "list"}, strings.NewReader(""), false, &out, true, &errBuf, nil); code != 0 || !strings.Contains(out.String(), ".log") {
		t.Fatalf("expected ctx tee list to show archived log, code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// `ctx tee search latest boom_marker`
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"ctx", "tee", "search", "-i", "-C", "1", "latest", "BOOM_MARKER"}, strings.NewReader(""), false, &out, true, &errBuf, nil); code != 0 || !strings.Contains(out.String(), "> src/main.c:99: error: boom_marker") {
		t.Fatalf("expected ctx tee search to match case-insensitively with line marker, code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// `ctx tee search` invalid regex falls back cleanly to literal match; missing pattern exits 1
	out.Reset()
	if code := RunCLI([]string{"ctx", "tee", "search", "latest", "[unclosed_regex"}, strings.NewReader(""), false, &out, true, &errBuf, nil); code != 1 {
		t.Fatalf("expected exit 1 on 0 matches, got %d out=%q", code, out.String())
	}

	// Sensitive path rejection
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"ctx", "tee", "search", "/etc/secret.pem", "KEY"}, strings.NewReader(""), false, &out, true, &errBuf, nil); code != 1 || !strings.Contains(errBuf.String(), "sensitive file") {
		t.Fatalf("expected sensitive file rejection, code=%d err=%q", code, errBuf.String())
	}
}

func TestOpenRouterFallbackModelsPayloadAndCacheTag(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "or-test-key")
	t.Setenv("OPENROUTER_BASE_URL", "https://openrouter.test/api/v1")
	t.Setenv("CTX_OPENROUTER_MODEL", "deepseek/deepseek-v4.1-flash-1017")
	t.Setenv("CTX_OPENROUTER_FALLBACK_MODELS", "deepseek/deepseek-v4.1-flash-1017, openai/gpt-5-mini, qwen/qwen3-coder")

	var seenBody map[string]any
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &seenBody)
		return makeJSONResponse(http.StatusOK, `{
			"model": "openai/gpt-5-mini",
			"provider": "OpenAI",
			"choices": [{"message": {"content": "Fallback Antwort"}}],
			"usage": {"prompt_tokens": 500, "completion_tokens": 10, "cost": 0.0002}
		}`), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	res, err := CallOpenRouter(context.Background(), "hello log", 0, "run")
	if err != nil {
		t.Fatalf("CallOpenRouter failed: %v", err)
	}
	if res.Backend != "openai/gpt-5-mini" {
		t.Fatalf("expected actual routed model openai/gpt-5-mini recorded in Backend, got %q", res.Backend)
	}
	rawModels, ok := seenBody["models"].([]any)
	if !ok || len(rawModels) != 3 {
		t.Fatalf("expected deduplicated 3-element models array in body, got %#v", seenBody["models"])
	}
	if rawModels[0] != "deepseek/deepseek-v4.1-flash-1017" || rawModels[1] != "openai/gpt-5-mini" || rawModels[2] != "qwen/qwen3-coder" {
		t.Fatalf("unexpected models array ordering: %#v", rawModels)
	}
	tag := OpenRouterRoutingCacheTag()
	if !strings.Contains(tag, "fallback_models=deepseek/deepseek-v4.1-flash-1017,openai/gpt-5-mini,qwen/qwen3-coder") {
		t.Fatalf("expected fallback_models in cache tag, got %q", tag)
	}
}

func TestRewriteAndHookPreToolSafetyMatrix(t *testing.T) {
	rewriteCases := []struct {
		name string
		cmd  string
		cwd  string
		want string
		ok   bool
	}{
		{"go test", "go test -v ./...", "/tmp/projects/demo", "ctx run go test -v ./...", true},
		{"pytest with env", `FOO="a b" pytest -k "unit"`, "/tmp/proj", `FOO="a b" ctx run pytest -k "unit"`, true},
		{"check-local", "./scripts/check-local.sh --host-only", "/tmp/proj", "ctx run ./scripts/check-local.sh --host-only", true},
		{"gh run view logs", "gh run view 12345 --log-failed", "/tmp/proj", "ctx run gh run view 12345 --log-failed", true},
		{"git show patch", "git show HEAD~1", "/tmp/proj", "ctx run git show HEAD~1", true},
		{"cd && heavy", "cd /tmp/demo && go test -v ./...", "/tmp", "cd /tmp/demo && ctx run go test -v ./...", true},
		{"quoted cd && heavy", `cd "/tmp/my demo" && ./scripts/check-local.sh`, "/tmp", `cd "/tmp/my demo" && ctx run ./scripts/check-local.sh`, true},

		// Safety & exclusions -> MUST NOT rewrite
		{"already wrapped", "ctx run go test ./...", "/tmp/proj", "ctx run go test ./...", false},
		{"chained &&", "go test ./... && echo done", "/tmp/proj", "go test ./... && echo done", false},
		{"cd into ctx-filter", "cd /tmp/Projects/ctx-filter && go test ./...", "/tmp", "cd /tmp/Projects/ctx-filter && go test ./...", false},
		{"cd && guarded push", "cd /tmp/proj && git push origin main", "/tmp", "cd /tmp/proj && git push origin main", false},
		{"cd && multi-chain", "cd /tmp/proj && go test ./... && echo done", "/tmp", "cd /tmp/proj && go test ./... && echo done", false},
		{"cd && piped", "cd /tmp/proj && pytest | tail -n 20", "/tmp", "cd /tmp/proj && pytest | tail -n 20", false},
		{"cd subshell", "cd $(pwd) && go test ./...", "/tmp", "cd $(pwd) && go test ./...", false},
		{"cd var expansion", "cd $DIR && go test ./...", "/tmp", "cd $DIR && go test ./...", false},
		{"cd flag", "cd -P /tmp/proj && go test ./...", "/tmp", "cd -P /tmp/proj && go test ./...", false},
		{"cd && gh run view json", "cd /tmp/proj && gh run view 1 --json status", "/tmp", "cd /tmp/proj && gh run view 1 --json status", false},
		{"piped", "pytest | tail -n 20", "/tmp/proj", "pytest | tail -n 20", false},
		{"redirected", "go test ./... > out.log", "/tmp/proj", "go test ./... > out.log", false},
		{"subshell", "go test $(pwd)", "/tmp/proj", "go test $(pwd)", false},
		{"git show metadata", "git show -s --format=%s HEAD", "/tmp/proj", "git show -s --format=%s HEAD", false},
		{"gh run view json", "gh run view 12345 --json status,conclusion", "/tmp/proj", "gh run view 12345 --json status,conclusion", false},
		{"espsecure guarded", "espsecure.py sign_data --version 2 fw.bin", "/tmp/proj", "espsecure.py sign_data --version 2 fw.bin", false},
		{"git push guarded", "git push origin main", "/tmp/proj", "git push origin main", false},
		{"gh pr merge guarded", "gh pr merge 42 --squash", "/tmp/proj", "gh pr merge 42 --squash", false},
		{"ota key hint", `OTA_SIGNING_KEY_FILE=/tmp/k.pem ./scripts/sign-ota.sh`, "/tmp/proj", `OTA_SIGNING_KEY_FILE=/tmp/k.pem ./scripts/sign-ota.sh`, false},
		{"self repo cwd", "go test ./...", "/tmp/projects/ctx-filter", "go test ./...", false},
		{"no rewrite env prefix", "CTX_FILTER_NO_REWRITE=1 go test ./...", "/tmp/proj", "CTX_FILTER_NO_REWRITE=1 go test ./...", false},
		{"plain ls", "ls -la", "/tmp/proj", "ls -la", false},
	}

	for _, tc := range rewriteCases {
		got, changed := RewriteCommand(tc.cmd, tc.cwd, "ctx")
		if changed != tc.ok || got != tc.want {
			t.Fatalf("case %s: RewriteCommand(%q, %q) = (%q, %v), want (%q, %v)", tc.name, tc.cmd, tc.cwd, got, changed, tc.want, tc.ok)
		}
	}

	// `ctx rewrite --check` CLI exit codes
	var out, errBuf bytes.Buffer
	if code := RunCLI([]string{"ctx", "rewrite", "--check", "--cwd", "/tmp/proj", "go", "test", "./..."}, strings.NewReader(""), false, &out, false, &errBuf, nil); code != 0 || strings.TrimSpace(out.String()) != "ctx run go test ./..." {
		t.Fatalf("expected rewrite --check exit 0 with wrapped cmd, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	if code := RunCLI([]string{"ctx", "rewrite", "--check", "--cwd", "/tmp/proj", "ls", "-la"}, strings.NewReader(""), false, &out, false, &errBuf, nil); code != 1 {
		t.Fatalf("expected rewrite --check unchanged exit 1, got code=%d out=%q", code, out.String())
	}

	// `ctx hook pre-tool` (Antigravity schema)
	in := `{"cwd":"/tmp/demo","toolCall":{"name":"run_command","args":{"CommandLine":"go test ./..."}}}`
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"ctx", "hook", "pre-tool", "--bin", "/usr/local/bin/ctx"}, strings.NewReader(in), false, &out, false, &errBuf, nil); code != 0 {
		t.Fatalf("hook pre-tool failed: code=%d err=%q", code, errBuf.String())
	}
	var agyResp map[string]any
	if err := json.Unmarshal(out.Bytes(), &agyResp); err != nil {
		t.Fatalf("invalid hook JSON output %q: %v", out.String(), err)
	}
	ov, _ := agyResp["overwrite"].(map[string]any)
	if agyResp["decision"] != "allow" || ov == nil || ov["CommandLine"] != "/usr/local/bin/ctx run go test ./..." {
		t.Fatalf("unexpected antigravity overwrite response: %+v", agyResp)
	}

	// Non-shell tool passes through with {"decision":"allow"} and no overwrite
	out.Reset()
	if code := RunCLI([]string{"ctx", "hook", "pre-tool"}, strings.NewReader(`{"cwd":"/tmp/demo","toolCall":{"name":"read_file","args":{"Path":"/tmp/a.log"}}}`), false, &out, false, &errBuf, nil); code != 0 || strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("expected non-shell tool passthrough allow, got code=%d out=%q", code, out.String())
	}

	// Guarded command passes through with {"decision":"allow"} and no overwrite
	out.Reset()
	if code := RunCLI([]string{"ctx", "hook", "pre-tool"}, strings.NewReader(`{"cwd":"/tmp/demo","toolCall":{"name":"run_command","args":{"CommandLine":"git push origin main"}}}`), false, &out, false, &errBuf, nil); code != 0 || strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("expected guarded command passthrough allow, got code=%d out=%q", code, out.String())
	}

	// `ctx hook claude` schema
	out.Reset()
	claudeIn := `{"cwd":"/tmp/demo","tool_name":"Bash","tool_input":{"command":"pytest -q"}}`
	if code := RunCLI([]string{"ctx", "hook", "claude", "--bin", "ctx"}, strings.NewReader(claudeIn), false, &out, false, &errBuf, nil); code != 0 {
		t.Fatalf("hook claude failed: code=%d", code)
	}
	if !strings.Contains(out.String(), `"updatedInput":{"command":"ctx run pytest -q"}`) {
		t.Fatalf("expected claude updatedInput payload, got %q", out.String())
	}
}

func TestHeavyCommandRulesAndHookArgsCwdOverride(t *testing.T) {
	scripts := []struct {
		cmd   string
		label string
	}{
		{"./scripts/matter-docker.sh test", "matter-docker.sh"},
		{"./scripts/matter-ninja.sh build", "matter-ninja.sh"},
		{"./scripts/run-local-release-checks.sh", "run-local-release-checks.sh"},
		{"./scripts/run-runtime-integration-tests.sh", "run-runtime-integration-tests.sh"},
		{"./scripts/run-sanitizer-tests.sh", "run-sanitizer-tests"},
		{"./scripts/run-sanitizer-fuzz-tests.sh", "run-sanitizer-tests"},
		{"python3 ./scripts/run-local-checks.py --fast", "run-local-checks.py"},
		{"./scripts/local-ci.sh --only yaml", "local-ci.sh"},
		{"make check", "make check"},
	}
	for _, tc := range scripts {
		if got := detectUnwrappedHeavyPattern(tc.cmd); got != tc.label {
			t.Fatalf("detectUnwrappedHeavyPattern(%q) = %q, want %q", tc.cmd, got, tc.label)
		}
		rewritten, changed := RewriteCommand(tc.cmd, "/tmp/other", "ctx")
		if !changed || rewritten != "ctx run "+tc.cmd {
			t.Fatalf("RewriteCommand(%q) = (%q, %v), want (%q, true)", tc.cmd, rewritten, changed, "ctx run "+tc.cmd)
		}
	}

	var out, errBuf bytes.Buffer
	// args.Cwd pointing at ctx-filter MUST prevent rewriting even if top-level cwd is /tmp/other
	inSelfOverride := `{"cwd":"/tmp/other","toolCall":{"name":"run_command","args":{"CommandLine":"go test ./...","Cwd":"/tmp/projects/ctx-filter"}}}`
	if code := RunCLI([]string{"ctx", "hook", "pre-tool", "--bin", "ctx"}, strings.NewReader(inSelfOverride), false, &out, false, &errBuf, nil); code != 0 || strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("expected args.Cwd self-repo override to suppress rewrite, code=%d out=%q", code, out.String())
	}

	// args.Cwd pointing at another repo MUST allow rewriting even when workspacePaths includes ctx-filter
	out.Reset()
	inExternalOverride := `{"cwd":"/tmp/other","workspacePaths":["/tmp/projects/ctx-filter"],"toolCall":{"name":"run_command","args":{"CommandLine":"make check","Cwd":"/tmp/infra"}}}`
	if code := RunCLI([]string{"ctx", "hook", "pre-tool", "--bin", "ctx"}, strings.NewReader(inExternalOverride), false, &out, false, &errBuf, nil); code != 0 || !strings.Contains(out.String(), `"CommandLine":"ctx run make check"`) {
		t.Fatalf("expected args.Cwd external override to rewrite, code=%d out=%q", code, out.String())
	}
}

func TestAgentDocsParityContract(t *testing.T) {
	readRepoDoc := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", "..", rel))
		if err != nil {
			t.Fatalf("failed reading %s: %v", rel, err)
		}
		return string(raw)
	}

	agentsDoc := readRepoDoc("docs/AGENTS.md")
	refDoc := readRepoDoc("docs/REFERENCE.md")
	readmeDoc := readRepoDoc("README.md")
	comparisonDoc := readRepoDoc("docs/COMPARISON.md")

	subcommands := []string{
		"run", "read", "map", "log", "diff", "hygiene", "commit", "stats",
		"tee", "rewrite", "hook", "repair-lock",
	}
	for _, sub := range subcommands {
		if !strings.Contains(UsageText, sub) {
			t.Fatalf("UsageText missing subcommand %q", sub)
		}
		if !strings.Contains(agentsDoc, sub) {
			t.Fatalf("docs/AGENTS.md missing subcommand %q", sub)
		}
		if !strings.Contains(refDoc, sub) {
			t.Fatalf("docs/REFERENCE.md missing subcommand %q", sub)
		}
	}

	requiredTokens := []string{
		"openrouter",
		"OPENROUTER_API_KEY",
		"CTX_OPENROUTER_FALLBACK_MODELS",
		"--backend flex",
		"tee list",
		"tee search",
		"[Roh-Log-Anker:",
		"CTX_FILTER_NO_REWRITE",
		"ctx-rewrite",
		"CTX_FILTER_NO_READ_GUARD",
	}
	for _, tok := range requiredTokens {
		if !strings.Contains(agentsDoc, tok) {
			t.Fatalf("docs/AGENTS.md missing required token %q", tok)
		}
		if !strings.Contains(refDoc, tok) {
			t.Fatalf("docs/REFERENCE.md missing required token %q", tok)
		}
	}

	if !strings.Contains(readmeDoc, "tee search") || !strings.Contains(readmeDoc, "rewrite") {
		t.Fatalf("README.md missing tee search or rewrite quickstart entries")
	}

	forbiddenStale := []string{
		"--backend deepseek",
		"DEEPSEEK_API_KEY",
		"CTX_DEEPSEEK_",
		"deepseek-flash",
	}
	for _, bad := range forbiddenStale {
		if strings.Contains(agentsDoc, bad) {
			t.Fatalf("docs/AGENTS.md contains stale DeepSeek token %q", bad)
		}
		if strings.Contains(readmeDoc, bad) {
			t.Fatalf("README.md contains stale DeepSeek token %q", bad)
		}
		if strings.Contains(comparisonDoc, bad) {
			t.Fatalf("docs/COMPARISON.md contains stale DeepSeek token %q", bad)
		}
	}

	for _, legacy := range []string{"agy-filter", "ai-filter", "openai-filter", "deepseek-filter"} {
		if strings.Contains(comparisonDoc, legacy) {
			t.Fatalf("docs/COMPARISON.md contains removed legacy binary name %q", legacy)
		}
	}

	if !strings.Contains(comparisonDoc, "v"+Version) {
		t.Errorf("docs/COMPARISON.md does not mention v%s", Version)
	}
	if !strings.Contains(refDoc, "CTX_FILTER_LANG") {
		t.Errorf("docs/REFERENCE.md does not document CTX_FILTER_LANG")
	}
	comparisonLower := strings.ToLower(comparisonDoc)
	for _, privOrHW := range []string{"/users/", "espsecure", "esptool", "esp-idf", "esp32", "tesla", "daikin", "supramatic"} {
		if strings.Contains(comparisonLower, privOrHW) {
			t.Fatalf("docs/COMPARISON.md contains private or hardware-specific token %q", privOrHW)
		}
	}
}

func parseAgentFrontmatter(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed reading %s: %v", path, err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || lines[0] != "---" {
		t.Fatalf("%s missing YAML frontmatter", path)
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		t.Fatalf("%s has unterminated YAML frontmatter", path)
	}
	fields := make(map[string]string)
	currentKey := ""
	for _, line := range lines[1:end] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && currentKey != "" {
			fields[currentKey] = strings.TrimSpace(fields[currentKey] + " " + strings.TrimSpace(line))
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			t.Fatalf("%s invalid frontmatter line %q", path, line)
		}
		currentKey = strings.TrimSpace(key)
		if _, dup := fields[currentKey]; dup {
			t.Fatalf("%s duplicate frontmatter key %q", path, currentKey)
		}
		fields[currentKey] = strings.TrimSpace(val)
	}
	return fields
}

func TestAgentSetupContract(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	repoPath := func(rel string) string {
		return filepath.Join(repoRoot, filepath.FromSlash(rel))
	}

	for _, retired := range []string{".claude", ".codex", "scripts/pre-push-hook.py"} {
		if _, err := os.Stat(repoPath(retired)); !os.IsNotExist(err) {
			t.Fatalf("retired path %s must not exist", retired)
		}
	}

	agentsBytes, err := os.ReadFile(repoPath("AGENTS.md"))
	if err != nil {
		t.Fatalf("failed reading AGENTS.md: %v", err)
	}
	if len(agentsBytes) >= 24000 {
		t.Fatalf("AGENTS.md size %d bytes exceeds 24000-byte limit", len(agentsBytes))
	}
	agentsLower := strings.ToLower(string(agentsBytes))
	if strings.Contains(agentsLower, "/users/") {
		t.Fatal("AGENTS.md must not contain personal /Users/ paths")
	}
	for _, legacy := range []string{"agy-filter", "ai-filter", "openai-filter", "deepseek-filter"} {
		if strings.Contains(agentsLower, legacy) {
			t.Fatalf("AGENTS.md contains removed legacy binary name %q", legacy)
		}
	}

	hooksRaw, err := os.ReadFile(repoPath(".agents/hooks.json"))
	if err != nil {
		t.Fatalf("failed reading .agents/hooks.json: %v", err)
	}
	var hooksDoc map[string]map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(hooksRaw, &hooksDoc); err != nil {
		t.Fatalf("invalid .agents/hooks.json: %v", err)
	}
	expectedGroups := map[string]bool{
		"safety-guards": true,
		"pre-push-sync": true,
		"go-format":     true,
	}
	if len(hooksDoc) != len(expectedGroups) {
		t.Fatalf("expected %d hook groups, got %d", len(expectedGroups), len(hooksDoc))
	}
	for group, events := range hooksDoc {
		if !expectedGroups[group] {
			t.Fatalf("unexpected hook group %q", group)
		}
		for eventName, entries := range events {
			if eventName != "PreToolUse" && eventName != "PostToolUse" {
				t.Fatalf("unexpected hook event %q in %q", eventName, group)
			}
			for _, entry := range entries {
				if strings.TrimSpace(entry.Matcher) == "" || len(entry.Hooks) == 0 {
					t.Fatalf("empty matcher or hooks in %s/%s", group, eventName)
				}
				for _, hk := range entry.Hooks {
					if !strings.Contains(hk.Command, "scripts/agent-hook.py") {
						t.Fatalf("hook %s/%s must invoke scripts/agent-hook.py, got %q", group, eventName, hk.Command)
					}
					if eventName == "PreToolUse" && !strings.Contains(hk.Command, `"decision":"deny"`) {
						t.Fatalf("PreToolUse hook %s must include fail-closed decision:deny fallback", group)
					}
				}
			}
		}
	}

	agentEntries, err := os.ReadDir(repoPath(".agents/agents"))
	if err != nil {
		t.Fatalf("failed reading .agents/agents: %v", err)
	}
	expectedAgents := map[string]bool{
		"doc_drift_checker":           true,
		"security_redaction_reviewer": true,
	}
	seenAgents := make(map[string]bool)
	for _, entry := range agentEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			t.Fatalf("unexpected entry in .agents/agents: %s", entry.Name())
		}
		stem := strings.TrimSuffix(entry.Name(), ".md")
		if !expectedAgents[stem] {
			t.Fatalf("unexpected reviewer %q", stem)
		}
		seenAgents[stem] = true
		fm := parseAgentFrontmatter(t, repoPath(".agents/agents/"+entry.Name()))
		if strings.Trim(fm["name"], `"'`) != stem {
			t.Fatalf("%s frontmatter name=%q, want %q", entry.Name(), fm["name"], stem)
		}
		if fm["description"] == "" {
			t.Fatalf("%s missing description", entry.Name())
		}
		if fm["mainAgent"] != "false" || fm["subagent"] != "true" {
			t.Fatalf("%s must set mainAgent: false and subagent: true", entry.Name())
		}
		if strings.Trim(fm["commandExecutionPolicy"], `"'`) != "off" || fm["inheritMcp"] != "false" {
			t.Fatalf("%s must disable command execution and MCP inheritance", entry.Name())
		}
		if fm["tools"] != "[read_file]" {
			t.Fatalf("%s tools=%q, want [read_file]", entry.Name(), fm["tools"])
		}
	}
	if len(seenAgents) != len(expectedAgents) {
		t.Fatalf("expected %d reviewers, found %d", len(expectedAgents), len(seenAgents))
	}

	skillEntries, err := os.ReadDir(repoPath(".agents/skills"))
	if err != nil {
		t.Fatalf("failed reading .agents/skills: %v", err)
	}
	expectedSkills := map[string]bool{
		"project-review": true,
		"pr-hygiene":     true,
		"skill-audit":    true,
	}
	seenSkills := make(map[string]bool)
	for _, entry := range skillEntries {
		if !entry.IsDir() {
			t.Fatalf("unexpected file in .agents/skills: %s", entry.Name())
		}
		name := entry.Name()
		if !expectedSkills[name] {
			t.Fatalf("unexpected skill %q", name)
		}
		seenSkills[name] = true
		skillFile := repoPath(".agents/skills/" + name + "/SKILL.md")
		fm := parseAgentFrontmatter(t, skillFile)
		if len(fm) != 2 || strings.Trim(fm["name"], `"'`) != name || fm["description"] == "" {
			t.Fatalf("%s must have strictly name (%q) and description frontmatter keys, got %v", skillFile, name, fm)
		}
	}
	if len(seenSkills) != len(expectedSkills) {
		t.Fatalf("expected %d skills, found %d", len(expectedSkills), len(seenSkills))
	}

	executables := []string{
		".githooks/pre-commit",
		".githooks/pre-push",
		"scripts/agent-hook.py",
		"scripts/check-publication.py",
		"scripts/check-local.sh",
		"scripts/check-agent-sync.sh",
		"scripts/install-git-hooks.sh",
	}
	for _, rel := range executables {
		info, err := os.Stat(repoPath(rel))
		if err != nil {
			t.Fatalf("missing executable %s: %v", rel, err)
		}
		if info.Mode().IsDir() || info.Mode()&0o111 == 0 {
			t.Fatalf("%s must be an executable regular file (mode %v)", rel, info.Mode())
		}
	}
}

func TestRenderStatsDynamicAlignmentAndSeparateModelColumn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CTX_FILTER_STATE_DIR", filepath.Join(home, "state"))
	t.Setenv("CTX_FILTER_CACHE_DIR", filepath.Join(home, "cache"))
	t.Setenv("CTX_OPENROUTER_MODEL", "deepseek/deepseek-v4.1-flash-1017")

	today := time.Now().Format("2006-01-02")
	nowTS := time.Now().Format(time.RFC3339)
	oaTier := "std/none"
	orTier := "DeepInfra/none"
	locTier := "map"

	if !appendPrimaryStats("openai", RawEntry{
		TS: nowTS, Date: today, CWD: "/tmp/huge-repo", Mode: "run",
		Backend: "gpt-6-luna", Tier: &oaTier, ElapsedS: 4.3,
		RawTokens: 106_960_821, FilteredTokens: 6_309_955, CostUSD: 16.8635,
	}) {
		t.Fatal("failed seeding openai entry")
	}
	if !appendPrimaryStats("openrouter", RawEntry{
		TS: nowTS, Date: today, CWD: "/tmp/or-repo", Mode: "ask",
		Backend: "deepseek/deepseek-v4.1-flash-1017", Tier: &orTier, ElapsedS: 0.9,
		RawTokens: 12_223_777, FilteredTokens: 2_944_658, CostUSD: 0.001,
	}) {
		t.Fatal("failed seeding openrouter entry")
	}
	if !appendPrimaryStats("local", RawEntry{
		TS: nowTS, Date: today, CWD: "/tmp/loc-repo", Mode: "map",
		Backend: "ctx (local)", Tier: &locTier, ElapsedS: 0.0,
		RawTokens: 120_000, FilteredTokens: 4_000, IsLocal: true,
	}) {
		t.Fatal("failed seeding local entry")
	}

	rendered := RenderStats(false, nil, true)
	for _, needle := range []string{"Backend", "Model", "gpt-6-luna", "deepseek-v4.1-flash-1017", "prestrip/map", "106,960,821"} {
		if !strings.Contains(rendered, needle) {
			t.Fatalf("expected %q in RenderStats output, got:\n%s", needle, rendered)
		}
	}

	// Verify pipe/cross column alignment within each table section (lines containing │ or ┼)
	pipePositions := func(line string) []int {
		var cols []int
		col := 0
		for _, r := range line {
			if r == '│' || r == '┼' {
				cols = append(cols, col)
			}
			col++
		}
		return cols
	}

	var secLines []string
	for _, line := range strings.Split(rendered, "\n") {
		if strings.HasPrefix(line, "1.") || strings.HasPrefix(line, "2.") || strings.HasPrefix(line, "3.") {
			secLines = nil
			continue
		}
		if strings.Contains(line, "│") || strings.Contains(line, "┼") {
			cols := pipePositions(line)
			if len(cols) >= 5 { // table row in sec 1, 2, or 3
				secLines = append(secLines, line)
				if len(secLines) > 1 {
					first := pipePositions(secLines[0])
					if len(cols) != len(first) {
						t.Fatalf("mismatched column count %v vs %v on line %q", cols, first, line)
					}
					for i := range cols {
						if cols[i] != first[i] {
							t.Fatalf("misaligned column %d (%d vs %d) on line:\n%s\nvs header:\n%s", i, cols[i], first[i], line, secLines[0])
						}
					}
				}
			}
		}
	}
}

func TestResponseCacheSharedAcrossOpenAITiersAndFailingVolatileRun(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "oa-test-key")
	t.Setenv("OPENAI_BASE_URL", "https://openai.test")
	t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

	var oaCalls atomic.Int32
	prevTransport := httpTransport
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := oaCalls.Add(1)
		return makeJSONResponse(http.StatusOK, fmt.Sprintf(`{
			"service_tier":"default",
			"choices":[{"message":{"content":"TierCache-Antwort #%d"}}],
			"usage":{"prompt_tokens":2100,"completion_tokens":20}
		}`, n)), nil
	})
	t.Cleanup(func() { httpTransport = prevTransport })

	makeVolatileScript := func(sec, pid int, durMs string, exitCode int) string {
		return fmt.Sprintf(
			`python3 -c 'import sys
for i in range(140):
    print(f"2026-12-10T11:%02d:{i%%60:02d}.123Z [pid %d] /tmp/fixed/work/item_{i}_{chr(65+(i%%26))}: elapsed=%s")
sys.exit(%d)'`,
			sec, pid, durMs, exitCode,
		)
	}

	// 1. Default OpenAI (std) -> flex -> luna must share the same cache entry (1 API call total)
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"ctx", "run", "sh", "-c", makeVolatileScript(10, 1001, "12.3ms", 0)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "TierCache-Antwort #1") {
		t.Fatalf("expected 1st std call to hit API once, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "--backend", "flex", "run", "sh", "-c", makeVolatileScript(10, 1001, "12.3ms", 0)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected --backend flex to hit std cache entry, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "--backend", "luna", "run", "sh", "-c", makeVolatileScript(10, 1001, "12.3ms", 0)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 0 || oaCalls.Load() != 1 || !strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected --backend luna to hit shared OpenAI cache entry, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	// 2. Failing run (exitCode=1) with identical paths but changed timestamp/PID/duration hits cache
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", makeVolatileScript(15, 2002, "18.1ms", 1)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 1 || oaCalls.Load() != 2 || !strings.Contains(out.String(), "TierCache-Antwort #2") {
		t.Fatalf("expected 1st failing run to call API (#2), code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", makeVolatileScript(29, 3003, "44.9ms", 1)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 1 || oaCalls.Load() != 2 || !strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected identical-path failing run with new timestamp/pid/duration to hit cache, code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}

	// 3. Different exitCode (2 vs 1) must miss cache
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", makeVolatileScript(29, 3003, "44.9ms", 2)}, strings.NewReader(""), false, &out, false, &errBuf, nil)
	if code != 2 || oaCalls.Load() != 3 || strings.Contains(out.String(), "cache-hit") {
		t.Fatalf("expected different exitCode (2) to miss cache (oa=3), code=%d oa=%d out=%q err=%q", code, oaCalls.Load(), out.String(), errBuf.String())
	}
}

func TestPrestripStage1Fixes(t *testing.T) {
	// 1. `PASS:` lines stripped cleanly even with error/coredump words; `PASS: 10, FAIL: 2` kept;
	// GN/Ninja `c++`/`cc` stripped while `FAILED:` kept; benign `error=0` folded while real error kept.
	var lines []string
	lines = append(lines,
		"[146/892] c++ obj/third_party/chip/foo.o",
		"[58/892] cc obj/bar.o",
		"PASS: coredump real-PSA callback stays bounded",
		"PASS: error handling path",
	)
	for i := 0; i < 60; i++ {
		lines = append(lines, fmt.Sprintf("ULP_FLASH nonce=0x%04x state=%d erased=0 error=0", 0x1000+i, i%3))
	}
	lines = append(lines,
		"[147/892] FAILED: obj/baz.o",
		"PASS: 10, FAIL: 2",
		"ULP_FLASH nonce=0x9999 state=1 erased=0 error=7",
		"metric threshold error=0.5 exceeded",
		"diag code error=0x01",
		"diag erased=0 error=0 warning: low heap",
	)
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("summary_tail_%d completed", i))
	}

	out := string(PrestripBuildLog([]byte(strings.Join(lines, "\n"))))
	for _, stripped := range []string{
		"obj/third_party/chip/foo.o",
		"obj/bar.o",
		"coredump real-PSA callback stays bounded",
		"PASS: error handling path",
	} {
		if strings.Contains(out, stripped) {
			t.Fatalf("expected %q stripped from prestrip output, got:\n%s", stripped, out)
		}
	}
	for _, kept := range []string{
		"[147/892] FAILED: obj/baz.o",
		"PASS: 10, FAIL: 2",
		"ULP_FLASH nonce=0x9999 state=1 erased=0 error=7",
		"metric threshold error=0.5 exceeded",
		"diag code error=0x01",
		"diag erased=0 error=0 warning: low heap",
	} {
		if !strings.Contains(out, kept) {
			t.Fatalf("expected %q preserved in prestrip output, got:\n%s", kept, out)
		}
	}
	if got := strings.Count(out, "erased=0 error=0"); got > 4 {
		t.Fatalf("expected benign ULP_FLASH error=0 lines folded (<=4 lines incl. warning line), got %d:\n%s", got, out)
	}

	// 2. Signal unit edge cases
	for _, benign := range []string{
		"ULP_FLASH erased=0 error=0",
		"status warnings=0, fails: 0",
		"health error=0x00 ok=1",
		"report error=none",
	} {
		if isRealLogSignal(benign) {
			t.Fatalf("expected benign zero signal %q to return false", benign)
		}
	}
	for _, realSig := range []string{
		"ULP_FLASH erased=0 error=7",
		"metric error=0.5",
		"diag error=0x01",
		"erased=0 error=0 warning: low heap",
		"main.c:10: error: syntax error",
	} {
		if !isRealLogSignal(realSig) {
			t.Fatalf("expected real signal %q to return true", realSig)
		}
	}

	// 3. High-frequency (>=10x) foldable error folding vs protected ##[error] and --- FAIL:
	var burst []string
	for i := 0; i < 110; i++ {
		burst = append(burst, fmt.Sprintf("step_%d unique_tag_%c_%c initialized", i, 'A'+(i%26), 'a'+((i*5)%26)))
	}
	for i := 0; i < 20; i++ {
		burst = append(burst, fmt.Sprintf("[ERROR][Peer] Counter %d is a replay (highest: %d)", 100+i, 200+i))
	}
	for i := 0; i < 10; i++ {
		burst = append(burst, fmt.Sprintf("##[error]critical ci failure line %d", i))
		burst = append(burst, fmt.Sprintf("--- FAIL: TestCritical_%d (0.01s)", i))
	}
	for i := 0; i < 25; i++ {
		burst = append(burst, fmt.Sprintf("tail_line_%d done", i))
	}

	burstOut := string(PrestripBuildLog([]byte(strings.Join(burst, "\n"))))
	if got := strings.Count(burstOut, "[ERROR][Peer] Counter"); got != 3 {
		t.Fatalf("expected 20x repetitive error folded to 3 kept lines (first 2 + last 1), got %d:\n%s", got, burstOut)
	}
	if !strings.Contains(burstOut, "recurring log lines") {
		t.Fatalf("expected deduplication marker in burst output, got:\n%s", burstOut)
	}
	if got := strings.Count(burstOut, "##[error]critical ci failure line"); got != 10 {
		t.Fatalf("expected all 10 ##[error] lines preserved, got %d", got)
	}
	if got := strings.Count(burstOut, "--- FAIL: TestCritical_"); got != 10 {
		t.Fatalf("expected all 10 --- FAIL: lines preserved, got %d", got)
	}
}

func TestPrestripExtendedTestsKconfigAndMultiRunFolding(t *testing.T) {
	lines := []string{
		// Passing extended test & noise lines (including signal words in passing names)
		"  PASS  wrapper rejects foreign host before lookup",
		"  PASS  PR creation closes draft after lookup failure",
		"CASE opaque-fence/torn-data/erased/foreign PASS",
		"ok:   caught an unset identifier redacted into existence",
		"negative control space-route-unknown-word: rejected by space_route_values",
		"runner selftest: detected — failure path stayed bounded",
		"runner selftest passed: error-budget-check",
		"NOTE: /opt/sdk/components/bootloader/Kconfig.projbuild:383: Deprecation notice: hex literal '0'",
		"NOTE: /opt/sdk/components/bt/Kconfig.in:75: Choice symbol FOO is defined with a warning, which has no effect for choice symbols.",
		"--   -> Preprocessing .in script: /opt/sdk/components/foo/Kconfig.in",
		"Creating target-chip image...",
		"Merged 5 ELF sections.",
		"Successfully created target-chip image.",
		" * [new tag]         v1.2.3     -> v1.2.3",
		// TAP passing subtest + YAML timing block
		"# Subtest: port closes on error cleanup",
		"ok 1 - port closes on error cleanup",
		"  ---",
		"  duration_ms: 1.23",
		"  type: 'test'",
		"  ...",
		// TAP failing subtest + error YAML MUST be preserved
		"# Subtest: real broken assertion",
		"not ok 2 - real broken assertion",
		"  ---",
		"  duration_ms: 4.56",
		"  error: expected 1 got 2",
		"  ...",
		// Node passing vs failing ▶ suites
		"▶ passing suite with error in name",
		"  ✔ handles error path cleanly (0.5ms)",
		"✔ passing suite with error in name (1.0ms)",
		"▶ failing suite",
		"  ✖ breaks on null input (0.8ms)",
		"✖ failing suite (1.2ms)",
		// Guarded negative lines MUST stay preserved
		"ok: false — validation error must stay visible",
		"  PASS  10, FAIL: 2",
		"selftest: detected memory error in stack check",
	}
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("tail_marker_%d ok", i))
	}

	out := string(PrestripBuildLog([]byte(strings.Join(lines, "\n"))))
	for _, stripped := range []string{
		"wrapper rejects foreign host",
		"PR creation closes draft after lookup failure",
		"CASE opaque-fence/torn-data",
		"caught an unset identifier",
		"space-route-unknown-word",
		"failure path stayed bounded",
		"error-budget-check",
		"Deprecation notice: hex literal",
		"Choice symbol FOO is defined with a warning",
		"Preprocessing .in script:",
		"Merged 5 ELF sections.",
		"[new tag]",
		"port closes on error cleanup",
		"duration_ms: 1.23",
		"▶ passing suite with error in name",
	} {
		if strings.Contains(out, stripped) {
			t.Fatalf("expected %q stripped, got:\n%s", stripped, out)
		}
	}
	for _, kept := range []string{
		"# Subtest: real broken assertion",
		"not ok 2 - real broken assertion",
		"error: expected 1 got 2",
		"▶ failing suite",
		"✖ breaks on null input",
		"ok: false — validation error must stay visible",
		"  PASS  10, FAIL: 2",
		"selftest: detected memory error in stack check",
	} {
		if !strings.Contains(out, kept) {
			t.Fatalf("expected %q preserved, got:\n%s", kept, out)
		}
	}

	// Multi-run Drain folding: 10 repeated 4-line bursts (>120 lines total) collapse without orphaned placeholders,
	// whereas a single 50-line run retains its first + placeholder + last lines intact.
	var multi []string
	for i := 0; i < 100; i++ {
		multi = append(multi, fmt.Sprintf("unique_step_%d_tag_%c", i, 'A'+(i%26)))
	}
	for b := 0; b < 10; b++ {
		multi = append(multi, fmt.Sprintf("marker_block_%d", b))
		for k := 0; k < 4; k++ {
			multi = append(multi, fmt.Sprintf("HEARTBEAT seq=%d ms=%d", b*10+k, 1000+k))
		}
	}
	for i := 0; i < 20; i++ {
		multi = append(multi, fmt.Sprintf("final_tail_%d", i))
	}
	multiOut := string(PrestripBuildLog([]byte(strings.Join(multi, "\n"))))
	if got := strings.Count(multiOut, "HEARTBEAT seq="); got != 3 {
		t.Fatalf("expected 10x4-line HEARTBEAT bursts collapsed to 3 lines in Pass 2, got %d:\n%s", got, multiOut)
	}
	if got := strings.Count(multiOut, "similar lines omitted"); got != 1 {
		t.Fatalf("expected only preserved first burst to keep its Pass-1 placeholder (1 total, 0 orphaned in blocks 1..9), got %d:\n%s", got, multiOut)
	}
	if !strings.Contains(multiOut, "recurring log lines") {
		t.Fatalf("expected Pass-2 deduplication marker in multi-run output, got:\n%s", multiOut)
	}

	var single []string
	for i := 0; i < 110; i++ {
		single = append(single, fmt.Sprintf("distinct_line_%d_%c", i, 'a'+(i%26)))
	}
	for k := 0; k < 50; k++ {
		single = append(single, fmt.Sprintf("SINGLE_BURST item=%d", k))
	}
	for i := 0; i < 20; i++ {
		single = append(single, fmt.Sprintf("end_tail_%d", i))
	}
	singleOut := string(PrestripBuildLog([]byte(strings.Join(single, "\n"))))
	if got := strings.Count(singleOut, "SINGLE_BURST item="); got != 2 || !strings.Contains(singleOut, "[... 48 similar lines omitted ...]") {
		t.Fatalf("expected single 50-line burst to retain first/placeholder/last, got:\n%s", singleOut)
	}
}

func TestBuildAgentUsageAuditPrecisionAndTeeSearch(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tRoot := TranscriptsDir()
	convDir := filepath.Join(tRoot, "conv-precision", ".system_generated", "logs")
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}

	quoteArg := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	makeLine := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}

	lines := []string{
		// 1. Exempt calls: structured gh run view, bounded git show pipe, Cwd inside ctx-filter, and ctx 2>&1 redirect edge case
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("gh run view 999 --json status,conclusion")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("git show HEAD:main.go | head -n 30")}},
				{"name": "run_command", "args": map[string]any{"Cwd": quoteArg("/home/user/Projects/ctx-filter"), "CommandLine": quoteArg("go test ./...")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx 2>&1 run echo ok")}},
			},
		}),
		// 2. Flagged calls: unbounded git show & piped go test
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("git show HEAD:main.go")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("go test ./... | tail -n 20")}},
			},
		}),
		// 3. False-positive strings inside read_file output and go test output MUST NOT inflate TeeEmitted or FilterFailureEvents
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "read_file", "args": map[string]any{"Path": quoteArg("/repo/doc.md")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "Showing lines 1-50 of 50\n[Roh-Log: /home/user/.local/state/ctx-filter/tee/fake-doc.log]\n[ctx: FILTER_FAILED in docs]",
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "=== RUN TestExample\n--- PASS: TestExample (0.00s)\n[ctx: FILTER_FAILED simulated]",
		}),
		// 4. Placeholder [Roh-Log: <pfad>] in command output MUST NOT count as TeeEmitted
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "[Roh-Log: <pfad>] beachten",
		}),
		// 5. Real tee emitted #1, inspected via `ctx tee search latest "err"` -> opened=1, rerun ignored=0
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "[Roh-Log: /home/user/.local/state/ctx-filter/tee/10-pytest_q.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg(`ctx tee search -C 3 latest "err"`)}},
			},
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run pytest -q")}},
			},
		}),
		// 6. Real tee emitted #2, followed by edit_file then re-run -> rerun ignored=0 (edit happened between runs)
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run make check")}},
			},
		}),
		makeLine(map[string]any{
			"type":    "GENERIC",
			"content": "[Roh-Log: /home/user/.local/state/ctx-filter/tee/11-make_check.log]",
		}),
		makeLine(map[string]any{
			"type": "PLANNER_RESPONSE",
			"tool_calls": []map[string]any{
				{"name": "edit_file", "args": map[string]any{"Path": quoteArg("/repo/main.go")}},
				{"name": "run_command", "args": map[string]any{"CommandLine": quoteArg("ctx run make check")}},
			},
		}),
	}

	if err := os.WriteFile(filepath.Join(convDir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	au := BuildAgentUsageAudit(24)
	if au.UnwrappedHeavyCommands != 2 {
		t.Fatalf("expected 2 unwrapped heavy commands (unbounded git show + go test|tail), got %d (%+v)", au.UnwrappedHeavyCommands, au.UnwrappedHeavyPatterns)
	}
	if au.FilterByMode["2>&1"] != 0 || au.FilterByMode["run"] != 5 {
		t.Fatalf("expected 2>&1 skipped in FilterByMode and 5 run calls, got %+v", au.FilterByMode)
	}
	if au.TeeEmitted != 2 || au.TeeOpenedByAgent != 1 || au.TeeIgnoredReruns != 0 {
		t.Fatalf("unexpected tee precision stats: emitted=%d opened=%d ignored=%d", au.TeeEmitted, au.TeeOpenedByAgent, au.TeeIgnoredReruns)
	}
	if au.FilterFailureEvents != 0 {
		t.Fatalf("expected 0 FilterFailureEvents from read_file/go-test output, got %d", au.FilterFailureEvents)
	}
}

func TestAuditOpenAIStdVsFlexSplit(t *testing.T) {
	stdTier := "std/none"
	flexTier := "flex/none"
	entries := []RawEntry{
		{Mode: "run", Backend: "gpt-6-luna", Tier: &stdTier, ElapsedS: 2.0, RawTokens: 1000, FilteredTokens: 100, provider: "openai"},
		{Mode: "run", Backend: "gpt-6-luna", Tier: &stdTier, ElapsedS: 4.0, RawTokens: 1000, FilteredTokens: 100, provider: "openai"},
		{Mode: "read", Backend: "gpt-6-luna", Tier: &flexTier, ElapsedS: 20.0, RawTokens: 1000, FilteredTokens: 100, provider: "openai"},
		{Mode: "hygiene", Backend: "gpt-6-luna", Tier: &flexTier, ElapsedS: 30.0, RawTokens: 1000, FilteredTokens: 100, provider: "openai"},
	}

	sum := summarizeAuditEntries(entries)
	if sum.OpenAIStdCalls != 2 || sum.OpenAIStdAvgElapsedS != 3.0 || sum.OpenAIStdP90ElapsedS != 4.0 {
		t.Fatalf("unexpected OpenAI std summary: %+v", sum)
	}
	if sum.OpenAIFlexCalls != 2 || sum.OpenAIFlexAvgElapsedS != 25.0 || sum.OpenAIFlexP90ElapsedS != 30.0 {
		t.Fatalf("unexpected OpenAI flex summary: %+v", sum)
	}

	rep := AuditReport{
		WindowDays:     7,
		FromDate:       "2026-12-05",
		ToDate:         "2026-12-11",
		GeneratedLocal: "09:00:00",
		OpenAIBadge:    "FLAT",
		StatsReadable:  true,
		Last24h:        sum,
		WindowTotal:    sum,
	}
	txt := FormatAuditText(rep, false)
	if !strings.Contains(txt, "OpenAI 24h: std avg 3.00s / p90 4.00s (2) · flex avg 25.00s / p90 30.00s (2)") {
		t.Fatalf("expected OpenAI std/flex split line in FormatAuditText, got:\n%s", txt)
	}
}

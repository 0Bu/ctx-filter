package filter

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

func TestPrestripDiffBlocksUnframedPlainAndCRSmuggledSensitiveDiffs(t *testing.T) {
	setupIsolatedFilterEnv(t)
	policyMock(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("sensitive or smuggled diff reached backend")
		return nil, nil
	})

	for _, name := range []string{
		`C:\app\.env.local`,
		`dir\id_rsa`,
		`dir\id_dsa`,
		`keys\cert.p8`,
		`repo\.npmrc`,
		`repo\.pypirc`,
		`repo\.pgpass`,
		`repo\.htpasswd`,
		`app.jks`,
		`release.keystore`,
		`secret.pem `,
	} {
		if !IsSensitivePath(name) {
			t.Errorf("IsSensitivePath(%q) = false, want true", name)
		}
	}

	plainMixed := "diff -u old/.env new/.env\n--- old/.env\t2026-01-01\n+++ new/.env\t2026-01-02\n@@ -1 +1 @@\n-DB_PASS=topsecret123\n+DB_PASS=newsecret456\n" +
		"diff -u old/main.go new/main.go\n--- old/main.go\n+++ new/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	got, withheld := PrestripDiff([]byte(plainMixed))
	if !withheld || strings.Contains(string(got), "topsecret123") || !strings.Contains(string(got), "+new") {
		t.Fatalf("plain diff -u mixed failed: withheld=%v got=%q", withheld, string(got))
	}

	smuggledCases := []struct {
		name  string
		patch string
	}{
		{
			name:  "unframed unified diff before diff --git",
			patch: "--- a/.env\n+++ b/.env\n@@ -1 +1 @@\n+DB_PASS=topsecret123\ndiff --git a/ok.go b/ok.go\n@@ -1 +1 @@\n-a\n+b\n",
		},
		{
			name:  "bare CR prefix hiding diff --git header",
			patch: "spinner...\rdiff --git a/.env b/.env\n@@ -1 +1 @@\n+DB_PASS=topsecret123\n",
		},
		{
			name:  "bare CR suffix erasing diff --git header after clean file",
			patch: "diff --git a/ok.go b/ok.go\n--- a/ok.go\n+++ b/ok.go\n@@ -1 +1 @@\n-a\n+b\ndiff --git a/.env b/.env\r+harmless\n@@ -1 +1 @@\n+DB_PASS=topsecret123\n",
		},
		{
			name:  "unframed binary differ line on sensitive file",
			patch: "Binary files a/.env and b/.env differ\n",
		},
		{
			name:  "unattributable raw hunk without file paths",
			patch: "@@ -1 +1 @@\n+DB_PASS=topsecret123\n",
		},
	}

	for _, tc := range smuggledCases {
		t.Run(tc.name, func(t *testing.T) {
			cleaned, w := PrestripDiff([]byte(tc.patch))
			if !w || strings.Contains(string(cleaned), "topsecret123") {
				t.Fatalf("PrestripDiff leaked %s: withheld=%v got=%q", tc.name, w, string(cleaned))
			}
			rc, out, _ := policyCLI(tc.patch, "--local-only", "diff")
			if rc != 0 || strings.Contains(out, "topsecret123") {
				t.Fatalf("ctx diff leaked %s: rc=%d out=%q", tc.name, rc, out)
			}
			rc, out, _ = policyCLI(tc.patch, "hygiene")
			if rc != 1 || strings.Contains(out, "CLEAN") {
				t.Fatalf("ctx hygiene accepted %s: rc=%d out=%q", tc.name, rc, out)
			}
		})
	}

	// Benign commit preamble + diffstat before diff --git must not false-positive.
	withPreamble := "commit abc123\nAuthor: Dev <dev" + "@example.invalid>\n\n    fix: update handler\n\n---\n main.go | 2 +-\n 1 file changed\n\n" +
		"diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	if got, w := PrestripDiff([]byte(withPreamble)); w || string(got) != withPreamble {
		t.Fatalf("benign preamble falsely withheld: withheld=%v got=%q", w, string(got))
	}
}

func TestCommitAbortsWhenAllDiffFilesWithheld(t *testing.T) {
	setupIsolatedFilterEnv(t)
	policyMock(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("commit uploaded a pure-warning withheld diff")
		return nil, nil
	})
	repo := t.TempDir()
	t.Chdir(repo)
	if err := os.WriteFile(".env", []byte("DB_PASS=secret123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-f", ".env"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	rc, out, errOut := policyCLI("", "commit")
	if rc != 1 || out != "" || !strings.Contains(errOut, "Commit draft aborted") {
		t.Fatalf("expected commit abort on sensitive-only diff, got rc=%d out=%q err=%q", rc, out, errOut)
	}
}

func TestSingleLineOverflowPreservesSafeContentWithoutExposingSplitSecrets(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// 1. Single-line >2 MiB log must retain both ends and never fall into pass-direct.
	singleLine := `{"status":"starting","items":[` + strings.Repeat(`"entry",`, MaxCaptureBytes/7) + `"LAST_ERROR_MARKER"]}`
	rc, out, errOut := policyCLI(singleLine, "--local-only", "log", "--report-json")
	var r logReport
	if rc != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("single-line log report failed: rc=%d err=%q out=%.200q", rc, errOut, out)
	}
	if !r.Truncated || r.Filter == "pass-direct" || !strings.Contains(r.Text, "starting") || !strings.Contains(r.Text, "LAST_ERROR_MARKER") {
		t.Fatalf("single-line overflow lost content or misreported filter: truncated=%v filter=%q textLen=%d", r.Truncated, r.Filter, len(r.Text))
	}

	// 2. Single-line split secrets at head/tail boundaries must never expose fragments.
	const secretPart = "neverVisibleSecret"
	head := []byte(`{"ok":"hello","token":"sk-` + secretPart)
	tail := []byte(secretPart + `","error":"boom"}`)
	joined := string(joinTextSample(head, tail, 5000))
	if strings.Contains(joined, "neverVisible") || !strings.Contains(joined, `"hello"`) || !strings.Contains(joined, `"boom"`) {
		t.Fatalf("single-line joinTextSample leaked secret or lost safe content: %q", joined)
	}

	// 3. Single-line orphan Bearer across gap must still be redacted.
	bearerVal := strings.Repeat("neverVisible", 3)
	bearerTail := []byte("arer " + bearerVal + " error: boom")
	joinedBearer := string(joinTextSample([]byte(`{"start":1} `), bearerTail, 5000))
	if strings.Contains(joinedBearer, "neverVisible") || !strings.Contains(joinedBearer, "error: boom") {
		t.Fatalf("single-line orphan bearer leaked or lost error: %q", joinedBearer)
	}
}

func TestTrimLogForModelAndReportEvidenceSurviveRepeatedWarningFlood(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// Guard against panics on tiny limits or raw shorter than limit.
	for _, lim := range []int{-1, 0, 5, 32, 63, 64} {
		got := trimLogForModel([]byte("short äöü\n"), lim)
		if !utf8.ValidString(got) {
			t.Fatalf("invalid UTF-8 for limit=%d: %q", lim, got)
		}
	}

	// Repeated warnings in middle must not crowd out a later distinct error.
	// Head keeps ~108 KB and tail keeps ~325 KB, so pad both sides to place warnings+fatal firmly in middle.
	repeatedWarn := strings.Repeat("include/legacy.h:12: warning: deprecated function call\n", 400)
	fatalMid := "src/crypto.c:88: error: undefined symbol 'verify_sig'\n"
	padHead := strings.Repeat("info tick ok\n", 12000) // ~156 KB (> left ~108 KB)
	padTail := strings.Repeat("info tick ok\n", 28000) // ~364 KB (> tail ~325 KB)
	raw := []byte("build start\n" + padHead + repeatedWarn + fatalMid + padTail + "build end\n")
	trimmed := TrimBytes(raw, MaxInputBytes, true)
	if len(trimmed) > MaxInputBytes || !utf8.ValidString(trimmed) {
		t.Fatalf("trimmed overflow or invalid UTF-8: len=%d", len(trimmed))
	}
	if !strings.Contains(trimmed, fatalMid) {
		t.Fatalf("fatal middle error was crowded out by repeated warnings")
	}
	if strings.Count(trimmed, "include/legacy.h:12: warning: deprecated function call") != 1 {
		t.Fatalf("expected repeated warning deduplicated in middle selection")
	}

	// logReport.capture must keep tail fatal errors even after 50 warnings.
	var logBuf strings.Builder
	for i := 1; i <= 50; i++ {
		logBuf.WriteString("include/legacy.h:12: warning: deprecated function call\n")
	}
	logBuf.WriteString("src/a.c:10: error: first fatal\n")
	logBuf.WriteString("src/b.c:20: error: second fatal\n")
	var rep logReport
	rep.capture([]byte(logBuf.String()))
	if rep.SignalCount != 52 {
		t.Fatalf("expected SignalCount=52, got %d", rep.SignalCount)
	}
	var evText strings.Builder
	for _, ev := range rep.Evidence {
		evText.WriteString(ev.Text + "\n")
	}
	if !strings.Contains(evText.String(), "first fatal") || !strings.Contains(evText.String(), "second fatal") {
		t.Fatalf("report evidence dropped tail fatal errors: %+v", rep.Evidence)
	}
}

func TestPrestripFailureSummariesAndNonZeroExitSignals(t *testing.T) {
	setupIsolatedFilterEnv(t)

	for _, failLine := range []string{
		"ok: 5 passed, 2 failed",
		"PASS: 3 passed, 1 failed",
		"✓ build finished with 2 errors",
		"--- PASS: test_x (1 failure)",
		"ok: assertion failed",
		"Process completed with exit code 1.",
		"exit status 2",
		"=== 2 failed, 10 passed ===",
	} {
		if isPassingTestLine(failLine) {
			t.Errorf("isPassingTestLine(%q) = true, want false", failLine)
		}
		if !isRealLogSignal(failLine) {
			t.Errorf("isRealLogSignal(%q) = false, want true", failLine)
		}
		noise := strings.Repeat("[1/2] Building file.c\n", 125)
		got := string(PrestripBuildLog([]byte(noise + failLine + "\n")))
		if !strings.Contains(got, failLine) {
			t.Errorf("PrestripBuildLog dropped failure line %q", failLine)
		}
	}

	for _, benign := range []string{
		"Process completed with exit code 0.",
		"ok: 5 passed, 0 failed",
		"PASS: test_raises_AssertionError",
		"PASS: test_panics_on_empty",
	} {
		if isRealLogSignal(benign) {
			t.Errorf("isRealLogSignal(%q) = true, want false", benign)
		}
	}

	// GH Actions boilerplate step failing with only an exit-code line must survive.
	ghLog := strings.Repeat("build\tSet up job\t2026-01-01T12:00:00Z runner\n", 6) +
		"build\tSet up job\t2026-01-01T12:00:00Z Process completed with exit code 1.\n"
	if got := string(PrestripBuildLog([]byte(ghLog))); !strings.Contains(got, "exit code 1") {
		t.Fatalf("GH boilerplate exit code dropped: %q", got)
	}
}

func TestHookGuardBypassesRecursiveCtxAndFalsePositives(t *testing.T) {
	setupIsolatedFilterEnv(t)

	guarded := [][]string{
		{"echo ok;espsecure sign-data fw.bin"},
		{"FOO=1;espsecure.py sign_data fw.bin"},
		{"python3.12 -u -m espsecure sign-data fw.bin"},
		{"python3", "-u", "-m", "espsecure", "sign_data"},
		{"env -S 'git push origin main'"},
		{"env", "-S", "git push origin main"},
		{"env", "--split-string=gh pr merge 1"},
		{"sh", "-c", "git -C /repo push origin main"},
		{`echo "$(git push)"`},
		{"gh --hostname enterprise.local pr create --fill"},
	}
	for _, cmd := range guarded {
		if !IsHookGuardedCommand(cmd) {
			t.Errorf("IsHookGuardedCommand(%v) = false, want true", cmd)
		}
		rc, _, _ := policyCLI("", append([]string{"--local-only", "run"}, cmd...)...)
		if rc != 2 {
			t.Errorf("ctx run %v returned %d, want 2", cmd, rc)
		}
	}

	nonGuarded := [][]string{
		{"git", "commit", "-m", "fix push notification"},
		{"git", "log", "--grep", "push"},
		{`git commit -m "fix push notification"`},
		{`echo "hello) git push"`},
		{`echo "ctx is great"`},
	}
	for _, cmd := range nonGuarded {
		if IsHookGuardedCommand(cmd) {
			t.Errorf("IsHookGuardedCommand(%v) = true, want false", cmd)
		}
	}

	// Recursive ctx wrapping ctx must be blocked with exit 2.
	for _, cmd := range [][]string{
		{"ctx", "--version"},
		{"/usr/local/bin/ctx", "run", "echo", "hi"},
		{"sh", "-c", "ctx log a.log"},
		{"env ctx --version"},
	} {
		if !IsRecursiveCtxCommand(cmd) {
			t.Errorf("IsRecursiveCtxCommand(%v) = false, want true", cmd)
		}
		rc, _, errOut := policyCLI("", append([]string{"--local-only", "run"}, cmd...)...)
		if rc != 2 || !strings.Contains(errOut, "recursively") {
			t.Errorf("recursive ctx run %v returned rc=%d err=%q, want rc=2", cmd, rc, errOut)
		}
	}
}

func TestRewriteShellBuiltinsParensAndReadGuardByteLimit(t *testing.T) {
	setupIsolatedFilterEnv(t)

	for _, cmd := range []string{
		"time go test ./...",
		"command go test ./...",
		"exec go test ./...",
		"(go test ./...)",
	} {
		if got, changed := RewriteCommand(cmd, "/tmp/demo", "ctx"); changed {
			t.Errorf("RewriteCommand(%q) unexpectedly rewrote to %q", cmd, got)
		}
	}

	dir := t.TempDir()
	// 200 KiB single-line minified log must be blocked by EvaluateReadFileGuard even with 1 line.
	minLog := filepath.Join(dir, "minified.log")
	if err := os.WriteFile(minLog, bytes.Repeat([]byte("a"), 200*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if reason := EvaluateReadFileGuard(map[string]any{"Path": minLog}, dir, "ctx"); reason == "" {
		t.Fatal("expected read_file guard to block 200 KB 1-line log")
	}
	// Bounded read on the same file stays allowed.
	if reason := EvaluateReadFileGuard(map[string]any{"Path": minLog, "StartLine": 1, "EndLine": 50}, dir, "ctx"); reason != "" {
		t.Fatalf("expected bounded read allowed, got %q", reason)
	}

	// >4 MiB single-line file (triggers capBytes exceeded with lines=0) must be blocked.
	hugeOneLine := filepath.Join(dir, "bundle.json")
	if err := os.WriteFile(hugeOneLine, bytes.Repeat([]byte("b"), 4*1024*1024+1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if reason := EvaluateReadFileGuard(map[string]any{"Path": hugeOneLine}, dir, "ctx"); reason == "" {
		t.Fatal("expected read_file guard to block >4 MB 1-line file")
	}

	// Symlink to a sensitive file must fail open (not suggest ctx read <symlink>).
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte(strings.Repeat("KEY=VAL\n", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	envLink := filepath.Join(dir, "notes.txt")
	if err := os.Symlink(envFile, envLink); err != nil {
		t.Fatal(err)
	}
	if reason := EvaluateReadFileGuard(map[string]any{"Path": envLink}, dir, "ctx"); reason != "" {
		t.Fatalf("expected symlink to .env to fail open, got %q", reason)
	}
}

func TestParseGlobalOptionsRespectsSeparatorQueryAndAskPrompt(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// `--` stops post-subcommand global flag parsing.
	backend, _, rest, err := ParseGlobalOptions([]string{"ctx", "read", "--", "--local-only"})
	if err != nil || backend == "local" || len(rest) != 3 || rest[2] != "--local-only" {
		t.Fatalf("read -- --local-only misparsed: backend=%q rest=%v err=%v", backend, rest, err)
	}

	// `-q` argument value must not be hijacked as a global option.
	backend, _, rest, err = ParseGlobalOptions([]string{"ctx", "log", "-q", "--local-only", "app.log"})
	if err != nil || backend == "local" || len(rest) != 4 || rest[2] != "--local-only" {
		t.Fatalf("log -q --local-only misparsed: backend=%q rest=%v err=%v", backend, rest, err)
	}

	// `ask` prompt words mentioning global flags must stay in prompt, while leading flags still work.
	backend, _, rest, err = ParseGlobalOptions([]string{"ctx", "ask", "why", "does", "--local-only", "exit", "2"})
	if err != nil || backend == "local" || strings.Join(rest, " ") != "ask why does --local-only exit 2" {
		t.Fatalf("ask prompt hijacked flag: backend=%q rest=%v err=%v", backend, rest, err)
	}
	backend, _, rest, err = ParseGlobalOptions([]string{"ctx", "ask", "--backend", "openrouter", "why?"})
	if err != nil || backend != "openrouter" || strings.Join(rest, " ") != "ask why?" {
		t.Fatalf("ask leading flag failed: backend=%q rest=%v err=%v", backend, rest, err)
	}
}

func TestRedactionJSONPreservationExtendedURLsBasicAuthPGPAndTeeBoundaries(t *testing.T) {
	setupIsolatedFilterEnv(t)

	// JSON containing a URL and an email must NOT be corrupted by URL-credential redaction.
	jsonDoc := `{"homepage":"https://example.invalid","author":"dev` + `@example.invalid"}`
	if got := RedactSecrets(jsonDoc); got != jsonDoc {
		t.Fatalf("RedactSecrets corrupted benign JSON: got %q, want %q", got, jsonDoc)
	}

	// Non-HTTP URL credentials, Basic auth, and PGP private key blocks must be redacted.
	secrets := []struct {
		input  string
		leaked string
	}{
		{"postgres://" + "admin:pgsecret99" + "@db.invalid:5432/app", "pgsecret99"},
		{"redis://" + ":redissecret99" + "@127.0.0.1:6379/0", "redissecret99"},
		{"mqtts://" + "user:mqttsecret99" + "@broker.invalid:8883", "mqttsecret99"},
		{"Authorization: Basic " + "dXNlcjpzZWNyZXQ=", "dXNlcjpzZWNyZXQ="},
		{"-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\npgpkeybody\n-----END PGP " + "PRIVATE KEY BLOCK-----", "pgpkeybody"},
	}
	for _, tc := range secrets {
		if got := RedactSecrets(tc.input); strings.Contains(got, tc.leaked) {
			t.Errorf("RedactSecrets failed to redact %q -> %q", tc.input, got)
		}
	}

	// BuildTeeSlug must strip values from secret-named assignments at any token position.
	for _, args := range [][]string{
		{"env", "MY_TOKEN=supersecret123", "cmd"},
		{"MY_TOKEN=supersecret123 go test"},
		{"curl", "--password=topsecret456"},
	} {
		slug := BuildTeeSlug(args)
		if strings.Contains(slug, "supersecret") || strings.Contains(slug, "topsecret") {
			t.Errorf("BuildTeeSlug(%v) leaked secret: %q", args, slug)
		}
	}

	// SaveTeeRawLogWithAnchors must prevent path traversal in slug.
	savedPath, _ := SaveTeeRawLogWithAnchors("../../escape_attempt", []byte("error: test\n"))
	teeDir := CandidateTeeDirs()[0].Dir
	if savedPath == "" || filepath.Dir(savedPath) != teeDir {
		t.Fatalf("SaveTeeRawLogWithAnchors escaped tee dir: got %q, want dir %q", savedPath, teeDir)
	}

	// resolveTeeTargetFile must not resolve symlinks inside tee directory by bare name.
	outside := filepath.Join(t.TempDir(), "outside.log")
	if err := os.WriteFile(outside, []byte("outside content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(teeDir, "evil.log")); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveTeeTargetFile("evil.log"); err == nil {
		t.Fatal("resolveTeeTargetFile followed symlink inside tee dir")
	}

	// repair-lock must redact secrets in persisted reason/summary and respect ttl=0.
	tokSecret := "sk-" + strings.Repeat("secret", 5)
	var out, errBuf bytes.Buffer
	if rc := RunRepairLockCLI([]string{"acquire", "--owner", "test", "--reason", "failed " + tokSecret}, &out, &errBuf); rc != 0 {
		t.Fatalf("repair-lock acquire failed: %d %s", rc, errBuf.String())
	}
	var acq struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(out.Bytes(), &acq)
	lockRaw, _ := os.ReadFile(filepath.Join(RepairDir(), "lock.json"))
	if bytes.Contains(lockRaw, []byte(tokSecret)) {
		t.Fatal("repair-lock persisted unredacted secret in lock.json")
	}
	out.Reset()
	if rc := RunRepairLockCLI([]string{"release", "--token", acq.Token, "--status", "unfixable", "--summary", "key " + tokSecret}, &out, &errBuf); rc != 0 {
		t.Fatalf("repair-lock release failed: %d %s", rc, errBuf.String())
	}
	resRaw, _ := os.ReadFile(filepath.Join(RepairDir(), "last_result.json"))
	if bytes.Contains(resRaw, []byte(tokSecret)) {
		t.Fatal("repair-lock persisted unredacted secret in last_result.json")
	}
	futureRes := &data.RepairResult{Status: "unfixable", FinishedAt: nowFloatSeconds() + 3600}
	if active, _ := isRepairUnfixableCacheActive(futureRes, nowFloatSeconds(), 0); active {
		t.Fatal("unfixable cache active when ttl == 0")
	}
}

func TestInvokeWithFallbackStopsOnParentCancelAndOversizedTranscriptLine(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("CTX_FILTER_FALLBACK", "1")
	calls := 0
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		calls++
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var errBuf bytes.Buffer
	res, _ := InvokeWithFallback(ctx, "openai", true, `{"source":"x","task":"y"}`, 10, "log", &errBuf)
	if res != nil || calls != 1 {
		t.Fatalf("expected 1 attempt on cancelled parent ctx, got res=%v calls=%d", res, calls)
	}

	// Transcript with an oversized (>4 MiB) JSONL line must skip only that line and stay Readable.
	root := TranscriptsDir()
	t.Setenv("CTX_FILTER_TRANSCRIPTS_DIR", root)
	oversized := `{"type":"user","content":"` + strings.Repeat("A", 4*1024*1024+1024) + "\"}\n"
	valid := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"ctx run pytest -q"}}]}}` + "\n"
	p := filepath.Join(root, "bigline.jsonl")
	writeShellTranscript(t, p, oversized+valid)
	_ = os.Chtimes(p, time.Now(), time.Now())

	audit := BuildAgentUsageAudit(24)
	if !audit.Readable || audit.SessionsScanned != 1 || audit.FilterInvocations != 1 {
		t.Fatalf("oversized transcript line broke audit: %+v", audit)
	}
}

func TestPrestripDiffAndHygieneBlockAppendedUnframedQuotedSpaceAndContextDiffs(t *testing.T) {
	setupIsolatedFilterEnv(t)
	policyMock(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("smuggled sensitive diff reached backend")
		return nil, nil
	})

	cases := []struct {
		name  string
		patch string
		leak  string
	}{
		{
			name:  "unframed unified diff appended after valid diff --git",
			patch: "diff --git a/ok.go b/ok.go\n--- a/ok.go\n+++ b/ok.go\n@@ -1 +1 @@\n-a\n+b\n--- a/.env\n+++ b/.env\n@@ -1 +1 @@\n+DB_PASS=topsecret123\n",
			leak:  "topsecret123",
		},
		{
			name:  "diff -u appended after valid diff --git",
			patch: "diff --git a/ok.go b/ok.go\n--- a/ok.go\n+++ b/ok.go\n@@ -1 +1 @@\n-a\n+b\ndiff -u old/.env new/.env\n--- old/.env\n+++ new/.env\n@@ -1 +1 @@\n+DB_PASS=topsecret123\n",
			leak:  "topsecret123",
		},
		{
			name:  "forged huge hunk count hiding appended unified diff",
			patch: "diff --git a/ok.go b/ok.go\n--- a/ok.go\n+++ b/ok.go\n@@ -1,99 +1,99 @@\n-a\n+b\n--- a/.env\n+++ b/.env\n@@ -1 +1 @@\n+DB_PASS=topsecret123\n",
			leak:  "topsecret123",
		},
		{
			name:  "Files ... differ appended after valid diff --git",
			patch: "diff --git a/ok.go b/ok.go\n--- a/ok.go\n+++ b/ok.go\n@@ -1 +1 @@\n-a\n+b\nFiles a/.env and b/.env differ\n",
			leak:  "a/.env",
		},
		{
			name:  "quoted path with space-separated timestamp",
			patch: "--- \"a/certs/server.pem\" 2026-01-01 00:00:00\n+++ \"b/certs/server.pem\" 2026-01-01 00:00:00\n@@ -1 +1 @@\n+CERTSECRET99\n",
			leak:  "CERTSECRET99",
		},
		{
			name:  "unquoted path with space and space-separated timestamp",
			patch: "--- a/my dir/server.pem 2026-01-01 00:00:00\n+++ b/my dir/server.pem 2026-01-01 00:00:00\n@@ -1 +1 @@\n+CERTSECRET99\n",
			leak:  "CERTSECRET99",
		},
		{
			name:  "binary differ line with and inside path",
			patch: "Binary files a/rock and my dir/server.pem and b/ok.bin differ\n",
			leak:  "server.pem",
		},
		{
			name:  "context diff without diff -c header",
			patch: "*** a/server.pem\t2026-01-01\n--- b/server.pem\t2026-01-01\n***************\n*** 1 ****\n! CERTSECRET99\n",
			leak:  "CERTSECRET99",
		},
		{
			name:  "diff --cc with octal-escaped sensitive extension",
			patch: "diff --cc a/server\\056pem\n@@@ -1 -1 +1 @@@\n++CERTSECRET99\n",
			leak:  "CERTSECRET99",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cleaned, withheld := PrestripDiff([]byte(tc.patch))
			if !withheld || strings.Contains(string(cleaned), tc.leak) {
				t.Fatalf("PrestripDiff leaked %s: withheld=%v got=%q", tc.name, withheld, string(cleaned))
			}
			rc, out, _ := policyCLI(tc.patch, "--local-only", "diff")
			if rc != 0 || strings.Contains(out, tc.leak) {
				t.Fatalf("ctx diff leaked %s: rc=%d out=%q", tc.name, rc, out)
			}
			rc, out, _ = policyCLI(tc.patch, "hygiene")
			if rc != 1 || strings.Contains(out, "CLEAN") {
				t.Fatalf("ctx hygiene accepted %s: rc=%d out=%q", tc.name, rc, out)
			}
		})
	}

	// Benign git diff modifying "-- old" / "++ new" inside an active hunk must not false-positive.
	benign := "diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1,4 +1,4 @@\n intro\n--- old separator\n+++ new separator\n outro\n"
	if got, w := PrestripDiff([]byte(benign)); w || string(got) != benign {
		t.Fatalf("benign markdown diff falsely withheld: withheld=%v got=%q", w, string(got))
	}
	if !containsGitPatch([]byte(benign)) {
		t.Fatal("containsGitPatch falsely rejected benign markdown diff")
	}
}

func TestHookGuardAndRecursiveCtxBlockSubshellHeredocAndBundledFlags(t *testing.T) {
	setupIsolatedFilterEnv(t)

	guarded := [][]string{
		{`echo "$(echo ok; git push)"`},
		{`echo "$(echo ok; espsecure sign-data fw.bin)"`},
		{"echo \"`echo ok; git push`\""},
		{`echo "$(echo 'a)'; git push)"`},
		{`echo "$( (echo ok; git push) ; echo done )"`},
		{"echo '<<EOF'\ngit push origin main\nEOF"},
		{"sh <<EOF\ngit push origin main\nEOF"},
		{"cat <<EOF | bash\ngit push origin main\nEOF"},
		{"env -iS 'git push origin main'"},
		{"env", "-iS", "git push origin main"},
		{"env", "-Sgit push origin main"},
		{"python3", "-mespsecure", "sign-data"},
		{"python3", "-um", "espsecure.main"},
		{"python3", "-uc", "import espsecure"},
		{"exec -c git push origin main"},
		{"exec", "-a", "fake", "git", "push"},
		{"sh", "-c", "--", "git push origin main"},
		{"bash", "-O", "extglob", "-c", "git push origin main"},
		{"bash", "--rcfile", "/dev/null", "-c", "git push origin main"},
		{"sudo", "--user", "root", "git", "push"},
		{"eval", "git push origin main"},
	}
	for _, cmd := range guarded {
		if !IsHookGuardedCommand(cmd) {
			t.Errorf("IsHookGuardedCommand(%v) = false, want true", cmd)
		}
		rc, _, _ := policyCLI("", append([]string{"--local-only", "run"}, cmd...)...)
		if rc != 2 {
			t.Errorf("ctx run %v returned %d, want 2", cmd, rc)
		}
	}

	nonGuarded := [][]string{
		{"cat <<EOF > README.md\nRun git push\nEOF"},
		{"git commit -F - <<EOF\nfix push handling\nEOF"},
		{"python3", "-m", "pytest", "tests/test_espsecure.py"},
		{`echo "hello) git push"`},
	}
	for _, cmd := range nonGuarded {
		if IsHookGuardedCommand(cmd) {
			t.Errorf("IsHookGuardedCommand(%v) = true, want false", cmd)
		}
	}

	recursive := [][]string{
		{`echo "$(echo ok; ctx --version)"`},
		{"sh <<EOF\nctx --version\nEOF"},
		{"echo '<<EOF'\nctx --version\nEOF"},
		{"env", "-iS", "ctx --version"},
		{"exec", "--", "ctx", "--version"},
		{"sh", "-c", "--", "ctx log a.log"},
		{"eval", "ctx --version"},
		{`ctx --version "unclosed`},
	}
	for _, cmd := range recursive {
		if !IsRecursiveCtxCommand(cmd) {
			t.Errorf("IsRecursiveCtxCommand(%v) = false, want true", cmd)
		}
		rc, _, errOut := policyCLI("", append([]string{"--local-only", "run"}, cmd...)...)
		if rc != 2 || !strings.Contains(errOut, "recursively") {
			t.Errorf("recursive ctx run %v returned rc=%d err=%q, want rc=2", cmd, rc, errOut)
		}
	}
}

func TestDoubleDashEndToEndLogMapAsk(t *testing.T) {
	setupIsolatedFilterEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)

	if err := os.WriteFile("--local-only", []byte("literal flag filename log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("-q", []byte("literal -q filename log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("--max-lines.go", []byte("package demo\n\nfunc Hello() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rc, out, errOut := policyCLI("", "--local-only", "log", "--", "--local-only")
	if rc != 0 || !strings.Contains(out, "literal flag filename log") {
		t.Fatalf("ctx --local-only log -- --local-only failed: rc=%d out=%q err=%q", rc, out, errOut)
	}
	rc, out, errOut = policyCLI("", "--local-only", "log", "--", "-q")
	if rc != 0 || !strings.Contains(out, "literal -q filename log") {
		t.Fatalf("ctx --local-only log -- -q failed: rc=%d out=%q err=%q", rc, out, errOut)
	}
	rc, out, errOut = policyCLI("", "map", "--", "--max-lines.go")
	if rc != 0 || !strings.Contains(out, "func Hello()") {
		t.Fatalf("ctx map -- --max-lines.go failed: rc=%d out=%q err=%q", rc, out, errOut)
	}

	var uploaded string
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 1 {
			uploaded = req.Messages[1].Content
		}
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"ok"}}]}`), nil
	})
	rc, out, errOut = policyCLI("", "ask", "--", "--local-only")
	if rc != 0 || uploaded != "--local-only" {
		t.Fatalf("ctx ask -- --local-only failed: rc=%d uploaded=%q out=%q err=%q", rc, uploaded, out, errOut)
	}
}

func TestReadFileGuardRangeBytesTailReadAndOverflow(t *testing.T) {
	setupIsolatedFilterEnv(t)
	dir := t.TempDir()
	// 2000-line, ~160 KB Go file: unbounded read must be blocked, small tail read allowed.
	bigGo := filepath.Join(dir, "big.go")
	line := "// " + strings.Repeat("x", 75) + "\n"
	if err := os.WriteFile(bigGo, []byte(strings.Repeat(line, 2000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if reason := EvaluateReadFileGuard(map[string]any{"Path": bigGo}, dir, "ctx"); reason == "" {
		t.Fatal("expected unbounded read of 2000-line 160 KB file to be blocked")
	}
	if reason := EvaluateReadFileGuard(map[string]any{"Path": bigGo, "StartLine": 1990}, dir, "ctx"); reason != "" {
		t.Fatalf("expected 11-line tail read on 160 KB file to be allowed, got %q", reason)
	}
	// Huge StartLine must not overflow capLines or panic.
	_ = EvaluateReadFileGuard(map[string]any{"Path": bigGo, "StartLine": 1 << 60}, dir, "ctx")
}

func TestPrestripSpaceSeparatedFailCountsTrailingFailedNegativeExitAndTrimBounds(t *testing.T) {
	setupIsolatedFilterEnv(t)

	for _, failLine := range []string{
		"ℹ pass 5, fail 2",
		"ok: 3 passed, failed 2",
		"PASS: 10 passed, errors 1",
		"ok: build failed",
		"✓ deploy failed.",
		"✓ step exited with code 1",
		"Process completed with exit code -1",
		"exited with status -11",
	} {
		if isPassingTestLine(failLine) {
			t.Errorf("isPassingTestLine(%q) = true, want false", failLine)
		}
		if !isRealLogSignal(failLine) {
			t.Errorf("isRealLogSignal(%q) = false, want true", failLine)
		}
		noise := strings.Repeat("[1/2] Building file.c\n", 125)
		got := string(PrestripBuildLog([]byte(noise + failLine + "\n")))
		if !strings.Contains(got, failLine) {
			t.Errorf("PrestripBuildLog dropped failure line %q", failLine)
		}
	}

	for _, passLine := range []string{
		"✔ handles error 404 safely (1.0ms)",
		"✔ a Syslog persistence failure preserves queued error case 1 (2.475ms)",
		"ok: 5 passed, 0 failed",
	} {
		if !isPassingTestLine(passLine) {
			t.Errorf("isPassingTestLine(%q) = false, want true", passLine)
		}
	}

	if got := TrimBytes([]byte("hello"), 0, false); got != "" {
		t.Fatalf("TrimBytes(max=0) = %q, want empty", got)
	}
	if got := TrimBytes([]byte("hello"), -5, false); got != "" {
		t.Fatalf("TrimBytes(max=-5) = %q, want empty", got)
	}
}

func TestRedactionJSONBasicAuthSplitBasicQuotedSlugAndCooldown(t *testing.T) {
	setupIsolatedFilterEnv(t)

	jsonHdr := `{"Authorization": "Basic ` + `dXNlcjpzZWNyZXQ="}`
	if got := RedactSecrets(jsonHdr); strings.Contains(got, "dXNlcjpzZWNyZXQ=") {
		t.Fatalf("RedactSecrets leaked JSON Basic auth: %q", got)
	}

	// Split Basic auth across gap (multiline and single-line).
	mlBasic := string(joinTextSample(
		[]byte("start\nAuthorization: Basic\n"),
		[]byte("Basic\ndXNlcjpzZWNyZXQ=\nerror: boom\n"),
		5000,
	))
	if strings.Contains(mlBasic, "dXNlcjpzZWNyZXQ=") || !strings.Contains(mlBasic, "error: boom") {
		t.Fatalf("multiline split Basic auth leaked or lost error: %q", mlBasic)
	}
	slBasic := string(joinTextSample(
		[]byte(`{"Authorization": "Basic `),
		[]byte(` dXNlcjpzZWNyZXQ=" error: boom`),
		5000,
	))
	if strings.Contains(slBasic, "dXNlcjpzZWNyZXQ=") || !strings.Contains(slBasic, "error: boom") {
		t.Fatalf("single-line split Basic auth leaked or lost error: %q", slBasic)
	}
	// Normal leading word after blank cut line must not be redacted.
	normal := string(joinTextSample([]byte("start\n"), []byte("\nstarting build\n"), 5000))
	if !strings.Contains(normal, "starting build") {
		t.Fatalf("joinTextSample falsely redacted benign leading word: %q", normal)
	}

	// Quoted secret assignment in single-string command must not leak into tee slug or filename.
	if slug := BuildTeeSlug([]string{"MY_SECRET='top secret123' make"}); strings.Contains(slug, "secret123") {
		t.Fatalf("BuildTeeSlug leaked quoted secret: %q", slug)
	}
	saved, _ := SaveTeeRawLogWithAnchors("MY_TOKEN=supersecret123", []byte("error: boom\n"))
	if saved == "" || strings.Contains(saved, "supersecret123") {
		t.Fatalf("SaveTeeRawLogWithAnchors leaked secret in filename: %q", saved)
	}

	// RecordQuotaCooldown must redact secrets before writing cooldown JSON.
	tokSecret := "sk-" + strings.Repeat("secret", 5)
	RecordQuotaCooldown("openai", "HTTP 402 "+tokSecret)
	cd := GetQuotaCooldown("openai")
	if cd == nil || strings.Contains(cd.Reason, tokSecret) {
		t.Fatalf("RecordQuotaCooldown leaked secret: %+v", cd)
	}
}

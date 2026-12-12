package filter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDiffInputErrorsAndMetadata(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"diff"}, {"hygiene", "--staged"}, {"commit"}} {
		var out, stderr bytes.Buffer
		if code := RunCLI(append([]string{"ctx"}, args...), nil, true, &out, false, &stderr, nil); code == 0 || out.Len() != 0 {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", args, code, &out, &stderr)
		}
	}

	t.Setenv("OPENAI_API_KEY", "mock-key")
	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	var uploaded bool
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		uploaded = true
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"Reviewed rename"}}]}`), nil
	})
	rename := "diff --git a/old.go b/new.go\nsimilarity index 100%\nrename from old.go\nrename to new.go\n"
	var out, stderr bytes.Buffer
	code := RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(rename), false, &out, false, &stderr, nil)
	if code != 0 || !uploaded || !strings.Contains(out.String(), "Reviewed rename") {
		t.Fatalf("metadata diff: code=%d uploaded=%v stdout=%q stderr=%q", code, uploaded, &out, &stderr)
	}

	generated := "diff --git a/go.sum b/go.sum\n@@ -1,22 +0,0 @@\n" + strings.Repeat("-dependency checksum\n", 22)
	out.Reset()
	uploaded = false
	code = RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(generated), false, &out, false, &stderr, nil)
	if code != 0 || uploaded || !strings.Contains(out.String(), "CLEAN") {
		t.Fatalf("generated-only diff: code=%d uploaded=%v stdout=%q stderr=%q", code, uploaded, &out, &stderr)
	}
}

func TestRunForwardsStdinAndReportsChildSignal(t *testing.T) {
	setupIsolatedFilterEnv(t)
	var out, stderr bytes.Buffer
	code := RunCLI([]string{"ctx", "run", "cat", "-"}, strings.NewReader("piped input\n"), false, &out, false, &stderr, nil)
	if code != 0 || out.String() != "piped input\n" {
		t.Fatalf("stdin: code=%d stdout=%q stderr=%q", code, &out, &stderr)
	}
	out.Reset()
	code = RunCLI([]string{"ctx", "run", "sh", "-c", "kill -TERM $$"}, nil, false, &out, false, &stderr, nil)
	if code != 143 {
		t.Fatalf("SIGTERM: code=%d stderr=%q", code, &stderr)
	}
}

func TestBoundedCaptureRetainsTailAcrossWrites(t *testing.T) {
	var buffer lockedCountBuffer
	first := bytes.Repeat([]byte("abcd\n"), MaxCaptureBytes/5+20)
	second := []byte("last line\n")
	for _, part := range [][]byte{first[:128], first[128:], second} {
		if n, err := buffer.Write(part); n != len(part) || err != nil {
			t.Fatalf("short capture write: %d, %v", n, err)
		}
	}
	total := append(first, second...)
	sample := buffer.Bytes()
	_, tail, ok := bytes.Cut(sample, []byte("\n"))
	if !ok || !bytes.Equal(tail, total[len(total)-MaxCaptureBytes:]) {
		t.Fatalf("incorrect wraparound tail: sample %d bytes, tail %d bytes", len(sample), len(tail))
	}
	n, lines := buffer.Stats()
	if n != int64(len(total)) || lines != int64(bytes.Count(total, []byte("\n"))) {
		t.Fatalf("incorrect totals: %d bytes, %d lines", n, lines)
	}
}

func TestResponseCacheRespectsAPIEndpoint(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "mock-key")
	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := json.Marshal(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": r.URL.Host}},
		}})
		if err != nil {
			return nil, err
		}
		return makeJSONResponse(200, string(body)), nil
	})
	for _, host := range []string{"first.test", "second.test"} {
		t.Setenv("OPENAI_BASE_URL", "https://"+host+"/v1")
		var out, stderr bytes.Buffer
		code := RunCLI([]string{"ctx", "--no-fallback", "log", "-q", "Summarize"}, strings.NewReader("application output\n"), false, &out, false, &stderr, nil)
		if code != 0 || !strings.HasPrefix(out.String(), host+"\n") {
			t.Fatalf("%s: code=%d stdout=%q stderr=%q", host, code, &out, &stderr)
		}
	}
}

func TestRecentStatsSortByInstant(t *testing.T) {
	setupIsolatedFilterEnv(t)
	for _, entry := range []RawEntry{
		{TS: "2026-10-25T02:05:00+01:00", Mode: "newer"},
		{TS: "2026-10-25T02:55:00+02:00", Mode: "older"},
	} {
		if !appendPrimaryStats("local", entry) {
			t.Fatal("could not write stats fixture")
		}
	}
	snap := BuildStatsSnapshot(context.Background(), false, true, 1)
	if len(snap.Recent) != 1 || snap.Recent[0].Mode != "newer" {
		t.Fatalf("unexpected recent calls: %+v", snap.Recent)
	}
}

// Restore the subprocess soft limit before the Go test runner writes coverage.
func limitSpoolWrites(t *testing.T) {
	t.Helper()
	var original syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &original); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	limit := original
	limit.Cur = 256
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &original); err != nil {
			t.Error(err)
		}
		signal.Reset(syscall.SIGXFSZ)
	})
}

func TestSpoolDrainRetainsBatchOnShortWrite(t *testing.T) {
	const subprocess = "CTX_TEST_SPOOL_SHORT_WRITE"
	if os.Getenv(subprocess) == "1" {
		limitSpoolWrites(t)
		result := DrainSpoolReport()
		if result.OK || result.Drained != 0 || result.SpoolPending != 1 || result.Error == nil {
			t.Fatalf("incorrect failure report: %+v", result)
		}
		return
	}
	setupIsolatedFilterEnv(t)
	prior := RawEntry{Mode: "prior", TS: "2026-10-25T02:00:00+01:00"}
	if !appendPrimaryStats("local", prior) {
		t.Fatal("could not write primary stats fixture")
	}
	queued := RawEntry{Mode: "queued", TS: "2026-10-25T02:05:00+01:00", CWD: strings.Repeat("a", 1024)}
	if ok, err := appendSpoolStats("local", queued); !ok || err != nil {
		t.Fatalf("could not queue entry: %v", err)
	}
	path := StatsPathFor("local")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSpoolDrainRetainsBatchOnShortWrite$")
	cmd.Env = append(os.Environ(), subprocess+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("short-write subprocess: %v\n%s", err, output)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("primary file changed on failure: %v, %d bytes before and %d after", err, len(before), len(after))
	}
	if result := DrainSpoolReport(); !result.OK || result.Drained != 1 {
		t.Fatalf("retry failed: %+v", result)
	}
	if entries := LoadStatsFile(path, "local"); len(entries) != 2 || entries[1].Mode != "queued" {
		t.Fatalf("unexpected primary after retry: %+v", entries)
	}
}

func TestMapReportsOmittedSymbols(t *testing.T) {
	setupIsolatedFilterEnv(t)
	path := filepath.Join(t.TempDir(), "sample.go")
	if err := os.WriteFile(path, []byte("package sample\n"+strings.Repeat("func Example() {}\n", 25)), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code := RunMapMode([]string{"--max-lines", "20", path}, &out, &stderr)
	if code != 0 || !strings.Contains(out.String(), "1 files omitted") {
		t.Fatalf("symbol map: code=%d stdout=%q stderr=%q", code, &out, &stderr)
	}
}

func TestBalanceOnlyWithoutJSONFlag(t *testing.T) {
	setupIsolatedFilterEnv(t)
	var out, stderr bytes.Buffer
	code := RunCLI([]string{"ctx", "stats", "--balance-only"}, nil, false, &out, false, &stderr, nil)
	var reply map[string]json.RawMessage
	if code != 0 || json.Unmarshal(out.Bytes(), &reply) != nil || len(reply["balance"]) == 0 || len(reply["totals"]) != 0 {
		t.Fatalf("balance-only: code=%d stdout=%q stderr=%q", code, &out, &stderr)
	}
}

func TestReadFilterFileReturnsBoundedSample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.txt")
	content := "begin\n" + strings.Repeat("middle\n", 1024) + "end\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sample, size, err := readFilterFile(path, 256, false)
	if err != nil || size != int64(len(content)) || len(sample) > 300 ||
		!bytes.HasPrefix(sample, []byte("begin\n")) || !bytes.HasSuffix(sample, []byte("end\n")) {
		t.Fatalf("unexpected sample: %d bytes from %d, err=%v", len(sample), size, err)
	}
}

func TestTrimBytesFoldsPriorBannerForTeeAndLLM(t *testing.T) {
	_, stateDir, _ := setupIsolatedFilterEnv(t)
	var buffer lockedCountBuffer
	extra := 50_000
	total := make([]byte, MaxCaptureBytes+extra)
	for i := range total {
		total[i] = byte('a' + (i % 26))
	}
	if _, err := buffer.Write(total); err != nil {
		t.Fatal(err)
	}
	raw := buffer.Bytes()

	teeTrimmed := TrimBytes(raw, DefaultTeeMaxFileBytes, true)
	if !strings.HasPrefix(teeTrimmed, "[... 50,000 bytes trimmed from start ...]\n") {
		t.Fatalf("expected folded 50,000 banner for tee, got prefix %q", teeTrimmed[:min(100, len(teeTrimmed))])
	}
	if !strings.HasSuffix(teeTrimmed, string(total[len(total)-128:])) {
		t.Fatalf("expected tee tail preserved")
	}

	llmTrimmed := TrimBytes(raw, MaxInputBytes, true)
	expectedLLMDropped := formatCommaInt64(int64(extra + MaxCaptureBytes - MaxInputBytes))
	if !strings.HasPrefix(llmTrimmed, fmt.Sprintf("[... %s bytes trimmed from start ...]\n", expectedLLMDropped)) {
		t.Fatalf("expected folded %s banner for LLM, got prefix %q", expectedLLMDropped, llmTrimmed[:min(100, len(llmTrimmed))])
	}

	teePath, _ := SaveTeeRawLogWithAnchors("overflow", raw)
	if teePath == "" || !strings.HasPrefix(teePath, filepath.Join(stateDir, "tee")) {
		t.Fatalf("expected tee file written, got %q", teePath)
	}
	teeContent, err := os.ReadFile(teePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(teeContent, []byte("[... 50,000 bytes trimmed from start ...]\n")) {
		t.Fatalf("expected saved tee file to keep 50,000 banner, got %q", teeContent[:min(100, len(teeContent))])
	}

	logPath := filepath.Join(t.TempDir(), "tail.log")
	if err := os.WriteFile(logPath, bytes.Repeat([]byte("line\n"), 410), 0o600); err != nil {
		t.Fatal(err)
	}
	sample, size, err := readFilterFile(logPath, 256, true)
	if err != nil || size != 2050 {
		t.Fatalf("readFilterFile tailOnly: size=%d err=%v", size, err)
	}
	if !bytes.HasPrefix(sample, []byte("[... 1,794 bytes trimmed from start ...]\n")) {
		t.Fatalf("expected clean tail-only banner without leading newline, got %q", sample[:min(80, len(sample))])
	}
	folded := TrimBytes(sample, 128, true)
	if !strings.HasPrefix(folded, "[... 1,922 bytes trimmed from start ...]\n") {
		t.Fatalf("expected folded tail-only sample banner 1,922, got %q", folded[:min(80, len(folded))])
	}
}

func TestTeeSearchRejectsSensitiveSymlinkAndDirectory(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tmp := t.TempDir()
	secretPath := filepath.Join(tmp, "secret.pem")
	if err := os.WriteFile(secretPath, []byte("TOP_SECRET_KEY_MATERIAL\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(tmp, "innocent.log")
	if err := os.Symlink(secretPath, linkPath); err != nil {
		t.Fatal(err)
	}

	var out, stderr bytes.Buffer
	code := RunCLI([]string{"ctx", "tee", "search", linkPath, "SECRET"}, nil, true, &out, false, &stderr, nil)
	if code != 1 || !strings.Contains(stderr.String(), "sensitive file") || strings.Contains(out.String(), "TOP_SECRET_KEY_MATERIAL") {
		t.Fatalf("symlink bypass: code=%d out=%q stderr=%q", code, out.String(), stderr.String())
	}

	out.Reset()
	stderr.Reset()
	code = RunCLI([]string{"ctx", "tee", "search", tmp, "x"}, nil, true, &out, false, &stderr, nil)
	if code != 1 || !strings.Contains(stderr.String(), "Not a regular file") {
		t.Fatalf("directory target: code=%d out=%q stderr=%q", code, out.String(), stderr.String())
	}
}

func TestReadAndLogRejectSensitiveSymlink(t *testing.T) {
	setupIsolatedFilterEnv(t)
	tmp := t.TempDir()
	secretPath := filepath.Join(tmp, "secret.env")
	if err := os.WriteFile(secretPath, []byte("OPENAI_API_KEY=sk-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(tmp, "notes.txt")
	if err := os.Symlink(secretPath, linkPath); err != nil {
		t.Fatal(err)
	}

	if _, _, _, err := BuildReadPayload([]string{linkPath}, MaxInputBytes); err == nil || !strings.Contains(err.Error(), "Sensitive file") {
		t.Fatalf("expected BuildReadPayload to reject sensitive symlink, got %v", err)
	}
	if _, _, _, _, err := BuildLogPayload([]string{linkPath}, true, nil); err == nil || !strings.Contains(err.Error(), "Sensitive file") {
		t.Fatalf("expected BuildLogPayload to reject sensitive symlink, got %v", err)
	}
}

func TestAppendSpoolStatsRollsBackShortWrite(t *testing.T) {
	const subprocess = "CTX_TEST_SPOOL_APPEND_SHORT_WRITE"
	if os.Getenv(subprocess) == "1" {
		limitSpoolWrites(t)
		queued := RawEntry{Mode: "oversized", TS: "2026-10-25T02:05:00+01:00", CWD: strings.Repeat("b", 1024)}
		if ok, err := appendSpoolStats("local", queued); ok || err == nil {
			t.Fatalf("expected appendSpoolStats to fail under RLIMIT_FSIZE, ok=%v err=%v", ok, err)
		}
		return
	}

	_, stateDir, _ := setupIsolatedFilterEnv(t)
	spoolDir := filepath.Join(stateDir, "spool")
	t.Setenv("CTX_FILTER_SPOOL_DIR", spoolDir)

	prior := RawEntry{Mode: "prior-spool", TS: "2026-10-25T02:00:00+01:00"}
	if ok, err := appendSpoolStats("local", prior); !ok || err != nil {
		t.Fatalf("could not seed spool fixture: %v", err)
	}
	spoolPath := filepath.Join(spoolDir, "local.jsonl")
	before, err := os.ReadFile(spoolPath)
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestAppendSpoolStatsRollsBackShortWrite$")
	cmd.Env = append(os.Environ(), subprocess+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("short-write subprocess: %v\n%s", err, output)
	}

	after, err := os.ReadFile(spoolPath)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("spool file changed on failed append: %v, %d bytes before and %d after", err, len(before), len(after))
	}
	if result := DrainSpoolReport(); !result.OK || result.Drained != 1 {
		t.Fatalf("drain after failed append failed: %+v", result)
	}
	if entries := LoadStatsFile(StatsPathFor("local"), "local"); len(entries) != 1 || entries[0].Mode != "prior-spool" {
		t.Fatalf("unexpected primary entries after drain: %+v", entries)
	}
}

func TestResolveOpenAIBaseURLTrimsWhitespace(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "   ")
	if got := ResolveOpenAIBaseURL(); got != "https://api.openai.com/v1" {
		t.Fatalf("whitespace OPENAI_BASE_URL: got %q", got)
	}
	t.Setenv("OPENAI_BASE_URL", " https://proxy.test/v1/ ")
	if got := ResolveOpenAIBaseURL(); got != "https://proxy.test/v1" {
		t.Fatalf("trimmed OPENAI_BASE_URL: got %q", got)
	}
}

func TestHygieneReviewsEntireRetainedDiffOrFails(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "mock-key")
	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	var uploaded string
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var request struct {
			Messages []struct {
				Content string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			return nil, err
		}
		uploaded = request.Messages[1].Content
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"CLEAN"}}]}`), nil
	})
	diff := "diff --git a/source.go b/source.go\n@@ -0,0 +1,701 @@\n" +
		strings.Repeat("+ordinary line\n", 350) + "+middle of the diff\n" + strings.Repeat("+ordinary line\n", 350)
	var out, stderr bytes.Buffer
	code := RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(diff), false, &out, false, &stderr, nil)
	if code != 0 || !strings.Contains(uploaded, "+middle of the diff") {
		t.Errorf("hygiene omitted middle of diff: code=%d stderr=%q", code, &stderr)
	}

	uploaded = ""
	out.Reset()
	stderr.Reset()
	largeDiff := "diff --git a/large.go b/large.go\n@@ -0,0 +1 @@\n+" + strings.Repeat("x", MaxInputBytes) + "\n"
	code = RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(largeDiff), false, &out, false, &stderr, nil)
	if code == 0 || uploaded != "" || strings.Contains(out.String(), "CLEAN") {
		t.Errorf("hygiene reviewed only a prefix: code=%d stdout=%q sent=%d bytes", code, &out, len(uploaded))
	}
}

func TestDrainSpoolIsolatesMalformedBatch(t *testing.T) {
	_, stateDir, _ := setupIsolatedFilterEnv(t)
	if ok, err := appendSpoolStats("local", RawEntry{Mode: "valid", SpoolID: "valid"}); !ok || err != nil {
		t.Fatalf("spool fixture: %v", err)
	}
	damagedPath := filepath.Join(stateDir, "spool", "local.draining.old")
	damaged := []byte("{\"mode\":\"pending\",\"spool_id\":\"pending\"}\n{")
	if err := os.WriteFile(damagedPath, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	result := DrainSpoolReport()
	if result.OK || result.Error == nil || result.Drained != 1 || result.SpoolPending != 1 {
		t.Errorf("unexpected drain report: %+v", result)
	}
	if raw, err := os.ReadFile(damagedPath); err != nil || !bytes.Equal(raw, damaged) {
		t.Errorf("damaged source not retained: %q, %v", raw, err)
	}
	if entries := LoadStatsFile(StatsPathFor("local"), "local"); len(entries) != 1 || entries[0].Mode != "valid" {
		t.Errorf("valid batch did not drain: %+v", entries)
	}
}

func TestPrimaryStatsAppendPreservesUnterminatedLegacyRecord(t *testing.T) {
	setupIsolatedFilterEnv(t)
	path := StatsPathFor("local")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"mode":"legacy"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !appendPrimaryStats("local", RawEntry{Mode: "new"}) {
		t.Fatal("append failed")
	}
	if entries := LoadStatsFile(path, "local"); len(entries) != 2 || entries[0].Mode != "legacy" || entries[1].Mode != "new" {
		t.Fatalf("unexpected records: %+v", entries)
	}
}

func TestResponseCacheKeyIncludesFallbackReasoning(t *testing.T) {
	setupIsolatedFilterEnv(t)
	for _, test := range []struct {
		primary, fallbackEnv string
	}{
		{"openai", "CTX_OPENROUTER_REASONING"},
		{"openrouter", "CTX_OPENAI_REASONING"},
	} {
		t.Run(test.primary, func(t *testing.T) {
			fallback := responseCacheKeyForRoute("log", test.primary, true, "same input")
			direct := responseCacheKeyForRoute("log", test.primary, false, "same input")
			t.Setenv(test.fallbackEnv, "high")
			if updated := responseCacheKeyForRoute("log", test.primary, true, "same input"); updated == fallback {
				t.Fatal("fallback reasoning change left cache key unchanged")
			}
			if updated := responseCacheKeyForRoute("log", test.primary, false, "same input"); updated != direct {
				t.Fatal("disabled fallback changed direct cache key")
			}
		})
	}
}

func TestBalanceOnlyRejectsNoBalance(t *testing.T) {
	setupIsolatedFilterEnv(t)
	var out, stderr bytes.Buffer
	code := RunCLI([]string{"ctx", "stats", "--balance-only", "--no-balance"}, nil, false, &out, false, &stderr, nil)
	if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "--no-balance") {
		t.Fatalf("conflicting flags: code=%d stdout=%q stderr=%q", code, &out, &stderr)
	}
}

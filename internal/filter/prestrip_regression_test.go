package filter

import (
	"fmt"
	"strings"
	"testing"
)

func TestPrestripPreservesDistinctDiagnosticsAndContext(t *testing.T) {
	// Force the preprocessing path and both deduplication passes.
	noise := strings.Repeat("[1/2] Building file.c\n", 130)
	for _, format := range []string{
		"ERROR code=E%d",
		"ERROR request_id=%d",
		"src/input.go:%d:4: error: invalid type",
		"src/input.cc(12,%d): error C2143: syntax error",
		"2026-01-01T10:00:00.%03dZ INFO tick=1",
		"id=%d",
	} {
		var messages strings.Builder
		for i := 1; i <= 130; i++ {
			fmt.Fprintf(&messages, format+"\n", i)
		}
		got := string(PrestripBuildLog([]byte(noise + messages.String())))
		if !strings.Contains(got, strings.TrimSuffix(messages.String(), "\n")) {
			t.Errorf("lost a distinct value or changed order for %q", format)
		}
		if strings.Count(got, "Building file.c") > 2 {
			t.Errorf("unexpected progress output for %q", format)
		}
	}

	var log strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&log, "request=%d\nERROR worker stopped\nretry scheduled\n", i)
	}
	got := string(PrestripBuildLog([]byte(noise + log.String())))
	if !strings.Contains(got, strings.TrimSuffix(log.String(), "\n")) {
		t.Fatal("a repeated diagnostic or its context was folded")
	}
}

func TestPrestripNeverTreatsDiagnosticsAsProgress(t *testing.T) {
	const gitFatal = "fatal: detected dubious ownership in repository at '/opt/app'"
	for _, diagnostic := range []string{
		gitFatal,
		"-- git rev-parse returned 'fatal: not a git repository'",
		"[2/3] Building foo.c:12:8: error: invalid type",
		"ccache: error: compiler not found",
		"ccache: fatal error C1001: internal compiler error",
		"test_file.c:3: warning: implicit declaration",
		"--- PASS: broken.c:4: error: diagnostic from child process",
		"tests/test_store.py:41: AssertionError: currency mismatch",
		"ValueError: invalid port",
		"TypeError: cannot read properties of undefined",
		"java.lang.NullPointerException: missing tenant",
	} {
		log := strings.Repeat("[1/2] Building file.c\n", 125) + diagnostic + "\rok\n"
		got := string(PrestripBuildLog([]byte(log)))
		if !strings.Contains(got, diagnostic) || strings.Count(got, "Building file.c") > 2 {
			t.Errorf("expected diagnostic with bounded context for %q, got %q", diagnostic, got)
		}
		if !isRealLogSignal(diagnostic) {
			t.Errorf("expected isRealLogSignal(%q) == true", diagnostic)
		}
	}
	for _, nonDiagnostic := range []string{
		"PASS: test_raises_AssertionError",
		"tests/test_api.py::test_value_error PASSED [ 10%]",
		"compiling error.c",
		"Error: 0",
		"AssertionError_helper.py",
	} {
		if isRealLogSignal(nonDiagnostic) {
			t.Errorf("expected isRealLogSignal(%q) == false", nonDiagnostic)
		}
	}
	// Middle exception diagnostics survive trimLogForModel selection.
	const pyMid = "tests/test_store.py:41: AssertionError: currency mismatch\n"
	pad := strings.Repeat("data line\n", 26000)
	trimmed := TrimBytes([]byte("start\n"+pad+pyMid+pad+"done\n"), MaxInputBytes, true)
	if !strings.Contains(trimmed, pyMid) {
		t.Fatalf("expected middle AssertionError retained by TrimBytes")
	}
	ghLog := strings.Repeat("build\tSet up job\t2026-01-01T12:00:00Z runner\n", 6) +
		"build\tSet up job\t2026-01-01T12:00:00Z " + gitFatal
	if got := string(PrestripBuildLog([]byte(ghLog))); !strings.Contains(got, gitFatal) {
		t.Fatalf("setup error dropped from GitHub Actions log: %s", got)
	}
}

func TestPrestripDiffKeepsCompleteSingleFile(t *testing.T) {
	for _, path := range []string{"main.go", "package-lock.json", "ui.snap"} {
		patch := fmt.Sprintf("diff --git a/%s b/%s\n@@ -0,0 +1,701 @@\n", path, path) +
			strings.Repeat("+line\n", 350) + "+important middle change\n" + strings.Repeat("+line\n", 350)
		got, withheld := PrestripDiff([]byte(patch))
		if withheld || string(got) != patch {
			t.Fatalf("expected unmodified patch for %s", path)
		}
	}
}

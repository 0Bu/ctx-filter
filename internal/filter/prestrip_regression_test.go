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
		"error: nil pointer dereference",
		"panic: nil map assignment",
		"src/app.go:42: error: nil pointer dereference",
		"error: 0 bytes written to disk",
		"error: none of the mirrors responded",
		"thread 'main' panicked at src/main.rs:12:5:",
		"thread 'main' panicked at 'index out of bounds'",
		"error[E0382]: borrow of moved value: x",
		"E       AssertionError",
		"java.lang.NullPointerException",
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
		"PASS: test_panics_on_empty",
		"tests/test_api.py::test_value_error PASSED [ 10%]",
		"compiling error.c",
		"Error: 0",
		"errors: 0 warnings: 0",
		"failed: false, error: none",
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

func TestPrestripDiffWithholdsSensitivePathContainingSpaceBSlash(t *testing.T) {
	for _, tc := range []struct {
		name  string
		patch string
	}{
		{
			name: "rename with embedded b/ prefix and headers",
			patch: "diff --git a/foo b/.env b/safe.txt\n" +
				"--- a/foo b/.env\n+++ b/safe.txt\n@@ -1 +1 @@\n-SECRET_VAL=topsecret\n+ok\n",
		},
		{
			name: "rename with embedded b/ prefix without unified headers",
			patch: "diff --git a/foo b/wake-capture-1.txt b/safe.txt\n" +
				"similarity index 100%\nrename from foo b/wake-capture-1.txt\nrename to safe.txt\n",
		},
		{
			name: "quoted path with embedded b/ prefix",
			patch: "diff --git \"a/foo b/.env\" b/safe.txt\n" +
				"@@ -1 +1 @@\n-SECRET_VAL=topsecret\n+ok\n",
		},
		{
			name: "mode change on symmetric path with embedded b/",
			patch: "diff --git a/foo b/.env b/foo b/.env\n" +
				"old mode 100644\nnew mode 100755\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, withheld := PrestripDiff([]byte(tc.patch))
			if !withheld || strings.Contains(string(got), "topsecret") || strings.Contains(string(got), "wake-capture-1") {
				t.Fatalf("sensitive path bypassed PrestripDiff: withheld=%v got=%q", withheld, string(got))
			}
		})
	}

	// Symmetric non-sensitive path whose directory segment happens to end in .env must not false-positive.
	safe := "diff --git a/foo.env b/bar.go b/foo.env b/bar.go\n--- a/foo.env b/bar.go\n+++ b/foo.env b/bar.go\n@@ -1 +1 @@\n-old\n+new\n"
	if got, withheld := PrestripDiff([]byte(safe)); withheld || string(got) != safe {
		t.Fatalf("unexpected withhold on non-sensitive symmetric path: withheld=%v got=%q", withheld, string(got))
	}
}

func TestPrestripESPIDFBannerAndEmptyObjdump(t *testing.T) {
	lines := []string{
		`idf-docker: using espressif/idf:v6.1.1 (from .github/workflows/build.yml)`,
		`Checking "python3" ...`,
		`Python 3.12.3`,
		`"python3" has been detected`,
		`Activating ESP-IDF 6.1`,
		`Setting IDF_PATH to '/opt/esp/idf'.`,
		`* Checking python version ... 3.12.3`,
		`* Checking python dependencies ... OK`,
		`* Deactivating the current ESP-IDF environment (if any) ... OK`,
		`* Establishing a new ESP-IDF environment ... OK`,
		`* Identifying shell ... bash`,
		`* Detecting outdated tools in system ... OK - no outdated tools found`,
		`* Shell completion ... Autocompletion code generated`,
		``,
		`Done! You can now compile ESP-IDF projects.`,
		`Go to the project directory and run:`,
		``,
		`  idf.py build`,
		`42041670 <app::handle(std::vector<int>&)>:`,
	}
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("%08x:\t", 0x42041670+i*4))
	}
	lines = append(lines,
		"42041710:\ts32i.n\ta6, a1, 0",
		"Setting IDF_PATH to '/bad/path': Permission denied",
		"* Checking python version ... 3.12.3 is unsupported",
		"main/app_main.cpp:42:5: error: invalid conversion",
		"idf.py build",
	)
	got := string(PrestripBuildLog([]byte(strings.Join(lines, "\n"))))
	for _, stripped := range []string{
		"Activating ESP-IDF",
		"Setting IDF_PATH to '/opt/esp/idf'.",
		"Checking python dependencies",
		"Done! You can now compile ESP-IDF projects.",
		"Go to the project directory and run:",
		"42041674:\t",
		"42041680:\t",
	} {
		if strings.Contains(got, stripped) {
			t.Fatalf("expected ESP-IDF/objdump noise %q stripped, got:\n%s", stripped, got)
		}
	}
	for _, kept := range []string{
		"42041670 <app::handle(std::vector<int>&)>:",
		"42041710:\ts32i.n\ta6, a1, 0",
		"Setting IDF_PATH to '/bad/path': Permission denied",
		"* Checking python version ... 3.12.3 is unsupported",
		"main/app_main.cpp:42:5: error: invalid conversion",
		"idf.py build",
	} {
		if !strings.Contains(got, kept) {
			t.Fatalf("expected signal/content %q preserved, got:\n%s", kept, got)
		}
	}
}

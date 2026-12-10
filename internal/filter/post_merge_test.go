package filter

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMapOmissionNoticeFitsLineLimit(t *testing.T) {
	setupIsolatedFilterEnv(t)
	dir := t.TempDir()
	first := filepath.Join(dir, "first.go")
	second := filepath.Join(dir, "second.go")
	var src strings.Builder
	src.WriteString("package sample\n")
	for i := 0; i < 19; i++ {
		fmt.Fprintf(&src, "func Example%d() {}\n", i)
	}
	for path, content := range map[string]string{
		first: src.String(), second: "package sample\nfunc Last() {}\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, stderr bytes.Buffer
	rc := RunMapMode([]string{"--max-lines", "20", first, second}, &out, &stderr)
	if rc != 0 || strings.Count(out.String(), "\n") != 20 ||
		!strings.Contains(out.String(), "Dateien gekürzt") || !strings.Contains(out.String(), "Example0") {
		t.Fatalf("unexpected map output: code=%d stdout=%q stderr=%q", rc, &out, &stderr)
	}
}

func TestGitDiffPathsRecognizesCombinedFile(t *testing.T) {
	for _, tc := range []struct {
		header   string
		wantPath string
		wantOK   bool
	}{
		{header: "diff --cc hello.go", wantPath: "hello.go", wantOK: true},
		{header: "diff --combined hello.go", wantPath: "hello.go", wantOK: true},
		{header: `diff --cc "dir/my file.go"`, wantPath: "dir/my file.go", wantOK: true},
		{header: `diff --combined "foo\"bar.go"`, wantPath: `foo"bar.go`, wantOK: true},
		{header: `diff --cc "foo\""`, wantPath: `foo"`, wantOK: true},
		{header: "diff --cc ", wantOK: false},
		{header: `diff --cc ""`, wantOK: false},
		{header: `diff --cc "unterminated`, wantOK: false},
	} {
		old, newPath, ok := gitDiffPaths(tc.header)
		if ok != tc.wantOK || old != tc.wantPath || newPath != tc.wantPath {
			t.Errorf("%q: got (%q, %q, %t), want (%q, %q, %t)", tc.header, old, newPath, ok, tc.wantPath, tc.wantPath, tc.wantOK)
		}
	}
}

func TestPrestripDiffWithholdsEmptyPathHeaders(t *testing.T) {
	for _, header := range []string{"diff --git ", "diff --cc ", "diff --combined "} {
		raw := []byte(header + "\n+SECRET_TOKEN=leak\n")
		cleaned, sensitive, onlyGenerated := prestripDiff(raw, true, false)
		if !sensitive || onlyGenerated || strings.Contains(string(cleaned), "SECRET_TOKEN") {
			t.Errorf("%q: sensitive=%t onlyGenerated=%t cleaned=%q", header, sensitive, onlyGenerated, cleaned)
		}
	}
}

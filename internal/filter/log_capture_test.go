package filter

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCaptureLimitAndArchiveAfterReset(t *testing.T) {
	setupIsolatedFilterEnv(t)
	for _, input := range []string{"", "1", "-1", "invalid"} {
		t.Setenv("CTX_FILTER_CAPTURE_BYTES", input)
		if got := ResolveCaptureBytes(); got != MaxCaptureBytes {
			t.Fatalf("default capture for %q: %d", input, got)
		}
	}
	t.Setenv("CTX_FILTER_CAPTURE_BYTES", strconv.Itoa(maxLogCaptureBytes+1))
	if got := ResolveCaptureBytes(); got != maxLogCaptureBytes {
		t.Fatalf("unbounded capture: %d", got)
	}

	t.Setenv("CTX_FILTER_CAPTURE_BYTES", "4194304")
	const marker = "unexpected middle detail"
	input := "first error\n" + strings.Repeat(" ", 1_715_000) + "\n" + marker + "\n" +
		strings.Repeat(" ", 1_715_000) + "\nlast failure\n"
	raw, err := readLogStream(strings.NewReader(input))
	if err != nil || string(raw) != input {
		t.Fatalf("capture %d bytes, err=%v", len(raw), err)
	}
	path := SaveTeeRawLog("expanded", raw)
	t.Setenv("CTX_FILTER_CAPTURE_BYTES", "")
	archive, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(archive, raw) {
		t.Fatalf("archive %d bytes, err=%v", len(archive), err)
	}
	if files := ListTeeFiles(1); len(files) != 1 || files[0].Path != path || files[0].Lines != 5 {
		t.Fatalf("missing archive: %+v", files)
	}
	var out, stderr bytes.Buffer
	if RunTeeCLI([]string{"search", "-C", "0", "latest", marker}, &out, &stderr) != 0 ||
		!strings.Contains(out.String(), marker) {
		t.Fatalf("search failed: %s", &stderr)
	}
}

func TestCaptureDoesNotExposeSplitCredentials(t *testing.T) {
	setupIsolatedFilterEnv(t)
	const limit = 512
	const hidden = "neverVisible"
	value := strings.Repeat(hidden, 4)
	// Split the head and tail inside distinct token lines.
	input := "error: first\n" + strings.Repeat(" ", 105) + "sk-" + value + "\n" +
		strings.Repeat(" ", 300) + "ghp_" + value + "\nBearer\n" + value + "\n" +
		strings.Repeat(" ", 290) + "\nerror: last\n"
	buf := lockedCountBuffer{limit: limit}
	_, _ = buf.Write([]byte(input))
	got := string(buf.Bytes())
	if strings.Contains(got, "never") || !strings.Contains(got, "first") || !strings.Contains(got, "last") {
		t.Fatal("broken mask or missing error at capture boundary")
	}
	path := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	sample, _, _, err := BuildReadPayload([]string{path}, limit/2)
	if err != nil || bytes.Contains(sample, []byte("never")) || !logCaptureTruncated(sample) {
		t.Fatal("unsafe or missing file excerpt")
	}
	for _, prefix := range []string{"Authorization: Bearer", "arer", ""} {
		tail := []byte(prefix + "\n" + value + "\nerror: last")
		got := joinTextSample([]byte("error: first\n"), tail, 180)
		if bytes.Contains(got, []byte(hidden)) {
			t.Error("exposed bearer value after omitted prefix")
		}
	}
}

func TestModelLogSampleIncludesDiagnosticsAndFitsBudget(t *testing.T) {
	setupIsolatedFilterEnv(t)
	const first = "failure in parser\n"
	const middle = "src/lexer.go:9:1: error: unexpected rune\n"
	const last = "final status\n"
	pad := strings.Repeat("äöü", 65000) + "\n"
	raw := []byte(first + pad + middle + pad + last)
	got := TrimBytes(raw, MaxInputBytes, true)
	if len(got) > MaxInputBytes || !utf8.ValidString(got) || !strings.HasPrefix(got, first) ||
		!strings.HasSuffix(got, last) || strings.Count(got, middle) != 1 || !strings.Contains(got, "[Selected diagnostics]") || !logCaptureTruncated([]byte(got)) {
		t.Fatalf("expected bounded head, diagnostics, gap and tail, got %d bytes", len(got))
	}
}

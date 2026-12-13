package filter

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunBinaryCapturePreservesSmallOutputAndRejectsOverflow(t *testing.T) {
	setupIsolatedFilterEnv(t)

	small := []byte{0, 0xff, 'a', '\n'}
	for _, tc := range []struct {
		name      string
		input     []byte
		exitCode  int
		wantBytes []byte
	}{
		{name: "small", input: small, wantBytes: small},
		{
			name:     "overflow with binary prefix beyond retention",
			input:    append([]byte{0}, bytes.Repeat([]byte{'a'}, MaxCaptureBytes)...),
			exitCode: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := RunCLI([]string{"ctx", "run", "cat", "-"}, bytes.NewReader(tc.input), false, &out, false, &stderr, nil)
			if code != tc.exitCode || !bytes.Equal(out.Bytes(), tc.wantBytes) {
				t.Fatalf("exit=%d, stdout length=%d, stderr=%q", code, out.Len(), stderr.String())
			}
			if tc.exitCode != 0 && !strings.Contains(stderr.String(), "output limit") {
				t.Fatalf("missing capture-limit diagnostic: %q", stderr.String())
			}
		})
	}
}

func TestRunArchivesInterruptedTextOutput(t *testing.T) {
	const subprocess = "CTX_TEST_RUN_INTERRUPTED"
	_, stateDir, _ := setupIsolatedFilterEnv(t)
	if os.Getenv(subprocess) == "1" {
		var out, stderr bytes.Buffer
		code := RunCLI(
			[]string{"ctx", "run", "sh", "-c", `printf 'interrupted task output\n'; kill -INT "$PPID"; exec sleep 15`},
			nil, false, &out, false, &stderr, nil,
		)
		if code != 130 || !strings.Contains(stderr.String(), "[Raw-Log:") {
			t.Fatalf("exit=%d, stdout=%q, stderr=%q", code, out.String(), stderr.String())
		}
		logs, err := filepath.Glob(filepath.Join(stateDir, "tee", "*.log"))
		if err != nil || len(logs) != 1 {
			t.Fatalf("archives=%v, error=%v", logs, err)
		}
		content, err := os.ReadFile(logs[0])
		if err != nil || string(content) != "interrupted task output\n" {
			t.Fatalf("archive=%q, error=%v", content, err)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunArchivesInterruptedTextOutput$")
	cmd.Env = append(os.Environ(), subprocess+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("interrupted run test: %v\n%s", err, out)
	}
}

func TestDiffUsesGitWithDevNullButNotAnEmptyPipe(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Chdir(t.TempDir())
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()

	for _, mode := range []string{"diff", "hygiene"} {
		var out, stderr bytes.Buffer
		if code := RunCLI([]string{"ctx", mode}, null, false, &out, false, &stderr, nil); code == 0 || !strings.Contains(stderr.String(), "git diff") {
			t.Fatalf("%s with /dev/null did not invoke Git: exit=%d, stdout=%q, stderr=%q", mode, code, &out, &stderr)
		}
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		pw.Close()
		out.Reset()
		stderr.Reset()
		code := RunCLI([]string{"ctx", mode}, pr, false, &out, false, &stderr, nil)
		pr.Close()
		want := 0
		if mode == "hygiene" {
			want = 1
		}
		if code != want || stderr.Len() != 0 || !strings.Contains(out.String(), "No diff") {
			t.Fatalf("%s with empty pipe: exit=%d, stdout=%q, stderr=%q", mode, code, &out, &stderr)
		}
	}
}

func TestLogRejectsBinaryPrefixBeyondRetention(t *testing.T) {
	setupIsolatedFilterEnv(t)
	input := append([]byte{0}, bytes.Repeat([]byte{'a'}, MaxCaptureBytes)...)
	var out, stderr bytes.Buffer
	code := RunCLI([]string{"ctx", "log"}, bytes.NewReader(input), false, &out, false, &stderr, nil)
	if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "Binary data") {
		t.Fatalf("exit=%d, stdout length=%d, stderr=%q", code, out.Len(), &stderr)
	}
}

func assertProcessTerminated(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if err == syscall.ESRCH {
			return
		}
		// A container's PID 1 may leave an exited orphan as a zombie.
		// Its PID still exists, but the process can no longer execute.
		if stat, readErr := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); readErr == nil {
			if end := bytes.LastIndexByte(stat, ')'); end >= 0 && bytes.HasPrefix(stat[end+1:], []byte(" Z ")) {
				return
			}
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("descendant pid %d still alive after process-group kill (err=%v)", pid, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestRunTerminatesDescendantWhenLeaderExitsOrCatchesSIGTERM(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
	}{
		{
			name:   "leader exits before timeout",
			script: `sh -c 'trap "" TERM; printf "%d\n" "$$" > "$1.tmp" && mv "$1.tmp" "$1"; exec sleep 20' _ "$1" & exit 0`,
		},
		{
			name:   "leader catches SIGTERM while descendant ignores it",
			script: `sh -c 'trap "" TERM; printf "%d\n" "$$" > "$1.tmp" && mv "$1.tmp" "$1"; exec sleep 20' _ "$1" & child=$!; trap 'exit 0' TERM; wait "$child"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupIsolatedFilterEnv(t)
			t.Setenv("CTX_FILTER_CMD_TIMEOUT_S", "0.5")
			t.Setenv("CTX_FILTER_HEARTBEAT_S", "0")

			pidFile := filepath.Join(t.TempDir(), "descendant.pid")
			var out, stderr bytes.Buffer
			t0 := time.Now()
			code := RunCLI([]string{"ctx", "run", "sh", "-c", tc.script, "_", pidFile}, strings.NewReader(""), false, &out, false, &stderr, nil)
			elapsed := time.Since(t0)
			if code != 124 {
				t.Fatalf("expected exit 124, got %d (elapsed=%v out=%q stderr=%q)", code, elapsed, &out, &stderr)
			}
			if elapsed > 4*time.Second {
				t.Fatalf("timeout cleanup took too long: %v", elapsed)
			}
			rawPID, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatalf("missing descendant pid file: %v", err)
			}
			descPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
			if err != nil || descPID <= 0 {
				t.Fatalf("invalid descendant pid %q: %v", rawPID, err)
			}
			t.Cleanup(func() { _ = syscall.Kill(descPID, syscall.SIGKILL) })
			assertProcessTerminated(t, descPID)
		})
	}
}

func TestHygieneExitsOneWhenDiffWithheld(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "mock-key")
	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })

	var uploaded bool
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		uploaded = true
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"CLEAN"}}]}`), nil
	})

	for _, tc := range []struct {
		name string
		diff string
	}{
		{
			name: "sensitive .env file",
			diff: "diff --git a/.env b/.env\n@@ -0,0 +1 @@\n+API_KEY=secret\n",
		},
		{
			name: "combined .env file",
			diff: "diff --cc .env\n@@ -0,0 +1 @@\n+API_KEY=secret\n",
		},
		{
			name: "empty-path diff --git header",
			diff: "diff --git \n+API_KEY=secret\n",
		},
		{
			name: "empty-path diff --cc header",
			diff: "diff --cc \n+API_KEY=secret\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uploaded = false
			var out, stderr bytes.Buffer
			code := RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(tc.diff), false, &out, false, &stderr, nil)
			if code != 1 || uploaded || !strings.Contains(stderr.String(), "Hygiene check incomplete") {
				t.Fatalf("hygiene withheld %s: code=%d uploaded=%v stdout=%q stderr=%q", tc.name, code, uploaded, &out, &stderr)
			}
		})
	}
}

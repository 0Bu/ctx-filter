package filter

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHygieneRequiresPatchContent(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "mock-key")
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"init", "-q"}, {"add", "tracked.txt"}} {
		if args[0] == "add" {
			if err := os.WriteFile("tracked.txt", []byte("review this change\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	var requested bool
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requested = true
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"CLEAN"}}]}`), nil
	})

	var out, stderr bytes.Buffer
	summary := " tracked.txt | 1 +\n 1 file changed, 1 insertion(+)\n"
	if rc := RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(summary), false, &out, false, &stderr, nil); rc == 0 || requested {
		t.Errorf("summary was reviewed: code=%d stdout=%q stderr=%q", rc, &out, &stderr)
	}
	out.Reset()
	stderr.Reset()
	requested = false
	if rc := RunCLI([]string{"ctx", "hygiene", "--staged", "--no-patch", "--", "tracked.txt"}, nil, false, &out, false, &stderr, nil); rc != 0 || !requested {
		t.Errorf("Git failed to produce a reviewable patch: code=%d stdout=%q stderr=%q", rc, &out, &stderr)
	}
}

func TestHygieneGitDiffOptionsAndPipedANSI(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "mock-key")
	t.Setenv("CTX_FILTER_CACHE", "0")
	repoDir := t.TempDir()
	t.Chdir(repoDir)

	if err := os.WriteFile("tracked.txt", []byte("review this change\n--quiet\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("--quiet", []byte("literal path named --quiet\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "--", "tracked.txt", "--quiet"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	var requested bool
	var uploaded string
	httpTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requested = true
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		if len(req.Messages) > 1 {
			uploaded = req.Messages[1].Content
		}
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"CLEAN"}}]}`), nil
	})

	t.Run("valid patch invocations", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			args   []string
			header string
		}{
			{
				name:   "path without separator",
				args:   []string{"--staged", "tracked.txt"},
				header: "diff --git a/tracked.txt b/tracked.txt",
			},
			{
				name:   "no-patch with separator",
				args:   []string{"--staged", "--no-patch", "--", "tracked.txt"},
				header: "diff --git a/tracked.txt b/tracked.txt",
			},
			{
				name:   "no-patch without separator",
				args:   []string{"--staged", "--no-patch", "tracked.txt"},
				header: "diff --git a/tracked.txt b/tracked.txt",
			},
			{
				name:   "short -s flag",
				args:   []string{"--staged", "-s", "tracked.txt"},
				header: "diff --git a/tracked.txt b/tracked.txt",
			},
			{
				name:   "color=always overridden",
				args:   []string{"--staged", "--color=always", "tracked.txt"},
				header: "diff --git a/tracked.txt b/tracked.txt",
			},
			{
				name:   "pickaxe value matching rejected flag",
				args:   []string{"--staged", "-S", "--quiet"},
				header: "diff --git a/tracked.txt b/tracked.txt",
			},
			{
				name:   "literal path matching rejected flag after separator",
				args:   []string{"--staged", "--", "--quiet"},
				header: "diff --git a/--quiet b/--quiet",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				requested = false
				uploaded = ""
				var out, stderr bytes.Buffer
				rc := RunCLI(append([]string{"ctx", "hygiene"}, tc.args...), nil, false, &out, false, &stderr, nil)
				if rc != 0 || !requested || !strings.Contains(uploaded, tc.header) || strings.Contains(uploaded, "\x1b[") {
					t.Fatalf("args=%v: rc=%d requested=%v uploaded=%q stdout=%q stderr=%q", tc.args, rc, requested, uploaded, &out, &stderr)
				}
			})
		}
	})

	t.Run("diff.external overridden by --no-ext-diff", func(t *testing.T) {
		if out, err := exec.Command("git", "config", "diff.external", "false").CombinedOutput(); err != nil {
			t.Fatalf("git config diff.external: %v: %s", err, out)
		}
		t.Cleanup(func() {
			_ = exec.Command("git", "config", "--unset", "diff.external").Run()
		})
		requested = false
		uploaded = ""
		var out, stderr bytes.Buffer
		rc := RunCLI([]string{"ctx", "hygiene", "--staged", "tracked.txt"}, nil, false, &out, false, &stderr, nil)
		if rc != 0 || !requested || !strings.Contains(uploaded, "diff --git a/tracked.txt b/tracked.txt") || strings.Contains(uploaded, "\x1b[") {
			t.Fatalf("rc=%d requested=%v uploaded=%q stdout=%q stderr=%q", rc, requested, uploaded, &out, &stderr)
		}
	})

	t.Run("rejected options", func(t *testing.T) {
		outputEq := filepath.Join(t.TempDir(), "out-eq.patch")
		outputSep := filepath.Join(t.TempDir(), "out-sep.patch")
		for _, tc := range []struct {
			name string
			args []string
		}{
			{name: "quiet", args: []string{"--staged", "--quiet"}},
			{name: "check", args: []string{"--staged", "--check"}},
			{name: "name-only", args: []string{"--staged", "--name-only"}},
			{name: "name-status", args: []string{"--staged", "--name-status"}},
			{name: "ext-diff", args: []string{"--staged", "--ext-diff"}},
			{name: "output=", args: []string{"--staged", "--output=" + outputEq}},
			{name: "output separate", args: []string{"--staged", "--output", outputSep}},
			{name: "color-words", args: []string{"--staged", "--color-words"}},
			{name: "word-diff=color", args: []string{"--staged", "--word-diff=color"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				requested = false
				var out, stderr bytes.Buffer
				rc := RunCLI(append([]string{"ctx", "hygiene"}, tc.args...), nil, false, &out, false, &stderr, nil)
				if rc != 1 || requested {
					t.Fatalf("args=%v: rc=%d requested=%v stdout=%q stderr=%q", tc.args, rc, requested, &out, &stderr)
				}
			})
		}
		for _, p := range []string{outputEq, outputSep} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("rejected --output created file %s (err=%v)", p, err)
			}
		}
	})

	t.Run("piped ansi diff rejected", func(t *testing.T) {
		requested = false
		var out, stderr bytes.Buffer
		ansiDiff := "\x1b[1mdiff --git a/tracked.txt b/tracked.txt\x1b[m\n+leak\n"
		rc := RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(ansiDiff), false, &out, false, &stderr, nil)
		if rc != 1 || requested {
			t.Fatalf("ansi diff was reviewed: rc=%d requested=%v stdout=%q stderr=%q", rc, requested, &out, &stderr)
		}
	})
}

func TestHygieneRequiresEveryFileToBeReviewable(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("OPENAI_API_KEY", "mock-key")
	prev := httpTransport
	t.Cleanup(func() { httpTransport = prev })
	httpTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("incomplete diff reached backend")
		return makeJSONResponse(200, `{"choices":[{"message":{"content":"CLEAN"}}]}`), nil
	})
	good := "diff --git a/test.go b/test.go\n@@ -0,0 +1 @@\n+package test\n"
	for _, extra := range []string{"diff --git a/other.go b/other.go\n", "\x1b[1mdiff --git a/other.go b/other.go\x1b[m\n+other\n", "diff --git a/other.go b/other.go\nBinary files a/other.go and b/other.go differ\n"} {
		var out, stderr bytes.Buffer
		if code := RunCLI([]string{"ctx", "hygiene"}, strings.NewReader(good+extra), false, &out, false, &stderr, nil); code == 0 || strings.Contains(out.String(), "CLEAN") {
			t.Errorf("accepted incomplete patch %q", extra)
		}
	}
}

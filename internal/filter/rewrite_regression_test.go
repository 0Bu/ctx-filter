package filter

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRewriteTargetsCommandOnly(t *testing.T) {
	for _, cmd := range []string{`"git show"`, `echo "go test ./..."`, `printf '%s' pytest`, `git commit -m "go test"`, `ls ./scripts/check-local.sh`, `go test "unterminated`, `cd /work/ctx-filter/internal && pytest`, `CTX_FILTER_NO_REWRITE="1" go test`} {
		if _, changed := RewriteCommand(cmd, "/work/demo", "ctx"); changed {
			t.Errorf("unexpected rewrite of %q", cmd)
		}
	}
	for _, cmd := range []string{"python3 -m pytest -q", "bash scripts/check-local.sh", "go test ./...", "git show --stat -p HEAD", "git show HEAD -- --stat", "git show --oneline HEAD"} {
		got, changed := RewriteCommand(cmd, "/work/Projects/ctx-filter-extra", "/opt/my tools/ctx")
		if !changed || got != "'/opt/my tools/ctx' run "+cmd {
			t.Errorf("rewrite %q: %q", cmd, got)
		}
	}
}

func TestHookRespectsWorkdirAndOtherToolInputs(t *testing.T) {
	var out, stderr bytes.Buffer
	for _, tc := range []struct {
		dir     string
		changed bool
	}{{"/work/ctx-filter/internal", false}, {"/work/sample", true}} {
		out.Reset()
		payload := `{"cwd":"/work","tool_name":"Bash","tool_input":{"workdir":"` + tc.dir + `","command":"go test","timeout":1200,"description":"suite"}}`
		if RunHookCLI([]string{"claude", "--bin", "ctx"}, strings.NewReader(payload), &out, &stderr) != 0 {
			t.Fatal(stderr.String())
		}
		if !tc.changed {
			if strings.TrimSpace(out.String()) != "{}" {
				t.Errorf("rewrote inside own project: %s", out.String())
			}
			continue
		}
		var result struct {
			HookSpecificOutput struct {
				UpdatedInput struct {
					Command, Workdir, Description string
					Timeout                       int
				}
			}
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		input := result.HookSpecificOutput.UpdatedInput
		if input.Command != "ctx run go test" || input.Workdir != tc.dir || input.Description != "suite" || input.Timeout != 1200 {
			t.Errorf("lost input fields: %+v", input)
		}
	}
}

func TestAuditTeeSearchUsesCLIDefaults(t *testing.T) {
	for _, args := range [][]string{{"search", "error"}, {"search", "--max-matches", "3", "latest", "error"}, {"grep", "-i", "--", "-pattern"}} {
		events := []*teeEvent{{path: "older"}, {path: "newer"}}
		if markTeeOpenedBySearch(args, events) != 1 || !events[1].opened || markTeeOpenedBySearch(args, events) != 0 || events[0].opened {
			t.Errorf("wrong archive for %v", args)
		}
	}
}

func TestReadFileGuardFailsOpenOnFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if reason := EvaluateReadFileGuard(map[string]any{"Path": fifo}, dir, "ctx"); reason != "" {
		t.Fatalf("expected FIFO to fail open, got %q", reason)
	}
}

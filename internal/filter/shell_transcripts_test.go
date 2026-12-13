package filter

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeShellTranscript(t *testing.T, path, events string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(events), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestShellTranscriptAudit(t *testing.T) {
	setupIsolatedFilterEnv(t)
	root := TranscriptsDir()
	const codex = `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"ctx --local-only run go test ./...\",\"workdir\":\"/work/demo\"}"}}
{"type":"response_item","payload":{"type":"function_call","name":"shell_command","arguments":{"command":"pytest -q"}}}
{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":{"command":["/bin/bash","-lc","ctx log sample.log"]}}}
{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":{"command":["ctx","read","file name.go"]}}}
{"type":"response_item","payload":{"type":"function_call_output","output":"ctx run make check"}}
{"type":"response_item","payload":{"type":"function_call","name":"unrelated","arguments":{"cmd":"go test ./..."}}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"malformed"}}
{"timestamp":"2001-01-01T12:00:00Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":{"cmd":"pytest"}}}
invalid
`
	const claude = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"ctx run pytest"},{"type":"tool_use","name":"Bash","input":{"command":"ctx --backend flex run npm test"}},{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}},{"type":"tool_use","name":"Read","input":{"command":"ctx read"}}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"ctx audit_private_marker"}}]}}
{"type":"user","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}}]}}
`
	writeShellTranscript(t, filepath.Join(root, "2026", "04", "01", "rollout-sample.jsonl"), codex)
	writeShellTranscript(t, filepath.Join(root, "demo", "session.jsonl"), claude)
	writeShellTranscript(t, filepath.Join(root, "misc.jsonl"), `{"type":"user","content":"ctx run go test ./..."}`)
	writeShellTranscript(t, filepath.Join(root, "conv", ".system_generated", "logs", "transcript.jsonl"),
		`{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command","args":{"CommandLine":"ctx map ."}}]}`)

	got := BuildAgentUsageAudit(24)
	if !got.Readable || got.SessionsScanned != 3 || got.SessionsUsingFilter != 3 ||
		got.TotalRunCommands != 8 || got.FilterInvocations != 6 || got.UnwrappedHeavyCommands != 2 ||
		got.FlexInvocations != 1 || got.FilterByMode["run"] != 2 || got.FilterByMode["log"] != 1 ||
		got.FilterByMode["read"] != 1 || got.FilterByMode["map"] != 1 || got.FilterByMode["unknown"] != 1 {
		t.Fatalf("unexpected combined audit: %+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil || bytes.Contains(raw, []byte("audit_private_marker")) {
		t.Fatalf("audit leaked command text or failed to encode: %s (%v)", raw, err)
	}
}

func TestShellTranscriptAuditRequiresExplicitDirectory(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("CTX_FILTER_TRANSCRIPTS_DIR", "")
	root := TranscriptsDir()
	const event = `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"ctx run pytest"}}]}}`
	writeShellTranscript(t, filepath.Join(root, "sample.jsonl"), event)
	if got := BuildAgentUsageAudit(24); got.SessionsScanned != 0 || got.TotalRunCommands != 0 {
		t.Fatalf("unexpected scan of additional files by default: %+v", got)
	}

	t.Setenv("CTX_FILTER_TRANSCRIPTS_DIR", root)
	stale := filepath.Join(root, "old.jsonl")
	writeShellTranscript(t, stale, event)
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "other.jsonl")
	writeShellTranscript(t, external, event)
	if err := os.Symlink(external, filepath.Join(root, "link.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(external), filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	if got := BuildAgentUsageAudit(24); !got.Readable || got.SessionsScanned != 1 || got.FilterInvocations != 1 {
		t.Fatalf("expected only the explicitly selected recent file: %+v", got)
	}
}

func TestTranscriptCommandUnwrapsSpacedShellPath(t *testing.T) {
	got := transcriptCommand([]any{"/opt/my tools/bash", "-lc", "ctx --local-only run go test ./..."})
	if got != "ctx --local-only run go test ./..." {
		t.Fatalf("expected unwrapped shell command, got %q", got)
	}
}

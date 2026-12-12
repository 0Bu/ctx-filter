package filter

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvalidStatsOptionsDoNotMutateState(t *testing.T) {
	for _, args := range [][]string{
		{"--reset", "--local"}, {"--reset="}, {"--limit", "--reset"},
		{"--reset", "--reset", "openai"}, {"--reset", "--audit"},
		{"--days=1", "--reset"}, {"--reset", "local", "--limit", "3"},
		{"--clear-cooldown="}, {"--clear-cooldown", "--openrouter"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			setupIsolatedFilterEnv(t)
			RecordQuotaCooldown("openai", "quota")
			if !appendPrimaryStats("local", RawEntry{Mode: "run"}) {
				t.Fatal("fixture setup failed")
			}
			var out, stderr bytes.Buffer
			if code := RunCLI(append([]string{"ctx", "stats"}, args...), nil, false, &out, false, &stderr, nil); code == 0 || stderr.Len() == 0 {
				t.Errorf("accepted invalid stats options: %s", out.String())
			}
			if len(LoadStatsFile(StatsPathFor("local"), "local")) != 1 || GetQuotaCooldown("openai") == nil {
				t.Error("invalid options mutated local state")
			}
		})
	}
}

func TestStatsMaintenanceErrors(t *testing.T) {
	_, state, _ := setupIsolatedFilterEnv(t)
	for _, path := range []string{filepath.Join(state, "cooldown_openai.json"), filepath.Join(state, "spool", "local.jsonl")} {
		if err := os.MkdirAll(filepath.Join(path, "child"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if res, code := ClearCooldownReport("openai"); code == 0 || res.OK || res.Error == nil {
		t.Error("failed cooldown removal reported success")
	}
	var out, stderr bytes.Buffer
	if ResetStats("local", &out, &stderr) == 0 || stderr.Len() == 0 {
		t.Error("failed spool removal reported success")
	}
}

func TestReadOnlyAuditAndTranscriptErrors(t *testing.T) {
	_, state, _ := setupIsolatedFilterEnv(t)
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(state, "cooldown_openai.json")
	expired := `{"provider":"openai","until":1}`
	if err := os.WriteFile(file, []byte(expired), 0600); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(TranscriptsDir(), "sample", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(transcript, 0700); err != nil {
		t.Fatal(err)
	}
	report := BuildAuditReport(7)
	if report.Cooldowns["openai"] != nil {
		t.Error("expired cooldown still active")
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != expired {
		t.Error("audit changed stored cooldown")
	}
	if report.AgentUsage.Readable || report.AgentUsage.UnreadablePath != transcript {
		t.Error("failed transcript scan reported success")
	}
}

func TestRepairWaitOnlyReportsLatestSession(t *testing.T) {
	setupIsolatedFilterEnv(t)
	run := func(want int, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := RunRepairLockCLI(args, &out, &stderr); code != want {
			t.Fatalf("%s exit %d, want %d: %s", args[0], code, want, stderr.String())
		}
		return out.String()
	}
	for _, status := range []string{"fixed", "aborted"} {
		var acq struct{ Token string }
		raw := run(0, "acquire", "--owner", "sample", "--reason", "test")
		if err := json.Unmarshal([]byte(raw), &acq); err != nil {
			t.Fatal(err)
		}
		run(0, "release", "--token", acq.Token, "--status", status)
		if status == "fixed" {
			run(0, "clear-cache")
			run(0, "wait", "--timeout", "0")
		}
	}
	run(12, "wait", "--timeout", "0")
}

func TestClearingAbsentNegativeCacheDoesNotCreateState(t *testing.T) {
	_, _, dir := setupIsolatedFilterEnv(t)
	ClearUnfixableRepairCache()
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("unexpected repair state: %v", err)
	}
}

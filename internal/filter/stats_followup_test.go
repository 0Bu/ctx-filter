package filter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStatsSnapshotHoldsSpoolLockWhileReadingPrimary(t *testing.T) {
	setupIsolatedFilterEnv(t)
	if ok, err := appendSpoolStats("local", RawEntry{Mode: "spooled"}); !ok || err != nil {
		t.Fatalf("spool fixture: %v", err)
	}
	lock, err := os.Open(filepath.Join(CandidateSpoolDirs()[0].Dir, ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	checked := false
	_, spooled := readStatsSnapshot(func(path, provider string) []RawEntry {
		if path == StatsPathFor("openai") {
			checked = true
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
				t.Errorf("snapshot did not hold the shared spool lock: %v", err)
			}
		}
		return LoadStatsFile(path, provider)
	})
	if !checked || len(spooled) != 1 || spooled[0].Mode != "spooled" {
		t.Fatalf("unexpected snapshot: %+v", spooled)
	}
}

func TestAuditAnomalyTiesSortByInstant(t *testing.T) {
	setupIsolatedFilterEnv(t)
	now := time.Now()
	older := now.Add(-30 * time.Minute).In(time.FixedZone("older", 2*60*60)).Format(time.RFC3339)
	newer := now.Add(-10 * time.Minute).In(time.FixedZone("newer", 60*60)).Format(time.RFC3339)
	for mode, ts := range map[string]string{"older": older, "newer": newer} {
		entry := RawEntry{TS: ts, Mode: mode, RawTokens: 70_000, FilteredTokens: 70_000, ElapsedS: 21}
		if !appendPrimaryStats("openai", entry) {
			t.Fatal("could not write stats fixture")
		}
	}
	anomalies := BuildAuditReport(1).Anomalies24h
	for name, outliers := range map[string][]AuditOutlier{
		"large payloads": anomalies.LargePayloads,
		"low savings":    anomalies.LowSavings,
		"slow calls":     anomalies.SlowCalls,
	} {
		if len(outliers) != 2 || outliers[0].TS != newer {
			t.Errorf("%s: expected newer entry first, got %+v", name, outliers)
		}
	}
}

func TestAuditLargePayloadsModeSeparation(t *testing.T) {
	setupIsolatedFilterEnv(t)
	now := time.Now().UTC()
	mkTS := func(minsAgo int) string {
		return now.Add(-time.Duration(minsAgo) * time.Minute).Format(time.RFC3339)
	}

	entries := []RawEntry{
		// Prestrip-eligible gaps (>60k) -> LargePayloads
		{TS: mkTS(10), Mode: "run", CmdSlug: "check-local_sh_--base", RawTokens: 160_000, PrestripSavedTokens: 70_000, RawIncludesPrestrip: true, PrestripApplied: true, FilteredTokens: 200, ElapsedS: 3.0},
		{TS: mkTS(11), Mode: "log", RawTokens: 75_000, PrestripApplied: true, FilteredTokens: 300, ElapsedS: 4.0},
		{TS: mkTS(12), Mode: "log", RawTokens: 70_000, PrestripSavedTokens: 5_000, RawIncludesPrestrip: true, FilteredTokens: 250, ElapsedS: 3.5},
		// Deliberately unprestripped (>60k, <=160k) -> LargeUnprestripped (not LargePayloads)
		{TS: mkTS(20), Mode: "read", RawTokens: 145_000, FilteredTokens: 600, ElapsedS: 10.0},
		{TS: mkTS(21), Mode: "hygiene", RawTokens: 106_000, FilteredTokens: 300, ElapsedS: 12.0},
		{TS: mkTS(22), Mode: "log", Queried: true, RawTokens: 89_000, FilteredTokens: 800, ElapsedS: 6.5},
		{TS: mkTS(23), Mode: "log", RawTokens: 71_000, FilteredTokens: 900, ElapsedS: 7.0},
		// Extreme unprestripped overflow (>160k) -> LargePayloads
		{TS: mkTS(30), Mode: "read", RawTokens: 175_000, FilteredTokens: 700, ElapsedS: 11.0},
	}
	for _, e := range entries {
		if !appendPrimaryStats("openai", e) {
			t.Fatal("could not write stats fixture")
		}
	}

	rep := BuildAuditReport(1)
	anom := rep.Anomalies24h
	if len(anom.LargePayloads) != 4 {
		t.Fatalf("expected 4 LargePayloads (2 prestrip gaps? no: 1 run + 2 unqueried log + 1 >160k overflow), got %d: %+v", len(anom.LargePayloads), anom.LargePayloads)
	}
	if anom.LargePayloads[0].PostPrestripTokens != 175_000 || anom.LargePayloads[0].PayloadScope != "unprestripped_overflow" {
		t.Fatalf("unexpected top LargePayloads entry: %+v", anom.LargePayloads[0])
	}
	for _, o := range anom.LargePayloads[1:] {
		if o.PayloadScope != "prestrip_gap" {
			t.Fatalf("expected prestrip_gap scope on %+v", o)
		}
	}

	if len(anom.LargeUnprestripped) != 4 {
		t.Fatalf("expected 4 LargeUnprestripped (read, hygiene, log -q, legacy log), got %d: %+v", len(anom.LargeUnprestripped), anom.LargeUnprestripped)
	}
	wantScopes := map[int64]string{
		145_000: "unprestripped_mode",
		106_000: "unprestripped_mode",
		89_000:  "unprestripped_query",
		71_000:  "unprestripped_legacy_log",
	}
	for _, o := range anom.LargeUnprestripped {
		if wantScopes[o.PostPrestripTokens] != o.PayloadScope {
			t.Fatalf("unexpected scope for %d: got %q, want %q", o.PostPrestripTokens, o.PayloadScope, wantScopes[o.PostPrestripTokens])
		}
	}

	withLang(t, "en")
	if txt := FormatAuditText(rep, false); !strings.Contains(txt, ">60k post-prestrip=4") || !strings.Contains(txt, "unprestripped >60k=4") {
		t.Fatalf("unexpected EN FormatAuditText summary:\n%s", txt)
	}
	withLang(t, "de")
	if txt := FormatAuditText(rep, false); !strings.Contains(txt, ">60k Post-Prestrip=4") || !strings.Contains(txt, "Unprestripped >60k=4") {
		t.Fatalf("unexpected DE FormatAuditText summary:\n%s", txt)
	}
}

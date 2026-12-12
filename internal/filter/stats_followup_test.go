package filter

import (
	"errors"
	"os"
	"path/filepath"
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

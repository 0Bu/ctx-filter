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
	path := StatsPathFor("openai")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// Synchronize with the snapshot by waiting until it opens its first
	// primary input, then confirm that a drain cannot move the spool file.
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan []RawEntry, 1)
	go func() {
		entries, _ := LoadAllStatsWithMeta(false)
		done <- entries
	}()

	var writer *os.File
	deadline := time.Now().Add(5 * time.Second)
	for writer == nil {
		fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			writer = os.NewFile(uintptr(fd), path)
		} else if !errors.Is(err, syscall.ENXIO) || time.Now().After(deadline) {
			t.Fatalf("could not synchronize with snapshot: %v", err)
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	defer writer.Close()

	lock, err := os.Open(filepath.Join(CandidateSpoolDirs()[0].Dir, ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Errorf("snapshot did not hold the shared spool lock: %v", err)
	}
	_ = writer.Close()
	select {
	case entries := <-done:
		if len(entries) != 1 || entries[0].Mode != "spooled" {
			t.Fatalf("unexpected snapshot: %+v", entries)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot did not finish")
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

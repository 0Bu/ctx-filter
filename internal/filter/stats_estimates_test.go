package filter

import (
	"context"
	"io"
	"math"
	"strings"
	"testing"
)

func TestEstimatedTargetCost(t *testing.T) {
	setupIsolatedFilterEnv(t)
	for _, s := range []string{"", "-2", "none", "Inf", "NaN", "1e300"} {
		t.Setenv("CTX_FILTER_TARGET_INPUT_PER_M", s)
		if got := targetInputPricePerM(); got != FrontierInputPricePerM {
			t.Errorf("rate %q fell back to %g", s, got)
		}
	}
	t.Setenv("CTX_FILTER_TARGET_INPUT_PER_M", "2.5")
	res := CallResult{Provider: "openai", Backend: "gpt-6-luna", RawTokens: 400_000, FilteredTokens: 100_000, CostUSD: 0.25}
	RecordStats("run", res, 200_000, "", io.Discard)
	snap := BuildStatsSnapshot(context.Background(), false, true, 10)
	agg := snap.Totals.All
	if !snap.SavingsEstimated || snap.FrontierPricePerM != 2.5 || agg.SavedDirect != 500_000 ||
		agg.NetDirect != 1 || agg.Net5x != 6 || len(snap.Workspaces) != 1 || snap.Workspaces[0].NetDirect != 1 {
		t.Fatalf("unexpected estimates: %+v", snap)
	}
	if len(snap.Recent) != 1 || snap.Recent[0].RawTokens != 600_000 || snap.Recent[0].SavedTokens != agg.SavedDirect {
		t.Fatalf("prestrip savings must be included exactly once: %+v", snap.Recent)
	}
	for lang, label := range map[string]string{"en": "Estimate", "de": "Schätz"} {
		withLang(t, lang)
		footer := FormatFooter(res, 200_000)
		report := RenderStats(false, nil, true)
		if strings.Contains(footer, "\n") || !strings.Contains(footer, label) || !strings.Contains(report, label) ||
			!strings.Contains(report, "$2.5/1M") || strings.Contains(footer+report, "×5") {
			t.Errorf("expected a direct estimate in %s: %s\n%s", lang, footer, report)
		}
	}

	t.Setenv("CTX_FILTER_TARGET_INPUT_PER_M", "0")
	if got := AggregateEntries([]RawEntry{{RawTokens: math.MaxInt32, CostUSD: 0.25}}); got.NetDirect != -0.25 {
		t.Fatalf("unmetered input still incurs the filter cost: %+v", got)
	}
}

func TestLocalEntriesUseNoAPITokens(t *testing.T) {
	setupIsolatedFilterEnv(t)
	RecordLocalStats("log", 400, 40, 0, "pass-strip", "", io.Discard)
	RecordStats("run", CallResult{Provider: "local", Tier: "cache-hit", RawTokens: 100, FilteredTokens: 10, PromptTokens: 100}, 0, "", io.Discard)
	snap := BuildStatsSnapshot(context.Background(), false, true, 10)
	if len(snap.Recent) != 2 {
		t.Fatalf("missing local calls: %+v", snap.Recent)
	}
	for _, c := range snap.Recent {
		if c.SavedTokens != 90 || c.PromptTokens != 0 || c.CompletionTokens != 0 || c.CostUSD != 0 {
			t.Fatalf("local API usage: %+v", c)
		}
	}
}

func TestStatsOptOutLeavesPrimaryAndSpoolUntouched(t *testing.T) {
	setupIsolatedFilterEnv(t)
	if ok, err := appendSpoolStats("local", RawEntry{Mode: "before"}); !ok || err != nil {
		t.Fatalf("spool fixture: %v", err)
	}
	t.Setenv("CTX_FILTER_STATS", "0")
	RecordLocalStats("map", 400, 40, 0, "map", "", io.Discard)
	RecordStats("log", CallResult{Provider: "openai", RawTokens: 200}, 0, "", io.Discard)
	entries, meta := LoadAllStatsWithMeta(false)
	if len(entries) != 1 || entries[0].Mode != "before" || meta.Pending != 1 {
		t.Fatalf("opt-out wrote new entries or drained the spool: %+v %+v", entries, meta)
	}
}

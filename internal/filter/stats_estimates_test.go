package filter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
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

func TestJSONFramingNoHTMLEscapeAndOverheadAccounting(t *testing.T) {
	setupIsolatedFilterEnv(t)
	var capturedUserContent string
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(rawBody, []byte(`\u003c`)) || bytes.Contains(rawBody, []byte(`\u003e`)) || bytes.Contains(rawBody, []byte(`\u0026`)) {
			t.Fatalf("expected JSON payload without HTML escaping bloat, got %s", rawBody[:min(300, len(rawBody))])
		}
		if err := json.Unmarshal(rawBody, &req); err != nil || len(req.Messages) < 2 {
			t.Fatalf("invalid request payload: %v", err)
		}
		capturedUserContent = req.Messages[1].Content
		pt := (len(req.Messages[0].Content) + len(capturedUserContent)) / 4
		body := `{"choices":[{"message":{"content":"summary ok"}}],"usage":{"prompt_tokens":` +
			strings.TrimSpace(string(func() []byte { b, _ := json.Marshal(pt); return b }())) +
			`,"completion_tokens":10}}`
		return makeJSONResponse(http.StatusOK, body), nil
	})

	// Input rich in <, >, &, tabs and newlines (> 6 KB distinct lines so it hits the backend path).
	var sb strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&sb, "%08x:\ts32i.n\ta6, a1, %d <ns::Type%d<A&B>>\n", 0x42041670+i*4, i, i)
	}
	input := sb.String()
	rc, _, stderr := policyCLI(input, "log")
	if rc != 0 {
		t.Fatalf("log failed: rc=%d stderr=%q", rc, stderr)
	}
	if strings.Contains(capturedUserContent, `\u003c`) || strings.Contains(capturedUserContent, `\u003e`) || strings.Contains(capturedUserContent, `\u0026`) {
		t.Fatalf("expected userContent without HTML escaping, got %q", capturedUserContent[:min(200, len(capturedUserContent))])
	}

	rawStats, err := os.ReadFile(StatsPathFor("openai"))
	if err != nil {
		t.Fatal(err)
	}
	var entry RawEntry
	if err := json.Unmarshal(bytes.TrimSpace(rawStats), &entry); err != nil {
		t.Fatal(err)
	}
	if diff := entry.PromptTokens - entry.RawTokens; diff <= 0 || diff > 350 {
		// Overhead is only sysPrompt + JSON wrapper, never snippet's \t/\n escaping expansion.
		t.Fatalf("unexpected overhead diff=%d (RawTokens=%d, PromptTokens=%d)", diff, entry.RawTokens, entry.PromptTokens)
	}
	if post := postPrestripTokens(entry); post > EntryRawTokens(entry) {
		t.Fatalf("invariant broken: PostPrestripTokens=%d > EntryRawTokens=%d", post, EntryRawTokens(entry))
	}

	// Verify postPrestripTokens invariants across legacy and current entry shapes.
	if got := postPrestripTokens(RawEntry{RawTokens: 78086, PromptTokens: 78274, PrestripSavedTokens: 0}); got != 78086 {
		t.Fatalf("expected PostPrestripTokens=78086 when PrestripSavedTokens=0, got %d", got)
	}
	if got := postPrestripTokens(RawEntry{RawTokens: 196065, PromptTokens: 213553, PrestripSavedTokens: 127, RawIncludesPrestrip: true}); got != 195938 {
		t.Fatalf("expected PostPrestripTokens=195938 when RawIncludesPrestrip=true, got %d", got)
	}
	if got := postPrestripTokens(RawEntry{RawTokens: 90000, PromptTokens: 70000, PrestripSavedTokens: 20000}); got != 70000 {
		t.Fatalf("expected legacy PostPrestripTokens=70000 preserved, got %d", got)
	}
}

func TestCLIRecordsQueriedAndPrestripApplied(t *testing.T) {
	setupIsolatedFilterEnv(t)
	t.Setenv("CTX_FILTER_CACHE", "0")
	policyMock(t, func(r *http.Request) (*http.Response, error) {
		return makeJSONResponse(http.StatusOK, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":2000,"completion_tokens":10}}`), nil
	})

	tmp := t.TempDir()
	var bigContent strings.Builder
	for i := 0; i < 220; i++ {
		fmt.Fprintf(&bigContent, "line %03d: unique diagnostic value %d\n", i, i*17)
	}
	logFile := filepath.Join(tmp, "app.log")
	if err := os.WriteFile(logFile, []byte(bigContent.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	if rc, _, stderr := policyCLI("", "log", logFile); rc != 0 {
		t.Fatalf("unqueried log failed: rc=%d stderr=%q", rc, stderr)
	}
	if rc, _, stderr := policyCLI("", "log", "-q", "Find line 10", logFile); rc != 0 {
		t.Fatalf("queried log failed: rc=%d stderr=%q", rc, stderr)
	}
	if rc, _, stderr := policyCLI("", "read", "-q", "Find line 10", logFile); rc != 0 {
		t.Fatalf("queried read failed: rc=%d stderr=%q", rc, stderr)
	}

	entries := LoadStatsFile(StatsPathFor("openai"), "openai")
	if len(entries) != 3 {
		t.Fatalf("expected 3 openai stats entries, got %d (%+v)", len(entries), entries)
	}
	if entries[0].Mode != "log" || entries[0].Queried || !entries[0].PrestripApplied {
		t.Fatalf("entry 0 (unqueried log): expected queried=false, prestrip_applied=true, got %+v", entries[0])
	}
	if entries[1].Mode != "log" || !entries[1].Queried || entries[1].PrestripApplied {
		t.Fatalf("entry 1 (log -q): expected queried=true, prestrip_applied=false, got %+v", entries[1])
	}
	if entries[2].Mode != "read" || !entries[2].Queried || entries[2].PrestripApplied {
		t.Fatalf("entry 2 (read -q): expected queried=true, prestrip_applied=false, got %+v", entries[2])
	}
}

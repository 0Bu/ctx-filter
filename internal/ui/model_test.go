package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

type mockClient struct {
	snap           data.Snapshot
	audit          data.AuditReport
	bal            data.Balance
	lock           data.RepairLockStatus
	drainCalls     int
	cooldownCalls  int
	clearCacheCall int
	auditCalls     int
}

func (m *mockClient) FetchStats(_ context.Context, includePassDirect bool, limit int) (data.Snapshot, error) {
	out := m.snap
	out.RecentIncludePassDirect = includePassDirect
	out.RecentLimit = limit
	if !includePassDirect {
		filtered := make([]data.CallEntry, 0, len(m.snap.Recent))
		hidden := 0
		for _, c := range m.snap.Recent {
			if c.Provider == "local" && c.Tier == "pass-direct" {
				hidden++
				continue
			}
			filtered = append(filtered, c)
		}
		out.Recent = filtered
		out.RecentHiddenPassDirect = hidden
	}
	return out, nil
}

func (m *mockClient) FetchAudit(_ context.Context, days int) (data.AuditReport, error) {
	m.auditCalls++
	rep := m.audit
	if days > 0 {
		rep.WindowDays = days
	}
	return rep, nil
}

func (m *mockClient) FetchBalance(_ context.Context) (data.Balance, error) {
	return m.bal, nil
}

func (m *mockClient) FetchRepairLock(_ context.Context) (data.RepairLockStatus, error) {
	return m.lock, nil
}

func (m *mockClient) DrainSpool(_ context.Context) (data.DrainResult, error) {
	m.drainCalls++
	return data.DrainResult{OK: true, Drained: 1, SpoolPending: 0}, nil
}

func (m *mockClient) ClearCooldown(_ context.Context, target string) (data.ClearCooldownResult, error) {
	m.cooldownCalls++
	return data.ClearCooldownResult{OK: true, Cleared: target}, nil
}

func (m *mockClient) ClearRepairCache(_ context.Context) (data.ClearCacheResult, error) {
	m.clearCacheCall++
	return data.ClearCacheResult{State: "cleared"}, nil
}

func sampleSnapshot() data.Snapshot {
	tot := "20.18"
	lim := "25.00"
	usg := "4.82"
	day := "0.14"
	ft := "16:00:00"
	return data.Snapshot{
		SchemaVersion:     1,
		FrontierPricePerM: 3,
		GeneratedLocal:    "16:00:00",
		Date:              "2026-11-25",
		DefaultBackend:    "openrouter",
		FallbackEnabled:   true,
		Badges: data.Badges{
			OpenAI:      "FLAT",
			OpenAIModel: "gpt-6-luna",
			OpenRouter:  "deepseek-v4.1-flash-1017",
			Local:       "0-API",
		},
		Totals: data.TotalsSection{
			All:        data.Aggregate{Calls: 14, RawSum: 105104444, FilteredSum: 6255627, SavedDirect: 98848817, PctDirect: 94.05, CostSum: 16.7839, NetDirect: 1465.9483},
			OpenRouter: data.Aggregate{Calls: 8, RawSum: 83540615, FilteredSum: 3242589, SavedDirect: 80298026, PctDirect: 96.12, CostSum: 15.8522, NetDirect: 1188.6181},
			OpenAI:     data.Aggregate{Calls: 4, RawSum: 9943047, FilteredSum: 117106, SavedDirect: 9825941, PctDirect: 98.82, CostSum: 0.9317, NetDirect: 146.4574},
			Local:      data.Aggregate{Calls: 2, RawSum: 11620782, FilteredSum: 2895932, SavedDirect: 8724850, PctDirect: 75.08, NetDirect: 130.8727},
		},
		Today: data.TodaySection{
			Date:       "2026-11-25",
			All:        data.Aggregate{Calls: 4, RawSum: 15000, FilteredSum: 1500, PrestripSum: 300, SavedDirect: 13500, PctDirect: 90.0, CostSum: 0.012, NetDirect: 0.0285, Net5x: 0.1905},
			OpenRouter: data.Aggregate{Calls: 2},
			OpenAI:     data.Aggregate{Calls: 1},
			Local:      data.Aggregate{Calls: 1},
		},
		Last7d: data.TotalsSection{
			All:        data.Aggregate{Calls: 10, RawSum: 500000, FilteredSum: 25000, SavedDirect: 475000, PctDirect: 95.0, CostSum: 0.42, NetDirect: 6.705},
			OpenRouter: data.Aggregate{Calls: 5, RawSum: 300000, FilteredSum: 15000, SavedDirect: 285000, PctDirect: 95.0, CostSum: 0.30, NetDirect: 3.975},
			OpenAI:     data.Aggregate{Calls: 3, RawSum: 180000, FilteredSum: 8000, SavedDirect: 172000, PctDirect: 95.6, CostSum: 0.12, NetDirect: 2.46},
			Local:      data.Aggregate{Calls: 2, RawSum: 20000, FilteredSum: 2000, SavedDirect: 18000, PctDirect: 90.0, NetDirect: 0.27},
		},
		LocalBreakdown: data.LocalBreakdown{Map: 2, PassStrip: 1, PassDirect: 1, CacheHit: 3, PrestripTotalTokens: 3000, PrestripTodayTokens: 300},
		Providers: data.Providers{
			OpenAI: data.ProviderStatus{KeyOK: true},
			OpenRouter: data.ProviderStatus{
				KeyOK: true,
				Cooldown: &data.Cooldown{
					Provider:       "openrouter",
					RemainingS:     900,
					RemainingLabel: "15m",
					Reason:         "http_402",
				},
				Balance: &data.Balance{OK: true, Mode: "key_limit", Currency: "USD", Total: &tot, Limit: &lim, Usage: &usg, UsageDaily: &day, FetchedAt: &ft},
			},
		},
		Spool: data.SpoolInfo{Pending: 1, ByProvider: map[string]int{"openrouter": 1}},
		Modes: []data.ModeStat{
			{Mode: "run", Total: 3, OpenRouter: 2, Local: 1},
			{Mode: "diff", Total: 1, OpenAI: 1},
		},
		Workspaces: []data.WorkspaceStat{
			{Name: "alpha-repo", Calls: 8, TodayCalls: 3, SavedDirect: 9000, PctDirect: 90.0, CostSum: 0.01, NetDirect: 1465.9483},
			{Name: "beta-repo", Calls: 2, TodayCalls: 0, SavedDirect: 4500, PctDirect: 91.8, CostSum: 0.002, NetDirect: 0.0655},
		},
		Recent: []data.CallEntry{
			{TS: "2026-11-25T16:00:00+01:00", TSShort: "11-25 16:00:00", Provider: "openrouter", Backend: "deepseek/deepseek-v4.1-flash-1017", Mode: "run", CmdSlug: "go_test", CWD: "/tmp/alpha-repo", Workspace: "alpha-repo", RawTokens: 7000, FilteredTokens: 600, SavedTokens: 6400, SavedPct: 91.4, PrestripSavedTokens: 400, PromptTokens: 6000, CompletionTokens: 600, ElapsedS: 2.1, Tier: "DeepInfra/none", CostUSD: 0.006, FromSpool: true},
			{TS: "2026-11-25T15:55:00+01:00", TSShort: "11-25 15:55:00", Provider: "openai", Backend: "gpt-6-luna", Mode: "diff", CWD: "/tmp/beta-repo", Workspace: "beta-repo", RawTokens: 4900, FilteredTokens: 400, SavedTokens: 4500, SavedPct: 91.8, PromptTokens: 4500, CompletionTokens: 400, ElapsedS: 1.4, Tier: "none", CostUSD: 0.002},
			{TS: "2026-11-25T15:50:00+01:00", TSShort: "11-25 15:50:00", Provider: "openrouter", Backend: "deepseek/deepseek-v4.1-flash-1017", Mode: "run", CmdSlug: "pytest", CWD: "/tmp/alpha-repo", Workspace: "alpha-repo", RawTokens: 3000, FilteredTokens: 400, SavedTokens: 2600, SavedPct: 86.7, ElapsedS: 1.8, Tier: "DeepInfra/none", CostUSD: 0.004},
			{TS: "2026-11-25T15:45:00+01:00", TSShort: "11-25 15:45:00", Provider: "local", Backend: "ctx (local)", Mode: "run", CWD: "/tmp/alpha-repo", Workspace: "alpha-repo", RawTokens: 100, FilteredTokens: 100, SavedTokens: 0, SavedPct: 0.0, ElapsedS: 0.1, Tier: "pass-direct", CostUSD: 0},
		},
	}
}

func sampleAuditReport() data.AuditReport {
	return data.AuditReport{
		SchemaVersion:  1,
		WindowDays:     7,
		FromDate:       "2026-11-19",
		ToDate:         "2026-11-25",
		DefaultBackend: "openai",
		OpenAIBadge:    "FLAT",
		StatsReadable:  true,
		Last24h: data.AuditSummary{
			Calls:            12,
			CloudCalls:       8,
			CacheHits:        2,
			PassStrip:        1,
			SavedPct:         96.2,
			CostUSD:          0.084,
			CloudP90ElapsedS: 11.4,
		},
		WindowTotal: data.AuditSummary{
			Calls:            42,
			CloudCalls:       24,
			CacheHits:        6,
			SavedPct:         95.4,
			CostUSD:          0.42,
			CloudP90ElapsedS: 14.2,
		},
		Daily: []data.AuditDayStat{
			{Date: "2026-11-24", Calls: 18, CloudCalls: 10, CacheHits: 2, SavedPct: 94.1, P90ElapsedS: 15.0, CostUSD: 0.21},
			{Date: "2026-11-25", Calls: 24, CloudCalls: 14, CacheHits: 4, SavedPct: 96.5, P90ElapsedS: 11.4, CostUSD: 0.21},
		},
		TopByCost: []data.AuditSlugStat{
			{Key: "run:go_test", Mode: "run", CmdSlug: "go_test", Calls: 15, CloudCalls: 10, P90ElapsedS: 8.5, CostUSD: 0.25},
			{Key: "diff", Mode: "diff", Calls: 5, CloudCalls: 5, P90ElapsedS: 4.2, CostUSD: 0.10},
		},
		Anomalies24h: data.AuditAnomalies{
			LargePayloads: []data.AuditOutlier{
				{TS: "2026-11-25T15:40:00+01:00", Workspace: "alpha-repo", Provider: "openai", Backend: "gpt-6-luna", Tier: "std", Mode: "run", CmdSlug: "go_test", RawTokens: 90000, PostPrestripTokens: 70000, FilteredTokens: 1200, SavedPct: 98.7, ElapsedS: 22.5, CostUSD: 0.015},
			},
			DuplicateSuspects: 1,
		},
		AgentUsage: data.AgentUsageAudit{
			Readable:               true,
			SessionsScanned:        4,
			SessionsUsingFilter:    4,
			FilterInvocations:      22,
			UnwrappedHeavyCommands: 1,
			CoachingSignals:        []string{"1x go test ohne ctx run"},
		},
		TeeFiles: []data.AuditTeeFile{
			{Path: "/tmp/tee/run_go_test.log", Name: "run_go_test.log", SizeBytes: 24576, ModTime: "11-25 15:40"},
		},
	}
}

func sendKey(m Model, k tea.KeyMsg) (Model, tea.Cmd) {
	next, cmd := m.Update(k)
	return next.(Model), cmd
}

func runeKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func newLoadedModel(t *testing.T) (Model, *mockClient) {
	t.Helper()
	snap := sampleSnapshot()
	mc := &mockClient{
		snap:  snap,
		audit: sampleAuditReport(),
		bal:   *snap.Providers.OpenRouter.Balance,
		lock: data.RepairLockStatus{
			StateDir:             "/tmp/repair-test",
			UnfixableCacheActive: true,
			LastResult:           &data.RepairResult{Status: "unfixable", Summary: "402 insufficient balance", FinishedISO: "2026-11-25T15:59:00+01:00"},
		},
	}
	m := NewModel(mc, Config{Interval: 2 * time.Second, Limit: 500})
	m, _ = sendKey(m, tea.KeyMsg{})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	sSnap, _ := mc.FetchStats(context.Background(), false, 500)
	next, _ = m.Update(statsFetchedMsg{snap: sSnap, includePassDirect: false})
	m = next.(Model)
	aRep, _ := mc.FetchAudit(context.Background(), 7)
	next, _ = m.Update(auditFetchedMsg{rep: aRep, days: 7})
	m = next.(Model)
	next, _ = m.Update(balanceFetchedMsg{bal: mc.bal})
	m = next.(Model)
	next, _ = m.Update(lockFetchedMsg{status: mc.lock})
	m = next.(Model)
	return m, mc
}

func TestFormatAndVisualPrimitives(t *testing.T) {
	if got := FormatUSDAdaptive(0.0273); got != "$0.0273" {
		t.Fatalf("unexpected micro USD: %q", got)
	}
	if got := FormatUSDAdaptive(16.7839); got != "$16.78" {
		t.Fatalf("unexpected mid USD: %q", got)
	}
	if got := FormatSignedUSDAdaptive(1465.9483); got != "+$1,465.95" {
		t.Fatalf("unexpected large signed USD: %q", got)
	}
	if got := FormatSignedUSDAdaptive(-12.345); got != "-$12.35" {
		t.Fatalf("unexpected negative USD: %q", got)
	}
	if got := FormatCallSlug("run", "go_test"); got != "run:go_test" {
		t.Fatalf("unexpected FormatCallSlug: %q", got)
	}
	if got := FormatCallSlug("run", "run:go_test"); got != "run:go_test" {
		t.Fatalf("unexpected prefixed FormatCallSlug: %q", got)
	}

	st := NewStyles()
	bar := RenderPipelineBar(1000, 300, 100, 10, st)
	if lipgloss.Width(bar) != 10 {
		t.Fatalf("expected pipeline bar width 10, got %d", lipgloss.Width(bar))
	}
	sp := RenderSparkline([]float64{1, 5, 2, 10, 4}, 5, st.Sparkline)
	if lipgloss.Width(sp) != 5 {
		t.Fatalf("expected sparkline width 5, got %d", lipgloss.Width(sp))
	}
	sb := RenderScrollbar(20, 5, 7, st)
	if len(sb) != 5 {
		t.Fatalf("expected scrollbar len 5, got %d", len(sb))
	}
	box := RenderTitledBox(st.Accent.Render("Titel"), st.Muted.Render("1-5/20"), []string{"row1", "row2"}, 40, 6, true, st)
	if lipgloss.Width(box) != 40 || lipgloss.Height(box) != 6 {
		t.Fatalf("expected RenderTitledBox exact 40x6, got %dx%d\n%s", lipgloss.Width(box), lipgloss.Height(box), box)
	}
}

func TestFilterAndSortHelpers(t *testing.T) {
	snap := sampleSnapshot()
	res := FilterCalls(snap.Recent, "openrouter", "", "", "")
	if len(res) != 2 {
		t.Fatalf("expected 2 openrouter calls, got %d", len(res))
	}
	res = FilterCalls(snap.Recent, "", "diff", "", "")
	if len(res) != 1 || res[0].Workspace != "beta-repo" {
		t.Fatalf("expected 1 diff call in beta-repo, got %+v", res)
	}
	res = FilterCalls(snap.Recent, "", "", "", "go_test")
	if len(res) != 1 || res[0].CmdSlug != "go_test" {
		t.Fatalf("expected CmdSlug search match for go_test, got %+v", res)
	}
	sorted := SortCallsDir(snap.Recent, SortSaved, false)
	if sorted[0].SavedTokens != 6400 || sorted[len(sorted)-1].SavedTokens != 0 {
		t.Fatalf("unexpected SortSaved order: %+v", sorted)
	}
	sortedRev := SortCallsDir(snap.Recent, SortSaved, true)
	if sortedRev[0].SavedTokens != 0 || sortedRev[len(sortedRev)-1].SavedTokens != 6400 {
		t.Fatalf("unexpected reversed SortSaved order: %+v", sortedRev)
	}
	wsSorted := SortWorkspaces(snap.Workspaces, WsSortName)
	if wsSorted[0].Name != "alpha-repo" || wsSorted[1].Name != "beta-repo" {
		t.Fatalf("unexpected WsSortName order: %+v", wsSorted)
	}
	wsToday := FilterWorkspacesByMode(snap.Workspaces, WsFilterToday, "")
	if len(wsToday) != 1 || wsToday[0].Name != "alpha-repo" {
		t.Fatalf("unexpected WsFilterToday result: %+v", wsToday)
	}
	wsMin5 := FilterWorkspacesByMode(snap.Workspaces, WsFilterMin5, "")
	if len(wsMin5) != 1 || wsMin5[0].Name != "alpha-repo" {
		t.Fatalf("unexpected WsFilterMin5 result: %+v", wsMin5)
	}
}

func TestModelInteractionsAndModals(t *testing.T) {
	m, mc := newLoadedModel(t)

	// Overview: no truncation of large NetDirect (+$1,465.95) & scope toggle 't'
	ov := m.View()
	if !strings.Contains(ov, "+$1,465.95") {
		t.Fatalf("expected non-truncated +$1,465.95 in overview, got:\n%s", ov)
	}
	m, _ = sendKey(m, runeKey('t'))
	if m.overviewScope != Scope7d || !strings.Contains(m.View(), "7 Days") {
		t.Fatalf("expected Scope7d after 't', got %v", m.overviewScope)
	}
	m, _ = sendKey(m, runeKey('t'))
	if m.overviewScope != ScopeToday {
		t.Fatalf("expected ScopeToday after second 't', got %v", m.overviewScope)
	}
	m, _ = sendKey(m, runeKey('t')) // back to ScopeAll

	// Overview preview navigation + Enter opens navigable ModalDetail
	m, _ = sendKey(m, runeKey('j'))
	if m.overviewCursor != 1 {
		t.Fatalf("expected overviewCursor=1, got %d", m.overviewCursor)
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal != ModalDetail || !m.detailNavigable {
		t.Fatalf("expected navigable ModalDetail from overview")
	}
	m, _ = sendKey(m, runeKey('k'))
	if m.overviewCursor != 0 || m.detailEntry == nil || m.detailEntry.CmdSlug != "go_test" {
		t.Fatalf("expected 'k' inside ModalDetail to step back to row 0 (go_test)")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Tab switching: 1 -> 2 -> 3 (Audit) -> 4 (Workspaces) -> Tab -> 1
	m, _ = sendKey(m, runeKey('2'))
	if m.activeTab != TabCalls {
		t.Fatalf("expected TabCalls, got %v", m.activeTab)
	}
	m, _ = sendKey(m, runeKey('3'))
	if m.activeTab != TabAudit {
		t.Fatalf("expected TabAudit, got %v", m.activeTab)
	}
	m, _ = sendKey(m, runeKey('4'))
	if m.activeTab != TabWorkspaces {
		t.Fatalf("expected TabWorkspaces, got %v", m.activeTab)
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.activeTab != TabOverview {
		t.Fatalf("expected wrap to TabOverview, got %v", m.activeTab)
	}
	m, _ = sendKey(m, runeKey('2'))

	// Live pause ('Space') prevents tick poll; unpause resumes
	m, pauseCmd := sendKey(m, runeKey(' '))
	if !m.paused || pauseCmd != nil {
		t.Fatalf("expected paused=true with nil cmd")
	}
	nextPaused, tickCmd := m.Update(tickStatsMsg{})
	if tickCmd == nil {
		t.Fatalf("expected tick reschedule while paused")
	}
	modelPaused := nextPaused.(Model)
	if modelPaused.statsInFlight {
		t.Fatalf("expected no stats fetch started while paused")
	}
	m, resumeCmd := sendKey(modelPaused, runeKey(' '))
	if m.paused || resumeCmd == nil {
		t.Fatalf("expected paused=false and poll batch on resume")
	}
	// Drain resumed in-flight flags by completing stats/audit/lock updates
	sSnap, _ := mc.FetchStats(context.Background(), m.showPassDirect, 500)
	nextResumed, _ := m.Update(statsFetchedMsg{snap: sSnap, includePassDirect: m.showPassDirect})
	m = nextResumed.(Model)
	aRep, _ := mc.FetchAudit(context.Background(), m.auditDays)
	nextResumed, _ = m.Update(auditFetchedMsg{rep: aRep, days: m.auditDays})
	m = nextResumed.(Model)
	lSt, _ := mc.FetchRepairLock(context.Background())
	nextResumed, _ = m.Update(lockFetchedMsg{status: lSt})
	m = nextResumed.(Model)

	// Initially 3 non-pass-direct calls
	if got := len(m.filteredCalls()); got != 3 {
		t.Fatalf("expected 3 calls without pass-direct, got %d", got)
	}

	// Toggle pass-direct with 'p' and apply returned command
	m, cmd := sendKey(m, runeKey('p'))
	if !m.showPassDirect || cmd == nil {
		t.Fatalf("expected showPassDirect=true and fetch cmd")
	}
	next, _ := m.Update(cmd())
	m = next.(Model)
	if got := len(m.filteredCalls()); got != 4 {
		t.Fatalf("expected 4 calls with pass-direct, got %d", got)
	}

	// Stable cursor binding across live stats refresh when a new call arrives at top
	m, _ = sendKey(m, runeKey('j')) // selects index 1 (diff in beta-repo)
	if m.callCursor != 1 || m.selectedCallKey == "" {
		t.Fatalf("expected callCursor=1 and selectedCallKey set")
	}
	newSnap := m.snap
	newSnap.Recent = append([]data.CallEntry{
		{TS: "2026-11-25T16:05:00+01:00", TSShort: "11-25 16:05:00", Provider: "openai", Mode: "run", CmdSlug: "new_cmd", Workspace: "alpha-repo", RawTokens: 500, FilteredTokens: 100, SavedTokens: 400, SavedPct: 80.0},
	}, newSnap.Recent...)
	next, _ = m.Update(statsFetchedMsg{snap: newSnap, includePassDirect: true})
	m = next.(Model)
	if m.callCursor != 2 {
		t.Fatalf("expected stable cursor pinned to shifted index 2, got %d", m.callCursor)
	}
	m.callCursor = 0
	m.syncSelectedCallKey()

	// Backend filter cycling 'b' -> openai -> openrouter -> local -> deepseek -> ""
	m, _ = sendKey(m, runeKey('b'))
	if m.callBackend != "openai" {
		t.Fatalf("expected openai filter first, got %q", m.callBackend)
	}
	m, _ = sendKey(m, runeKey('b'))
	if m.callBackend != "openrouter" || len(m.filteredCalls()) != 2 {
		t.Fatalf("expected openrouter filter with 2 calls, got %s (%d)", m.callBackend, len(m.filteredCalls()))
	}
	// Esc resets filters
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.callBackend != "" || len(m.filteredCalls()) != 5 {
		t.Fatalf("expected filters cleared by Esc, got %d", len(m.filteredCalls()))
	}

	// Incremental search '/' + typing 'beta' + Enter + ModalDetail + Esc
	m, _ = sendKey(m, runeKey('/'))
	for _, r := range "beta" {
		m, _ = sendKey(m, runeKey(r))
	}
	if len(m.filteredCalls()) != 1 {
		t.Fatalf("expected 1 match for 'beta', got %d", len(m.filteredCalls()))
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal != ModalDetail || m.detailEntry == nil || m.detailEntry.Workspace != "beta-repo" {
		t.Fatalf("expected ModalDetail for beta-repo, got %+v", m.detailEntry)
	}
	if !strings.Contains(m.View(), "Call Details") {
		t.Fatalf("expected detail modal rendered")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc}) // clear search

	// Sort cycle 's' and reverse 'S'
	m, _ = sendKey(m, runeKey('s'))
	if m.callSort != SortSaved || m.callSortRev {
		t.Fatalf("expected SortSaved desc, got %v rev=%v", m.callSort, m.callSortRev)
	}
	m, _ = sendKey(m, runeKey('S'))
	if !m.callSortRev {
		t.Fatalf("expected callSortRev=true after 'S'")
	}

	// Split-pane inspector toggle 'i' at width=100
	m, _ = sendKey(m, runeKey('i'))
	if !m.inspectorVisible() || !strings.Contains(m.View(), "Call Inspector") {
		t.Fatalf("expected Split-Pane Inspector visible at width=100 after 'i'")
	}
	m, _ = sendKey(m, runeKey('i'))
	if m.inspectorVisible() {
		t.Fatalf("expected Split-Pane Inspector hidden after second 'i'")
	}

	// Audit tab: window toggle 't', section switching 'l', drill-down Enter on Kostentreiber
	m, _ = sendKey(m, runeKey('3'))
	prevAuditCalls := mc.auditCalls
	m, cmd = sendKey(m, runeKey('t'))
	if m.auditDays != 14 || cmd == nil {
		t.Fatalf("expected auditDays=14 and fetch cmd, got %d", m.auditDays)
	}
	next, _ = m.Update(cmd())
	m = next.(Model)
	if mc.auditCalls != prevAuditCalls+1 {
		t.Fatalf("expected audit refetch on 't'")
	}
	m, _ = sendKey(m, runeKey('l')) // section 1 = TopByCost
	if m.auditSection != 1 {
		t.Fatalf("expected auditSection=1, got %d", m.auditSection)
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTab != TabCalls || m.callMode != "run" || m.callSearch != "go_test" {
		t.Fatalf("expected drill-down from TopByCost to TabCalls run/go_test, got tab=%v mode=%q search=%q", m.activeTab, m.callMode, m.callSearch)
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Audit tab anomaly detail modal
	m, _ = sendKey(m, runeKey('3'))
	m, _ = sendKey(m, runeKey('l')) // section 2 = Anomalies
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal != ModalDetail || m.detailEntry == nil || m.detailEntry.RawTokens != 90000 {
		t.Fatalf("expected anomaly ModalDetail, got %+v", m.detailEntry)
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Workspaces tab: filter 'f', health focus 'h', jump to TabCalls
	m, _ = sendKey(m, runeKey('4'))
	m, _ = sendKey(m, runeKey('f'))
	if m.wsFilter != WsFilterToday || len(m.filteredWorkspaces()) != 1 {
		t.Fatalf("expected WsFilterToday with 1 workspace, got %v (%d)", m.wsFilter, len(m.filteredWorkspaces()))
	}
	m, _ = sendKey(m, runeKey('f'))
	m, _ = sendKey(m, runeKey('f')) // back to WsFilterAll
	m, _ = sendKey(m, runeKey('h')) // focus health
	if !m.wsFocusHealth {
		t.Fatalf("expected wsFocusHealth=true")
	}
	m, _ = sendKey(m, runeKey('h')) // back to workspaces
	m, _ = sendKey(m, runeKey('j')) // select beta-repo
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTab != TabCalls || m.callWs != "beta-repo" {
		t.Fatalf("expected jump to TabCalls filtered by beta-repo, got tab=%v ws=%s", m.activeTab, m.callWs)
	}

	// Confirm cooldown clear modal: c -> n cancels, c -> y executes
	m, _ = sendKey(m, runeKey('c'))
	if m.modal != ModalConfirmCooldown {
		t.Fatalf("expected ModalConfirmCooldown")
	}
	m, _ = sendKey(m, runeKey('n'))
	if m.modal != ModalNone || mc.cooldownCalls != 0 {
		t.Fatalf("expected cancel without calling ClearCooldown")
	}
	m, _ = sendKey(m, runeKey('c'))
	m, cmd = sendKey(m, runeKey('y'))
	next, _ = m.Update(cmd())
	m = next.(Model)
	if mc.cooldownCalls != 1 {
		t.Fatalf("expected 1 ClearCooldown call, got %d", mc.cooldownCalls)
	}

	// Confirm repair cache clear modal: x -> y executes
	m, _ = sendKey(m, runeKey('x'))
	m, cmd = sendKey(m, runeKey('y'))
	next, _ = m.Update(cmd())
	m = next.(Model)
	if mc.clearCacheCall != 1 {
		t.Fatalf("expected 1 ClearRepairCache call, got %d", mc.clearCacheCall)
	}

	// Help & Quit
	m, _ = sendKey(m, runeKey('?'))
	if m.modal != ModalHelp || !strings.Contains(m.View(), "Keybindings") {
		t.Fatalf("expected Help modal")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	_, qCmd := sendKey(m, runeKey('q'))
	if qCmd == nil {
		t.Fatalf("expected quit cmd on 'q'")
	}
	if _, ok := qCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg on 'q'")
	}
	_, cCmd := sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if cCmd == nil {
		t.Fatalf("expected quit cmd on Ctrl+C")
	}
	if _, ok := cCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg on Ctrl+C")
	}
}

func TestResponsiveResizeRendering(t *testing.T) {
	m, _ := newLoadedModel(t)
	sizes := []struct{ w, h int }{
		{50, 14},
		{60, 16},
		{80, 24},
		{100, 30},
		{120, 35},
		{140, 40},
		{200, 50},
	}
	tabs := []Tab{TabOverview, TabCalls, TabAudit, TabWorkspaces}

	for _, sz := range sizes {
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)
		for _, tab := range tabs {
			m.activeTab = tab
			view := m.View()
			if view == "" {
				t.Fatalf("empty view at %dx%d tab %v", sz.w, sz.h, tab)
			}
			if sz.w < 60 {
				if !strings.Contains(view, "Terminal too small") {
					t.Fatalf("expected small terminal notice at %dx%d", sz.w, sz.h)
				}
				continue
			}
			if w := lipgloss.Width(view); w > sz.w {
				t.Fatalf("view width %d exceeds terminal width %d on tab %v:\n%s", w, sz.w, tab, view)
			}
			if h := lipgloss.Height(view); h > sz.h {
				t.Fatalf("view height %d exceeds terminal height %d on tab %v:\n%s", h, sz.h, tab, view)
			}
			if sz.w == 80 && tab == TabCalls {
				if !strings.Contains(view, "TIME▼") || !strings.Contains(view, "COST") || !strings.Contains(view, "q Quit") {
					t.Fatalf("expected sort arrow, COST column, and quit hint visible at 80 cols on TabCalls, got:\n%s", view)
				}
			}
		}
	}

	// Verify all modals fit cleanly at BOTH 60x16 and 80x24, and +$1,465.95 stays untruncated at 60x16
	next, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	m = next.(Model)
	m.activeTab = TabOverview
	m.modal = ModalNone
	if ov60 := m.View(); !strings.Contains(ov60, "+$1,465.95") {
		t.Fatalf("expected +$1,465.95 untruncated on TabOverview at 60x16, got:\n%s", ov60)
	}
	bigCall := data.CallEntry{
		TS: "2026-11-25T16:00:00+01:00", Provider: "openai", Backend: "gpt-6-luna",
		Mode: "run", CmdSlug: "very_long_command_slug_name_example", Workspace: "some-very-long-workspace-repo-name",
		CWD:       "/home/user/projects/very/deep/nested/workspace/directory/structure/here",
		RawTokens: 1234567, FilteredTokens: 12345, SavedTokens: 1222222, SavedPct: 99.0,
		PrestripSavedTokens: 456789, PromptTokens: 777778, CompletionTokens: 12345, ElapsedS: 12.3, Tier: "std/low", CostUSD: 0.1234,
	}
	m.detailEntry = &bigCall
	for _, msz := range []struct{ w, h int }{{60, 16}, {80, 24}} {
		next, _ = m.Update(tea.WindowSizeMsg{Width: msz.w, Height: msz.h})
		m = next.(Model)
		for _, modal := range []ModalKind{ModalHelp, ModalDetail, ModalConfirmCooldown, ModalConfirmRepairCache} {
			m.modal = modal
			mv := m.View()
			if lipgloss.Width(mv) > msz.w || lipgloss.Height(mv) > msz.h {
				t.Fatalf("modal %v clipped at %dx%d (%dx%d):\n%s", modal, msz.w, msz.h, lipgloss.Width(mv), lipgloss.Height(mv), mv)
			}
		}
	}
}

func sendMouse(m Model, x, y int, action tea.MouseAction, btn tea.MouseButton) (Model, tea.Cmd) {
	next, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Action: action, Button: btn})
	return next.(Model), cmd
}

func TestMouseSupportAndToggle(t *testing.T) {
	m, _ := newLoadedModel(t)
	if !m.mouseEnabled {
		t.Fatal("expected mouseEnabled=true by default")
	}
	lay := m.computeLayout()

	// Switch to TabCalls
	m, _ = sendKey(m, runeKey('2'))
	lay = m.computeLayout()

	// Click column header 'KOSTEN' to sort by Cost, click again to reverse
	var costX int
	for _, ch := range lay.callsColHits {
		if CallSort(ch.sortKey) == SortCost {
			costX = ch.startX + 1
			break
		}
	}
	if costX == 0 {
		t.Fatalf("expected SortCost column hit at width=100")
	}
	m, _ = sendMouse(m, costX, lay.callsHeaderY, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.callSort != SortCost || m.callSortRev {
		t.Fatalf("expected SortCost desc after header click, got %v rev=%v", m.callSort, m.callSortRev)
	}
	m, _ = sendMouse(m, costX, lay.callsHeaderY, tea.MouseActionPress, tea.MouseButtonLeft)
	if !m.callSortRev {
		t.Fatalf("expected SortCost asc after second header click")
	}
	// Reset to SortTime
	m.callSort = SortTime
	m.callSortRev = false

	// Wheel down/up scrolls calls cursor
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.callCursor != 1 {
		t.Fatalf("expected wheel down to move callCursor to 1, got %d", m.callCursor)
	}
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelUp)
	if m.callCursor != 0 {
		t.Fatalf("expected wheel up to move callCursor to 0, got %d", m.callCursor)
	}

	// Left click on row 1 selects it; second click opens ModalDetail; right click closes it
	row1Y := lay.callsRowsRect.y + 1
	m, _ = sendMouse(m, 5, row1Y, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.callCursor != 1 || m.modal != ModalNone {
		t.Fatalf("expected first row click to select idx 1, got cursor=%d modal=%v", m.callCursor, m.modal)
	}
	m, _ = sendMouse(m, 5, row1Y, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalDetail {
		t.Fatalf("expected second click on selected row to open ModalDetail, got %v", m.modal)
	}
	m, _ = sendMouse(m, 5, row1Y, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.callCursor != 1 {
		t.Fatalf("expected wheel absorbed while modal open, got %d", m.callCursor)
	}
	m, _ = sendMouse(m, 5, row1Y, tea.MouseActionPress, tea.MouseButtonRight)
	if m.modal != ModalNone {
		t.Fatalf("expected right click to close ModalDetail, got %v", m.modal)
	}

	// Click on TabAudit pill, then click sub-section chip 1 ('Kostentreiber') & [t] window chip
	tLay := m.tabBarLayout()
	m, _ = sendMouse(m, tLay.tabs[2].startX+1, lay.tabY, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.activeTab != TabAudit {
		t.Fatalf("expected click on tab 3 to switch to TabAudit, got %v", m.activeTab)
	}
	lay = m.computeLayout()
	aLay := m.auditBarLayout()
	m, _ = sendMouse(m, aLay.secs[1].startX+1, lay.auditBarY, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.auditSection != 1 {
		t.Fatalf("expected click on Kostentreiber chip to set auditSection=1, got %d", m.auditSection)
	}
	m, audCmd := sendMouse(m, aLay.winStartX+1, lay.auditBarY, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.auditDays != 14 || audCmd == nil {
		t.Fatalf("expected click on [t] audit window chip to switch to 14d with fetch cmd, got days=%d cmd=%v", m.auditDays, audCmd)
	}
	nextAud, _ := m.Update(audCmd())
	m = nextAud.(Model)

	// Test manualBalanceReq flag drives success toast on 'r'
	m, balCmd := sendKey(m, runeKey('r'))
	if !m.manualBalanceReq || balCmd == nil {
		t.Fatalf("expected manualBalanceReq=true and balance cmd on 'r'")
	}
	nextBal, _ := m.Update(balCmd())
	m = nextBal.(Model)
	if m.manualBalanceReq || !strings.Contains(m.toastText, "updated") {
		t.Fatalf("expected manualBalanceReq cleared and success toast shown, got req=%v toast=%q", m.manualBalanceReq, m.toastText)
	}

	// Click on TabWorkspaces pill in dynamic tab bar (y=lay.tabY)
	tLay = m.tabBarLayout()
	m, _ = sendMouse(m, tLay.tabs[3].startX+1, lay.tabY, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.activeTab != TabWorkspaces {
		t.Fatalf("expected click on tab 4 to switch to TabWorkspaces, got %v", m.activeTab)
	}

	// Wheel down in TabWorkspaces, then click row 1 twice to jump to TabCalls filtered by workspace
	lay = m.computeLayout()
	m, _ = sendMouse(m, lay.wsRowsRect.x+2, lay.wsRowsRect.y, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.wsCursor != 1 {
		t.Fatalf("expected wheel down in TabWorkspaces to move wsCursor to 1, got %d", m.wsCursor)
	}
	m, _ = sendMouse(m, lay.wsRowsRect.x+2, lay.wsRowsRect.y, tea.MouseActionPress, tea.MouseButtonWheelUp)
	wsRow1Y := lay.wsRowsRect.y + 1
	m, _ = sendMouse(m, lay.wsRowsRect.x+2, wsRow1Y, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.wsCursor != 1 || m.activeTab != TabWorkspaces {
		t.Fatalf("expected first click on ws row 1 to select it, got cursor=%d tab=%v", m.wsCursor, m.activeTab)
	}
	expectedWs := m.filteredWorkspaces()[1].Name
	m, _ = sendMouse(m, lay.wsRowsRect.x+2, wsRow1Y, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.activeTab != TabCalls || m.callWs != expectedWs {
		t.Fatalf("expected second click on ws row 1 to jump to TabCalls filtered by %q, got tab=%v ws=%q", expectedWs, m.activeTab, m.callWs)
	}

	// Toggle mouse OFF with 'm'
	m, offCmd := sendKey(m, runeKey('m'))
	if m.mouseEnabled || offCmd == nil {
		t.Fatalf("expected mouseEnabled=false and DisableMouse cmd")
	}
	prevCursor := m.callCursor
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.callCursor != prevCursor {
		t.Fatalf("expected mouse events ignored when mouseEnabled=false")
	}
	m, onCmd := sendKey(m, runeKey('m'))
	if !m.mouseEnabled || onCmd == nil {
		t.Fatalf("expected mouseEnabled=true and EnableMouseCellMotion cmd")
	}
}

func TestHelpModalContentAndScrolling(t *testing.T) {
	m, _ := newLoadedModel(t)

	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 48})
	m = next.(Model)
	m, _ = sendKey(m, runeKey('?'))
	if m.modal != ModalHelp {
		t.Fatalf("expected ModalHelp, got %v", m.modal)
	}
	if m.helpMaxScroll() != 0 {
		t.Fatalf("expected helpMaxScroll() == 0 at 120x48, got %d", m.helpMaxScroll())
	}
	largeView := m.View()
	if lipgloss.Width(largeView) > 120 || lipgloss.Height(largeView) > 48 {
		t.Fatalf("help modal exceeded 120x48: %dx%d", lipgloss.Width(largeView), lipgloss.Height(largeView))
	}
	for _, needle := range []string{
		"≈ Net",
		"Pipeline bar",
		"Sparklines",
		"cmd_slug",
		"cache-hit",
		"pass-strip",
		"pass-direct",
		"Space / R",
		"Keybindings",
	} {
		if !strings.Contains(largeView, needle) {
			t.Fatalf("expected help modal to explain %q, got:\n%s", needle, largeView)
		}
	}

	for _, sz := range []struct{ w, h int }{{80, 24}, {60, 16}} {
		next, _ = m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)
		m, _ = sendKey(m, runeKey('g'))
		if m.helpScroll != 0 {
			t.Fatalf("expected helpScroll=0 after 'g' at %dx%d, got %d", sz.w, sz.h, m.helpScroll)
		}
		if m.helpMaxScroll() <= 0 {
			t.Fatalf("expected scrollable help at %dx%d", sz.w, sz.h)
		}
		v := m.View()
		if lipgloss.Width(v) > sz.w || lipgloss.Height(v) > sz.h {
			t.Fatalf("help modal clipped at %dx%d: %dx%d", sz.w, sz.h, lipgloss.Width(v), lipgloss.Height(v))
		}
		if !strings.Contains(v, "1–") {
			t.Fatalf("expected scroll range indicator at %dx%d, got:\n%s", sz.w, sz.h, v)
		}
		m, _ = sendKey(m, runeKey('j'))
		if m.helpScroll != 1 {
			t.Fatalf("expected helpScroll=1 after 'j', got %d", m.helpScroll)
		}
		m, _ = sendKey(m, runeKey('k'))
		if m.helpScroll != 0 {
			t.Fatalf("expected helpScroll=0 after 'k', got %d", m.helpScroll)
		}
		m, _ = sendKey(m, runeKey('G'))
		if m.helpScroll != m.helpMaxScroll() {
			t.Fatalf("expected helpScroll == max (%d) after 'G', got %d", m.helpMaxScroll(), m.helpScroll)
		}
		bottomView := m.View()
		if !strings.Contains(bottomView, "Open/close help") {
			t.Fatalf("expected last help item visible after 'G' at %dx%d, got:\n%s", sz.w, sz.h, bottomView)
		}
	}

	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal != ModalNone || m.helpScroll != 0 {
		t.Fatalf("expected modal closed and helpScroll reset on Esc")
	}
}

func TestTableFullWidthExpansion(t *testing.T) {
	// 1. callsColsSpec fills full available width across sizes and inspector/scrollbar modes
	widths := []int{56, 68, 74, 80, 96, 114, 124, 136, 160, 184, 220}
	for _, iw := range widths {
		for _, insp := range []bool{false, true} {
			for _, hasScroll := range []bool{false, true} {
				cols := callsColsSpec(iw, insp, hasScroll)
				if cols.contentMax >= 53 && cols.totalWidth() != cols.contentMax {
					t.Fatalf("callsColsSpec(%d, insp=%v, scroll=%v): totalWidth()=%d != contentMax=%d (%+v)",
						iw, insp, hasScroll, cols.totalWidth(), cols.contentMax, cols)
				}
			}
		}
	}
	wideCols := callsColsSpec(184, false, false)
	if wideCols.slugW < 40 || wideCols.wsW < 40 || wideCols.tierW < 12 {
		t.Fatalf("expected wide callsColsSpec(184) to expand slugW/wsW/tierW, got slugW=%d wsW=%d tierW=%d",
			wideCols.slugW, wideCols.wsW, wideCols.tierW)
	}

	// 2. Render TabOverview & TabCalls at 188x40 with long slugs/workspaces/tiers untruncated
	m, _ := newLoadedModel(t)
	m.showPassDirect = true
	m.snap.Recent = append([]data.CallEntry{
		{
			TS: "2026-12-10T01:24:15+01:00", TSShort: "12-10 01:24:15",
			Provider: "openai", Backend: "gpt-6-luna", Mode: "run", CmdSlug: "run-contract-tests_sh",
			Workspace: "example-firmware-repo", RawTokens: 2540, FilteredTokens: 151,
			SavedTokens: 2390, SavedPct: 94.1, ElapsedS: 1.7, Tier: "std/none", CostUSD: 0.0003,
		},
		{
			TS: "2026-12-10T01:20:00+01:00", TSShort: "12-10 01:20:00",
			Provider: "local", Backend: "ctx (local)", Mode: "map",
			Workspace: "issue185_implementation", RawTokens: 72000, FilteredTokens: 4040,
			SavedTokens: 67960, SavedPct: 94.4, ElapsedS: 0.0, Tier: "map (0-API)", CostUSD: 0.0,
		},
		{
			TS: "2026-12-10T01:15:00+01:00", TSShort: "12-10 01:15:00",
			Provider: "local", Backend: "ctx (local)", Mode: "run", CmdSlug: "echo",
			Workspace: "alpha-repo", RawTokens: 100, FilteredTokens: 100,
			SavedTokens: 0, SavedPct: 0.0, ElapsedS: 0.1, Tier: "pass-direct", CostUSD: 0.0,
		},
	}, m.snap.Recent...)

	next, _ := m.Update(tea.WindowSizeMsg{Width: 188, Height: 40})
	m = next.(Model)

	needles := []string{
		"run:run-contract-tests_sh",
		"example-firmware-repo",
		"issue185_implementation",
		"map (0-API)",
		"pass-direct",
	}

	m.activeTab = TabOverview
	ovWide := m.View()
	if lipgloss.Width(ovWide) > 188 || lipgloss.Height(ovWide) > 40 {
		t.Fatalf("TabOverview exceeded 188x40: %dx%d", lipgloss.Width(ovWide), lipgloss.Height(ovWide))
	}
	for _, needle := range needles {
		if !strings.Contains(ovWide, needle) {
			t.Fatalf("expected %q untruncated in TabOverview at 188x40, got:\n%s", needle, ovWide)
		}
	}

	m.activeTab = TabCalls
	m.inspectorPref = -1
	callsNoInsp := m.View()
	if lipgloss.Width(callsNoInsp) > 188 || lipgloss.Height(callsNoInsp) > 40 {
		t.Fatalf("TabCalls (no insp) exceeded 188x40: %dx%d", lipgloss.Width(callsNoInsp), lipgloss.Height(callsNoInsp))
	}
	for _, needle := range needles {
		if !strings.Contains(callsNoInsp, needle) {
			t.Fatalf("expected %q untruncated in TabCalls (no insp) at 188x40, got:\n%s", needle, callsNoInsp)
		}
	}

	m.inspectorPref = 1
	callsWithInsp := m.View()
	if lipgloss.Width(callsWithInsp) > 188 || lipgloss.Height(callsWithInsp) > 40 {
		t.Fatalf("TabCalls (with insp) exceeded 188x40: %dx%d", lipgloss.Width(callsWithInsp), lipgloss.Height(callsWithInsp))
	}

	// 3. Backend Comparison renders dedicated BACKEND & MODEL columns untruncated at 100x30, 120x35, and 188x40
	m.activeTab = TabOverview
	for _, sz := range []struct{ w, h int }{{100, 30}, {120, 35}, {188, 40}} {
		next, _ = m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)
		ov := m.View()
		for _, label := range []string{"BACKEND", "MODEL", "openai", "gpt-6-luna", "openrouter", "deepseek-v4.1-flash-1017", "local", "prestrip/map"} {
			if !strings.Contains(ov, label) {
				t.Fatalf("expected %q untruncated in Backend Comparison at %dx%d, got:\n%s", label, sz.w, sz.h, ov)
			}
		}
	}
	// Ultra-narrow 60x16 omits MODELL cleanly and keeps backend + NetDirect untruncated
	next, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	m = next.(Model)
	ov60 := m.View()
	for _, label := range []string{"openrouter", "+$1,465.95"} {
		if !strings.Contains(ov60, label) {
			t.Fatalf("expected %q untruncated in Backend-Vergleich at 60x16, got:\n%s", label, ov60)
		}
	}

	// 4. TabWorkspaces at 120x35 and 188x40 renders +$1,465.95 untruncated
	m.activeTab = TabWorkspaces
	for _, sz := range []struct{ w, h int }{{120, 35}, {188, 40}} {
		next, _ = m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)
		wsView := m.View()
		if lipgloss.Width(wsView) > sz.w || lipgloss.Height(wsView) > sz.h {
			t.Fatalf("TabWorkspaces exceeded %dx%d: %dx%d", sz.w, sz.h, lipgloss.Width(wsView), lipgloss.Height(wsView))
		}
		if !strings.Contains(wsView, "+$1,465.95") {
			t.Fatalf("expected +$1,465.95 untruncated in TabWorkspaces at %dx%d, got:\n%s", sz.w, sz.h, wsView)
		}
	}

	// 5. Clicking every sortable column header in wide TabCalls (200x40, inspector off) sorts accordingly
	next, _ = m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	m = next.(Model)
	m.activeTab = TabCalls
	m.inspectorPref = -1
	lay := m.computeLayout()
	expectedSorts := map[CallSort]bool{
		SortTime:      false,
		SortWorkspace: false,
		SortSaved:     false,
		SortDuration:  false,
		SortCost:      false,
		SortRaw:       false,
	}
	for _, ch := range lay.callsColHits {
		cs := CallSort(ch.sortKey)
		if _, ok := expectedSorts[cs]; ok {
			expectedSorts[cs] = true
			m, _ = sendMouse(m, ch.startX+1, lay.callsHeaderY, tea.MouseActionPress, tea.MouseButtonLeft)
			if m.callSort != cs {
				t.Fatalf("expected click at x=%d (col %v) to set callSort=%v, got %v", ch.startX+1, cs, cs, m.callSort)
			}
		}
	}
	for cs, seen := range expectedSorts {
		if !seen {
			t.Fatalf("expected sortable column hit for %v at 200x40", cs)
		}
	}
}

func TestWindowResizeClearsScreenAndSettles(t *testing.T) {
	mc := &mockClient{
		snap: data.Snapshot{
			Recent: []data.CallEntry{
				{TS: "2026-12-10T01:24:15+01:00", TSShort: "12-10 01:24:15", Provider: "openai", Backend: "gpt-6-luna", Mode: "run", CmdSlug: "go_test", Workspace: "alpha-repo", RawTokens: 5000, FilteredTokens: 500, SavedTokens: 4500, SavedPct: 90.0, ElapsedS: 1.5, Tier: "std/none", CostUSD: 0.002},
			},
			Workspaces: []data.WorkspaceStat{
				{Name: "alpha-repo", Calls: 8, TodayCalls: 3, SavedDirect: 9000, PctDirect: 90.0, CostSum: 0.01, NetDirect: 12.34},
			},
		},
	}
	m := NewModel(mc, Config{Interval: 2 * time.Second, Limit: 500})

	// Initial sizing (0x0 -> 100x30) should not emit ClearScreen/settle
	next, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)
	if m.width != 100 || m.height != 30 {
		t.Fatalf("expected 100x30, got %dx%d", m.width, m.height)
	}
	if cmd != nil {
		t.Fatalf("expected nil cmd on initial WindowSizeMsg, got non-nil")
	}

	// Subsequent resize clears screen and schedules settle seq=1
	next, cmd = m.Update(tea.WindowSizeMsg{Width: 168, Height: 40})
	m = next.(Model)
	if m.resizeSeq != 1 || cmd == nil {
		t.Fatalf("expected resizeSeq=1 and non-nil cmd on resize, got seq=%d cmd=%v", m.resizeSeq, cmd)
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("expected tea.BatchMsg of 2 cmds on resize, got %T (%d)", batch, len(batch))
	}
	if batch[0] == nil || batch[0]() != tea.ClearScreen() {
		t.Fatalf("expected first batch cmd on resize to be tea.ClearScreen")
	}

	// Duplicate WindowSizeMsg with identical dimensions terminates without scheduling another settle
	next, cmd = m.Update(tea.WindowSizeMsg{Width: 168, Height: 40})
	m = next.(Model)
	if m.resizeSeq != 1 || cmd != nil {
		t.Fatalf("expected unchanged resizeSeq=1 and nil cmd on duplicate size, got seq=%d cmd=%v", m.resizeSeq, cmd)
	}

	// Second resize increments resizeSeq to 2
	next, _ = m.Update(tea.WindowSizeMsg{Width: 190, Height: 18})
	m = next.(Model)
	if m.resizeSeq != 2 {
		t.Fatalf("expected resizeSeq=2, got %d", m.resizeSeq)
	}

	// Stale settle msg is ignored
	next, cmd = m.Update(resizeSettleMsg{seq: 1})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("expected stale resizeSettleMsg to return nil cmd")
	}

	// Current settle msg queries WindowSize and clears screen
	next, cmd = m.Update(resizeSettleMsg{seq: 2})
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected non-nil cmd for current resizeSettleMsg")
	}
	settleBatch, ok := cmd().(tea.BatchMsg)
	if !ok || len(settleBatch) != 2 {
		t.Fatalf("expected tea.BatchMsg(2) on settle, got %T", settleBatch)
	}
	wantWin := tea.WindowSize()()
	wantClr := tea.ClearScreen()
	var gotWin, gotClr bool
	for _, c := range settleBatch {
		if c == nil {
			continue
		}
		msg := c()
		if msg == wantWin {
			gotWin = true
		}
		if msg == wantClr {
			gotClr = true
		}
	}
	if !gotWin || !gotClr {
		t.Fatalf("expected settle batch to contain WindowSize (%v) and ClearScreen (%v)", gotWin, gotClr)
	}

	// Ctrl+L also triggers WindowSize + ClearScreen
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected non-nil cmd on Ctrl+L")
	}
	ctrlBatch, ok := cmd().(tea.BatchMsg)
	if !ok || len(ctrlBatch) != 2 {
		t.Fatalf("expected tea.BatchMsg(2) on Ctrl+L, got %T", ctrlBatch)
	}
	gotWin, gotClr = false, false
	for _, c := range ctrlBatch {
		if c == nil {
			continue
		}
		msg := c()
		if msg == wantWin {
			gotWin = true
		}
		if msg == wantClr {
			gotClr = true
		}
	}
	if !gotWin || !gotClr {
		t.Fatalf("expected Ctrl+L batch to contain WindowSize (%v) and ClearScreen (%v)", gotWin, gotClr)
	}

	// Per-line width & height invariant across resize transitions on all tabs
	loaded, _ := newLoadedModel(t)
	sizes := []struct{ w, h int }{
		{190, 18},
		{168, 40},
		{171, 40},
		{80, 24},
		{60, 16},
	}
	tabs := []Tab{TabOverview, TabCalls, TabAudit, TabWorkspaces}
	for _, sz := range sizes {
		next, _ = loaded.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		loaded = next.(Model)
		for _, tab := range tabs {
			loaded.activeTab = tab
			view := loaded.View()
			lines := strings.Split(view, "\n")
			if len(lines) != sz.h {
				t.Fatalf("expected %d lines at %dx%d tab %v, got %d", sz.h, sz.w, sz.h, tab, len(lines))
			}
			for i, l := range lines {
				if lw := ansi.StringWidth(l); lw > sz.w {
					t.Fatalf("line %d width %d exceeds %d at %dx%d tab %v: %q", i, lw, sz.w, sz.w, sz.h, tab, l)
				}
			}
		}
	}
}

func TestModalMouseClickDismiss(t *testing.T) {
	m, mc := newLoadedModel(t)

	// Switch to TabCalls and select row 1, then open ModalDetail via click
	m, _ = sendKey(m, runeKey('2'))
	lay := m.computeLayout()
	tLay := m.tabBarLayout()
	row1Y := lay.callsRowsRect.y + 1

	m, _ = sendMouse(m, 5, row1Y, tea.MouseActionPress, tea.MouseButtonLeft)
	m, _ = sendMouse(m, 5, row1Y, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalDetail || m.detailEntry == nil || !m.detailNavigable {
		t.Fatalf("expected ModalDetail opened, got modal=%v entry=%v nav=%v", m.modal, m.detailEntry, m.detailNavigable)
	}
	if !strings.Contains(m.View(), "Esc/Enter/q/Click") {
		t.Fatalf("expected detail modal footer to advertise Click when mouseEnabled=true, got:\n%s", m.View())
	}

	// Release and motion events must NOT close ModalDetail
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionRelease, tea.MouseButtonLeft)
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionMotion, tea.MouseButtonLeft)
	if m.modal != ModalDetail {
		t.Fatalf("expected release/motion not to close ModalDetail, got %v", m.modal)
	}

	// Middle click must NOT close ModalDetail
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionPress, tea.MouseButtonMiddle)
	if m.modal != ModalDetail {
		t.Fatalf("expected middle click not to close ModalDetail, got %v", m.modal)
	}

	// Left-click inside centered dialog closes ModalDetail without changing activeTab or callCursor
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalNone || m.detailEntry != nil || m.detailNavigable {
		t.Fatalf("expected inside left-click to close and reset ModalDetail, got modal=%v entry=%v nav=%v", m.modal, m.detailEntry, m.detailNavigable)
	}
	if m.activeTab != TabCalls || m.callCursor != 1 {
		t.Fatalf("expected activeTab=TabCalls and callCursor=1 preserved, got tab=%v cursor=%d", m.activeTab, m.callCursor)
	}

	// Re-open ModalDetail and left-click outside at (0,0) -> closes without click-through
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal != ModalDetail {
		t.Fatalf("expected ModalDetail re-opened via Enter")
	}
	m, _ = sendMouse(m, 0, 0, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalNone || m.detailEntry != nil || m.detailNavigable || m.activeTab != TabCalls || m.callCursor != 1 {
		t.Fatalf("expected outside (0,0) left-click to close ModalDetail without side effects, got modal=%v tab=%v cursor=%d", m.modal, m.activeTab, m.callCursor)
	}

	// Re-open ModalDetail and left-click outside on another tab pill -> closes without switching tab
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal != ModalDetail {
		t.Fatalf("expected ModalDetail re-opened via Enter")
	}
	m, _ = sendMouse(m, tLay.tabs[2].startX+1, lay.tabY, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalNone || m.detailEntry != nil || m.detailNavigable || m.activeTab != TabCalls {
		t.Fatalf("expected click on tab pill while ModalDetail open to close modal without switching tab, got modal=%v tab=%v", m.modal, m.activeTab)
	}

	// ModalHelp: open via '?', scroll down, left-click inside closes and resets helpScroll
	m, _ = sendKey(m, runeKey('?'))
	if m.modal != ModalHelp {
		t.Fatalf("expected ModalHelp")
	}
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.helpScroll <= 0 {
		t.Fatalf("expected helpScroll > 0 after wheel down, got %d", m.helpScroll)
	}
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalNone || m.helpScroll != 0 {
		t.Fatalf("expected inside left-click to close ModalHelp and reset helpScroll, got modal=%v scroll=%d", m.modal, m.helpScroll)
	}

	// ModalHelp: re-open, scroll down, left-click outside on tab 4 pill -> closes, resets helpScroll, no tab switch
	m, _ = sendKey(m, runeKey('?'))
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.helpScroll <= 0 {
		t.Fatalf("expected helpScroll > 0 after wheel down, got %d", m.helpScroll)
	}
	m, _ = sendMouse(m, tLay.tabs[3].startX+1, lay.tabY, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalNone || m.helpScroll != 0 || m.activeTab != TabCalls {
		t.Fatalf("expected outside tab-pill click to close ModalHelp and reset helpScroll without switching tab, got modal=%v scroll=%d tab=%v", m.modal, m.helpScroll, m.activeTab)
	}

	// Confirmation modals must NOT dismiss on left/right click (inside or outside)
	m, _ = sendKey(m, runeKey('c'))
	if m.modal != ModalConfirmCooldown {
		t.Fatalf("expected ModalConfirmCooldown, got %v", m.modal)
	}
	for _, click := range []struct {
		x, y int
		btn  tea.MouseButton
	}{
		{m.width / 2, m.height / 2, tea.MouseButtonLeft},
		{0, 0, tea.MouseButtonLeft},
		{m.width / 2, m.height / 2, tea.MouseButtonRight},
	} {
		m, _ = sendMouse(m, click.x, click.y, tea.MouseActionPress, click.btn)
		if m.modal != ModalConfirmCooldown || mc.cooldownCalls != 0 {
			t.Fatalf("expected ModalConfirmCooldown to ignore mouse click (%d,%d btn=%v), got modal=%v calls=%d", click.x, click.y, click.btn, m.modal, mc.cooldownCalls)
		}
	}
	m, _ = sendKey(m, runeKey('n'))

	m, _ = sendKey(m, runeKey('x'))
	if m.modal != ModalConfirmRepairCache {
		t.Fatalf("expected ModalConfirmRepairCache, got %v", m.modal)
	}
	for _, click := range []struct {
		x, y int
		btn  tea.MouseButton
	}{
		{m.width / 2, m.height / 2, tea.MouseButtonLeft},
		{0, 0, tea.MouseButtonLeft},
		{m.width / 2, m.height / 2, tea.MouseButtonRight},
	} {
		m, _ = sendMouse(m, click.x, click.y, tea.MouseActionPress, click.btn)
		if m.modal != ModalConfirmRepairCache || mc.clearCacheCall != 0 {
			t.Fatalf("expected ModalConfirmRepairCache to ignore mouse click (%d,%d btn=%v), got modal=%v calls=%d", click.x, click.y, click.btn, m.modal, mc.clearCacheCall)
		}
	}
	m, _ = sendKey(m, runeKey('n'))

	// With mouse disabled ('m'), ModalDetail hides Klick hint and ignores mouse clicks
	m, _ = sendKey(m, runeKey('m'))
	if m.mouseEnabled {
		t.Fatalf("expected mouseEnabled=false")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal != ModalDetail {
		t.Fatalf("expected ModalDetail opened via Enter with mouse disabled")
	}
	if strings.Contains(m.View(), "Esc/Enter/q/Klick") {
		t.Fatalf("expected Klick hint omitted when mouseEnabled=false, got:\n%s", m.View())
	}
	m, _ = sendMouse(m, m.width/2, m.height/2, tea.MouseActionPress, tea.MouseButtonLeft)
	m, _ = sendMouse(m, 0, 0, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalDetail {
		t.Fatalf("expected clicks ignored when mouseEnabled=false, got %v", m.modal)
	}
}

func TestOpenRouterBalanceModesAndLegacyDeepSeekRendering(t *testing.T) {
	m, _ := newLoadedModel(t)

	// 1. key_usage (Total == nil) renders OR $.../d in header and OR-Usage in Health panel without Bal Err
	day := "0.08"
	totUsed := "3.42"
	next, _ := m.Update(balanceFetchedMsg{bal: data.Balance{
		OK: true, Mode: "key_usage", Currency: "USD", Total: nil, UsageDaily: &day, Usage: &totUsed,
	}})
	m = next.(Model)
	m.activeTab = TabWorkspaces
	view := m.View()
	if strings.Contains(view, "Bal Err") {
		t.Fatalf("expected no Bal Err for key_usage mode, got:\n%s", view)
	}
	if !strings.Contains(view, "OR $0.08/d") || !strings.Contains(view, "OR-Usage") || !strings.Contains(view, "no limit") {
		t.Fatalf("expected OR $0.08/d badge and OR-Usage health line, got:\n%s", view)
	}

	// 2. credits mode renders Bal $... and OR-Credits in Health panel
	rem := "18.50"
	lim := "25.00"
	used := "6.50"
	next, _ = m.Update(balanceFetchedMsg{bal: data.Balance{
		OK: true, Mode: "credits", Currency: "USD", Total: &rem, Limit: &lim, Usage: &used,
	}})
	m = next.(Model)
	view = m.View()
	if !strings.Contains(view, "Bal $18.50") || !strings.Contains(view, "OR-Credits") {
		t.Fatalf("expected Bal $18.50 and OR-Credits in health panel, got:\n%s", view)
	}

	// 3. Legacy deepseek entry renders in TabCalls without breaking TabOverview 4-row table
	snap := m.snap
	snap.Recent = append(snap.Recent, data.CallEntry{
		TS: "2026-11-24T12:00:00+01:00", TSShort: "11-24 12:00:00",
		Provider: "deepseek", Backend: "deepseek-flash", Mode: "run",
		Workspace: "legacy-repo", RawTokens: 2000, FilteredTokens: 200, SavedTokens: 1800, SavedPct: 90.0,
		Tier: "Off-Peak", CostUSD: 0.002,
	})
	next, _ = m.Update(statsFetchedMsg{snap: snap, includePassDirect: false})
	m = next.(Model)
	m.activeTab = TabOverview
	ov := m.View()
	if strings.Contains(ov, "deepseek (flash)") {
		t.Fatalf("did not expect separate deepseek row in Overview, got:\n%s", ov)
	}
	m.activeTab = TabCalls
	callsView := m.View()
	if !strings.Contains(callsView, "legacy-re") {
		t.Fatalf("expected legacy deepseek call visible in TabCalls, got:\n%s", callsView)
	}
}

func TestComprehensiveDisplayLayoutAndAuditFixes(t *testing.T) {
	st := NewStyles()

	// 1. RenderTitledBox & PadOrTruncateANSI sanitize embedded newlines/tabs and preserve right border corner
	box := RenderTitledBox(
		st.Accent.Render("Sehr langer Titel für ein schmales Panel"),
		st.Muted.Render("Rechter Titel"),
		[]string{"Zeile1\nUmbruch\tTab", "Zeile2\r\nCR"},
		30, 5, true, st,
	)
	if lipgloss.Width(box) != 30 || lipgloss.Height(box) != 5 {
		t.Fatalf("expected sanitized RenderTitledBox exact 30x5, got %dx%d\n%s", lipgloss.Width(box), lipgloss.Height(box), box)
	}
	firstLine := strings.Split(box, "\n")[0]
	if !strings.HasSuffix(ansi.Strip(firstLine), "╮") {
		t.Fatalf("expected top border to keep closing ╮, got %q", ansi.Strip(firstLine))
	}

	m, _ := newLoadedModel(t)

	// 2. Header Row 1 shows full OR model when healthy at 120 cols (and at 140 even with 3 alert badges),
	// while preserving Bal and alert badges at 60x16 and 120x35.
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	m = next.(Model)
	v120Alerts := m.View()
	for _, badge := range []string{"Bal $20.18", "Spool 1", "CD OR 15m", "Lock-Cache!"} {
		if !strings.Contains(v120Alerts, badge) {
			t.Fatalf("expected alert/balance badge %q preserved at 120 cols, got:\n%s", badge, v120Alerts)
		}
	}
	next, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m = next.(Model)
	if v140 := m.View(); !strings.Contains(v140, "OR·deepseek-v4.1-flash-1017") {
		t.Fatalf("expected full OR model badge in header at 140 cols even with 3 alerts, got:\n%s", v140)
	}

	mHealthy, _ := newLoadedModel(t)
	mHealthy.snap.Spool.Pending = 0
	mHealthy.snap.Providers.OpenRouter.Cooldown = nil
	mHealthy.lockStatus.UnfixableCacheActive = false
	next, _ = mHealthy.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	mHealthy = next.(Model)
	if v120 := mHealthy.View(); !strings.Contains(v120, "OR·deepseek-v4.1-flash-1017") {
		t.Fatalf("expected full OR model badge in healthy header at 120 cols, got:\n%s", v120)
	}
	next, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	m = next.(Model)
	v60 := m.View()
	for _, needle := range []string{"Bal $20.18", "≈N:+$0.0285", "? Help", "q Quit"} {
		if !strings.Contains(v60, needle) {
			t.Fatalf("expected %q preserved at 60x16, got:\n%s", needle, v60)
		}
	}

	// 3. Footer always preserves "? Help" and "q Quit" across widths and tabs
	for _, sz := range []struct{ w, h int }{{60, 16}, {80, 24}, {105, 30}, {120, 35}, {140, 40}, {188, 45}} {
		next, _ = m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(Model)
		for _, tab := range []Tab{TabOverview, TabCalls, TabAudit, TabWorkspaces} {
			m.activeTab = tab
			v := m.View()
			if !strings.Contains(v, "? Help") || !strings.Contains(v, "q Quit") {
				t.Fatalf("expected '? Help' and 'q Quit' in footer at %dx%d tab %v, got:\n%s", sz.w, sz.h, tab, v)
			}
		}
	}

	// 4. TabAudit loading state never claims "Keine 24h-Anomalien", formats RFC3339 tee ModTime, keeps nav chips at 60x16
	mLoading := NewModel(&mockClient{snap: sampleSnapshot()}, Config{Interval: 2 * time.Second, Limit: 50})
	next, _ = mLoading.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	mLoading = next.(Model)
	mLoading.activeTab = TabAudit
	loadingView := mLoading.View()
	if strings.Contains(loadingView, "No 24h anomalies") {
		t.Fatalf("expected loading state not to falsely report zero anomalies:\n%s", loadingView)
	}
	if !strings.Contains(loadingView, "Loading audit data") {
		t.Fatalf("expected explicit loading indicator in TabAudit:\n%s", loadingView)
	}

	m.activeTab = TabAudit
	m.audit.TeeFiles = []data.AuditTeeFile{
		{Path: "/tmp/tee/run_test.log", Name: "run_test.log", SizeBytes: 24576, ModTime: "2026-12-10T15:40:12+01:00"},
	}
	next, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m = next.(Model)
	aud140 := m.View()
	if !strings.Contains(aud140, "12-10 15:40") {
		t.Fatalf("expected RFC3339 tee ModTime formatted as '12-10 15:40', got:\n%s", aud140)
	}
	next, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	m = next.(Model)
	aud60 := m.View()
	for _, chip := range []string{"Hist", "Cost", "Anom", "Tee"} {
		if !strings.Contains(aud60, chip) {
			t.Fatalf("expected audit chip %q visible at 60x16, got:\n%s", chip, aud60)
		}
	}

	// 5. TabWorkspaces Health wraps cleanly at 120x35 (no truncated [r]/[d]/[x]) & mouse wheel over wsPanel scrolls workspaces
	next, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	m = next.(Model)
	m.activeTab = TabWorkspaces
	ws120 := m.View()
	for _, needle := range []string{"[r]", "[d]", "[x]", "OpenRouter active"} {
		if !strings.Contains(ws120, needle) {
			t.Fatalf("expected %q visible in Health panel at 120x35, got:\n%s", needle, ws120)
		}
	}
	m.wsFocusHealth = true
	m.wsCursor = 0
	lay := m.computeLayout()
	m, _ = sendMouse(m, lay.wsRowsRect.x+2, lay.wsRowsRect.y, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.wsFocusHealth || m.wsCursor != 1 {
		t.Fatalf("expected wheel over wsPanelRect to switch focus and scroll wsCursor to 1, got focusHealth=%v cursor=%d", m.wsFocusHealth, m.wsCursor)
	}

	// 6. ModalDetail keeps Tier: and Spool: visible even with very long slug/workspace at 60x16
	m.detailEntry = &data.CallEntry{
		TS: "2026-12-10T16:00:00+01:00", Provider: "openai", Backend: "gpt-6-luna",
		Mode: "run", CmdSlug: "very_long_command_slug_name_example_for_modal",
		Workspace: "very-long-workspace-name-that-would-overflow",
		Tier:      "flex/low", FromSpool: true, RawTokens: 5000, FilteredTokens: 500, SavedTokens: 4500, SavedPct: 90.0,
	}
	next, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	m = next.(Model)
	m.modal = ModalDetail
	md60 := m.View()
	if lipgloss.Width(md60) > 60 || lipgloss.Height(md60) > 16 {
		t.Fatalf("ModalDetail exceeded 60x16: %dx%d", lipgloss.Width(md60), lipgloss.Height(md60))
	}
	if !strings.Contains(md60, "Tier: flex/low") || !strings.Contains(md60, "Spool:") {
		t.Fatalf("expected Tier and Spool preserved in ModalDetail at 60x16, got:\n%s", md60)
	}
}

func TestPausedBalanceTickOnlyReschedules(t *testing.T) {
	model := NewModel(&mockClient{}, Config{})
	model.paused = true
	model.balanceInFlight = false
	updated, cmd := model.Update(tickBalanceMsg{})
	if updated.(Model).balanceInFlight || cmd == nil {
		t.Fatal("paused balance tick should reschedule without starting a fetch")
	}
}

func TestSortCallsUsesTimeInstantAcrossOffsets(t *testing.T) {
	calls := []data.CallEntry{
		{TS: "2026-10-25T02:55:00+02:00", Mode: "older"},
		{TS: "2026-10-25T02:05:00+01:00", Mode: "newer"},
	}
	for _, test := range []struct {
		sortBy  CallSort
		reverse bool
		want    string
	}{
		{SortTime, false, "newer"},
		{SortTime, true, "older"},
		{SortSaved, false, "newer"},
	} {
		got := SortCallsDir(calls, test.sortBy, test.reverse)
		if got[0].Mode != test.want {
			t.Errorf("sort=%v reverse=%v: got %s, want %s", test.sortBy, test.reverse, got[0].Mode, test.want)
		}
	}
}

func TestOverviewUsesCalendarWindowAndCloudOnlyLatency(t *testing.T) {
	m := NewModel(&mockClient{}, Config{Limit: 0})
	if m.cfg.Limit != 0 {
		t.Errorf("explicit zero limit became %d", m.cfg.Limit)
	}
	m.hasAudit = true
	m.audit.WindowDays = 7
	m.audit.WindowTotal.Calls = 7
	m.audit.WindowTotal.P90ElapsedS = 3
	m.audit.Daily = []data.AuditDayStat{{Calls: 7, P90ElapsedS: 3}}
	_, _, _, _, avg, _, p90, _ := m.overviewTrendSeries()
	if avg != 1 || p90 != 0 {
		t.Errorf("calls per day=%v cloud p90=%v", avg, p90)
	}
}

func TestNoBalanceBlocksManualAndTimerRefresh(t *testing.T) {
	m := NewModel(&mockClient{}, Config{NoBalance: true})
	if m.balanceInFlight {
		t.Fatal("startup scheduled a balance request")
	}
	for _, event := range []tea.Msg{tickBalanceMsg{}, runeKey('r'), runeKey('R')} {
		next, _ := m.Update(event)
		m = next.(Model)
		if m.balanceInFlight || m.manualBalanceReq {
			t.Fatalf("disabled balance refresh after %v", event)
		}
	}
}

func TestCallNetDirect(t *testing.T) {
	c := data.CallEntry{SavedTokens: 500_000, CostUSD: 0.25}
	if callNetDirectUSD(c, 3) != 1.25 || callNetDirectUSD(c, 0) != -0.25 {
		t.Fatal("expected a single turn at the configured input price")
	}
}

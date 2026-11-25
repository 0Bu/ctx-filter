package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"agy-filter-tui/internal/data"
)

type mockClient struct {
	snap           data.Snapshot
	bal            data.Balance
	lock           data.RepairLockStatus
	drainCalls     int
	cooldownCalls  int
	clearCacheCall int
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
	top := "20.18"
	gr := "0.00"
	ft := "16:00:00"
	return data.Snapshot{
		SchemaVersion:   1,
		GeneratedLocal:  "16:00:00",
		Date:            "2026-11-25",
		DefaultBackend:  "deepseek",
		FallbackEnabled: true,
		Badges: data.Badges{
			OpenAI:        "FLAT",
			DeepSeekPeak:  false,
			DeepSeekLabel: "OFF-PEAK (50%)",
			Local:         "0-API",
		},
		Totals: data.TotalsSection{
			All:      data.Aggregate{Calls: 4, RawSum: 15000, FilteredSum: 1500, SavedDirect: 13500, PctDirect: 90.0, CostSum: 0.012, Net5x: 0.1905},
			DeepSeek: data.Aggregate{Calls: 2, RawSum: 10000, FilteredSum: 1000, SavedDirect: 9000, PctDirect: 90.0, CostSum: 0.01, Net5x: 0.125},
			OpenAI:   data.Aggregate{Calls: 1, RawSum: 4900, FilteredSum: 400, SavedDirect: 4500, PctDirect: 91.8, CostSum: 0.002, Net5x: 0.0655},
			Local:    data.Aggregate{Calls: 1, RawSum: 100, FilteredSum: 100, SavedDirect: 0, PctDirect: 0.0},
		},
		Today: data.TodaySection{
			Date:     "2026-11-25",
			All:      data.Aggregate{Calls: 4, RawSum: 15000, FilteredSum: 1500, SavedDirect: 13500, PctDirect: 90.0, CostSum: 0.012, Net5x: 0.1905},
			DeepSeek: data.Aggregate{Calls: 2},
			OpenAI:   data.Aggregate{Calls: 1},
			Local:    data.Aggregate{Calls: 1},
		},
		LocalBreakdown: data.LocalBreakdown{Map: 0, PassStrip: 0, PassDirect: 1, PrestripTotalTokens: 300, PrestripTodayTokens: 300},
		Providers: data.Providers{
			OpenAI: data.ProviderStatus{KeyOK: true},
			DeepSeek: data.ProviderStatus{
				KeyOK: true,
				Cooldown: &data.Cooldown{
					Provider:       "deepseek",
					RemainingS:     900,
					RemainingLabel: "15m",
					Reason:         "http_402",
				},
				Balance: &data.Balance{OK: true, Currency: "USD", Total: &tot, ToppedUp: &top, Granted: &gr, FetchedAt: &ft},
			},
		},
		Spool: data.SpoolInfo{Pending: 1, ByProvider: map[string]int{"deepseek": 1}},
		Modes: []data.ModeStat{
			{Mode: "run", Total: 3, DeepSeek: 2, Local: 1},
			{Mode: "diff", Total: 1, OpenAI: 1},
		},
		Workspaces: []data.WorkspaceStat{
			{Name: "alpha-repo", Calls: 3, TodayCalls: 3, SavedDirect: 9000, PctDirect: 90.0, CostSum: 0.01, Net5x: 0.125},
			{Name: "beta-repo", Calls: 1, TodayCalls: 1, SavedDirect: 4500, PctDirect: 91.8, CostSum: 0.002, Net5x: 0.0655},
		},
		Recent: []data.CallEntry{
			{TS: "2026-11-25T16:00:00+01:00", TSShort: "11-25 16:00:00", Provider: "deepseek", Backend: "deepseek-flash", Mode: "run", CWD: "/tmp/alpha-repo", Workspace: "alpha-repo", RawTokens: 7000, FilteredTokens: 600, SavedTokens: 6400, SavedPct: 91.4, ElapsedS: 2.1, Tier: "Off-Peak", CostUSD: 0.006, FromSpool: true},
			{TS: "2026-11-25T15:55:00+01:00", TSShort: "11-25 15:55:00", Provider: "openai", Backend: "gpt-6-luna", Mode: "diff", CWD: "/tmp/beta-repo", Workspace: "beta-repo", RawTokens: 4900, FilteredTokens: 400, SavedTokens: 4500, SavedPct: 91.8, ElapsedS: 1.4, Tier: "none", CostUSD: 0.002},
			{TS: "2026-11-25T15:50:00+01:00", TSShort: "11-25 15:50:00", Provider: "deepseek", Backend: "deepseek-flash", Mode: "run", CWD: "/tmp/alpha-repo", Workspace: "alpha-repo", RawTokens: 3000, FilteredTokens: 400, SavedTokens: 2600, SavedPct: 86.7, ElapsedS: 1.8, Tier: "Off-Peak", CostUSD: 0.004},
			{TS: "2026-11-25T15:45:00+01:00", TSShort: "11-25 15:45:00", Provider: "local", Backend: "agy-filter (local)", Mode: "run", CWD: "/tmp/alpha-repo", Workspace: "alpha-repo", RawTokens: 100, FilteredTokens: 100, SavedTokens: 0, SavedPct: 0.0, ElapsedS: 0.1, Tier: "pass-direct", CostUSD: 0},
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
		snap: snap,
		bal:  *snap.Providers.DeepSeek.Balance,
		lock: data.RepairLockStatus{
			StateDir:             "/tmp/repair-test",
			UnfixableCacheActive: true,
			LastResult:           &data.RepairResult{Status: "unfixable", Summary: "402 insufficient balance", FinishedISO: "2026-11-25T15:59:00+01:00"},
		},
	}
	m := NewModel(mc, Config{Interval: 2 * time.Second, Limit: 500})
	m, _ = sendKey(m, tea.KeyMsg{}) // no-op to confirm type
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	sSnap, _ := mc.FetchStats(context.Background(), false, 500)
	next, _ = m.Update(statsFetchedMsg{snap: sSnap, includePassDirect: false})
	m = next.(Model)
	next, _ = m.Update(balanceFetchedMsg{bal: mc.bal})
	m = next.(Model)
	next, _ = m.Update(lockFetchedMsg{status: mc.lock})
	m = next.(Model)
	return m, mc
}

func TestFilterAndSortHelpers(t *testing.T) {
	snap := sampleSnapshot()
	res := FilterCalls(snap.Recent, "deepseek", "", "", "")
	if len(res) != 2 {
		t.Fatalf("expected 2 deepseek calls, got %d", len(res))
	}
	res = FilterCalls(snap.Recent, "", "diff", "", "")
	if len(res) != 1 || res[0].Workspace != "beta-repo" {
		t.Fatalf("expected 1 diff call in beta-repo, got %+v", res)
	}
	res = FilterCalls(snap.Recent, "", "", "", "BETA")
	if len(res) != 1 {
		t.Fatalf("expected case-insensitive search match, got %d", len(res))
	}
	sorted := SortCalls(snap.Recent, SortSaved)
	if sorted[0].SavedTokens != 6400 || sorted[len(sorted)-1].SavedTokens != 0 {
		t.Fatalf("unexpected SortSaved order: %+v", sorted)
	}
	wsSorted := SortWorkspaces(snap.Workspaces, WsSortName)
	if wsSorted[0].Name != "alpha-repo" || wsSorted[1].Name != "beta-repo" {
		t.Fatalf("unexpected WsSortName order: %+v", wsSorted)
	}
}

func TestModelInteractionsAndModals(t *testing.T) {
	m, mc := newLoadedModel(t)

	// Tab switching: 1 -> 2 -> 3 -> Tab -> 1
	m, _ = sendKey(m, runeKey('2'))
	if m.activeTab != TabCalls {
		t.Fatalf("expected TabCalls, got %v", m.activeTab)
	}
	m, _ = sendKey(m, runeKey('3'))
	if m.activeTab != TabWorkspaces {
		t.Fatalf("expected TabWorkspaces, got %v", m.activeTab)
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.activeTab != TabOverview {
		t.Fatalf("expected wrap to TabOverview, got %v", m.activeTab)
	}
	m, _ = sendKey(m, runeKey('2'))

	// Initially 3 non-pass-direct calls
	if got := len(m.filteredCalls()); got != 3 {
		t.Fatalf("expected 3 calls without pass-direct, got %d", got)
	}

	// Toggle pass-direct with 'p' and apply returned command
	m, cmd := sendKey(m, runeKey('p'))
	if !m.showPassDirect || cmd == nil {
		t.Fatalf("expected showPassDirect=true and fetch cmd")
	}
	msg := cmd()
	next, _ := m.Update(msg)
	m = next.(Model)
	if got := len(m.filteredCalls()); got != 4 {
		t.Fatalf("expected 4 calls with pass-direct, got %d", got)
	}

	// Backend filter cycling 'b' -> deepseek (2 calls) -> openai (1 call)
	m, _ = sendKey(m, runeKey('b'))
	if m.callBackend != "deepseek" || len(m.filteredCalls()) != 2 {
		t.Fatalf("expected deepseek filter with 2 calls, got %s (%d)", m.callBackend, len(m.filteredCalls()))
	}
	m, _ = sendKey(m, runeKey('b'))
	if m.callBackend != "openai" || len(m.filteredCalls()) != 1 {
		t.Fatalf("expected openai filter with 1 call, got %s (%d)", m.callBackend, len(m.filteredCalls()))
	}
	// Esc resets filters
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.callBackend != "" || len(m.filteredCalls()) != 4 {
		t.Fatalf("expected filters cleared by Esc")
	}

	// Incremental search '/' + typing 'beta' + Enter + Esc
	m, _ = sendKey(m, runeKey('/'))
	if !m.searching {
		t.Fatalf("expected search mode active")
	}
	for _, r := range "beta" {
		m, _ = sendKey(m, runeKey(r))
	}
	if len(m.filteredCalls()) != 1 {
		t.Fatalf("expected 1 match for 'beta', got %d", len(m.filteredCalls()))
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.searching || len(m.filteredCalls()) != 1 {
		t.Fatalf("expected search locked in after Enter")
	}
	// Open detail modal on Enter, close on Esc
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modal != ModalDetail || m.detailEntry == nil || m.detailEntry.Workspace != "beta-repo" {
		t.Fatalf("expected ModalDetail for beta-repo, got %+v", m.detailEntry)
	}
	if !strings.Contains(m.View(), "Aufruf-Details") {
		t.Fatalf("expected detail modal rendered")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal != ModalNone {
		t.Fatalf("expected detail modal closed")
	}

	// Clear search with Esc
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.callSearch != "" {
		t.Fatalf("expected callSearch cleared")
	}

	// Sort cycle 's'
	m, _ = sendKey(m, runeKey('s'))
	if m.callSort != SortSaved {
		t.Fatalf("expected SortSaved, got %v", m.callSort)
	}

	// Workspace jump from Tab 3
	m, _ = sendKey(m, runeKey('3'))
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
	if cmd == nil {
		t.Fatalf("expected ClearCooldown cmd")
	}
	next, _ = m.Update(cmd())
	m = next.(Model)
	if mc.cooldownCalls != 1 {
		t.Fatalf("expected 1 ClearCooldown call, got %d", mc.cooldownCalls)
	}

	// Confirm repair cache clear modal: x -> y executes
	m, _ = sendKey(m, runeKey('x'))
	if m.modal != ModalConfirmRepairCache {
		t.Fatalf("expected ModalConfirmRepairCache")
	}
	m, cmd = sendKey(m, runeKey('y'))
	if cmd == nil {
		t.Fatalf("expected ClearRepairCache cmd")
	}
	next, _ = m.Update(cmd())
	m = next.(Model)
	if mc.clearCacheCall != 1 {
		t.Fatalf("expected 1 ClearRepairCache call, got %d", mc.clearCacheCall)
	}

	// Help & Quit
	m, _ = sendKey(m, runeKey('?'))
	if m.modal != ModalHelp || !strings.Contains(m.View(), "Tastenkürzel") {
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
		{80, 24},
		{120, 35},
		{200, 50},
	}
	tabs := []Tab{TabOverview, TabCalls, TabWorkspaces}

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
				if !strings.Contains(view, "Terminal zu klein") {
					t.Fatalf("expected small terminal notice at %dx%d", sz.w, sz.h)
				}
				continue
			}
			if w := lipgloss.Width(view); w > sz.w {
				t.Fatalf("view width %d exceeds terminal width %d on tab %v", w, sz.w, tab)
			}
			if h := lipgloss.Height(view); h > sz.h {
				t.Fatalf("view height %d exceeds terminal height %d on tab %v", h, sz.h, tab)
			}
			if sz.w == 80 && tab == TabCalls {
				if !strings.Contains(view, "Zeit ↓") || !strings.Contains(view, "Cost") || !strings.Contains(view, "q Ende") {
					t.Fatalf("expected sort, Cost column, and quit hint visible at 80 cols on TabCalls, got:\n%s", view)
				}
			}
		}
	}

	// Verify Help modal fits cleanly in 80x24 without clipping
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)
	m.modal = ModalHelp
	helpView := m.View()
	if lipgloss.Height(helpView) > 24 || !strings.Contains(helpView, "agy-tui Hilfe") {
		t.Fatalf("help modal clipped at 80x24 (h=%d):\n%s", lipgloss.Height(helpView), helpView)
	}
}

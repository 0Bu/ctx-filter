package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"ai-filter/internal/data"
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
	if lipgloss.Height(helpView) > 24 || !strings.Contains(helpView, "ai-filter Hilfe") {
		t.Fatalf("help modal clipped at 80x24 (h=%d):\n%s", lipgloss.Height(helpView), helpView)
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

	// 'o' cycles mode filter in TabCalls
	m, _ = sendKey(m, runeKey('2'))
	m, _ = sendKey(m, runeKey('o'))
	if m.callMode == "" {
		t.Fatal("expected 'o' to cycle callMode in TabCalls")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Wheel down/up scrolls calls cursor, wheel is absorbed in TabOverview & modals
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.callCursor != 1 {
		t.Fatalf("expected wheel down to move callCursor to 1, got %d", m.callCursor)
	}
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelUp)
	if m.callCursor != 0 {
		t.Fatalf("expected wheel up to move callCursor to 0, got %d", m.callCursor)
	}

	// Left click on row 1 selects it; second click on row 1 opens ModalDetail; right click closes it
	m, _ = sendMouse(m, 5, 11, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.callCursor != 1 || m.modal != ModalNone {
		t.Fatalf("expected first row click to select idx 1, got cursor=%d modal=%v", m.callCursor, m.modal)
	}
	m, _ = sendMouse(m, 5, 11, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.modal != ModalDetail {
		t.Fatalf("expected second click on selected row to open ModalDetail, got %v", m.modal)
	}
	// Wheel while modal open does not change cursor
	m, _ = sendMouse(m, 5, 11, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.callCursor != 1 {
		t.Fatalf("expected wheel absorbed while modal open, got %d", m.callCursor)
	}
	m, _ = sendMouse(m, 5, 11, tea.MouseActionPress, tea.MouseButtonRight)
	if m.modal != ModalNone {
		t.Fatalf("expected right click to close ModalDetail, got %v", m.modal)
	}

	// Click on TabWorkspaces pill in tab bar (y=5)
	lay := m.tabBarLayout()
	m, _ = sendMouse(m, lay.tabs[2].startX+1, 5, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.activeTab != TabWorkspaces {
		t.Fatalf("expected click on tab 3 to switch to TabWorkspaces, got %v", m.activeTab)
	}

	// Wheel down in TabWorkspaces, then click row 1 (stacked at width=100 -> firstRowY=17, row 1=18) twice to jump to TabCalls filtered by workspace
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.wsCursor != 1 {
		t.Fatalf("expected wheel down in TabWorkspaces to move wsCursor to 1, got %d", m.wsCursor)
	}
	// Reset cursor to 0 with wheel up, click row 1 twice
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelUp)
	m, _ = sendMouse(m, 5, 18, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.wsCursor != 1 || m.activeTab != TabWorkspaces {
		t.Fatalf("expected first click on ws row 1 to select it, got cursor=%d tab=%v", m.wsCursor, m.activeTab)
	}
	expectedWs := m.filteredWorkspaces()[1].Name
	m, _ = sendMouse(m, 5, 18, tea.MouseActionPress, tea.MouseButtonLeft)
	if m.activeTab != TabCalls || m.callWs != expectedWs {
		t.Fatalf("expected second click on ws row 1 to jump to TabCalls filtered by %q, got tab=%v ws=%q", expectedWs, m.activeTab, m.callWs)
	}

	// Toggle mouse OFF with 'm' -> returns DisableMouse cmd and ignores mouse events
	m, offCmd := sendKey(m, runeKey('m'))
	if m.mouseEnabled || offCmd == nil {
		t.Fatalf("expected mouseEnabled=false and DisableMouse cmd, got enabled=%v cmd=%v", m.mouseEnabled, offCmd)
	}
	prevCursor := m.callCursor
	m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelDown)
	if m.callCursor != prevCursor {
		t.Fatalf("expected mouse events ignored when mouseEnabled=false")
	}

	// Toggle mouse ON with 'm' -> returns EnableMouseCellMotion cmd
	m, onCmd := sendKey(m, runeKey('m'))
	if !m.mouseEnabled || onCmd == nil {
		t.Fatalf("expected mouseEnabled=true and EnableMouseCellMotion cmd, got enabled=%v cmd=%v", m.mouseEnabled, onCmd)
	}
}

func TestHelpModalContentAndScrolling(t *testing.T) {
	m, _ := newLoadedModel(t)

	// Large terminal: fits completely without scrolling and shows all stat explanations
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
		"Netto ×5",
		"Roh → Filter",
		"OFF-PEAK",
		"pass-strip",
		"pass-direct",
		"Prestrip vor API",
		"Spool",
		"Cooldown",
		"Repair-Lock",
		"Tastenkürzel",
	} {
		if !strings.Contains(largeView, needle) {
			t.Fatalf("expected help modal to explain %q, got:\n%s", needle, largeView)
		}
	}

	// Small terminals: 80x24 and 60x16 must fit cleanly and allow scrolling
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

		// Key scrolling: j, k, PgDn, PgUp, G, g
		m, _ = sendKey(m, runeKey('j'))
		if m.helpScroll != 1 {
			t.Fatalf("expected helpScroll=1 after 'j', got %d", m.helpScroll)
		}
		m, _ = sendKey(m, runeKey('k'))
		if m.helpScroll != 0 {
			t.Fatalf("expected helpScroll=0 after 'k', got %d", m.helpScroll)
		}
		m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyPgDown})
		if m.helpScroll <= 0 {
			t.Fatalf("expected helpScroll > 0 after PgDn, got %d", m.helpScroll)
		}
		m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyPgUp})
		if m.helpScroll != 0 {
			t.Fatalf("expected helpScroll=0 after PgUp, got %d", m.helpScroll)
		}
		m, _ = sendKey(m, runeKey('G'))
		if m.helpScroll != m.helpMaxScroll() {
			t.Fatalf("expected helpScroll == max (%d) after 'G', got %d", m.helpMaxScroll(), m.helpScroll)
		}
		bottomView := m.View()
		if !strings.Contains(bottomView, "Hilfe öffnen/schließen") {
			t.Fatalf("expected last help item visible after 'G' at %dx%d, got:\n%s", sz.w, sz.h, bottomView)
		}
		if sz.h >= 24 && !strings.Contains(bottomView, "Tastenkürzel") {
			t.Fatalf("expected bottom section header 'Tastenkürzel' visible after 'G' at %dx%d, got:\n%s", sz.w, sz.h, bottomView)
		}
		if lipgloss.Width(bottomView) > sz.w || lipgloss.Height(bottomView) > sz.h {
			t.Fatalf("scrolled help modal exceeded %dx%d: %dx%d", sz.w, sz.h, lipgloss.Width(bottomView), lipgloss.Height(bottomView))
		}

		// Mouse wheel scrolling inside help modal
		m, _ = sendKey(m, runeKey('g'))
		m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelDown)
		if m.helpScroll != 1 {
			t.Fatalf("expected helpScroll=1 after wheel down, got %d", m.helpScroll)
		}
		m, _ = sendMouse(m, 10, 10, tea.MouseActionPress, tea.MouseButtonWheelUp)
		if m.helpScroll != 0 {
			t.Fatalf("expected helpScroll=0 after wheel up, got %d", m.helpScroll)
		}
	}

	// Closing and reopening resets helpScroll to 0
	m, _ = sendKey(m, runeKey('G'))
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modal != ModalNone || m.helpScroll != 0 {
		t.Fatalf("expected modal closed and helpScroll reset on Esc, got modal=%v scroll=%d", m.modal, m.helpScroll)
	}
	m, _ = sendKey(m, runeKey('G')) // unrelated key when closed shouldn't set helpScroll
	m, _ = sendKey(m, runeKey('?'))
	if m.modal != ModalHelp || m.helpScroll != 0 {
		t.Fatalf("expected help reopened at scroll=0, got modal=%v scroll=%d", m.modal, m.helpScroll)
	}
}

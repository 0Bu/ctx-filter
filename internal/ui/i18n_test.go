package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("CTX_FILTER_LANG", "en")
	data.ResetLocaleCache()
	os.Exit(m.Run())
}

func withUILang(t *testing.T, lang string) {
	t.Helper()
	prev, had := os.LookupEnv("CTX_FILTER_LANG")
	_ = os.Setenv("CTX_FILTER_LANG", lang)
	data.ResetLocaleCache()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("CTX_FILTER_LANG", prev)
		} else {
			_ = os.Unsetenv("CTX_FILTER_LANG")
		}
		data.ResetLocaleCache()
	})
}

func TestBilingualTUIRenderingAcrossTabsSizesAndModals(t *testing.T) {
	for _, tc := range []struct {
		lang       string
		tabTitle   string
		callsTitle string
		auditTitle string
		wsHealth   string
		helpTitle  string
		detailLbl  string
		cdConfirm  string
	}{
		{
			lang:       "en",
			tabTitle:   "Backend Comparison",
			callsTitle: "Call Inspector",
			auditTitle: "Top Cost Drivers",
			wsHealth:   "System-Health & Repair-Lock",
			helpTitle:  "ctx-filter Help",
			detailLbl:  "Call Details",
			cdConfirm:  "Clear quota cooldown?",
		},
		{
			lang:       "de",
			tabTitle:   "Backend-Vergleich",
			callsTitle: "Aufruf-Inspector",
			auditTitle: "Top-Kostentreiber",
			wsHealth:   "System-Health & Repair-Lock",
			helpTitle:  "ctx-filter Hilfe",
			detailLbl:  "Aufruf-Details",
			cdConfirm:  "Quota-Cooldown löschen?",
		},
	} {
		withUILang(t, tc.lang)
		mc := &mockClient{
			snap:  sampleSnapshot(),
			audit: data.AuditReport{WindowDays: 7},
		}
		m := NewModel(mc, Config{Interval: 2 * time.Second, Limit: 100})
		m.snap = mc.snap
		m.hasSnap = true
		m.audit = mc.audit
		m.hasAudit = true
		m.hasLock = true

		for _, sz := range [][2]int{{60, 16}, {80, 24}, {120, 35}} {
			m.width, m.height = sz[0], sz[1]
			for _, tab := range []Tab{TabOverview, TabCalls, TabAudit, TabWorkspaces} {
				m.activeTab = tab
				out := ansi.Strip(m.View())
				if strings.TrimSpace(out) == "" {
					t.Fatalf("empty view lang=%s size=%dx%d tab=%d", tc.lang, sz[0], sz[1], tab)
				}
			}
		}

		m.width, m.height = 120, 35
		m.activeTab = TabOverview
		if ov := ansi.Strip(m.View()); !strings.Contains(ov, tc.tabTitle) {
			t.Fatalf("lang=%s overview missing %q in:\n%s", tc.lang, tc.tabTitle, ov)
		}

		m.activeTab = TabCalls
		m.inspectorPref = 1
		if cv := ansi.Strip(m.View()); !strings.Contains(cv, tc.callsTitle) {
			t.Fatalf("lang=%s calls missing %q", tc.lang, tc.callsTitle)
		}

		m.activeTab = TabAudit
		if av := ansi.Strip(m.View()); !strings.Contains(av, tc.auditTitle) {
			t.Fatalf("lang=%s audit missing %q", tc.lang, tc.auditTitle)
		}

		m.activeTab = TabWorkspaces
		if wv := ansi.Strip(m.View()); !strings.Contains(wv, tc.wsHealth) {
			t.Fatalf("lang=%s workspaces missing %q", tc.lang, tc.wsHealth)
		}

		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
		mHelp := next.(Model)
		if hv := ansi.Strip(mHelp.View()); !strings.Contains(hv, tc.helpTitle) {
			t.Fatalf("lang=%s help modal missing %q", tc.lang, tc.helpTitle)
		}

		m.activeTab = TabOverview
		m.detailEntry = &m.snap.Recent[0]
		m.modal = ModalDetail
		if dv := ansi.Strip(m.View()); !strings.Contains(dv, tc.detailLbl) {
			t.Fatalf("lang=%s detail modal missing %q", tc.lang, tc.detailLbl)
		}

		m.modal = ModalConfirmCooldown
		if cv := ansi.Strip(m.View()); !strings.Contains(cv, tc.cdConfirm) {
			t.Fatalf("lang=%s confirm cooldown modal missing %q", tc.lang, tc.cdConfirm)
		}
	}
}

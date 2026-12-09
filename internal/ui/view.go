package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"ai-filter/internal/data"
)

func (m Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return "Lade ai-filter…"
	}
	if m.width < 60 || m.height < 16 {
		msg := m.styles.Warning.Render(
			fmt.Sprintf("Terminal zu klein (%dx%d).\nMindestens 60x16 erforderlich (empfohlen >= 80x24).", m.width, m.height),
		)
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, msg)
	}

	if m.modal != ModalNone {
		return m.renderModalScreen()
	}

	header := m.renderHeader()
	tabs := m.renderTabs()
	var body string
	switch m.activeTab {
	case TabCalls:
		body = m.renderCallsTab()
	case TabWorkspaces:
		body = m.renderWorkspacesTab()
	default:
		body = m.renderOverviewTab()
	}
	footer := m.renderFooter()

	return lipgloss.JoinVertical(lipgloss.Left, header, tabs, body, footer)
}

func (m Model) renderHeader() string {
	innerW := maxInt(20, m.width-4)

	// Row 1: Title + Live + Default + Tariff + Balance + Timestamp
	var liveBadge string
	if m.snapErr != "" {
		liveBadge = m.styles.BadgeErr.Render("● FEHLER")
	} else if !m.hasSnap {
		liveBadge = m.styles.BadgeMuted.Render("● LÄDT")
	} else {
		liveBadge = m.styles.BadgeOK.Render(fmt.Sprintf("● LIVE %s", m.cfg.Interval))
	}

	defBackend := m.snap.DefaultBackend
	if defBackend == "" {
		defBackend = "openai"
	}
	defLabel := "Def: " + defBackend
	if defBackend == "openai" && strings.HasPrefix(m.snap.Badges.OpenAI, "FLEX") {
		defLabel = "Def: openai-flex"
	}
	if innerW < 88 {
		defLabel = defBackend
		if defBackend == "openai" && strings.HasPrefix(m.snap.Badges.OpenAI, "FLEX") {
			defLabel = "oa-flex"
		}
	}
	defBadge := m.styles.BadgeAccent.Render(defLabel)

	var dsTariff string
	if m.snap.Badges.DeepSeekPeak {
		dsTariff = m.styles.BadgeWarn.Render("DS: PEAK")
	} else {
		lbl := m.snap.Badges.DeepSeekLabel
		if lbl == "" {
			lbl = "OFF-PEAK (50%)"
		}
		if innerW < 88 {
			lbl = "OFF-PEAK"
		}
		dsTariff = m.styles.BadgeOK.Render("DS: " + lbl)
	}

	balBadge := m.renderBalanceBadge()
	standStr := "—"
	if !m.lastUpdated.IsZero() {
		standStr = m.lastUpdated.Format("15:04:05")
	} else if m.snap.GeneratedLocal != "" {
		standStr = m.snap.GeneratedLocal
	}
	if innerW >= 88 {
		standStr = "Stand: " + standStr
	}

	left1 := strings.Join([]string{
		m.styles.Title.Render("ai-filter"),
		liveBadge,
		defBadge,
		dsTariff,
		balBadge,
	}, " ")
	right1 := m.styles.Muted.Render(standStr)
	row1 := joinLeftRight(left1, right1, innerW)

	// Row 2: Today KPIs + htop savings bar
	todayAll := m.snap.Today.All
	todayDs := m.snap.Today.DeepSeek
	todayOa := m.snap.Today.OpenAI
	todayLoc := m.snap.Today.Local

	barW := 12
	if innerW < 88 {
		barW = 6
	} else if innerW >= 130 {
		barW = 18
	}
	bar := RenderSavingsBar(todayAll.PctDirect, barW, m.styles)
	var row2Raw string
	if innerW < 88 {
		callsStr := fmt.Sprintf("Heu:%s(%dD/%dO/%dL)",
			m.styles.Bold.Render(FormatInt(int64(todayAll.Calls))),
			todayDs.Calls, todayOa.Calls, todayLoc.Calls,
		)
		savedStr := fmt.Sprintf("%s(%s) %s",
			m.styles.Success.Render(FormatSignedCompactTokens(todayAll.SavedDirect)),
			FormatPct(todayAll.PctDirect),
			bar,
		)
		costStr := m.styles.Bold.Render(FormatUSD(todayAll.CostSum))
		netStr := "N×5:" + m.renderSignedUSDStyled(todayAll.Net5x)
		row2Raw = strings.Join([]string{callsStr, savedStr, costStr, netStr}, "│")
	} else {
		callsStr := fmt.Sprintf("Heute: %s Calls (%dD/%dO/%dL)",
			m.styles.Bold.Render(FormatInt(int64(todayAll.Calls))),
			todayDs.Calls, todayOa.Calls, todayLoc.Calls,
		)
		savedStr := fmt.Sprintf("Gespart: %s (%s) %s",
			m.styles.Success.Render(FormatSignedCompactTokens(todayAll.SavedDirect)),
			FormatPct(todayAll.PctDirect),
			bar,
		)
		costStr := fmt.Sprintf("Heute: %s", m.styles.Bold.Render(FormatUSD(todayAll.CostSum)))
		netStr := fmt.Sprintf("Netto×5: %s", m.renderSignedUSDStyled(todayAll.Net5x))
		row2Raw = strings.Join([]string{callsStr, savedStr, costStr, netStr}, " │ ")
	}
	row2 := ansi.Truncate(row2Raw, innerW, "…")

	// Row 3: Health badges (Spool, Cooldown, Repair-Lock)
	spoolBadge := m.styles.BadgeOK.Render("Spool: 0")
	if m.snap.Spool.Pending > 0 {
		spoolBadge = m.styles.BadgeWarn.Render(fmt.Sprintf("Spool: %d offen", m.snap.Spool.Pending))
	}

	cdBadge := m.renderCooldownSummaryBadge()
	lockBadge := m.renderRepairLockBadge()

	row3 := ansi.Truncate(
		strings.Join([]string{spoolBadge, cdBadge, lockBadge}, "  "),
		innerW,
		"…",
	)

	content := lipgloss.JoinVertical(lipgloss.Left, row1, row2, row3)
	return m.styles.HeaderBox.Width(m.width - 2).Render(content)
}

func (m Model) renderBalanceBadge() string {
	if m.balanceInFlight && m.balance == nil {
		return m.styles.BadgeMuted.Render("Bal: Lädt…")
	}
	if m.balance == nil {
		return m.styles.BadgeMuted.Render("Bal: —")
	}
	if m.balance.OK && m.balance.Total != nil {
		suffix := ""
		if m.balance.Error != nil && *m.balance.Error != "" {
			suffix = " !"
		}
		return m.styles.BadgeAccent.Render(fmt.Sprintf("Bal: $%s%s", *m.balance.Total, suffix))
	}
	return m.styles.BadgeWarn.Render("Bal: Fehler")
}

func (m Model) renderCooldownSummaryBadge() string {
	var parts []string
	if m.snap.Providers.DeepSeek.Cooldown != nil {
		parts = append(parts, "DS "+m.snap.Providers.DeepSeek.Cooldown.RemainingLabel)
	}
	if m.snap.Providers.OpenAI.Cooldown != nil {
		parts = append(parts, "OA "+m.snap.Providers.OpenAI.Cooldown.RemainingLabel)
	}
	if len(parts) == 0 {
		return m.styles.BadgeOK.Render("Cooldown: keiner")
	}
	return m.styles.BadgeWarn.Render("Cooldown: " + strings.Join(parts, ", "))
}

func (m Model) renderRepairLockBadge() string {
	if m.lockErr != "" && !m.hasLock {
		return m.styles.BadgeErr.Render("Repair-Lock: Fehler")
	}
	if !m.hasLock {
		return m.styles.BadgeMuted.Render("Repair-Lock: …")
	}
	if m.lockStatus.ActiveLock != nil {
		owner := Truncate(m.lockStatus.ActiveLock.Owner, 18)
		return m.styles.BadgeWarn.Render("Repair-Lock: aktiv (" + owner + ")")
	}
	if m.lockStatus.UnfixableCacheActive {
		return m.styles.BadgeErr.Render("Repair-Lock: unfixable-Cache")
	}
	return m.styles.BadgeOK.Render("Repair-Lock: frei")
}

type tabBarInfo struct {
	left        string
	right       string
	tabs        [3]struct{ tab Tab; startX, endX int }
	mouseStartX int
	mouseEndX   int
	passStartX  int
	passEndX    int
}

func (m Model) tabBarLayout() tabBarInfo {
	tabLabels := []struct {
		tab   Tab
		label string
	}{
		{TabOverview, "1 Übersicht"},
		{TabCalls, fmt.Sprintf("2 Aufrufe (%d)", len(m.filteredCalls()))},
		{TabWorkspaces, fmt.Sprintf("3 Workspaces & Health (%d)", len(m.snap.Workspaces))},
	}

	var info tabBarInfo
	var rendered []string
	curX := 0
	for i, t := range tabLabels {
		var pill string
		if m.activeTab == t.tab {
			pill = m.styles.TabActive.Render(t.label)
		} else {
			pill = m.styles.TabInactive.Render(t.label)
		}
		w := lipgloss.Width(pill)
		info.tabs[i] = struct {
			tab    Tab
			startX int
			endX   int
		}{tab: t.tab, startX: curX, endX: curX + w}
		curX += w + 1
		rendered = append(rendered, pill)
	}
	info.left = strings.Join(rendered, " ")

	var mousePill, passPill, rightSep string
	if m.width < 108 {
		rightSep = " "
		if m.mouseEnabled {
			mousePill = m.styles.Accent.Render("[m] M:an")
		} else {
			mousePill = m.styles.Warning.Render("[m] M:aus")
		}
		if m.showPassDirect {
			passPill = m.styles.Accent.Render("[p] PD:an")
		} else {
			passPill = m.styles.Muted.Render("[p] PD:aus")
		}
	} else {
		rightSep = "  "
		if m.mouseEnabled {
			mousePill = m.styles.Accent.Render("[m] Maus: an")
		} else {
			mousePill = m.styles.Warning.Render("[m] Maus: aus")
		}
		if m.showPassDirect {
			passPill = m.styles.Accent.Render("[p] pass-direct: an")
		} else {
			passPill = m.styles.Muted.Render("[p] pass-direct: aus")
		}
	}
	info.right = mousePill + rightSep + passPill

	lw := lipgloss.Width(info.left)
	rw := lipgloss.Width(info.right)
	rightStart := lw + 1
	if lw+rw+1 <= m.width {
		rightStart = m.width - rw
	}
	info.mouseStartX = rightStart
	info.mouseEndX = rightStart + lipgloss.Width(mousePill)
	info.passStartX = info.mouseEndX + len(rightSep)
	info.passEndX = info.passStartX + lipgloss.Width(passPill)
	return info
}

func (m Model) renderTabs() string {
	lay := m.tabBarLayout()
	return joinLeftRight(lay.left, lay.right, m.width)
}

func (m Model) renderOverviewTab() string {
	bodyH := m.bodyHeight()
	innerW := maxInt(20, m.width-4)

	// 1. Combined Backend Comparison (Total + Today)
	var compLines []string
	if innerW >= 110 {
		compLines = append(compLines, m.styles.TableHeader.Render(
			fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s │ %s │ %s",
				PadRight("Backend", 21),
				PadLeft("Calls (Heu)", 13),
				PadLeft("Roh → Filter", 19),
				PadLeft("Gespart", 18),
				PadLeft("Ø Zeit", 7),
				PadLeft("Heute $", 8),
				PadLeft("Gesamt $", 8),
				PadLeft("Netto ×5", 10),
			),
		))
	} else {
		compLines = append(compLines, m.styles.TableHeader.Render(
			fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s",
				PadRight("Backend", 14),
				PadLeft("Calls(H)", 11),
				PadLeft("Gespart", 15),
				PadLeft("Heute $", 8),
				PadLeft("Ges. $", 8),
				PadLeft("Net×5", 9),
			),
		))
	}

	rows := []struct {
		label string
		tot   data.Aggregate
		tod   data.Aggregate
		prov  string
		bold  bool
	}{
		{"deepseek (flash)", m.snap.Totals.DeepSeek, m.snap.Today.DeepSeek, "deepseek", false},
		{"openai (gpt-6-luna)", m.snap.Totals.OpenAI, m.snap.Today.OpenAI, "openai", false},
		{"local (prestrip/map)", m.snap.Totals.Local, m.snap.Today.Local, "local", false},
		{"GESAMT", m.snap.Totals.All, m.snap.Today.All, "all", true},
	}

	for _, r := range rows {
		avg := r.tot.AvgElapsedS
		callsCell := fmt.Sprintf("%d (%d)", r.tot.Calls, r.tod.Calls)
		if innerW >= 110 {
			rohFilt := fmt.Sprintf("%s→%s", FormatCompactTokens(r.tot.RawSum), FormatCompactTokens(r.tot.FilteredSum))
			sav := fmt.Sprintf("%s (%s)", FormatSignedCompactTokens(r.tot.SavedDirect), FormatPct(r.tot.PctDirect))
			lbl := PadRight(r.label, 21)
			lblStyled := m.styleProvider(r.prov, lbl, r.bold)
			savStyled := m.styleSigned(r.tot.SavedDirect, PadLeft(sav, 18), r.bold)
			netStyled := m.styleSignedFloat(r.tot.Net5x, PadLeft(FormatSignedUSD(r.tot.Net5x), 10), r.bold)
			line := fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s │ %s │ %s",
				lblStyled,
				PadLeft(callsCell, 13),
				PadLeft(rohFilt, 19),
				savStyled,
				PadLeft(FormatDuration(avg), 7),
				PadLeft(FormatUSD(r.tod.CostSum), 8),
				PadLeft(FormatUSD(r.tot.CostSum), 8),
				netStyled,
			)
			compLines = append(compLines, ansi.Truncate(line, innerW, "…"))
		} else {
			sav := fmt.Sprintf("%s (%s)", FormatSignedCompactTokens(r.tot.SavedDirect), FormatPct(r.tot.PctDirect))
			lbl := PadRight(r.label, 14)
			lblStyled := m.styleProvider(r.prov, lbl, r.bold)
			savStyled := m.styleSigned(r.tot.SavedDirect, PadLeft(sav, 15), r.bold)
			netStyled := m.styleSignedFloat(r.tot.Net5x, PadLeft(FormatSignedUSD(r.tot.Net5x), 9), r.bold)
			line := fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s",
				lblStyled,
				PadLeft(callsCell, 11),
				savStyled,
				PadLeft(FormatUSD(r.tod.CostSum), 8),
				PadLeft(FormatUSD(r.tot.CostSum), 8),
				netStyled,
			)
			compLines = append(compLines, ansi.Truncate(line, innerW, "…"))
		}
	}

	compTitle := m.styles.Accent.Render("1. Backend-Vergleich (Gesamt & Heute)")
	compContent := lipgloss.JoinVertical(lipgloss.Left, append([]string{compTitle}, compLines...)...)
	compPanel := m.styles.PanelBox.Width(m.width - 2).Render(compContent)
	compH := lipgloss.Height(compPanel)

	// 2. Compact Local / Prestrip & Modes strip (2 lines)
	lb := m.snap.LocalBreakdown
	locLine := ansi.Truncate(
		fmt.Sprintf("  %s map:%d · pass-strip:%d · pass-direct:%d · Lokal:%s · Prestrip vor API:+%s (Heute:+%s)",
			m.styles.Bold.Render("Lokal/Prestrip:"),
			lb.Map, lb.PassStrip, lb.PassDirect,
			FormatSignedCompactTokens(lb.LocalSavedTokens),
			FormatCompactTokens(lb.PrestripTotalTokens),
			FormatCompactTokens(lb.PrestripTodayTokens),
		),
		m.width, "…",
	)
	var modeParts []string
	for i, ms := range m.snap.Modes {
		if i >= 6 {
			break
		}
		modeParts = append(modeParts, fmt.Sprintf("%s:%d", ms.Mode, ms.Total))
	}
	modeStr := "—"
	if len(modeParts) > 0 {
		modeStr = strings.Join(modeParts, " · ")
	}
	modeLine := ansi.Truncate(
		fmt.Sprintf("  %s %s", m.styles.Bold.Render("Top-Modi:"), m.styles.Muted.Render(modeStr)),
		m.width, "…",
	)

	// 3. Preview of latest filtered calls filling remaining height
	remH := maxInt(4, bodyH-compH-2)
	previewRows := maxInt(1, remH-4) // 2 borders + title + table header
	calls := m.filteredCalls()
	var prevLines []string
	prevTitle := m.styles.Accent.Render(
		fmt.Sprintf("2. Neueste Aufrufe (Vorschau · %d sichtbar, Tab [2] für alle)", minInt(previewRows, len(calls))),
	)
	if !m.showPassDirect && m.snap.RecentHiddenPassDirect > 0 {
		prevTitle += m.styles.Muted.Render(fmt.Sprintf(" · %d pass-direct ausgeblendet", m.snap.RecentHiddenPassDirect))
	}
	prevLines = append(prevLines, ansi.Truncate(prevTitle, innerW, "…"))
	prevLines = append(prevLines, m.renderCallsHeader(innerW))
	if len(calls) == 0 {
		prevLines = append(prevLines, m.styles.Muted.Render("  (keine gefilterten Aufrufe — [p] für pass-direct)"))
		for len(prevLines) < remH-2 {
			prevLines = append(prevLines, "")
		}
	} else {
		limit := minInt(previewRows, len(calls))
		for i := 0; i < limit; i++ {
			prevLines = append(prevLines, m.renderCallRow(calls[i], innerW, false))
		}
		for len(prevLines) < remH-2 {
			prevLines = append(prevLines, "")
		}
	}
	prevPanel := m.styles.PanelBox.Width(m.width - 2).Render(strings.Join(prevLines, "\n"))

	return lipgloss.JoinVertical(lipgloss.Left, compPanel, locLine, modeLine, prevPanel)
}

func (m Model) renderCallsTab() string {
	innerW := maxInt(20, m.width-4)

	// Top filter / search bar (1 line)
	var filterBar string
	if m.searching {
		filterBar = m.styles.Accent.Render("Suche: ") + m.searchInput.View() +
			m.styles.Muted.Render("  [Enter] übernehmen · [Esc] leeren")
	} else {
		be := m.callBackend
		if be == "" {
			be = "alle"
		}
		mo := m.callMode
		if mo == "" {
			mo = "alle"
		}
		ws := m.callWs
		if ws == "" {
			ws = "alle"
		}
		q := m.callSearch
		if q == "" {
			q = "—"
		}
		calls := m.filteredCalls()
		if m.width >= 115 {
			filterBar = ansi.Truncate(
				fmt.Sprintf("Filter: Backend=%s [b] · Modus=%s [o] · WS=%s [w] · Suche=%s [/] · Sort=%s [s] · Treffer:%d",
					m.styles.Accent.Render(be),
					m.styles.Accent.Render(mo),
					m.styles.Accent.Render(Truncate(ws, 16)),
					m.styles.Accent.Render(Truncate(q, 14)),
					m.styles.Cyan.Render(m.callSort.Label()),
					len(calls),
				),
				m.width, "…",
			)
		} else {
			filterBar = ansi.Truncate(
				fmt.Sprintf("B:%s[b] M:%s[o] W:%s[w] /:%s S:%s[s] (%d)",
					m.styles.Accent.Render(be),
					m.styles.Accent.Render(Truncate(mo, 8)),
					m.styles.Accent.Render(Truncate(ws, 10)),
					m.styles.Accent.Render(Truncate(q, 8)),
					m.styles.Cyan.Render(m.callSort.Label()),
					len(calls),
				),
				m.width, "…",
			)
		}
	}

	calls := m.filteredCalls()
	page := m.callsPageSize()
	cursor, scroll := clampCursorAndScroll(m.callCursor, m.callScroll, len(calls), page)

	var lines []string
	lines = append(lines, m.renderCallsHeader(innerW))
	lines = append(lines, m.styles.Divider.Render(strings.Repeat("─", innerW)))

	if len(calls) == 0 {
		lines = append(lines, m.styles.Muted.Render("  Keine passenden Aufrufe — [Esc] Filter zurücksetzen oder [p] pass-direct umschalten."))
		for len(lines) < page+2 {
			lines = append(lines, "")
		}
	} else {
		end := minInt(len(calls), scroll+page)
		for i := scroll; i < end; i++ {
			lines = append(lines, m.renderCallRow(calls[i], innerW, i == cursor))
		}
		for len(lines) < page+2 {
			lines = append(lines, "")
		}
	}

	panel := m.styles.PanelBox.Width(m.width - 2).Render(strings.Join(lines, "\n"))
	return lipgloss.JoinVertical(lipgloss.Left, filterBar, panel)
}

type callsColSpec struct {
	tsW   int
	wsW   int
	savW  int
	durW  int
	compactTS bool
}

func callsColsForWidth(innerW int) callsColSpec {
	if innerW < 88 {
		return callsColSpec{tsW: 11, wsW: 11, savW: 8, durW: 5, compactTS: true}
	}
	wsW := 18
	if innerW >= 140 {
		wsW = 24
	}
	return callsColSpec{tsW: 14, wsW: wsW, savW: 13, durW: 6, compactTS: false}
}

func (m Model) renderCallsHeader(innerW int) string {
	cols := callsColsForWidth(innerW)
	base := fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s │ %s",
		PadRight("Zeit", cols.tsW),
		PadRight("Backend", 8),
		PadRight("Modus", 7),
		PadRight("Workspace", cols.wsW),
		PadLeft("Gespart", cols.savW),
		PadLeft("Dauer", cols.durW),
		PadLeft("Cost", 7),
	)
	if innerW >= 102 {
		base += fmt.Sprintf(" │ %s", PadRight("Tier", 11))
	}
	if innerW >= 122 {
		base += fmt.Sprintf(" │ %s", PadLeft("Roh → Filter", 15))
	}
	if innerW >= 138 {
		base += " │ Sp"
	}
	return ansi.Truncate(m.styles.TableHeader.Render(base), innerW, "…")
}

func (m Model) renderCallRow(c data.CallEntry, innerW int, selected bool) string {
	cols := callsColsForWidth(innerW)

	ts := c.TSShort
	if ts == "" {
		ts = c.TS
	}
	if cols.compactTS && len(ts) >= 11 {
		ts = ts[:11]
	}
	savTxt := FormatSignedCompactTokens(c.SavedTokens)
	if !cols.compactTS && innerW >= 95 {
		savTxt = FormatSignedInt(c.SavedTokens) + " Tok"
	}

	if selected {
		line := fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s │ %s",
			PadRight(ts, cols.tsW),
			PadRight(c.Provider, 8),
			PadRight(c.Mode, 7),
			PadRight(c.Workspace, cols.wsW),
			PadLeft(savTxt, cols.savW),
			PadLeft(FormatDuration(c.ElapsedS), cols.durW),
			PadLeft(FormatUSD(c.CostUSD), 7),
		)
		if innerW >= 102 {
			line += fmt.Sprintf(" │ %s", PadRight(c.Tier, 11))
		}
		if innerW >= 122 {
			rf := fmt.Sprintf("%s→%s", FormatCompactTokens(c.RawTokens), FormatCompactTokens(c.FilteredTokens))
			line += fmt.Sprintf(" │ %s", PadLeft(rf, 15))
		}
		if innerW >= 138 {
			sp := "  "
			if c.FromSpool {
				sp = "SP"
			}
			line += " │ " + sp
		}
		return m.styles.RowSelected.Render(PadRight(line, innerW))
	}

	provStyled := m.styleProvider(c.Provider, PadRight(c.Provider, 8), false)
	savStyled := m.styleSigned(c.SavedTokens, PadLeft(savTxt, cols.savW), false)
	line := fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s │ %s",
		m.styles.Muted.Render(PadRight(ts, cols.tsW)),
		provStyled,
		m.styles.Cyan.Render(PadRight(c.Mode, 7)),
		PadRight(c.Workspace, cols.wsW),
		savStyled,
		PadLeft(FormatDuration(c.ElapsedS), cols.durW),
		PadLeft(FormatUSD(c.CostUSD), 7),
	)
	if innerW >= 102 {
		tierStyle := m.styles.Muted
		if c.Provider == "local" && c.Tier == "cache-hit" {
			tierStyle = m.styles.Success
		} else if c.Provider == "deepseek" {
			if c.Tier == "Peak" {
				tierStyle = m.styles.Warning
			} else {
				tierStyle = m.styles.Success
			}
		} else if c.Provider == "openai" {
			if strings.HasPrefix(c.Tier, "flex") {
				tierStyle = m.styles.Success
			} else {
				tierStyle = m.styles.Cyan
			}
		}
		line += fmt.Sprintf(" │ %s", tierStyle.Render(PadRight(c.Tier, 11)))
	}
	if innerW >= 122 {
		rf := fmt.Sprintf("%s→%s", FormatCompactTokens(c.RawTokens), FormatCompactTokens(c.FilteredTokens))
		line += fmt.Sprintf(" │ %s", m.styles.Muted.Render(PadLeft(rf, 15)))
	}
	if innerW >= 138 {
		sp := "  "
		if c.FromSpool {
			sp = m.styles.Warning.Render("SP")
		}
		line += " │ " + sp
	}
	return ansi.Truncate(line, innerW, "…")
}

func (m Model) renderWorkspacesTab() string {
	bodyH := m.bodyHeight()
	ws := m.filteredWorkspaces()
	page := m.wsPageSize()
	cursor, scroll := clampCursorAndScroll(m.wsCursor, m.wsScroll, len(ws), page)

	if m.width >= 115 {
		wsOuterW := (m.width * 60) / 100
		healthOuterW := m.width - wsOuterW
		wsPanel := m.renderWorkspacePanel(wsOuterW, bodyH, ws, page, cursor, scroll)
		healthPanel := m.renderHealthPanel(healthOuterW, bodyH)
		return lipgloss.JoinHorizontal(lipgloss.Top, wsPanel, healthPanel)
	}

	healthPanel := m.renderHealthPanel(m.width, 7)
	wsPanel := m.renderWorkspacePanel(m.width, maxInt(6, bodyH-7), ws, page, cursor, scroll)
	return lipgloss.JoinVertical(lipgloss.Left, healthPanel, wsPanel)
}

func (m Model) renderWorkspacePanel(
	outerW, outerH int,
	ws []data.WorkspaceStat,
	page, cursor, scroll int,
) string {
	innerW := maxInt(20, outerW-4)
	var title string
	if m.searching {
		title = m.styles.Accent.Render("Workspaces ") + m.searchInput.View() + m.styles.Muted.Render(" [Enter/Esc]")
	} else {
		qPart := ""
		if m.wsSearch != "" {
			qPart = fmt.Sprintf(" · Suche: %q", Truncate(m.wsSearch, 14))
		}
		title = ansi.Truncate(
			fmt.Sprintf("%s · Sort: %s [s] · Suche [/] · [Enter] Aufrufe%s",
				m.styles.Accent.Render(fmt.Sprintf("Workspaces (%d)", len(ws))),
				m.styles.Cyan.Render(m.wsSort.Label()),
				qPart,
			),
			innerW, "…",
		)
	}

	var nameW int
	var hdr string
	if innerW >= 74 {
		nameW = maxInt(12, innerW-54)
		hdr = fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s",
			PadRight("Workspace", nameW),
			PadLeft("Calls", 6),
			PadLeft("Heu", 5),
			PadLeft("Gespart", 11),
			PadLeft("Cost $", 8),
			PadLeft("Net×5", 9),
		)
	} else {
		nameW = maxInt(12, innerW-35)
		hdr = fmt.Sprintf("%s │ %s │ %s │ %s",
			PadRight("Workspace", nameW),
			PadLeft("Calls", 6),
			PadLeft("Gespart", 11),
			PadLeft("Net×5", 9),
		)
	}

	var lines []string
	lines = append(lines, title)
	lines = append(lines, ansi.Truncate(m.styles.TableHeader.Render(hdr), innerW, "…"))
	lines = append(lines, m.styles.Divider.Render(strings.Repeat("─", innerW)))

	if len(ws) == 0 {
		lines = append(lines, m.styles.Muted.Render("  Keine Workspaces gefunden."))
		for len(lines) < page+3 {
			lines = append(lines, "")
		}
	} else {
		end := minInt(len(ws), scroll+page)
		for i := scroll; i < end; i++ {
			w := ws[i]
			sav := FormatSignedCompactTokens(w.SavedDirect)
			var row string
			if innerW >= 74 {
				row = fmt.Sprintf("%s │ %s │ %s │ %s │ %s │ %s",
					PadRight(w.Name, nameW),
					PadLeft(fmt.Sprintf("%d", w.Calls), 6),
					PadLeft(fmt.Sprintf("%d", w.TodayCalls), 5),
					PadLeft(sav, 11),
					PadLeft(FormatUSD(w.CostSum), 8),
					PadLeft(FormatSignedUSD(w.Net5x), 9),
				)
			} else {
				row = fmt.Sprintf("%s │ %s │ %s │ %s",
					PadRight(w.Name, nameW),
					PadLeft(fmt.Sprintf("%d", w.Calls), 6),
					PadLeft(sav, 11),
					PadLeft(FormatSignedUSD(w.Net5x), 9),
				)
			}
			if i == cursor {
				lines = append(lines, m.styles.RowSelected.Render(PadRight(row, innerW)))
			} else {
				lines = append(lines, ansi.Truncate(row, innerW, "…"))
			}
		}
		for len(lines) < page+3 {
			lines = append(lines, "")
		}
	}
	return m.styles.PanelBox.Width(outerW - 2).Render(strings.Join(lines, "\n"))
}

func (m Model) renderHealthPanel(outerW, outerH int) string {
	innerW := maxInt(20, outerW-4)
	contentCap := maxInt(3, outerH-2)
	var lines []string

	lines = append(lines, m.styles.Accent.Render("System-Health & Repair-Lock"))

	oaKey := m.styles.Error.Render("fehlt")
	if m.snap.Providers.OpenAI.KeyOK {
		oaKey = m.styles.Success.Render("aktiv")
	}
	dsKey := m.styles.Error.Render("fehlt")
	if m.snap.Providers.DeepSeek.KeyOK {
		dsKey = m.styles.Success.Render("aktiv")
	}
	lines = append(lines, ansi.Truncate(fmt.Sprintf("Keys: DeepSeek %s · OpenAI %s", dsKey, oaKey), innerW, "…"))

	sp := m.snap.Spool
	spByProv := fmt.Sprintf("D:%d O:%d L:%d", sp.ByProvider["deepseek"], sp.ByProvider["openai"], sp.ByProvider["local"])
	lines = append(lines, ansi.Truncate(fmt.Sprintf("Spool: %d offen (%s)  [d] drain", sp.Pending, spByProv), innerW, "…"))

	cdText := m.styles.Success.Render("keine aktiven Cooldowns")
	var cdList []string
	if cd := m.snap.Providers.DeepSeek.Cooldown; cd != nil {
		cdList = append(cdList, fmt.Sprintf("DS %s (%s)", cd.RemainingLabel, Truncate(cd.Reason, 18)))
	}
	if cd := m.snap.Providers.OpenAI.Cooldown; cd != nil {
		cdList = append(cdList, fmt.Sprintf("OA %s (%s)", cd.RemainingLabel, Truncate(cd.Reason, 18)))
	}
	if len(cdList) > 0 {
		cdText = m.styles.Warning.Render(strings.Join(cdList, "; ") + " [c]")
	}
	lines = append(lines, ansi.Truncate("Cooldowns: "+cdText, innerW, "…"))

	// Repair lock status & last result
	if !m.hasLock {
		errPart := "lädt…"
		if m.lockErr != "" {
			errPart = m.styles.Error.Render(Truncate(m.lockErr, innerW-15))
		}
		lines = append(lines, ansi.Truncate("Repair-Lock: "+errPart, innerW, "…"))
	} else {
		if m.lockStatus.ActiveLock != nil {
			lk := m.lockStatus.ActiveLock
			lines = append(lines, ansi.Truncate(
				fmt.Sprintf("Lock: %s · Owner=%s · Grund=%s",
					m.styles.Warning.Render("AKTIV"),
					lk.Owner, Truncate(lk.Reason, 24)),
				innerW, "…",
			))
		} else if m.lockStatus.UnfixableCacheActive {
			lines = append(lines, ansi.Truncate(
				fmt.Sprintf("Lock: frei · %s [x] leeren", m.styles.Error.Render("unfixable-Cache AKTIV")),
				innerW, "…",
			))
		} else {
			lines = append(lines, ansi.Truncate("Lock: "+m.styles.Success.Render("frei")+" · Cache: inaktiv", innerW, "…"))
		}

		if contentCap > len(lines) && m.lockStatus.LastResult != nil {
			lr := m.lockStatus.LastResult
			stStyle := m.styles.Muted
			if lr.Status == "fixed" {
				stStyle = m.styles.Success
			} else if lr.Status == "unfixable" {
				stStyle = m.styles.Error
			}
			lines = append(lines, ansi.Truncate(
				fmt.Sprintf("Last-Result: %s (%s)", stStyle.Render(lr.Status), lr.FinishedISO),
				innerW, "…",
			))
			if contentCap > len(lines) && lr.Summary != "" {
				lines = append(lines, ansi.Truncate("  "+m.styles.Muted.Render(lr.Summary), innerW, "…"))
			}
		} else if contentCap > len(lines) {
			lines = append(lines, m.styles.Muted.Render("Last-Result: —"))
		}
	}

	if contentCap > len(lines) && m.balance != nil {
		if m.balance.OK && m.balance.Total != nil {
			top := "0.00"
			if m.balance.ToppedUp != nil {
				top = *m.balance.ToppedUp
			}
			gr := "0.00"
			if m.balance.Granted != nil {
				gr = *m.balance.Granted
			}
			lines = append(lines, ansi.Truncate(
				fmt.Sprintf("Balance: $%s %s (Top-up $%s · Bonus $%s)", *m.balance.Total, m.balance.Currency, top, gr),
				innerW, "…",
			))
		} else if m.balance.Error != nil {
			lines = append(lines, ansi.Truncate("Balance-Fehler: "+m.styles.Warning.Render(*m.balance.Error), innerW, "…"))
		}
	}

	if len(lines) > contentCap {
		lines = lines[:contentCap]
	}
	for len(lines) < contentCap {
		lines = append(lines, "")
	}
	return m.styles.PanelBox.Width(outerW - 2).Render(strings.Join(lines, "\n"))
}

func (m Model) renderFooter() string {
	var hints []string
	sep := "  "
	if m.width < 110 {
		hints = append(hints, m.hint("1-3", "Tab"))
		if m.activeTab == TabCalls {
			hints = append(hints, m.hint("Ent", "Det"), m.hint("b/o/w/s", "Filt"))
		} else if m.activeTab == TabWorkspaces {
			hints = append(hints, m.hint("Ent", "Calls"), m.hint("s//", "Sort"))
		}
		hints = append(hints,
			m.hint("m", "Maus"),
			m.hint("p", "pass"),
			m.hint("r", "Bal"),
			m.hint("d", "Drn"),
			m.hint("c/x", ""),
			m.hint("?", "Hilfe"),
			m.hint("q", "Ende"),
		)
		sep = " "
	} else {
		hints = append(hints, m.hint("1-3/Tab", "Views"))
		if m.activeTab == TabCalls {
			hints = append(hints, m.hint("j/k", "Nav"), m.hint("Enter", "Details"),
				m.hint("b/o/w", "Filter"), m.hint("/", "Suche"), m.hint("s", "Sort"))
		} else if m.activeTab == TabWorkspaces {
			hints = append(hints, m.hint("j/k", "Nav"), m.hint("Enter", "Aufrufe"),
				m.hint("/", "Suche"), m.hint("s", "Sort"))
		}
		hints = append(hints,
			m.hint("m", "Maus"),
			m.hint("p", "pass-direct"),
			m.hint("r", "Balance"),
			m.hint("d", "Drain"),
			m.hint("c", "Cooldown"),
			m.hint("x", "Lock-Cache"),
			m.hint("?", "Hilfe"),
			m.hint("q", "Beenden"),
		)
	}
	line1 := ansi.Truncate(strings.Join(hints, sep), m.width, "…")

	var line2 string
	if m.toastText != "" && time.Now().Before(m.toastUntil) {
		switch m.toastKind {
		case ToastSuccess:
			line2 = m.styles.ToastOK.Render("● " + m.toastText)
		case ToastError:
			line2 = m.styles.ToastErr.Render("● " + m.toastText)
		default:
			line2 = m.styles.ToastInfo.Render("● " + m.toastText)
		}
	} else if m.snapErr != "" {
		line2 = m.styles.ToastErr.Render("● Snapshot-Fehler: " + m.snapErr)
	} else if m.lockErr != "" {
		line2 = m.styles.ToastErr.Render("● Repair-Lock-Fehler: " + m.lockErr)
	} else {
		line2 = m.styles.Muted.Render(
			fmt.Sprintf("Limit: %d · Interval: %s · Quelle: ai-filter stats --json", m.cfg.Limit, m.cfg.Interval),
		)
	}
	line2 = ansi.Truncate(line2, m.width, "…")

	return lipgloss.JoinVertical(lipgloss.Left, line1, line2)
}

func (m Model) hint(key, desc string) string {
	return m.styles.KeyHintKey.Render(key) + " " + m.styles.KeyHintDesc.Render(desc)
}

func (m Model) renderModalScreen() string {
	maxModalW := minInt(maxInt(54, m.width-6), 88)
	innerW := maxModalW - 6

	var content string
	switch m.modal {
	case ModalDetail:
		content = m.renderDetailModal(innerW)
	case ModalConfirmCooldown:
		var active []string
		if m.snap.Providers.DeepSeek.Cooldown != nil {
			active = append(active, "deepseek ("+m.snap.Providers.DeepSeek.Cooldown.RemainingLabel+")")
		}
		if m.snap.Providers.OpenAI.Cooldown != nil {
			active = append(active, "openai ("+m.snap.Providers.OpenAI.Cooldown.RemainingLabel+")")
		}
		content = strings.Join([]string{
			m.styles.Warning.Render("Quota-Cooldown löschen?"),
			"",
			fmt.Sprintf("Aktive Cooldowns: %s", strings.Join(active, ", ")),
			"Aktion: ai-filter stats --clear-cooldown all --json",
			"",
			m.hint("y/Enter", "Bestätigen") + "   " + m.hint("n/Esc", "Abbrechen"),
		}, "\n")
	case ModalConfirmRepairCache:
		statusStr := "inaktiv"
		if m.lockStatus.UnfixableCacheActive {
			statusStr = "AKTIV (unfixable-Cache gesetzt)"
		}
		content = strings.Join([]string{
			m.styles.Warning.Render("Repair-Lock unfixable-Cache leeren?"),
			"",
			fmt.Sprintf("Aktueller Cache-Status: %s", statusStr),
			"Aktion: agy-filter-repair-lock clear-cache",
			"(Aktive Repair-Locks bleiben unberührt.)",
			"",
			m.hint("y/Enter", "Bestätigen") + "   " + m.hint("n/Esc", "Abbrechen"),
		}, "\n")
	case ModalHelp:
		var bodyCap int
		maxModalW, innerW, bodyCap = m.helpModalDims()
		content = m.renderHelpModal(innerW, bodyCap)
	}

	boxStyle := m.styles.ModalBox.Width(maxModalW)
	if m.height <= 26 {
		boxStyle = boxStyle.Padding(0, 2)
	}
	box := boxStyle.Render(content)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func (m Model) helpModalDims() (maxModalW, innerW, bodyCap int) {
	maxModalW = minInt(maxInt(54, m.width-6), 92)
	innerW = maxInt(20, maxModalW-6)
	vChrome := 4
	if m.height <= 26 {
		vChrome = 2
	}
	const fixedLines = 4 // title + top divider + bottom divider + footer
	bodyCap = maxInt(4, m.height-vChrome-fixedLines)
	return maxModalW, innerW, bodyCap
}

func wrapHelpItem(styles Styles, label, desc string, labelW, innerW int) []string {
	prefixW := 2 + labelW + 2
	descW := maxInt(16, innerW-prefixW)
	words := strings.Fields(desc)

	var descLines []string
	cur := ""
	for _, w := range words {
		if cur == "" {
			if lipgloss.Width(w) > descW {
				descLines = append(descLines, Truncate(w, descW))
			} else {
				cur = w
			}
			continue
		}
		cand := cur + " " + w
		if lipgloss.Width(cand) <= descW {
			cur = cand
		} else {
			descLines = append(descLines, cur)
			if lipgloss.Width(w) > descW {
				descLines = append(descLines, Truncate(w, descW))
				cur = ""
			} else {
				cur = w
			}
		}
	}
	if cur != "" {
		descLines = append(descLines, cur)
	}
	if len(descLines) == 0 {
		descLines = []string{""}
	}

	out := make([]string, 0, len(descLines))
	lblStyled := styles.Cyan.Render(PadRight(label, labelW))
	out = append(out, "  "+lblStyled+"  "+descLines[0])
	indent := strings.Repeat(" ", prefixW)
	for _, dl := range descLines[1:] {
		out = append(out, indent+dl)
	}
	return out
}

func (m Model) buildHelpLines(innerW int) []string {
	labelW := 21
	if innerW < 66 {
		labelW = 17
	}
	var lines []string
	addSec := func(title string, items [][2]string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, m.styles.Bold.Render(ansi.Truncate(title, innerW, "…")))
		for _, it := range items {
			lines = append(lines, wrapHelpItem(m.styles, it[0], it[1], labelW, innerW)...)
		}
	}

	addSec("Kopfzeile & Status-Badges", [][2]string{
		{"Heute (D/O/L)", "Heutige Aufrufe nach Backend: DeepSeek / OpenAI / Lokal."},
		{"DS: PEAK/OFF-PEAK", "Peak Mo–Fr 01–04 & 06–10 UTC; sonst Off-Peak (50% günstiger)."},
		{"Bal", "DeepSeek-Kontoguthaben ([r] aktualisieren; Auto-Refresh 5m)."},
		{"Spool", "Ausstehende Sandbox-Einträge ([d] in Haupt-Stats übernehmen)."},
		{"Cooldown", "Provider nach Quota-Fehler pausiert (30m; [c] hebt auf)."},
		{"Repair-Lock", "Cross-Session-Lock / 5m-unfixable-Cache ([x] leert Cache)."},
	})

	addSec("Kennzahlen (Tab 1 Übersicht & Tab 3 Workspaces)", [][2]string{
		{"Calls (Heu)", "Gesamtaufrufe und heutige Aufrufe in Klammern."},
		{"Roh → Filter", "Eingangs-Tokens vor Filterung vs. verdichtete Ausgabe-Tokens."},
		{"Gespart (%)", "Eingesparte Tokens (Roh − Filter) & Quote (Header-Balken)."},
		{"Ø Zeit", "Durchschnittliche Laufzeit pro Aufruf."},
		{"Heute/Gesamt $", "Tatsächliche API-Kosten (DeepSeek/OpenAI); lokal = $0.00."},
		{"Netto ×5", "Geschätzte Netto-Ersparnis am Hauptmodell (Gespart×5×$3/1M − Filter-$), da gesparter Kontext in Multi-Turn-Sessions mehrfach gelesen würde."},
	})

	addSec("Lokal / Prestrip & Aufrufe (Tab 1 & Tab 2)", [][2]string{
		{"map", "Lokale Symbol-Übersicht eines Ordners (0 API-Tokens)."},
		{"pass-strip", "Nach ANSI-/Lockfile-Stripping kurz genug (0 API-Tokens)."},
		{"pass-direct", "Bereits kurz (≤120 Z. & ≤6 KB), 1:1 ausgegeben ([p] ein/aus)."},
		{"cache-hit", "Identische Anfrage lokal aus SHA-256-Cache bedient (0 API-Tokens)."},
		{"Prestrip vor API", "Schon vor dem Cloud-Aufruf lokal entfernte Tokens."},
		{"Tier", "Peak/Off-Peak (DeepSeek), flex/std+effort (OpenAI) od. lokal."},
		{"Sp (SP)", "Aufruf liegt noch im Sandbox-Spool (noch nicht gedrainet)."},
	})

	addSec("Tastenkürzel", [][2]string{
		{"1–3 · Tab", "Views wechseln (Shift+Tab rückwärts)."},
		{"j/k · ↑/↓ · PgUp", "Scrollen (g/G = Anfang/Ende; Mausrad & Klicks analog)."},
		{"Enter", "Aufruf-Details (Tab 2) bzw. Workspace filtern (Tab 3)."},
		{"b/o/w · / · s", "Backend/Modus/WS filtern · Suche · Sortieren (Esc = Reset)."},
		{"p / m", "pass-direct ein/aus · Maus an/aus (aus = Text markieren)."},
		{"r / d / c / x", "Balance · Spool drainen · Cooldown · Repair-Lock Cache."},
		{"? / q / Ctrl+C", "Hilfe öffnen/schließen · Beenden."},
	})

	return lines
}

func (m Model) renderHelpModal(innerW, bodyCap int) string {
	allLines := m.buildHelpLines(innerW)
	total := len(allLines)
	maxScroll := maxInt(0, total-bodyCap)
	start := m.helpScroll
	if start > maxScroll {
		start = maxScroll
	}
	if start < 0 {
		start = 0
	}
	end := minInt(total, start+bodyCap)

	titleLeft := m.styles.Title.Render("ai-filter Hilfe — Statistik & Tastenkürzel")
	if innerW < 52 {
		titleLeft = m.styles.Title.Render("ai-filter Hilfe")
	}
	var titleLine string
	if total > bodyCap {
		pos := m.styles.Muted.Render(fmt.Sprintf("%d–%d/%d", start+1, end, total))
		titleLine = joinLeftRight(titleLeft, pos, innerW)
	} else {
		titleLine = ansi.Truncate(titleLeft, innerW, "…")
	}

	div := m.styles.Divider.Render(strings.Repeat("─", innerW))
	visible := append([]string(nil), allLines[start:end]...)

	var footer string
	if total > bodyCap {
		if innerW < 54 {
			footer = m.hint("j/k PgUp/Dn", "Scroll") + "  " + m.hint("Esc/q/?", "Zu")
		} else {
			footer = m.hint("j/k ↑/↓ PgUp/Dn", "Scrollen") + "  " + m.hint("Esc/Enter/q/?", "Schließen")
		}
	} else {
		footer = m.hint("Esc/Enter/q/?", "Schließen")
	}
	footer = ansi.Truncate(footer, innerW, "…")

	out := make([]string, 0, len(visible)+4)
	out = append(out, titleLine, div)
	out = append(out, visible...)
	out = append(out, div, footer)
	return strings.Join(out, "\n")
}

func (m Model) renderDetailModal(innerW int) string {
	if m.detailEntry == nil {
		return "Keine Details ausgewählt."
	}
	c := *m.detailEntry
	spoolStr := "nein"
	if c.FromSpool {
		spoolStr = "ja (aus Spool)"
	}
	lines := []string{
		m.styles.Title.Render("Aufruf-Details"),
		"",
		fmt.Sprintf("  Zeitstempel : %s", c.TS),
		fmt.Sprintf("  Provider    : %s (%s)", c.Provider, c.Backend),
		fmt.Sprintf("  Modus / Tier: %s / %s", c.Mode, c.Tier),
		fmt.Sprintf("  Workspace   : %s", c.Workspace),
		fmt.Sprintf("  CWD         : %s", Truncate(c.CWD, maxInt(20, innerW-16))),
		fmt.Sprintf("  Roh-Tokens  : %s", FormatInt(c.RawTokens)),
		fmt.Sprintf("  Filter-Tok  : %s", FormatInt(c.FilteredTokens)),
		fmt.Sprintf("  Prestrip    : %s", FormatInt(c.PrestripSavedTokens)),
		fmt.Sprintf("  Gespart     : %s (%s)", FormatSignedInt(c.SavedTokens), FormatPct(c.SavedPct)),
		fmt.Sprintf("  Dauer / Cost: %s / %s", FormatDuration(c.ElapsedS), FormatUSD(c.CostUSD)),
		fmt.Sprintf("  From Spool  : %s", spoolStr),
		"",
		m.hint("Esc/Enter/q", "Schließen"),
	}
	return strings.Join(lines, "\n")
}

func (m Model) styleProvider(prov, text string, bold bool) string {
	var st lipgloss.Style
	switch prov {
	case "openai":
		st = m.styles.Cyan
	case "deepseek":
		st = m.styles.Warning
	case "local":
		st = m.styles.Muted
	default:
		st = m.styles.Bold
	}
	if bold {
		st = st.Bold(true)
	}
	return st.Render(text)
}

func (m Model) styleSigned(val int64, text string, bold bool) string {
	st := m.styles.Success
	if val < 0 {
		st = m.styles.Error
	}
	if bold {
		st = st.Bold(true)
	}
	return st.Render(text)
}

func (m Model) styleSignedFloat(val float64, text string, bold bool) string {
	st := m.styles.Success
	if val < 0 {
		st = m.styles.Error
	}
	if bold {
		st = st.Bold(true)
	}
	return st.Render(text)
}

func (m Model) renderSignedUSDStyled(v float64) string {
	txt := FormatSignedUSD(v)
	if v < 0 {
		return m.styles.Error.Bold(true).Render(txt)
	}
	return m.styles.Success.Bold(true).Render(txt)
}

func joinLeftRight(left, right string, totalW int) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if lw+rw+1 <= totalW {
		return left + strings.Repeat(" ", totalW-lw-rw) + right
	}
	return ansi.Truncate(left+" "+right, totalW, "…")
}

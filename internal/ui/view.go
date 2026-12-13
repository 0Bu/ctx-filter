package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

func (m Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return data.Tr("Lade ctx-filter…", "Loading ctx-filter…")
	}
	if m.width < 60 || m.height < 16 {
		msg := m.styles.Warning.Render(
			fmt.Sprintf(data.Tr("Terminal zu klein (%dx%d).\nMindestens 60x16 erforderlich (empfohlen >= 80x24).", "Terminal too small (%dx%d).\nMinimum 60x16 required (recommended >= 80x24)."), m.width, m.height),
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
	case TabAudit:
		body = m.renderAuditTab()
	case TabWorkspaces:
		body = m.renderWorkspacesTab()
	default:
		body = m.renderOverviewTab()
	}
	footer := m.renderFooter()

	return lipgloss.JoinVertical(lipgloss.Left, header, tabs, body, footer)
}

func (m Model) renderHeader() string {
	w := maxInt(60, m.width)
	innerW := maxInt(20, w-2)

	// Row 1: Title + Live/Pause + Tariff/Backend + Balance + Quiet-Normal Status + Timestamp
	var liveBadge string
	if m.snapErr != "" {
		liveBadge = m.styles.BadgeErr.Render(data.Tr("● FEHLER", "● ERROR"))
	} else if m.paused {
		liveBadge = m.styles.BadgePause.Render("❚❚ PAUSE")
	} else if !m.hasSnap {
		liveBadge = m.styles.BadgeMuted.Render(data.Tr("● LÄDT", "● LOADING"))
	} else {
		liveBadge = m.styles.BadgeOK.Render(fmt.Sprintf("● LIVE %s", m.cfg.Interval))
	}

	defBackend := m.snap.DefaultBackend
	if defBackend == "" {
		defBackend = "openai"
	}
	oaLabel := "openai"
	if m.snap.Badges.OpenAI != "" {
		if defBackend == "openai" {
			oaLabel = "openai·" + m.snap.Badges.OpenAI
		} else {
			oaLabel = "OA·" + m.snap.Badges.OpenAI
		}
	}
	if w < 96 && defBackend == "openai" && strings.HasPrefix(m.snap.Badges.OpenAI, "FLEX") {
		oaLabel = "oa·flex"
	} else if w < 96 && defBackend == "openai" {
		oaLabel = "oa·" + m.snap.Badges.OpenAI
	}
	defPill := m.styles.Cyan.Render(oaLabel)
	if defBackend == "openai" {
		defPill = m.styles.BadgeAccent.Render(oaLabel)
	}

	balPill := m.renderBalanceBadge()
	healthPills := m.renderQuietHealthBadges(w >= 100)

	standStr := "—"
	if !m.lastUpdated.IsZero() {
		standStr = m.lastUpdated.Format("15:04:05")
	} else if m.snap.GeneratedLocal != "" {
		standStr = m.snap.GeneratedLocal
	}
	if w >= 96 {
		standStr = data.Tr("Stand ", "As of ") + standStr
	}

	titlePart := " " + m.styles.Title.Render("ctx-filter")
	right1 := m.styles.Muted.Render(standStr) + " "

	otherLeftW := lipgloss.Width(titlePart) + lipgloss.Width(liveBadge) + lipgloss.Width(defPill) + lipgloss.Width(balPill)
	numSpaces := 4
	if healthPills != "" {
		otherLeftW += lipgloss.Width(healthPills)
		numSpaces++
	}
	orChrome := 0
	if defBackend == "openrouter" {
		orChrome = 2 // BadgeOK Padding(0, 1)
	}
	remForOR := w - otherLeftW - numSpaces - lipgloss.Width(right1) - 1
	maxORText := remForOR - orChrome

	orRaw := strings.TrimSpace(m.snap.Badges.OpenRouter)
	orLbl := "OR"
	if orRaw != "" {
		fullOR := "OR·" + orRaw
		if runewidth.StringWidth(fullOR) <= maxORText {
			orLbl = fullOR
		} else if maxORText >= 7 {
			orLbl = "OR·" + Truncate(orRaw, maxORText-3)
		}
	}
	var orPill string
	if defBackend == "openrouter" {
		orPill = m.styles.BadgeOK.Render(orLbl)
	} else {
		orPill = m.styles.Warning.Render(orLbl)
	}

	leftParts := []string{
		titlePart,
		liveBadge,
		defPill,
		orPill,
		balPill,
	}
	if healthPills != "" {
		leftParts = append(leftParts, healthPills)
	}
	left1 := strings.Join(leftParts, " ")
	row1 := joinLeftRight(left1, right1, w)

	// Row 2: Today KPIs + htop multi-segment pipeline bar (without duplicate "Heute:")
	todayAll := m.snap.Today.All
	todayOr := m.snap.Today.OpenRouter
	todayOa := m.snap.Today.OpenAI
	todayLoc := m.snap.Today.Local

	pctStyled := m.styleSavingsPct(todayAll.PctDirect, FormatPct(todayAll.PctDirect), true)

	fullPrefix := fmt.Sprintf(data.Tr(" Heute: %s Calls (%dO/%dOR/%dL)  ", " Today: %s calls (%dO/%dOR/%dL)  "),
		m.styles.Bold.Render(FormatInt(int64(todayAll.Calls))),
		todayOa.Calls, todayOr.Calls, todayLoc.Calls,
	)
	fullSuffix := fmt.Sprintf(" %s (%s)  %s  ≈Net %s",
		pctStyled,
		m.styles.Success.Render(FormatSignedCompactTokens(todayAll.SavedDirect)),
		m.styles.Bold.Render(FormatUSDAdaptive(todayAll.CostSum)),
		m.renderSignedUSDStyled(todayAll.NetDirect),
	)
	availFullBar := w - lipgloss.Width(fullPrefix) - lipgloss.Width(fullSuffix)

	var row2Raw string
	if w >= 88 && availFullBar >= 8 {
		barW := minInt(32, availFullBar)
		bar := RenderPipelineBar(todayAll.RawSum, todayAll.PrestripSum, todayAll.FilteredSum, barW, m.styles)
		row2Raw = fullPrefix + bar + fullSuffix
	} else {
		compactPrefix := fmt.Sprintf(data.Tr(" Heu %s(%dO/%dOR/%dL) ", " Tod %s(%dO/%dOR/%dL) "),
			m.styles.Bold.Render(FormatInt(int64(todayAll.Calls))),
			todayOa.Calls, todayOr.Calls, todayLoc.Calls,
		)
		compactSuffix := fmt.Sprintf(" %s(%s) %s ≈N:%s",
			pctStyled,
			m.styles.Success.Render(FormatSignedCompactTokens(todayAll.SavedDirect)),
			m.styles.Bold.Render(FormatUSDAdaptive(todayAll.CostSum)),
			m.renderSignedUSDStyled(todayAll.NetDirect),
		)
		availCompactBar := w - lipgloss.Width(compactPrefix) - lipgloss.Width(compactSuffix)
		if availCompactBar >= 4 {
			barW := minInt(16, availCompactBar)
			bar := RenderPipelineBar(todayAll.RawSum, todayAll.PrestripSum, todayAll.FilteredSum, barW, m.styles)
			row2Raw = compactPrefix + bar + compactSuffix
		} else {
			row2Raw = compactPrefix + strings.TrimLeft(compactSuffix, " ")
		}
	}
	row2 := PadOrTruncateANSI(row2Raw, innerW+2)
	row3 := m.styles.HeaderRule.Render(strings.Repeat("─", w))

	return lipgloss.JoinVertical(lipgloss.Left, row1, row2, row3)
}

func (m Model) renderBalanceBadge() string {
	if m.cfg.NoBalance {
		return m.styles.Muted.Render("Bal —")
	}
	if m.balanceInFlight && m.balance == nil {
		return m.styles.Muted.Render("Bal …")
	}
	if m.balance == nil {
		return m.styles.Muted.Render("Bal —")
	}
	if m.balance.OK {
		if m.balance.Total != nil {
			val, err := strconv.ParseFloat(strings.TrimSpace(*m.balance.Total), 64)
			prefix := "$"
			if m.balance.Currency != "" && !strings.EqualFold(m.balance.Currency, "USD") {
				prefix = ""
			}
			txt := fmt.Sprintf("Bal %s%s", prefix, *m.balance.Total)
			if prefix == "" {
				txt += " " + m.balance.Currency
			}
			if m.balance.Error != nil && *m.balance.Error != "" {
				txt += "!"
			}
			if err == nil && val < 1.0 {
				return m.styles.BadgeWarn.Render(txt)
			}
			return m.styles.BadgeAccent.Render(txt)
		}
		if m.balance.UsageDaily != nil {
			return m.styles.BadgeAccent.Render("OR $" + *m.balance.UsageDaily + "/d")
		}
		if m.balance.Usage != nil {
			return m.styles.BadgeAccent.Render("OR $" + *m.balance.Usage)
		}
		return m.styles.BadgeAccent.Render("OR OK")
	}
	return m.styles.BadgeWarn.Render("Bal Err")
}

func (m Model) renderQuietHealthBadges(verbose bool) string {
	var alerts []string
	if m.snap.Spool.Pending > 0 {
		alerts = append(alerts, m.styles.BadgeWarn.Render(fmt.Sprintf("Spool %d", m.snap.Spool.Pending)))
	}
	var cdParts []string
	if m.snap.Providers.OpenRouter.Cooldown != nil {
		cdParts = append(cdParts, "OR "+m.snap.Providers.OpenRouter.Cooldown.RemainingLabel)
	}
	if m.snap.Providers.OpenAI.Cooldown != nil {
		cdParts = append(cdParts, "OA "+m.snap.Providers.OpenAI.Cooldown.RemainingLabel)
	}
	if len(cdParts) > 0 {
		alerts = append(alerts, m.styles.BadgeWarn.Render("CD "+strings.Join(cdParts, ",")))
	}
	if m.lockErr != "" && !m.hasLock {
		alerts = append(alerts, m.styles.BadgeErr.Render("Lock Err"))
	} else if m.hasLock {
		if m.lockStatus.ActiveLock != nil {
			alerts = append(alerts, m.styles.BadgeWarn.Render("Lock:"+Truncate(m.lockStatus.ActiveLock.Owner, 10)))
		} else if m.lockStatus.UnfixableCacheActive {
			alerts = append(alerts, m.styles.BadgeErr.Render("Lock-Cache!"))
		}
	}
	if len(alerts) > 0 {
		return strings.Join(alerts, " ")
	}
	if !m.hasLock {
		return ""
	}
	if verbose {
		return m.styles.Success.Render("✓ OK")
	}
	return m.styles.Success.Render("✓")
}

type tabBarInfo struct {
	left  string
	right string
	tabs  [4]struct {
		tab          Tab
		startX, endX int
	}
	mouseStartX int
	mouseEndX   int
	passStartX  int
	passEndX    int
}

func (m Model) tabBarLayout() tabBarInfo {
	callsN := len(m.filteredCalls())
	wsN := len(m.snap.Workspaces)
	var tabLabels [4]struct {
		tab   Tab
		label string
	}
	if m.width < 74 {
		tabLabels = [4]struct {
			tab   Tab
			label string
		}{
			{TabOverview, data.Tr("1 Üb", "1 Ov")},
			{TabCalls, "2 Cal"},
			{TabAudit, "3 Aud"},
			{TabWorkspaces, "4 WS"},
		}
	} else if m.width < 88 {
		tabLabels = [4]struct {
			tab   Tab
			label string
		}{
			{TabOverview, data.Tr("1 Über", "1 Over")},
			{TabCalls, fmt.Sprintf("2 Calls(%d)", callsN)},
			{TabAudit, fmt.Sprintf("3 Aud(%dd)", m.auditDays)},
			{TabWorkspaces, fmt.Sprintf("4 WS(%d)", wsN)},
		}
	} else if m.width < 115 {
		tabLabels = [4]struct {
			tab   Tab
			label string
		}{
			{TabOverview, data.Tr("1 Übersicht", "1 Overview")},
			{TabCalls, fmt.Sprintf(data.Tr("2 Aufrufe(%d)", "2 Calls(%d)"), callsN)},
			{TabAudit, fmt.Sprintf("3 Audit(%dd)", m.auditDays)},
			{TabWorkspaces, fmt.Sprintf("4 WS(%d)", wsN)},
		}
	} else {
		tabLabels = [4]struct {
			tab   Tab
			label string
		}{
			{TabOverview, data.Tr("1 Übersicht", "1 Overview")},
			{TabCalls, fmt.Sprintf(data.Tr("2 Aufrufe (%d)", "2 Calls (%d)"), callsN)},
			{TabAudit, fmt.Sprintf("3 Audit (%dd)", m.auditDays)},
			{TabWorkspaces, fmt.Sprintf("4 Workspaces (%d)", wsN)},
		}
	}

	var info tabBarInfo
	var rendered []string
	curX := 1 // leading space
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
	info.left = " " + strings.Join(rendered, " ")

	var mousePill, passPill, rightSep string
	if m.width < 108 {
		rightSep = " "
		if m.mouseEnabled {
			mousePill = m.styles.Accent.Render(data.Tr("[m]M:an", "[m]M:on"))
		} else {
			mousePill = m.styles.Warning.Render(data.Tr("[m]M:aus", "[m]M:off"))
		}
		if m.showPassDirect {
			passPill = m.styles.Accent.Render(data.Tr("[p]PD:an", "[p]PD:on"))
		} else {
			passPill = m.styles.Muted.Render(data.Tr("[p]PD:aus", "[p]PD:off"))
		}
		candRight := mousePill + rightSep + passPill + " "
		if m.width < 74 && lipgloss.Width(info.left)+lipgloss.Width(candRight)+1 > m.width {
			if m.mouseEnabled {
				mousePill = m.styles.Accent.Render("[m]M")
			} else {
				mousePill = m.styles.Warning.Render("[m]M")
			}
			if m.showPassDirect {
				passPill = m.styles.Accent.Render("[p]P")
			} else {
				passPill = m.styles.Muted.Render("[p]P")
			}
		}
	} else {
		rightSep = "  "
		if m.mouseEnabled {
			mousePill = m.styles.Accent.Render(data.Tr("[m] Maus: an", "[m] Mouse: on"))
		} else {
			mousePill = m.styles.Warning.Render(data.Tr("[m] Maus: aus", "[m] Mouse: off"))
		}
		if m.showPassDirect {
			passPill = m.styles.Accent.Render(data.Tr("[p] pass-direct: an", "[p] pass-direct: on"))
		} else {
			passPill = m.styles.Muted.Render(data.Tr("[p] pass-direct: aus", "[p] pass-direct: off"))
		}
	}
	info.right = mousePill + rightSep + passPill + " "

	lw := lipgloss.Width(info.left)
	rw := lipgloss.Width(info.right)
	rightStart := lw + 1
	if lw+rw+1 <= m.width || rw < m.width-4 {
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

func (m Model) renderFooter() string {
	availW := maxInt(10, m.width-2)

	compactHints := func(includeSpace bool) string {
		hints := []string{m.hint("1-4", "Tab")}
		switch m.activeTab {
		case TabOverview:
			hints = append(hints, m.hint("t", data.Tr("Zeit", "Range")), m.hint("Ent", "Det"))
		case TabCalls:
			hints = append(hints, m.hint("Ent", "Det"), m.hint("b/o/w", "Filt"), m.hint("s/S", "Sort"), m.hint("/", data.Tr("Suche", "Find")))
			if m.width >= 96 {
				hints = append(hints, m.hint("i", "Insp"))
			}
		case TabAudit:
			hints = append(hints, m.hint("t", data.Tr("Tage", "Days")), m.hint("h/l", "Box"), m.hint("Ent", data.Tr("Öffn", "Open")))
		case TabWorkspaces:
			hints = append(hints, m.hint("f", "Filt"), m.hint("s/S", "Sort"), m.hint("h/l", data.Tr("Fok", "Foc")))
		}
		if includeSpace {
			hints = append(hints, m.hint("Spc", "Pause"))
		}
		hints = append(hints, m.hint("?", data.Tr("Hilfe", "Help")), m.hint("q", data.Tr("Ende", "Quit")))
		return strings.Join(hints, " ")
	}

	var line1Content string
	if m.width >= 105 {
		base := []string{m.hint("1-4/Tab", "Views")}
		switch m.activeTab {
		case TabOverview:
			base = append(base, m.hint("t", data.Tr("Zeitraum", "Range")), m.hint("j/k", data.Tr("Vorschau", "Preview")), m.hint("Enter", "Details"))
		case TabCalls:
			base = append(base, m.hint("j/k", "Nav"), m.hint("Enter", "Details"),
				m.hint("b/o/w", "Filter"), m.hint("/", data.Tr("Suche", "Search")), m.hint("s/S", "Sort↕"), m.hint("i", "Inspector"))
		case TabAudit:
			base = append(base, m.hint("t", data.Tr("Fenster", "Window")), m.hint("h/l", data.Tr("Bereich", "Panel")), m.hint("j/k", "Nav"), m.hint("Enter", "Drilldown"))
		case TabWorkspaces:
			base = append(base, m.hint("j/k", "Nav"), m.hint("Enter", data.Tr("Aufrufe", "Calls")),
				m.hint("f", "Filter"), m.hint("/", data.Tr("Suche", "Search")), m.hint("s/S", "Sort↕"), m.hint("h/l", "Health"))
		}
		mid := []string{
			m.hint("Space", "Pause"),
			m.hint("R", "Reload"),
			m.hint("m", data.Tr("Maus", "Mouse")),
			m.hint("r", "Bal"),
			m.hint("d", "Drain"),
		}
		tail := []string{
			m.hint("?", data.Tr("Hilfe", "Help")),
			m.hint("q", data.Tr("Ende", "Quit")),
		}

		tryJoin := func(sep string, midCount int) (string, bool) {
			parts := make([]string, 0, len(base)+midCount+len(tail))
			parts = append(parts, base...)
			parts = append(parts, mid[:midCount]...)
			parts = append(parts, tail...)
			s := strings.Join(parts, sep)
			return s, lipgloss.Width(s) <= availW
		}

		if s, ok := tryJoin("  ", len(mid)); ok {
			line1Content = s
		} else {
			found := false
			for keep := len(mid); keep >= 0; keep-- {
				if s, ok := tryJoin(" ", keep); ok {
					line1Content = s
					found = true
					break
				}
			}
			if !found {
				line1Content = compactHints(true)
				if lipgloss.Width(line1Content) > availW {
					line1Content = compactHints(false)
				}
			}
		}
	} else {
		line1Content = compactHints(true)
		if lipgloss.Width(line1Content) > availW {
			line1Content = compactHints(false)
		}
	}
	line1 := " " + ansi.Truncate(line1Content, availW, "…")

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
		line2 = m.styles.ToastErr.Render(data.Tr("● Snapshot-Fehler: ", "● Snapshot error: ") + m.snapErr)
	} else if m.auditErr != "" && m.activeTab == TabAudit {
		line2 = m.styles.ToastErr.Render(data.Tr("● Audit-Fehler: ", "● Audit error: ") + m.auditErr)
	} else if m.lockErr != "" {
		line2 = m.styles.ToastErr.Render(data.Tr("● Repair-Lock-Fehler: ", "● Repair-lock error: ") + m.lockErr)
	} else {
		pauseNote := ""
		if m.paused {
			pauseNote = data.Tr(" · [PAUSIERT]", " · [PAUSED]")
		}
		line2 = m.styles.Muted.Render(
			fmt.Sprintf(data.Tr("Limit: %d · Intervall: %s · In-Process%s", "Limit: %d · Interval: %s · In-Process%s"), m.cfg.Limit, m.cfg.Interval, pauseNote),
		)
	}
	line2 = " " + ansi.Truncate(line2, maxInt(10, m.width-2), "…")

	return lipgloss.JoinVertical(lipgloss.Left, line1, line2)
}

func (m Model) hint(key, desc string) string {
	if desc == "" {
		return m.styles.KeyHintKey.Render(key)
	}
	return m.styles.KeyHintKey.Render(key) + " " + m.styles.KeyHintDesc.Render(desc)
}

func (m Model) renderModalScreen() string {
	maxModalW := minInt(maxInt(54, m.width-6), 88)
	maxModalW = minInt(maxModalW, maxInt(24, m.width-2))
	innerW := maxInt(20, maxModalW-4)

	var content string
	switch m.modal {
	case ModalDetail:
		content = m.renderDetailModal(innerW)
	case ModalConfirmCooldown:
		var active []string
		if m.snap.Providers.OpenRouter.Cooldown != nil {
			active = append(active, "openrouter ("+m.snap.Providers.OpenRouter.Cooldown.RemainingLabel+")")
		}
		if m.snap.Providers.OpenAI.Cooldown != nil {
			active = append(active, "openai ("+m.snap.Providers.OpenAI.Cooldown.RemainingLabel+")")
		}
		content = strings.Join([]string{
			m.styles.Warning.Render(data.Tr("Quota-Cooldown löschen?", "Clear quota cooldown?")),
			"",
			fmt.Sprintf(data.Tr("Aktive Cooldowns: %s", "Active cooldowns: %s"), strings.Join(active, ", ")),
			data.Tr("Aktion: ctx stats --clear-cooldown all --json", "Action: ctx stats --clear-cooldown all --json"),
			"",
			m.hint("y/Enter", data.Tr("Bestätigen", "Confirm")) + "   " + m.hint("n/Esc", data.Tr("Abbrechen", "Cancel")),
		}, "\n")
	case ModalConfirmRepairCache:
		statusStr := data.Tr("inaktiv", "inactive")
		if m.lockStatus.UnfixableCacheActive {
			statusStr = data.Tr("AKTIV (unfixable-Cache gesetzt)", "ACTIVE (unfixable cache set)")
		}
		content = strings.Join([]string{
			m.styles.Warning.Render(data.Tr("Repair-Lock unfixable-Cache leeren?", "Clear repair-lock unfixable cache?")),
			"",
			fmt.Sprintf(data.Tr("Aktueller Cache-Status: %s", "Current cache status: %s"), statusStr),
			data.Tr("Aktion: ctx repair-lock clear-cache", "Action: ctx repair-lock clear-cache"),
			data.Tr("(Aktive Repair-Locks bleiben unberührt.)", "(Active repair locks remain untouched.)"),
			"",
			m.hint("y/Enter", data.Tr("Bestätigen", "Confirm")) + "   " + m.hint("n/Esc", data.Tr("Abbrechen", "Cancel")),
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
	maxModalW = minInt(maxInt(54, m.width-6), 94)
	maxModalW = minInt(maxModalW, maxInt(24, m.width-2))
	innerW = maxInt(20, maxModalW-4)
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

	addSec(data.Tr("Kopfzeile & Visualisierung", "Header & Visualization"), [][2]string{
		{data.Tr("Pipeline-Balken", "Pipeline bar"), data.Tr("Prestrip (Cyan) + Cloud/Lokal (Grün) + Rest (Grau).", "Prestrip (cyan) + cloud/local (green) + remaining (gray).")},
		{"Quiet-Normal", data.Tr("✓ OK wenn gesund; Badges nur bei Spool, CD, Lock, Bal < $1.", "✓ OK when healthy; badges only on spool, CD, lock, bal < $1.")},
		{"Sparklines", data.Tr("7d-Verlauf (▁..█) für Calls, Kosten, p90 & Ersparnis-%.", "7d trend (▁..█) for calls, cost, p90 & savings %.")},
		{data.Tr("OR·<modell>", "OR·<model>"), data.Tr("Aktives OpenRouter-Fallback-Modell (Standard: DeepSeek V4.1 Flash).", "Active OpenRouter fallback model (default: DeepSeek V4.1 Flash).")},
		{"Bal / OR", data.Tr("OpenRouter Credits/Key-Limit oder Tages-Usage ([r] Refresh; 5m).", "OpenRouter credits/key limit or daily usage ([r] refresh; 5m).")},
	})

	addSec(data.Tr("Views & Kennzahlen (Tabs 1–4)", "Views & Metrics (Tabs 1–4)"), [][2]string{
		{data.Tr("Tab 1 Übersicht", "Tab 1 Overview"), data.Tr("Backend-Vergleich ([t] Gesamt/7d/Heute) & Sparklines.", "Backend comparison ([t] All/7d/Today) & sparklines.")},
		{data.Tr("Tab 2 Aufrufe", "Tab 2 Calls"), data.Tr("Filter/Suche inkl. cmd_slug, Sort [s/S], Inspector [i].", "Filter/search incl. cmd_slug, sort [s/S], inspector [i].")},
		{"Tab 3 Audit (7d)", data.Tr("Verlauf, Kostentreiber (Enter→Calls), Anomalien & Tee.", "History, cost drivers (Enter→Calls), anomalies & tee.")},
		{"Tab 4 Workspaces", data.Tr("Repo-Filter [f] (alle/heute/≥5) & scrollbarer Health [h/l].", "Repo filter [f] (all/today/≥5) & scrollable health [h/l].")},
		{data.Tr("≈ Netto", "≈ Net"), fmt.Sprintf(data.Tr("Schätzung für 1 Aufruf zu $%g/1M Eingabe-Tokens minus Filterkosten.", "Estimate for 1 turn at $%g/1M input tokens minus filter cost."), m.snap.FrontierPricePerM)},
	})

	addSec(data.Tr("Lokal / Prestrip & Token-Felder", "Local / Prestrip & Token Fields"), [][2]string{
		{"cmd_slug", data.Tr("Normalisierter Befehls-Slug bei run (z. B. run:go_test).", "Normalized command slug for run (e.g. run:go_test).")},
		{"map / pass-strip", data.Tr("Lokale Map bzw. nach Prestrip direkt durchgereicht (0-$).", "Local map or passed directly after prestrip (0-$).")},
		{"cache-hit", data.Tr("Identische Anfrage lokal aus SHA-256-Cache (0 API-Tokens).", "Identical request served from local SHA-256 cache (0 API tokens).")},
		{"pass-direct", data.Tr("Kurz (≤120 Z. & ≤6 KB), 1:1 ausgegeben ([p] ein/aus).", "Short (≤120 lines & ≤6 KB), passed 1:1 ([p] on/off).")},
		{"Sp (SP)", data.Tr("Aufruf liegt noch im Sandbox-Spool ([d] drainen).", "Call still in sandbox spool ([d] drain).")},
	})

	addSec(data.Tr("Tastenkürzel", "Keybindings"), [][2]string{
		{"1–4 · Tab", data.Tr("Views wechseln (Shift+Tab rückwärts).", "Switch views (Shift+Tab backwards).")},
		{"j/k · ↑/↓ · PgUp/Dn", data.Tr("Scrollen (g/G = Anfang/Ende; auch im Detail-Modal).", "Scroll (g/G = top/bottom; also in detail modal).")},
		{"Space / R", data.Tr("Live-Refresh pausieren/fortsetzen · Alles sofort neu laden.", "Pause/resume live refresh · Reload everything now.")},
		{"t", data.Tr("Zeitraum (Tab 1: Gesamt/7d/Heu) bzw. Audit (7d/14d/30d).", "Range (Tab 1: All/7d/Tod) or Audit window (7d/14d/30d).")},
		{"i", data.Tr("Split-Pane Aufruf-Inspector in Tab 2 ein/aus (≥96 Sp.).", "Toggle split-pane call inspector in Tab 2 (≥96 cols).")},
		{"b/o/w · f · / · s/S", data.Tr("Filter · Suche · Sort & Richtung (Esc = Reset).", "Filter · Search · Sort & order (Esc = reset).")},
		{"h/l · ←/→", data.Tr("Audit-Bereich (Tab 3) bzw. Workspaces/Health (Tab 4).", "Audit panel (Tab 3) or Workspaces/Health (Tab 4).")},
		{"p / m", data.Tr("pass-direct ein/aus · Maus an/aus (aus = Text markieren).", "Toggle pass-direct · Toggle mouse (off = select text).")},
		{"r / d / c / x", data.Tr("Balance · Spool drainen · Cooldown · Repair-Lock Cache.", "Balance · Drain spool · Cooldown · Repair-lock cache.")},
		{"? / q / Ctrl+C", data.Tr("Hilfe öffnen/schließen · Beenden.", "Open/close help · Quit.")},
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

	titleLeft := m.styles.Title.Render(data.Tr("ctx-filter Hilfe — Darstellung & Tastenkürzel", "ctx-filter Help — Display & Keybindings"))
	if innerW < 52 {
		titleLeft = m.styles.Title.Render(data.Tr("ctx-filter Hilfe", "ctx-filter Help"))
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
			footer = m.hint("j/k PgUp/Dn", "Scroll") + "  " + m.hint("Esc/q/?", data.Tr("Zu", "Close"))
		} else if m.mouseEnabled && innerW >= 60 {
			footer = m.hint("j/k ↑/↓ PgUp/Dn", data.Tr("Scrollen", "Scroll")) + "  " + m.hint(data.Tr("Esc/Enter/q/?/Klick", "Esc/Enter/q/?/Click"), data.Tr("Schließen", "Close"))
		} else {
			footer = m.hint("j/k ↑/↓ PgUp/Dn", data.Tr("Scrollen", "Scroll")) + "  " + m.hint("Esc/Enter/q/?", data.Tr("Schließen", "Close"))
		}
	} else if m.mouseEnabled {
		footer = m.hint(data.Tr("Esc/Enter/q/?/Klick", "Esc/Enter/q/?/Click"), data.Tr("Schließen", "Close"))
	} else {
		footer = m.hint("Esc/Enter/q/?", data.Tr("Schließen", "Close"))
	}
	footer = ansi.Truncate(footer, innerW, "…")

	out := make([]string, 0, len(visible)+4)
	out = append(out, titleLine, div)
	out = append(out, visible...)
	out = append(out, div, footer)
	return strings.Join(out, "\n")
}

func callNetDirectUSD(c data.CallEntry, frontierPricePerM float64) float64 {
	return float64(c.SavedTokens)*frontierPricePerM/1_000_000.0 - c.CostUSD
}

func (m Model) renderDetailModal(innerW int) string {
	if m.detailEntry == nil {
		return data.Tr("Keine Details ausgewählt.", "No call selected.")
	}
	c := *m.detailEntry
	spoolStr := data.Tr("nein", "no")
	if c.FromSpool {
		spoolStr = m.styles.Warning.Render(data.Tr("ja (aus Spool)", "yes (from spool)"))
	}
	slugStr := FormatCallSlug(c.Mode, c.CmdSlug)
	maxSlugW := maxInt(10, innerW-25-runewidth.StringWidth(c.Tier))
	if runewidth.StringWidth(slugStr) > maxSlugW {
		slugStr = Truncate(slugStr, maxSlugW)
	}
	wsStr := Truncate(c.Workspace, maxInt(10, innerW-26-lipgloss.Width(spoolStr)))
	barW := minInt(34, maxInt(10, innerW-22))
	bar := RenderPipelineBar(c.RawTokens, c.PrestripSavedTokens, c.FilteredTokens, barW, m.styles)
	netDirect := callNetDirectUSD(c, m.snap.FrontierPricePerM)

	lines := []string{
		m.styles.Title.Render(data.Tr("Aufruf-Details", "Call Details")) + "  " + m.styleProvider(c.Provider, c.Provider, true) + m.styles.Muted.Render(" ("+c.Backend+")"),
		m.styles.Divider.Render(strings.Repeat("─", innerW)),
		fmt.Sprintf(data.Tr("  Zeitstempel : %s", "  Timestamp   : %s"), c.TS),
		fmt.Sprintf(data.Tr("  Modus/Slug  : %s   Tier: %s", "  Mode/Slug   : %s   Tier: %s"), m.styles.Cyan.Render(slugStr), c.Tier),
		fmt.Sprintf("  Workspace   : %s   Spool: %s", wsStr, spoolStr),
		fmt.Sprintf("  CWD         : %s", Truncate(c.CWD, maxInt(14, innerW-16))),
	}
	if m.height > 18 {
		lines = append(lines, "")
	}
	lines = append(lines,
		fmt.Sprintf("  Pipeline    : %s  %s", bar, m.styleSavingsPct(c.SavedPct, FormatPct(c.SavedPct), true)),
		fmt.Sprintf(data.Tr("  Roh → Filter: %s → %s  (Pre: %s)", "  Raw → Filt. : %s → %s  (Pre: %s)"), FormatCompactTokens(c.RawTokens), FormatCompactTokens(c.FilteredTokens), FormatCompactTokens(c.PrestripSavedTokens)),
		fmt.Sprintf(data.Tr("  Gespart     : %s (%s)", "  Saved       : %s (%s)"), m.styleSigned(c.SavedTokens, FormatSignedInt(c.SavedTokens), true), FormatPct(c.SavedPct)),
		fmt.Sprintf("  API-Tokens  : P:%s O:%s R:%s C:%s",
			FormatCompactTokens(c.PromptTokens),
			FormatCompactTokens(c.CompletionTokens),
			FormatCompactTokens(c.ReasoningTokens),
			FormatCompactTokens(c.CacheHitTokens)),
		fmt.Sprintf(data.Tr("  Dauer/Kosten: %s · %s · ≈Net %s", "  Dur./Cost   : %s · %s · ≈Net %s"),
			m.styleLatency(c.ElapsedS, FormatDuration(c.ElapsedS)),
			FormatUSD(c.CostUSD),
			m.renderSignedUSDStyled(netDirect)),
	)
	if m.height > 18 {
		lines = append(lines, "")
	}
	closeKey := "Esc/Enter/q"
	if m.mouseEnabled {
		closeKey = data.Tr("Esc/Enter/q/Klick", "Esc/Enter/q/Click")
	}
	footer := m.hint(closeKey, data.Tr("Schließen", "Close"))
	if m.detailNavigable {
		footer = m.hint("j/k", data.Tr("Vorher/Nächst", "Prev/Next")) + "   " + footer
	}
	lines = append(lines, footer)
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], innerW, "…")
	}
	return strings.Join(lines, "\n")
}

type styledCell struct {
	text  string
	fg    *lipgloss.AdaptiveColor
	bold  bool
	align int // 0=left, 1=right
	w     int
}

func (m Model) renderStyledRow(cells []styledCell, availW int, selected bool) string {
	var b strings.Builder
	prefix := "  "
	if selected {
		prefix = m.styles.RowSelectedMarker.Render("▌") + lipgloss.NewStyle().Background(m.styles.SelBg).Render(" ")
	}
	b.WriteString(prefix)

	spaceSep := " "
	if selected {
		spaceSep = lipgloss.NewStyle().Background(m.styles.SelBg).Render(" ")
	}

	for i, c := range cells {
		if i > 0 {
			b.WriteString(spaceSep)
		}
		var txt string
		if c.align == 1 {
			txt = PadLeft(c.text, c.w)
		} else {
			txt = PadRight(c.text, c.w)
		}
		st := lipgloss.NewStyle()
		if c.fg != nil {
			st = st.Foreground(*c.fg)
		} else if selected {
			st = st.Foreground(m.styles.SelFg)
		}
		if c.bold || selected {
			st = st.Bold(true)
		}
		if selected {
			st = st.Background(m.styles.SelBg)
		}
		b.WriteString(st.Render(txt))
	}

	out := b.String()
	curW := lipgloss.Width(out)
	if curW > availW {
		out = ansi.Truncate(out, availW, "…")
		curW = lipgloss.Width(out)
	}
	if curW < availW {
		pad := strings.Repeat(" ", availW-curW)
		if selected {
			pad = lipgloss.NewStyle().Background(m.styles.SelBg).Render(pad)
		}
		out += pad
	}
	return out
}

func (m Model) providerColor(prov string) *lipgloss.AdaptiveColor {
	switch prov {
	case "openai":
		return &m.styles.CyanColor
	case "openrouter":
		return &m.styles.YellowColor
	case "deepseek":
		return &m.styles.MutedColor
	case "local":
		return &m.styles.LocalColor
	default:
		return nil
	}
}

func (m Model) savingsColor(pct float64) *lipgloss.AdaptiveColor {
	switch {
	case pct >= 90.0:
		return &m.styles.GreenColor
	case pct >= 60.0:
		return &m.styles.CyanColor
	case pct >= 20.0:
		return &m.styles.YellowColor
	default:
		return &m.styles.RedColor
	}
}

func (m Model) latencyColor(s float64) *lipgloss.AdaptiveColor {
	switch {
	case s > 20.0:
		return &m.styles.RedColor
	case s >= 8.0:
		return &m.styles.YellowColor
	case s > 0 && s < 2.0:
		return &m.styles.GreenColor
	default:
		return nil
	}
}

func (m Model) signedColor(val float64) *lipgloss.AdaptiveColor {
	if val < 0 {
		return &m.styles.RedColor
	}
	return &m.styles.GreenColor
}

func (m Model) styleProvider(prov, text string, bold bool) string {
	var st lipgloss.Style
	switch prov {
	case "openai":
		st = m.styles.Cyan
	case "openrouter":
		st = m.styles.Warning
	case "deepseek":
		st = m.styles.Muted
	case "local":
		st = m.styles.Local
	default:
		st = m.styles.Bold
	}
	if bold {
		st = st.Bold(true)
	}
	return st.Render(text)
}

func (m Model) styleSavingsPct(pct float64, text string, bold bool) string {
	c := m.savingsColor(pct)
	st := lipgloss.NewStyle().Foreground(*c)
	if bold {
		st = st.Bold(true)
	}
	return st.Render(text)
}

func (m Model) styleLatency(s float64, text string) string {
	c := m.latencyColor(s)
	if c == nil {
		return text
	}
	return lipgloss.NewStyle().Foreground(*c).Render(text)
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
	txt := FormatSignedUSDAdaptive(v)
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
	if rw < totalW-4 {
		truncLeft := ansi.Truncate(left, totalW-rw-1, "…")
		gap := maxInt(1, totalW-lipgloss.Width(truncLeft)-rw)
		return truncLeft + strings.Repeat(" ", gap) + right
	}
	return ansi.Truncate(left+" "+right, totalW, "…")
}

package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

func (m Model) renderWorkspacesTab() string {
	lay := m.computeLayout()
	ws := m.filteredWorkspaces()
	cursor, scroll := clampCursorAndScroll(m.wsCursor, m.wsScroll, len(ws), lay.wsPage)

	wsPanel := m.renderWorkspacePanel(
		lay.wsPanelRect.w, lay.wsPanelRect.h,
		ws, lay.wsPage, cursor, scroll,
		!m.wsFocusHealth,
	)
	healthPanel := m.renderHealthPanel(
		lay.healthPanelRect.w, lay.healthPanelRect.h,
		lay.healthContentCap, m.wsFocusHealth,
	)

	if lay.wsWide {
		return lipgloss.JoinHorizontal(lipgloss.Top, wsPanel, healthPanel)
	}
	return lipgloss.JoinVertical(lipgloss.Left, healthPanel, wsPanel)
}

func (m Model) renderWorkspacePanel(
	outerW, outerH int,
	ws []data.WorkspaceStat,
	page, cursor, scroll int,
	active bool,
) string {
	innerW := maxInt(20, outerW-4)
	cols := wsColsSpec(innerW)

	var titleL, titleR string
	if m.searching {
		titleL = m.styles.Accent.Render("Workspaces ") + m.searchInput.View()
		titleR = m.styles.Muted.Render("[Enter/Esc]")
	} else {
		qPart := ""
		if m.wsSearch != "" {
			qPart = fmt.Sprintf(" · /%s", Truncate(m.wsSearch, 12))
		}
		titleL = m.styles.Accent.Render(fmt.Sprintf("Workspaces (%d)", len(ws))) +
			m.styles.Muted.Render(" · ") +
			m.styles.ChipActive.Render("[f] "+m.wsFilter.Label()) +
			m.styles.Muted.Render(qPart)
		posTxt := "0/0"
		if len(ws) > 0 {
			posTxt = fmt.Sprintf("%d–%d/%d", scroll+1, minInt(len(ws), scroll+page), len(ws))
		}
		titleR = m.styles.Muted.Render(posTxt + data.Tr(" · [Enter] Aufrufe", " · [Enter] Calls"))
	}

	colHdr := func(name string, s WsSort, w int, right bool) string {
		txt := name
		if m.wsSort == s {
			txt = name + m.wsSort.Arrow(m.wsSortRev)
		}
		if right {
			return PadLeft(txt, w)
		}
		return PadRight(txt, w)
	}

	hdrParts := []string{
		colHdr("WORKSPACE", WsSortName, cols.nameW, false),
		colHdr("CALLS", WsSortCalls, cols.callsW, true),
	}
	if cols.showToday {
		hdrParts = append(hdrParts, colHdr(data.Tr("HEU", "TOD"), WsSortToday, cols.todayW, true))
	}
	hdrParts = append(hdrParts, colHdr(data.Tr("GESPART", "SAVED"), WsSortSaved, cols.savW, true))
	if cols.showBar {
		hdrParts = append(hdrParts, PadRight(data.Tr("QUOTE", "RATIO"), cols.barW), PadLeft("%", cols.pctW))
	}
	if cols.showCost {
		hdrParts = append(hdrParts, colHdr(data.Tr("KOSTEN", "COST"), WsSortCost, cols.costW, true))
	}
	hdrParts = append(hdrParts, colHdr(data.Tr("≈ NETTO", "≈ NET"), WsSortNetDirect, cols.netW, true))

	hdrLine := m.styles.TableHeaderRow.Render(PadOrTruncateANSI("  "+strings.Join(hdrParts, " "), cols.contentMax)) + " "

	lines := make([]string, 0, page+1)
	lines = append(lines, hdrLine)

	sb := RenderScrollbar(len(ws), page, scroll, m.styles)
	if len(ws) == 0 {
		lines = append(lines, m.styles.Muted.Render(data.Tr("  Keine Workspaces gefunden ([f] Filter / [Esc] Reset).", "  No workspaces found ([f] filter / [Esc] reset).")))
	} else {
		end := minInt(len(ws), scroll+page)
		for rowIdx := 0; rowIdx < page; rowIdx++ {
			idx := scroll + rowIdx
			if idx >= end {
				lines = append(lines, strings.Repeat(" ", cols.contentMax+1)+sb[rowIdx])
				continue
			}
			w := ws[idx]
			selected := active && idx == cursor
			row := m.renderWorkspaceRow(w, cols, selected)
			lines = append(lines, row+" "+sb[rowIdx])
		}
	}

	return RenderTitledBox(titleL, titleR, lines, outerW, outerH, active, m.styles)
}

func (m Model) renderWorkspaceRow(w data.WorkspaceStat, cols wsTableCols, selected bool) string {
	leftCells := []styledCell{
		{text: w.Name, bold: selected, w: cols.nameW},
		{text: fmt.Sprintf("%d", w.Calls), align: 1, w: cols.callsW},
	}
	if cols.showToday {
		var todayFG *lipgloss.AdaptiveColor
		if w.TodayCalls > 0 {
			todayFG = &m.styles.CyanColor
		} else {
			todayFG = &m.styles.MutedColor
		}
		leftCells = append(leftCells, styledCell{text: fmt.Sprintf("%d", w.TodayCalls), fg: todayFG, align: 1, w: cols.todayW})
	}
	leftCells = append(leftCells, styledCell{
		text: FormatSignedCompactTokens(w.SavedDirect),
		fg:   m.signedColor(float64(w.SavedDirect)), align: 1, w: cols.savW,
	})

	if !cols.showBar {
		if cols.showCost {
			leftCells = append(leftCells, styledCell{text: FormatUSDAdaptive(w.CostSum), align: 1, w: cols.costW})
		}
		leftCells = append(leftCells, styledCell{
			text: FormatSignedUSDAdaptive(w.NetDirect),
			fg:   m.signedColor(w.NetDirect), bold: true, align: 1, w: cols.netW,
		})
		return m.renderStyledRow(leftCells, cols.contentMax, selected)
	}

	leftW := 2 + cols.nameW + 1 + cols.callsW + 1 + cols.savW
	if cols.showToday {
		leftW += 1 + cols.todayW
	}
	leftPart := m.renderStyledRow(leftCells, leftW, selected)
	barFilled, barEmpty := m.styles.BarCloud, m.styles.BarEmpty
	if selected {
		barFilled = barFilled.Background(m.styles.SelBg)
		barEmpty = barEmpty.Background(m.styles.SelBg)
	}
	bar := RenderRatioBar(w.PctDirect, 100.0, cols.barW, barFilled, barEmpty)
	rightCells := []styledCell{
		{text: FormatPct(w.PctDirect), fg: m.savingsColor(w.PctDirect), align: 1, w: cols.pctW},
	}
	if cols.showCost {
		rightCells = append(rightCells, styledCell{text: FormatUSDAdaptive(w.CostSum), align: 1, w: cols.costW})
	}
	rightCells = append(rightCells, styledCell{
		text: FormatSignedUSDAdaptive(w.NetDirect),
		fg:   m.signedColor(w.NetDirect), bold: true, align: 1, w: cols.netW,
	})
	rightW := 2 + cols.pctW + 1 + cols.netW
	if cols.showCost {
		rightW += 1 + cols.costW
	}
	// Strip the 2-char prefix from rightPart
	rightRendered := m.renderStyledRow(rightCells, rightW, selected)
	rightTrimmed := ansi.Cut(rightRendered, 2, rightW)

	sep := " "
	if selected {
		sep = lipgloss.NewStyle().Background(m.styles.SelBg).Render(" ")
	}
	return PadOrTruncateANSI(leftPart+sep+bar+sep+rightTrimmed, cols.contentMax)
}

func (m Model) buildHealthLines(avail int) []string {
	var lines []string
	appendWrap := func(primary, continuation string) {
		if continuation == "" {
			lines = append(lines, primary)
			return
		}
		if lipgloss.Width(primary+" "+continuation) <= avail {
			lines = append(lines, primary+" "+continuation)
			return
		}
		lines = append(lines, primary)
		lines = append(lines, "  "+continuation)
	}

	oaKey := m.styles.Error.Render(data.Tr("fehlt", "missing"))
	if m.snap.Providers.OpenAI.KeyOK {
		oaKey = m.styles.Success.Render(data.Tr("aktiv", "active"))
	}
	orKey := m.styles.Error.Render(data.Tr("fehlt", "missing"))
	if m.snap.Providers.OpenRouter.KeyOK {
		orKey = m.styles.Success.Render(data.Tr("aktiv", "active"))
	}
	appendWrap(fmt.Sprintf("API-Keys     OpenAI %s", oaKey), fmt.Sprintf("· OpenRouter %s", orKey))

	if m.cfg.NoBalance {
		lines = append(lines, m.styles.Muted.Render(data.Tr("OR-Balance   deaktiviert", "OR-Balance   disabled")))
	} else if m.balance != nil {
		if m.balance.OK {
			switch m.balance.Mode {
			case "credits":
				tot := "0.00"
				if m.balance.Total != nil {
					tot = *m.balance.Total
				}
				lim := "0.00"
				if m.balance.Limit != nil {
					lim = *m.balance.Limit
				}
				usd := "0.00"
				if m.balance.Usage != nil {
					usd = *m.balance.Usage
				}
				appendWrap(
					fmt.Sprintf("OR-Credits   $%s %s", tot, m.balance.Currency),
					fmt.Sprintf(data.Tr("(Ges %s · Used $%s)  [r]", "(Tot %s · Used $%s)  [r]"), "$"+lim, usd),
				)
			case "key_limit":
				tot := "0.00"
				if m.balance.Total != nil {
					tot = *m.balance.Total
				}
				day := "0.00"
				if m.balance.UsageDaily != nil {
					day = *m.balance.UsageDaily
				}
				used := "0.00"
				if m.balance.Usage != nil {
					used = *m.balance.Usage
				}
				appendWrap(
					fmt.Sprintf("OR-Balance   $%s %s", tot, m.balance.Currency),
					fmt.Sprintf(data.Tr("(Heu $%s · Ges $%s)  [r]", "(Tod $%s · Tot $%s)  [r]"), day, used),
				)
			default:
				day := "0.00"
				if m.balance.UsageDaily != nil {
					day = *m.balance.UsageDaily
				}
				used := "0.00"
				if m.balance.Usage != nil {
					used = *m.balance.Usage
				}
				appendWrap(
					fmt.Sprintf(data.Tr("OR-Usage     Heu $%s · Ges $%s", "OR-Usage     Tod $%s · Tot $%s"), day, used),
					data.Tr("(kein Limit)  [r]", "(no limit)  [r]"),
				)
			}
		} else if m.balance.Error != nil {
			appendWrap(
				"OR-Balance   "+m.styles.Warning.Render(Truncate(*m.balance.Error, maxInt(10, avail-16))),
				"[r]",
			)
		}
	} else {
		lines = append(lines, m.styles.Muted.Render("OR-Balance   —  [r]"))
	}

	sp := m.snap.Spool
	spByProv := fmt.Sprintf("O:%d OR:%d L:%d", sp.ByProvider["openai"], sp.ByProvider["openrouter"], sp.ByProvider["local"])
	if dsSp := sp.ByProvider["deepseek"]; dsSp > 0 {
		spByProv += fmt.Sprintf(" D:%d", dsSp)
	}
	if sp.Pending > 0 {
		appendWrap(
			m.styles.Warning.Render(fmt.Sprintf(data.Tr("Spool        %d offen (%s)", "Spool        %d pending (%s)"), sp.Pending, spByProv)),
			m.styles.Warning.Render(" [d] drain"),
		)
	} else {
		appendWrap(
			fmt.Sprintf("Spool        %s (%s)", m.styles.Success.Render(data.Tr("0 offen", "0 pending")), spByProv),
			" [d]",
		)
	}

	cdText := m.styles.Success.Render(data.Tr("keine aktiv", "none active"))
	var cdList []string
	if cd := m.snap.Providers.OpenRouter.Cooldown; cd != nil {
		cdList = append(cdList, fmt.Sprintf("OR %s (%s)", cd.RemainingLabel, Truncate(cd.Reason, 16)))
	}
	if cd := m.snap.Providers.OpenAI.Cooldown; cd != nil {
		cdList = append(cdList, fmt.Sprintf("OA %s (%s)", cd.RemainingLabel, Truncate(cd.Reason, 16)))
	}
	if len(cdList) > 0 {
		appendWrap(
			"Cooldowns    "+m.styles.Warning.Render(strings.Join(cdList, "; ")),
			m.styles.Warning.Render(" [c]"),
		)
	} else {
		lines = append(lines, "Cooldowns    "+cdText)
	}

	if !m.hasLock {
		errPart := m.styles.Muted.Render(data.Tr("lädt…", "loading…"))
		if m.lockErr != "" {
			errPart = m.styles.Error.Render(Truncate(m.lockErr, maxInt(10, avail-15)))
		}
		lines = append(lines, "Repair-Lock  "+errPart)
	} else {
		if m.lockStatus.ActiveLock != nil {
			lk := m.lockStatus.ActiveLock
			appendWrap(
				fmt.Sprintf("Repair-Lock  %s · Owner=%s", m.styles.Warning.Render(data.Tr("AKTIV", "ACTIVE")), Truncate(lk.Owner, 14)),
				"· "+Truncate(lk.Reason, maxInt(14, avail-4)),
			)
		} else if m.lockStatus.UnfixableCacheActive {
			appendWrap(
				data.Tr("Repair-Lock  frei · ", "Repair-Lock  free · ")+m.styles.Error.Render(data.Tr("unfixable-Cache AKTIV", "unfixable cache ACTIVE")),
				data.Tr(" [x] leeren", " [x] clear"),
			)
		} else {
			appendWrap(
				"Repair-Lock  "+m.styles.Success.Render(data.Tr("frei", "free"))+data.Tr(" · Cache: inaktiv", " · Cache: inactive"),
				" [x]",
			)
		}

		if m.lockStatus.LastResult != nil {
			lr := m.lockStatus.LastResult
			stStyle := m.styles.Muted
			if lr.Status == "fixed" {
				stStyle = m.styles.Success
			} else if lr.Status == "unfixable" {
				stStyle = m.styles.Error
			}
			lines = append(lines, fmt.Sprintf("Last-Result  %s (%s)", stStyle.Render(lr.Status), Truncate(lr.FinishedISO, 19)))
			if lr.Summary != "" {
				lines = append(lines, "  "+m.styles.Muted.Render(Truncate(lr.Summary, maxInt(14, avail-2))))
			}
		} else {
			lines = append(lines, m.styles.Muted.Render("Last-Result  —"))
		}
	}

	if m.hasAudit {
		appendWrap(
			fmt.Sprintf("Audit/Tee    %d Tee-Logs", len(m.audit.TeeFiles)),
			fmt.Sprintf("· %d Cache-Hits (24h)", m.audit.Last24h.CacheHits),
		)
	}

	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], avail, "…")
	}
	return lines
}

func (m Model) renderHealthPanel(outerW, outerH, contentCap int, active bool) string {
	innerW := maxInt(20, outerW-4)
	avail := maxInt(16, innerW-2)
	allLines := m.buildHealthLines(avail)

	maxS := maxInt(0, len(allLines)-contentCap)
	scroll := m.healthScroll
	if scroll > maxS {
		scroll = maxS
	}
	if scroll < 0 {
		scroll = 0
	}

	sb := RenderScrollbar(len(allLines), contentCap, scroll, m.styles)
	lines := make([]string, 0, contentCap)
	for rowIdx := 0; rowIdx < contentCap; rowIdx++ {
		idx := scroll + rowIdx
		if idx < len(allLines) {
			lines = append(lines, PadOrTruncateANSI(allLines[idx], avail)+" "+sb[rowIdx])
		} else {
			lines = append(lines, strings.Repeat(" ", avail+1)+sb[rowIdx])
		}
	}

	titleR := ""
	if len(allLines) > contentCap {
		titleR = m.styles.Muted.Render(fmt.Sprintf("%d–%d/%d [h/l]", scroll+1, minInt(len(allLines), scroll+contentCap), len(allLines)))
	} else {
		titleR = m.styles.Muted.Render(data.Tr("[h/l] Fokus", "[h/l] Focus"))
	}
	return RenderTitledBox(
		m.styles.Accent.Render("System-Health & Repair-Lock"),
		titleR,
		lines, outerW, outerH, active, m.styles,
	)
}

package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

type auditBarInfo struct {
	left      string
	right     string
	winStartX int
	winEndX   int
	secs      [4]struct{ startX, endX int }
}

func (m Model) auditBarLayout() auditBarInfo {
	secNames := [4]string{
		data.Tr("Verlauf", "History"),
		data.Tr("Kostentreiber", "Cost Drivers"),
		data.Tr("Anomalien", "Anomalies"),
		"Tee & Agent",
	}
	if m.width < 96 {
		secNames = [4]string{
			data.Tr("Verl", "Hist"),
			data.Tr("Kost", "Cost"),
			"Anom",
			"Tee",
		}
	}
	var info auditBarInfo
	winChip := m.styles.Cyan.Render(fmt.Sprintf("[t] %dd", m.auditDays))
	info.winStartX = 1
	info.winEndX = 1 + lipgloss.Width(winChip)

	curX := info.winEndX + 2
	secChips := make([]string, 0, 4)
	for i, name := range secNames {
		var chip string
		if i == m.auditSection {
			chip = m.styles.ChipActive.Render(name)
		} else {
			chip = m.styles.ChipInactive.Render(name)
		}
		cw := lipgloss.Width(chip)
		info.secs[i] = struct{ startX, endX int }{startX: curX, endX: curX + cw}
		curX += cw + 1
		secChips = append(secChips, chip)
	}
	info.left = " " + winChip + "  " + strings.Join(secChips, " ")
	lw := lipgloss.Width(info.left)
	availRight := maxInt(0, maxInt(60, m.width)-lw-1)

	if !m.hasAudit {
		if m.auditErr != "" {
			info.right = m.styles.Error.Render(data.Tr("Fehler: ", "Error: ")+Truncate(m.auditErr, maxInt(8, minInt(28, availRight-9)))) + " "
		} else {
			info.right = m.styles.Muted.Render(data.Tr("lädt…", "loading…")) + " "
		}
	} else {
		l24 := m.audit.Last24h
		pctStr := m.styleSavingsPct(l24.SavedPct, FormatPct(l24.SavedPct), true)
		costStr := FormatUSDAdaptive(l24.CostUSD)
		candidates := []string{
			fmt.Sprintf("24h: %d · %s · %s · p90 %.1fs ", l24.Calls, pctStr, costStr, l24.CloudP90ElapsedS),
			fmt.Sprintf("24h: %d · %s · %s ", l24.Calls, pctStr, costStr),
			fmt.Sprintf("24h: %d · %s ", l24.Calls, pctStr),
			fmt.Sprintf("24h:%d ", l24.Calls),
		}
		info.right = candidates[len(candidates)-1]
		for _, cand := range candidates {
			if lipgloss.Width(cand) <= availRight {
				info.right = cand
				break
			}
		}
	}
	return info
}

func (m Model) renderAuditTab() string {
	lay := m.computeLayout()
	w := maxInt(60, m.width)

	bar := m.auditBarLayout()
	topBar := joinLeftRight(bar.left, bar.right, w)

	if lay.auditWide {
		p0 := m.renderAuditDailyPanel(lay.auditPanelRect[0].w, lay.auditPanelRect[0].h, lay.auditPage[0], m.auditSection == 0)
		p1 := m.renderAuditDriversPanel(lay.auditPanelRect[1].w, lay.auditPanelRect[1].h, lay.auditPage[1], m.auditSection == 1)
		p2 := m.renderAuditAnomaliesPanel(lay.auditPanelRect[2].w, lay.auditPanelRect[2].h, lay.auditPage[2], m.auditSection == 2)
		p3 := m.renderAuditCompliancePanel(lay.auditPanelRect[3].w, lay.auditPanelRect[3].h, lay.auditPage[3], m.auditSection == 3)

		topRow := lipgloss.JoinHorizontal(lipgloss.Top, p0, p1)
		botRow := lipgloss.JoinHorizontal(lipgloss.Top, p2, p3)
		return lipgloss.JoinVertical(lipgloss.Left, topBar, topRow, botRow)
	}

	r := lay.auditPanelRect[m.auditSection]
	pg := lay.auditPage[m.auditSection]
	var single string
	switch m.auditSection {
	case 0:
		single = m.renderAuditDailyPanel(r.w, r.h, pg, true)
	case 1:
		single = m.renderAuditDriversPanel(r.w, r.h, pg, true)
	case 2:
		single = m.renderAuditAnomaliesPanel(r.w, r.h, pg, true)
	default:
		single = m.renderAuditCompliancePanel(r.w, r.h, pg, true)
	}
	return lipgloss.JoinVertical(lipgloss.Left, topBar, single)
}

func (m Model) renderAuditDailyPanel(outerW, outerH, page int, active bool) string {
	innerW := maxInt(20, outerW-4)
	avail := maxInt(16, innerW-2)

	dateW, callsW, cldW, pctW, p90W, costW := 10, 6, 7, 6, 6, 8
	if extra := avail - 50; extra > 0 {
		addCld := minInt(2, extra)
		cldW += addCld
		extra -= addCld
		distributeExtra(extra, &dateW, &callsW, &cldW, &pctW, &p90W, &costW)
	}

	var lines []string
	hdr := fmt.Sprintf("  %s %s %s %s %s %s",
		PadRight(data.Tr("DATUM", "DATE"), dateW),
		PadLeft("CALLS", callsW),
		PadLeft("CLD/CA", cldW),
		PadLeft(data.Tr("ERSP", "SAV%"), pctW),
		PadLeft("P90", p90W),
		PadLeft(data.Tr("KOSTEN", "COST"), costW),
	)
	lines = append(lines, m.styles.TableHeaderRow.Render(PadOrTruncateANSI(hdr, avail))+" ")

	daily := m.audit.Daily
	if !m.hasAudit {
		if m.auditErr != "" {
			lines = append(lines, m.styles.Error.Render(data.Tr("  Fehler: ", "  Error: ")+Truncate(m.auditErr, maxInt(12, avail-10))))
		} else {
			lines = append(lines, m.styles.Muted.Render(data.Tr("  Audit-Daten werden geladen…", "  Loading audit data…")))
		}
		return RenderTitledBox(m.styles.Accent.Render(fmt.Sprintf(data.Tr("Tagesverlauf (%dd)", "Daily History (%dd)"), m.auditDays)), "", lines, outerW, outerH, active, m.styles)
	}
	if len(daily) == 0 {
		lines = append(lines, m.styles.Muted.Render(data.Tr("  (keine Tagesdaten im Fenster)", "  (no daily data in window)")))
		return RenderTitledBox(m.styles.Accent.Render(fmt.Sprintf(data.Tr("Tagesverlauf (%dd)", "Daily History (%dd)"), m.auditDays)), "", lines, outerW, outerH, active, m.styles)
	}

	// Show newest dates first for scannability, or chronological? Chronological keeps sparkline direction,
	// let's show newest first in table and put sparkline in header!
	rev := make([]int, len(daily))
	var sparkVals []float64
	for i := range daily {
		rev[i] = len(daily) - 1 - i
		sparkVals = append(sparkVals, float64(daily[i].Calls))
	}

	cursor, scroll := clampCursorAndScroll(m.auditCursor[0], m.auditScroll[0], len(rev), page)
	sb := RenderScrollbar(len(rev), page, scroll, m.styles)
	end := minInt(len(rev), scroll+page)
	for rowIdx := 0; rowIdx < page; rowIdx++ {
		idx := scroll + rowIdx
		if idx >= end {
			lines = append(lines, strings.Repeat(" ", avail+1)+sb[rowIdx])
			continue
		}
		d := daily[rev[idx]]
		cldCa := fmt.Sprintf("%d/%d", d.CloudCalls, d.CacheHits)
		cells := []styledCell{
			{text: d.Date, fg: &m.styles.MutedColor, w: dateW},
			{text: fmt.Sprintf("%d", d.Calls), bold: true, align: 1, w: callsW},
			{text: cldCa, fg: &m.styles.CyanColor, align: 1, w: cldW},
			{text: FormatPct(d.SavedPct), fg: m.savingsColor(d.SavedPct), align: 1, w: pctW},
			{text: FormatDurationSmart(d.P90ElapsedS), fg: m.latencyColor(d.P90ElapsedS), align: 1, w: p90W},
			{text: FormatUSDAdaptive(d.CostUSD), align: 1, w: costW},
		}
		row := m.renderStyledRow(cells, avail, active && idx == cursor)
		lines = append(lines, row+" "+sb[rowIdx])
	}

	spark := RenderSparkline(sparkVals, minInt(12, maxInt(4, len(sparkVals))), m.styles.Sparkline)
	return RenderTitledBox(
		m.styles.Accent.Render(fmt.Sprintf(data.Tr("Tagesverlauf (%dd)", "Daily History (%dd)"), m.auditDays)),
		spark,
		lines, outerW, outerH, active, m.styles,
	)
}

func (m Model) renderAuditDriversPanel(outerW, outerH, page int, active bool) string {
	innerW := maxInt(20, outerW-4)
	avail := maxInt(16, innerW-2)

	showBar := avail >= 54
	barW := 6
	if avail >= 66 {
		barW = minInt(10, 6+(avail-60)/6)
	}
	drivers := m.audit.TopByCost
	maxCost := 0.0
	for _, d := range drivers {
		if d.CostUSD > maxCost {
			maxCost = d.CostUSD
		}
	}
	costW := 8
	if avail >= 64 || maxCost >= 1000 {
		costW = 9
	}
	fixed := 17 + costW
	if showBar {
		fixed += 1 + barW
	}
	keyW := maxInt(10, avail-fixed)

	var hdr string
	if showBar {
		hdr = fmt.Sprintf("  %s %s %s %s %s",
			PadRight(data.Tr("SLUG / MODUS", "SLUG / MODE"), keyW),
			PadLeft("CALLS", 6),
			PadLeft("P90", 6),
			PadRight(data.Tr("ANTEIL", "SHARE"), barW),
			PadLeft(data.Tr("KOSTEN", "COST"), costW),
		)
	} else {
		hdr = fmt.Sprintf("  %s %s %s %s",
			PadRight(data.Tr("SLUG / MODUS", "SLUG / MODE"), keyW),
			PadLeft("CALLS", 6),
			PadLeft("P90", 6),
			PadLeft(data.Tr("KOSTEN", "COST"), costW),
		)
	}
	lines := []string{m.styles.TableHeaderRow.Render(PadOrTruncateANSI(hdr, avail)) + " "}

	if !m.hasAudit {
		if m.auditErr != "" {
			lines = append(lines, m.styles.Error.Render(data.Tr("  Fehler: ", "  Error: ")+Truncate(m.auditErr, maxInt(12, avail-10))))
		} else {
			lines = append(lines, m.styles.Muted.Render(data.Tr("  Audit-Daten werden geladen…", "  Loading audit data…")))
		}
		return RenderTitledBox(m.styles.Accent.Render(data.Tr("Top-Kostentreiber", "Top Cost Drivers")), "", lines, outerW, outerH, active, m.styles)
	}
	if len(drivers) == 0 {
		lines = append(lines, m.styles.Muted.Render(data.Tr("  (keine Kostentreiber im Fenster)", "  (no cost drivers in window)")))
		return RenderTitledBox(m.styles.Accent.Render(data.Tr("Top-Kostentreiber", "Top Cost Drivers")), "", lines, outerW, outerH, active, m.styles)
	}

	cursor, scroll := clampCursorAndScroll(m.auditCursor[1], m.auditScroll[1], len(drivers), page)
	sb := RenderScrollbar(len(drivers), page, scroll, m.styles)
	end := minInt(len(drivers), scroll+page)
	for rowIdx := 0; rowIdx < page; rowIdx++ {
		idx := scroll + rowIdx
		if idx >= end {
			lines = append(lines, strings.Repeat(" ", avail+1)+sb[rowIdx])
			continue
		}
		d := drivers[idx]
		if showBar {
			row := m.renderDriverRowWithBar(d.Key, d.Calls, d.P90ElapsedS, d.CostUSD, maxCost, keyW, barW, costW, avail, active && idx == cursor)
			lines = append(lines, row+" "+sb[rowIdx])
		} else {
			cells := []styledCell{
				{text: d.Key, fg: &m.styles.CyanColor, w: keyW},
				{text: fmt.Sprintf("%d", d.Calls), align: 1, w: 6},
				{text: FormatDurationSmart(d.P90ElapsedS), fg: m.latencyColor(d.P90ElapsedS), align: 1, w: 6},
				{text: FormatUSDAdaptive(d.CostUSD), bold: true, align: 1, w: costW},
			}
			row := m.renderStyledRow(cells, avail, active && idx == cursor)
			lines = append(lines, row+" "+sb[rowIdx])
		}
	}

	return RenderTitledBox(
		m.styles.Accent.Render(data.Tr("Top-Kostentreiber", "Top Cost Drivers")),
		m.styles.Muted.Render(data.Tr("[Enter] → Aufrufe", "[Enter] → Calls")),
		lines, outerW, outerH, active, m.styles,
	)
}

func (m Model) renderDriverRowWithBar(key string, calls int, p90, cost, maxCost float64, keyW, barW, costW, avail int, selected bool) string {
	leftCells := []styledCell{
		{text: key, fg: &m.styles.CyanColor, w: keyW},
		{text: fmt.Sprintf("%d", calls), align: 1, w: 6},
		{text: FormatDurationSmart(p90), fg: m.latencyColor(p90), align: 1, w: 6},
	}
	barFilled, barEmpty := m.styles.BarWarn, m.styles.BarEmpty
	if selected {
		barFilled = barFilled.Background(m.styles.SelBg)
		barEmpty = barEmpty.Background(m.styles.SelBg)
	}
	bar := RenderRatioBar(cost, maxCost, barW, barFilled, barEmpty)
	costTxt := PadLeft(FormatUSDAdaptive(cost), costW)
	if selected {
		costTxt = m.styles.RowSelected.Render(costTxt)
	} else {
		costTxt = m.styles.Bold.Render(costTxt)
	}
	leftW := 2 + keyW + 1 + 6 + 1 + 6
	leftPart := m.renderStyledRow(leftCells, leftW, selected)
	sep := " "
	if selected {
		sep = lipgloss.NewStyle().Background(m.styles.SelBg).Render(" ")
	}
	return PadOrTruncateANSI(leftPart+sep+bar+sep+costTxt, avail)
}

func (m Model) renderAuditAnomaliesPanel(outerW, outerH, page int, active bool) string {
	innerW := maxInt(20, outerW-4)
	avail := maxInt(16, innerW-2)
	slugW := maxInt(10, avail-32)

	hdr := fmt.Sprintf("  %s %s %s %s %s",
		PadRight(data.Tr("TYP", "TYPE"), 5),
		PadRight(data.Tr("MODUS / SLUG", "MODE / SLUG"), slugW),
		PadLeft("POST-PRE", 9),
		PadLeft(data.Tr("DAUER", "DUR."), 6),
		PadLeft(data.Tr("ERSP", "SAV%"), 6),
	)
	lines := []string{m.styles.TableHeaderRow.Render(PadOrTruncateANSI(hdr, avail)) + " "}

	if !m.hasAudit {
		if m.auditErr != "" {
			lines = append(lines, m.styles.Error.Render(data.Tr("  Fehler: ", "  Error: ")+Truncate(m.auditErr, maxInt(12, avail-10))))
		} else {
			lines = append(lines, m.styles.Muted.Render(data.Tr("  Audit-Daten werden geladen…", "  Loading audit data…")))
		}
		return RenderTitledBox(m.styles.Accent.Render(data.Tr("24h-Anomalien", "24h Anomalies")), "", lines, outerW, outerH, active, m.styles)
	}

	items := m.auditAnomalyItems()
	a := m.audit.Anomalies24h
	titleR := fmt.Sprintf("Dupl:%d", a.DuplicateSuspects)
	if len(items) == 0 {
		lines = append(lines, m.styles.Success.Render(data.Tr("  ✓ Keine 24h-Anomalien (>60k, >20s, <20%) erkannt.", "  ✓ No 24h anomalies (>60k, >20s, <20%) detected.")))
		return RenderTitledBox(m.styles.Accent.Render(data.Tr("24h-Anomalien", "24h Anomalies")), m.styles.Muted.Render(titleR), lines, outerW, outerH, active, m.styles)
	}

	cursor, scroll := clampCursorAndScroll(m.auditCursor[2], m.auditScroll[2], len(items), page)
	sb := RenderScrollbar(len(items), page, scroll, m.styles)
	end := minInt(len(items), scroll+page)
	for rowIdx := 0; rowIdx < page; rowIdx++ {
		idx := scroll + rowIdx
		if idx >= end {
			lines = append(lines, strings.Repeat(" ", avail+1)+sb[rowIdx])
			continue
		}
		it := items[idx]
		o := it.outlier
		tagFG := &m.styles.YellowColor
		if it.tag == ">20s" || it.tag == "<20%" {
			tagFG = &m.styles.RedColor
		}
		cells := []styledCell{
			{text: it.tag, fg: tagFG, bold: true, w: 5},
			{text: FormatCallSlug(o.Mode, o.CmdSlug), fg: &m.styles.CyanColor, w: slugW},
			{text: FormatCompactTokens(o.PostPrestripTokens), align: 1, w: 9},
			{text: FormatDurationSmart(o.ElapsedS), fg: m.latencyColor(o.ElapsedS), align: 1, w: 6},
			{text: FormatPct(o.SavedPct), fg: m.savingsColor(o.SavedPct), align: 1, w: 6},
		}
		row := m.renderStyledRow(cells, avail, active && idx == cursor)
		lines = append(lines, row+" "+sb[rowIdx])
	}

	return RenderTitledBox(
		m.styles.Accent.Render(fmt.Sprintf(data.Tr("24h-Anomalien (%d)", "24h Anomalies (%d)"), len(items))),
		m.styles.Muted.Render(titleR+" · [Enter]"),
		lines, outerW, outerH, active, m.styles,
	)
}

func (m Model) auditPanel3Lines(avail int) []string {
	if !m.hasAudit {
		return []string{m.styles.Muted.Render(data.Tr("Audit-Daten werden geladen…", "Loading audit data…"))}
	}
	var out []string
	au := m.audit.AgentUsage
	out = append(out, m.styles.Bold.Render(data.Tr("Agenten-Compliance (24h)", "Agent Compliance (24h)")))
	if !au.Readable {
		reason := data.Tr("Transkripte nicht lesbar", "Transcripts unreadable")
		if au.UnreadablePath != "" {
			reason += " (" + Truncate(au.UnreadablePath, maxInt(12, avail-30)) + ")"
		}
		out = append(out, m.styles.Muted.Render("  "+reason))
	} else {
		if avail < 56 {
			out = append(out, fmt.Sprintf("  Sess:%d/%d · ctx:%d · Unwr:%d · Tee:%d",
				au.SessionsUsingFilter, au.SessionsScanned, au.FilterInvocations,
				au.UnwrappedHeavyCommands, au.TeeIgnoredReruns))
		} else {
			out = append(out, fmt.Sprintf("  Sessions:%d/%d · ctx:%d · Unwrapped:%d · Tee-Ign:%d",
				au.SessionsUsingFilter, au.SessionsScanned, au.FilterInvocations,
				au.UnwrappedHeavyCommands, au.TeeIgnoredReruns))
		}
		for i, sig := range au.CoachingSignals {
			if i >= 2 {
				break
			}
			out = append(out, "  "+m.styles.Warning.Render("• "+Truncate(sig, maxInt(12, avail-4))))
		}
	}

	out = append(out, "")
	out = append(out, m.styles.Bold.Render(fmt.Sprintf(data.Tr("Tee-Roh-Logs (%d)", "Tee Raw Logs (%d)"), len(m.audit.TeeFiles))))
	if len(m.audit.TeeFiles) == 0 {
		out = append(out, m.styles.Muted.Render(data.Tr("  Keine Tee-Archive vorhanden.", "  No tee archives found.")))
	} else {
		for _, tf := range m.audit.TeeFiles {
			modDisp := tf.ModTime
			if len(modDisp) >= 16 && modDisp[10] == 'T' {
				modDisp = strings.Replace(modDisp[5:16], "T", " ", 1)
			}
			nameW := maxInt(10, avail-24)
			out = append(out, fmt.Sprintf("  %s  %s  %s",
				PadRight(tf.Name, nameW),
				PadLeft(FormatBytesCompact(tf.SizeBytes), 7),
				m.styles.Muted.Render(Truncate(modDisp, 11)),
			))
		}
	}
	for i := range out {
		out[i] = ansi.Truncate(out[i], avail, "…")
	}
	return out
}

func (m Model) renderAuditCompliancePanel(outerW, outerH, page int, active bool) string {
	innerW := maxInt(20, outerW-4)
	avail := maxInt(16, innerW-2)
	allLines := m.auditPanel3Lines(avail)

	maxS := maxInt(0, len(allLines)-page)
	scroll := m.auditScroll[3]
	if scroll > maxS {
		scroll = maxS
	}
	if scroll < 0 {
		scroll = 0
	}
	sb := RenderScrollbar(len(allLines), page, scroll, m.styles)
	lines := make([]string, 0, page)
	for rowIdx := 0; rowIdx < page; rowIdx++ {
		idx := scroll + rowIdx
		if idx < len(allLines) {
			lines = append(lines, PadOrTruncateANSI(allLines[idx], avail)+" "+sb[rowIdx])
		} else {
			lines = append(lines, strings.Repeat(" ", avail+1)+sb[rowIdx])
		}
	}

	return RenderTitledBox(
		m.styles.Accent.Render(data.Tr("Tee-Logs & Agent-Compliance", "Tee Logs & Agent Compliance")),
		m.styles.Muted.Render(fmt.Sprintf(data.Tr("%d Zeilen", "%d lines"), len(allLines))),
		lines, outerW, outerH, active, m.styles,
	)
}

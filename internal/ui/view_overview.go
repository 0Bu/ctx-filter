package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"ctx-filter/internal/data"
)

func (m Model) overviewTotalsSection() data.TotalsSection {
	switch m.overviewScope {
	case Scope7d:
		return m.snap.Last7d
	case ScopeToday:
		return data.TotalsSection{
			All:      m.snap.Today.All,
			OpenAI:   m.snap.Today.OpenAI,
			DeepSeek: m.snap.Today.DeepSeek,
			Local:    m.snap.Today.Local,
		}
	default:
		return m.snap.Totals
	}
}

func (m Model) renderOverviewTab() string {
	lay := m.computeLayout()
	w := maxInt(60, m.width)
	innerW := maxInt(20, w-4)

	compPanel := m.renderOverviewCompPanel(w, innerW, lay.ovCompH)
	parts := []string{compPanel}

	if lay.ovMidH > 0 {
		mid := m.renderOverviewMidSection(w, lay.ovMidH)
		parts = append(parts, mid)
	}

	if lay.ovPreviewH >= 4 {
		prevPanel := m.renderOverviewPreviewPanel(w, innerW, lay.ovPreviewH, lay.ovPreviewPage)
		parts = append(parts, prevPanel)
	}

	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func (m Model) renderOverviewCompPanel(outerW, innerW, outerH int) string {
	sec := m.overviewTotalsSection()
	tod := m.snap.Today
	wide := innerW >= 106
	ultraNarrow := innerW < 66

	var hdr string
	switch {
	case wide:
		callsHdr := "CALLS"
		if m.overviewScope == ScopeAll {
			callsHdr = "CALLS (HEU)"
		}
		hdr = fmt.Sprintf("  %s %s %s %s %s %s %s %s",
			PadRight("BACKEND", 21),
			PadLeft(callsHdr, 12),
			PadLeft("ROH → FILTER", 17),
			PadLeft("GESPART", 9),
			PadLeft("%", 6),
			PadLeft("Ø ZEIT", 7),
			PadLeft("KOSTEN", 9),
			PadLeft("NETTO ×5", 11),
		)
	case ultraNarrow:
		hdr = fmt.Sprintf("  %s %s %s %s %s %s",
			PadRight("BACKEND", 9),
			PadLeft("CALLS", 7),
			PadLeft("GESPART", 8),
			PadLeft("%", 5),
			PadLeft("KOSTEN", 7),
			PadLeft("NETTO×5", 10),
		)
	default:
		hdr = fmt.Sprintf("  %s %s %s %s %s %s",
			PadRight("BACKEND", 15),
			PadLeft("CALLS", 9),
			PadLeft("GESPART", 9),
			PadLeft("%", 6),
			PadLeft("KOSTEN", 8),
			PadLeft("NETTO×5", 11),
		)
	}

	rows := []struct {
		label      string
		shortLabel string
		agg        data.Aggregate
		tod        data.Aggregate
		prov       string
		bold       bool
	}{
		{"openai (gpt-6-luna)", "openai", sec.OpenAI, tod.OpenAI, "openai", false},
		{"deepseek (flash)", "deepseek", sec.DeepSeek, tod.DeepSeek, "deepseek", false},
		{"local (prestrip/map)", "local", sec.Local, tod.Local, "local", false},
		{"GESAMT", "GESAMT", sec.All, tod.All, "all", true},
	}

	lines := make([]string, 0, 5)
	lines = append(lines, m.styles.TableHeaderRow.Render(PadOrTruncateANSI(hdr, innerW)))

	for _, r := range rows {
		callsTxt := FormatInt(int64(r.agg.Calls))
		if m.overviewScope == ScopeAll {
			callsTxt = fmt.Sprintf("%s (%d)", FormatInt(int64(r.agg.Calls)), r.tod.Calls)
		}
		savTxt := FormatSignedCompactTokens(r.agg.SavedDirect)
		pctTxt := FormatPct(r.agg.PctDirect)
		costTxt := FormatUSDAdaptive(r.agg.CostSum)
		netTxt := FormatSignedUSDAdaptive(r.agg.Net5x)

		switch {
		case wide:
			rohFilt := fmt.Sprintf("%s→%s", FormatCompactTokens(r.agg.RawSum), FormatCompactTokens(r.agg.FilteredSum))
			cells := []styledCell{
				{text: r.label, fg: m.providerColor(r.prov), bold: r.bold, w: 21},
				{text: callsTxt, bold: r.bold, align: 1, w: 12},
				{text: rohFilt, fg: &m.styles.MutedColor, bold: r.bold, align: 1, w: 17},
				{text: savTxt, fg: m.signedColor(float64(r.agg.SavedDirect)), bold: r.bold, align: 1, w: 9},
				{text: pctTxt, fg: m.savingsColor(r.agg.PctDirect), bold: r.bold, align: 1, w: 6},
				{text: FormatDurationSmart(r.agg.AvgElapsedS), fg: m.latencyColor(r.agg.AvgElapsedS), bold: r.bold, align: 1, w: 7},
				{text: costTxt, bold: r.bold, align: 1, w: 9},
				{text: netTxt, fg: m.signedColor(r.agg.Net5x), bold: true, align: 1, w: 11},
			}
			lines = append(lines, m.renderStyledRow(cells, innerW, false))
		case ultraNarrow:
			narrowCalls := FormatCompactTokens(int64(r.agg.Calls))
			if m.overviewScope == ScopeAll && len(fmt.Sprintf("%d(%d)", r.agg.Calls, r.tod.Calls)) <= 7 {
				narrowCalls = fmt.Sprintf("%d(%d)", r.agg.Calls, r.tod.Calls)
			}
			cells := []styledCell{
				{text: r.shortLabel, fg: m.providerColor(r.prov), bold: r.bold, w: 9},
				{text: narrowCalls, bold: r.bold, align: 1, w: 7},
				{text: savTxt, fg: m.signedColor(float64(r.agg.SavedDirect)), bold: r.bold, align: 1, w: 8},
				{text: pctTxt, fg: m.savingsColor(r.agg.PctDirect), bold: r.bold, align: 1, w: 5},
				{text: costTxt, bold: r.bold, align: 1, w: 7},
				{text: netTxt, fg: m.signedColor(r.agg.Net5x), bold: true, align: 1, w: 10},
			}
			lines = append(lines, m.renderStyledRow(cells, innerW, false))
		default:
			cells := []styledCell{
				{text: r.label, fg: m.providerColor(r.prov), bold: r.bold, w: 15},
				{text: callsTxt, bold: r.bold, align: 1, w: 9},
				{text: savTxt, fg: m.signedColor(float64(r.agg.SavedDirect)), bold: r.bold, align: 1, w: 9},
				{text: pctTxt, fg: m.savingsColor(r.agg.PctDirect), bold: r.bold, align: 1, w: 6},
				{text: costTxt, bold: r.bold, align: 1, w: 8},
				{text: netTxt, fg: m.signedColor(r.agg.Net5x), bold: true, align: 1, w: 11},
			}
			lines = append(lines, m.renderStyledRow(cells, innerW, false))
		}
	}

	titleL := m.styles.Accent.Render("Backend-Vergleich (" + m.overviewScope.Label() + ")")
	titleR := m.styles.Muted.Render("[t] Gesamt / 7d / Heute")
	return RenderTitledBox(titleL, titleR, lines, outerW, outerH, false, m.styles)
}

func (m Model) overviewTrendSeries() (calls, costs, p90, pct []float64, callsAvg float64, cost7d, p90_7d, pct24h float64) {
	if !m.hasAudit {
		return nil, nil, nil, nil, 0, m.snap.Last7d.All.CostSum, 0, m.snap.Today.All.PctDirect
	}
	for _, d := range m.audit.Daily {
		calls = append(calls, float64(d.Calls))
		costs = append(costs, d.CostUSD)
		p90 = append(p90, d.P90ElapsedS)
		pct = append(pct, d.SavedPct)
	}
	if len(m.audit.Daily) > 0 {
		callsAvg = float64(m.audit.WindowTotal.Calls) / float64(len(m.audit.Daily))
	}
	cost7d = m.audit.WindowTotal.CostUSD
	p90_7d = m.audit.WindowTotal.CloudP90ElapsedS
	if p90_7d == 0 {
		p90_7d = m.audit.WindowTotal.P90ElapsedS
	}
	pct24h = m.audit.Last24h.SavedPct
	return calls, costs, p90, pct, callsAvg, cost7d, p90_7d, pct24h
}

func (m Model) renderOverviewMidSection(w, midH int) string {
	lb := m.snap.LocalBreakdown
	callsS, costsS, p90S, pctS, callsAvg, cost7d, p90_7d, pct24h := m.overviewTrendSeries()

	var anomBadge string
	if m.hasAudit {
		a := m.audit.Anomalies24h
		anomBadge = fmt.Sprintf(">60k:%d · >20s:%d · <20%%:%d · Dupl:%d · Tee:%d",
			len(a.LargePayloads), len(a.SlowCalls), len(a.LowSavings), a.DuplicateSuspects, len(m.audit.TeeFiles))
	} else {
		anomBadge = "lädt…"
	}

	if midH == 1 {
		spark := RenderSparkline(callsS, 7, m.styles.Sparkline)
		txt := fmt.Sprintf(" %dd: %s Ø%.0f/d · %s | Lokal map:%d strip:%d cache:%d pd:%d | Prestrip +%s | Anom: %s",
			m.auditDays, spark, callsAvg, FormatUSDAdaptive(cost7d),
			lb.Map, lb.PassStrip, lb.CacheHit, lb.PassDirect,
			FormatCompactTokens(lb.PrestripTotalTokens),
			anomBadge,
		)
		return PadOrTruncateANSI(txt, w)
	}

	if midH <= 4 || w < 100 {
		innerW := maxInt(20, w-4)
		sparkCalls := RenderSparkline(callsS, 7, m.styles.Sparkline)
		sparkCost := RenderSparkline(costsS, 7, m.styles.Success)
		if midH == 3 {
			l1 := fmt.Sprintf("%s Ø%.0f/d %s · map:%d strip:%d cache:%d pd:%d · Anom %s",
				sparkCalls, callsAvg, FormatUSDAdaptive(cost7d),
				lb.Map, lb.PassStrip, lb.CacheHit, lb.PassDirect, anomBadge)
			return RenderTitledBox(
				m.styles.Accent.Render(fmt.Sprintf("%dd-Trend & Lokal", m.auditDays)),
				m.styles.Muted.Render("[2] Aufrufe [3] Audit"),
				[]string{PadOrTruncateANSI(l1, innerW)},
				w, midH, false, m.styles,
			)
		}
		l1 := fmt.Sprintf("Calls/d %s Ø%.0f/d · Kosten %s %s · p90 %.1fs · Ersp 24h %.1f%%",
			sparkCalls, callsAvg, sparkCost, FormatUSDAdaptive(cost7d), p90_7d, pct24h)
		l2 := fmt.Sprintf("Lokal map:%d strip:%d cache:%d pd:%d · Prestrip +%s (Heu +%s) · Anom %s",
			lb.Map, lb.PassStrip, lb.CacheHit, lb.PassDirect,
			FormatCompactTokens(lb.PrestripTotalTokens), FormatCompactTokens(lb.PrestripTodayTokens),
			anomBadge)
		return RenderTitledBox(
			m.styles.Accent.Render(fmt.Sprintf("%dd-Trend & Lokal/Anomalien", m.auditDays)),
			m.styles.Muted.Render("[3] Audit"),
			[]string{PadOrTruncateANSI(l1, innerW), PadOrTruncateANSI(l2, innerW)},
			w, midH, false, m.styles,
		)
	}

	// Side-by-side 2 panels (midH == 6, 4 content lines each)
	leftW := w / 2
	rightW := w - leftW
	leftInner := maxInt(20, leftW-4)
	rightInner := maxInt(20, rightW-4)

	sparkW := 7
	if leftInner >= 50 {
		sparkW = 10
	}
	leftLines := []string{
		fmt.Sprintf("Calls/d  %s  %s heute · Ø %.0f/d",
			RenderSparkline(callsS, sparkW, m.styles.Sparkline),
			m.styles.Bold.Render(FormatInt(int64(m.snap.Today.All.Calls))),
			callsAvg),
		fmt.Sprintf("Kosten   %s  %s heute · %s / %dd",
			RenderSparkline(costsS, sparkW, m.styles.Success),
			FormatUSDAdaptive(m.snap.Today.All.CostSum),
			FormatUSDAdaptive(cost7d),
			m.auditDays),
		fmt.Sprintf("p90 Lat  %s  %.1fs / %dd Cloud-p90",
			RenderSparkline(p90S, sparkW, m.styles.Warning),
			p90_7d, m.auditDays),
		fmt.Sprintf("Ersparn  %s  %.1f%% heute · %.1f%% / 24h",
			RenderSparkline(pctS, sparkW, m.styles.Success),
			m.snap.Today.All.PctDirect, pct24h),
	}
	leftPanel := RenderTitledBox(
		m.styles.Accent.Render(fmt.Sprintf("%d-Tage-Trend (Sparklines)", m.auditDays)),
		m.styles.Muted.Render("[3] Audit"),
		leftLines, leftW, midH, false, m.styles,
	)

	var modeParts []string
	for i, ms := range m.snap.Modes {
		if i >= 4 {
			break
		}
		modeParts = append(modeParts, fmt.Sprintf("%s:%s", ms.Mode, FormatCompactTokens(int64(ms.Total))))
	}
	modeStr := "—"
	if len(modeParts) > 0 {
		modeStr = strings.Join(modeParts, " · ")
	}
	anomLine := m.styles.Muted.Render("Anom 24h  lädt…")
	if m.hasAudit {
		a := m.audit.Anomalies24h
		if len(a.LargePayloads) > 0 || len(a.SlowCalls) > 0 || len(a.LowSavings) > 0 || a.DuplicateSuspects > 0 {
			anomLine = fmt.Sprintf("%s %s",
				m.styles.Warning.Render("Anom 24h !"),
				fmt.Sprintf(">60k:%d · >20s:%d · <20%%:%d · Dupl:%d · Tee:%d",
					len(a.LargePayloads), len(a.SlowCalls), len(a.LowSavings), a.DuplicateSuspects, len(m.audit.TeeFiles)),
			)
		} else {
			anomLine = fmt.Sprintf("%s keine Ausreißer · Tee:%d",
				m.styles.Success.Render("Anom 24h ✓"), len(m.audit.TeeFiles))
		}
	}

	rightLines := []string{
		fmt.Sprintf("Lokal     map:%d · strip:%d · cache:%d · direct:%d",
			lb.Map, lb.PassStrip, lb.CacheHit, lb.PassDirect),
		fmt.Sprintf("Prestrip  %s gesamt · %s heute (vor API)",
			m.styles.Cyan.Render("+"+FormatCompactTokens(lb.PrestripTotalTokens)),
			"+"+FormatCompactTokens(lb.PrestripTodayTokens)),
		anomLine,
		fmt.Sprintf("Top-Modi  %s", m.styles.Muted.Render(modeStr)),
	}
	for i := range rightLines {
		rightLines[i] = PadOrTruncateANSI(rightLines[i], rightInner)
	}
	rightPanel := RenderTitledBox(
		m.styles.Accent.Render("Lokal, Cache & 24h-Anomalien"),
		"",
		rightLines, rightW, midH, false, m.styles,
	)

	return lipgloss.JoinHorizontal(lipgloss.Top, leftPanel, rightPanel)
}

func (m Model) renderOverviewPreviewPanel(outerW, innerW, outerH, page int) string {
	calls := m.filteredCalls()
	limit := minInt(page, len(calls))

	lines := make([]string, 0, page+1)
	cols := callsColsSpec(innerW, false)
	lines = append(lines, m.renderCallsTableHeader(innerW, cols, false))

	if len(calls) == 0 {
		lines = append(lines, m.styles.Muted.Render("  (keine gefilterten Aufrufe — [p] für pass-direct)"))
	} else {
		for i := 0; i < limit; i++ {
			lines = append(lines, m.renderCallTableRow(calls[i], innerW, cols, i == m.overviewCursor))
		}
	}

	titleL := m.styles.Accent.Render("Neueste Aufrufe (Enter = Details · [2] alle)")
	posTxt := "0 / 0"
	if limit > 0 {
		posTxt = fmt.Sprintf("1–%d / %d", limit, len(calls))
	}
	titleR := m.styles.Muted.Render(posTxt)
	if !m.showPassDirect && m.snap.RecentHiddenPassDirect > 0 {
		titleR = m.styles.Muted.Render(fmt.Sprintf("%d/%d (+%d PD aus)", limit, len(calls), m.snap.RecentHiddenPassDirect))
	}
	return RenderTitledBox(titleL, titleR, lines, outerW, outerH, false, m.styles)
}

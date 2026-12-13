package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

func (m Model) overviewTotalsSection() data.TotalsSection {
	switch m.overviewScope {
	case Scope7d:
		return m.snap.Last7d
	case ScopeToday:
		return data.TotalsSection{
			All:        m.snap.Today.All,
			OpenAI:     m.snap.Today.OpenAI,
			OpenRouter: m.snap.Today.OpenRouter,
			DeepSeek:   m.snap.Today.DeepSeek,
			Local:      m.snap.Today.Local,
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

func growUpTo(extra *int, cur *int, target int) {
	if *extra <= 0 || target <= *cur {
		return
	}
	need := target - *cur
	if need > *extra {
		need = *extra
	}
	*cur += need
	*extra -= need
}

func (m Model) renderOverviewCompPanel(outerW, innerW, outerH int) string {
	sec := m.overviewTotalsSection()
	tod := m.snap.Today
	wide := innerW >= 106
	ultraNarrow := innerW < 66

	oaModel := strings.TrimSpace(m.snap.Badges.OpenAIModel)
	if oaModel == "" {
		oaModel = "gpt-6-luna"
	}
	orModel := strings.TrimSpace(m.snap.Badges.OpenRouter)
	if orModel == "" {
		orModel = "—"
	}

	type compRow struct {
		backend string
		model   string
		agg     data.Aggregate
		tod     data.Aggregate
		prov    string
		bold    bool

		callsTxt string
		rfTxt    string
		savTxt   string
		pctTxt   string
		durTxt   string
		costTxt  string
		netTxt   string
	}

	rawRows := []compRow{
		{backend: "openai", model: oaModel, agg: sec.OpenAI, tod: tod.OpenAI, prov: "openai"},
		{backend: "openrouter", model: orModel, agg: sec.OpenRouter, tod: tod.OpenRouter, prov: "openrouter"},
		{backend: "local", model: "prestrip/map", agg: sec.Local, tod: tod.Local, prov: "local"},
		{backend: data.Tr("GESAMT", "TOTAL"), model: "", agg: sec.All, tod: tod.All, prov: "all", bold: true},
	}

	needBackend := runewidth.StringWidth("BACKEND")
	needModel := runewidth.StringWidth(data.Tr("MODELL", "MODEL"))
	needCalls := runewidth.StringWidth("CALLS")
	if wide && m.overviewScope == ScopeAll {
		needCalls = runewidth.StringWidth(data.Tr("CALLS (HEU)", "CALLS (TOD)"))
	}
	needRF := runewidth.StringWidth(data.Tr("ROH → FILTER", "RAW → FILT."))
	needSav := runewidth.StringWidth(data.Tr("GESPART", "SAVED"))
	needPct := 6 // "100.0%"
	needDur := runewidth.StringWidth(data.Tr("Ø ZEIT", "AVG DUR"))
	needCost := runewidth.StringWidth(data.Tr("KOSTEN", "COST"))
	needNet := runewidth.StringWidth(data.Tr("≈ NETTO", "≈ NET"))

	for i := range rawRows {
		r := &rawRows[i]
		r.callsTxt = FormatInt(int64(r.agg.Calls))
		if m.overviewScope == ScopeAll {
			r.callsTxt = fmt.Sprintf("%s (%d)", FormatInt(int64(r.agg.Calls)), r.tod.Calls)
		}
		r.rfTxt = fmt.Sprintf("%s→%s", FormatCompactTokens(r.agg.RawSum), FormatCompactTokens(r.agg.FilteredSum))
		r.savTxt = FormatSignedCompactTokens(r.agg.SavedDirect)
		r.pctTxt = FormatPct(r.agg.PctDirect)
		r.durTxt = FormatDurationSmart(r.agg.AvgElapsedS)
		r.costTxt = FormatUSDAdaptive(r.agg.CostSum)
		r.netTxt = FormatSignedUSDAdaptive(r.agg.NetDirect)

		needBackend = maxInt(needBackend, runewidth.StringWidth(r.backend))
		needModel = maxInt(needModel, runewidth.StringWidth(r.model))
		needCalls = maxInt(needCalls, runewidth.StringWidth(r.callsTxt))
		needRF = maxInt(needRF, runewidth.StringWidth(r.rfTxt))
		needSav = maxInt(needSav, runewidth.StringWidth(r.savTxt))
		needPct = maxInt(needPct, runewidth.StringWidth(r.pctTxt))
		needDur = maxInt(needDur, runewidth.StringWidth(r.durTxt))
		needCost = maxInt(needCost, runewidth.StringWidth(r.costTxt))
		needNet = maxInt(needNet, runewidth.StringWidth(r.netTxt))
	}

	var (
		backendW, modelW, callsW, rfW, savW, pctW, durW, costW, netW int
		hdr                                                          string
	)
	switch {
	case wide:
		backendW, modelW, callsW, rfW, savW, pctW, durW, costW, netW = 10, 12, 11, 14, 9, 6, 6, 8, 10
		extra := innerW - 96
		growUpTo(&extra, &callsW, needCalls)
		growUpTo(&extra, &rfW, needRF)
		growUpTo(&extra, &savW, needSav)
		growUpTo(&extra, &pctW, needPct)
		growUpTo(&extra, &durW, needDur)
		growUpTo(&extra, &costW, needCost)
		growUpTo(&extra, &netW, needNet)
		growUpTo(&extra, &modelW, needModel)
		growUpTo(&extra, &backendW, needBackend)
		distributeExtra(extra, &backendW, &modelW, &callsW, &rfW, &savW, &pctW, &durW, &costW, &netW)

		callsHdr := "CALLS"
		if m.overviewScope == ScopeAll {
			callsHdr = data.Tr("CALLS (HEU)", "CALLS (TOD)")
		}
		hdr = fmt.Sprintf("  %s %s %s %s %s %s %s %s %s",
			PadRight("BACKEND", backendW),
			PadRight(data.Tr("MODELL", "MODEL"), modelW),
			PadLeft(callsHdr, callsW),
			PadLeft(data.Tr("ROH → FILTER", "RAW → FILT."), rfW),
			PadLeft(data.Tr("GESPART", "SAVED"), savW),
			PadLeft("%", pctW),
			PadLeft(data.Tr("Ø ZEIT", "AVG DUR"), durW),
			PadLeft(data.Tr("KOSTEN", "COST"), costW),
			PadLeft(data.Tr("≈ NETTO", "≈ NET"), netW),
		)
	case ultraNarrow:
		backendW, callsW, savW, pctW, costW, netW = 10, 7, 8, 6, 7, 10
		extra := innerW - 55
		growUpTo(&extra, &callsW, needCalls)
		growUpTo(&extra, &savW, needSav)
		growUpTo(&extra, &pctW, needPct)
		growUpTo(&extra, &costW, needCost)
		growUpTo(&extra, &netW, needNet)
		growUpTo(&extra, &backendW, needBackend)
		distributeExtra(extra, &backendW, &callsW, &savW, &pctW, &costW, &netW)
		hdr = fmt.Sprintf("  %s %s %s %s %s %s",
			PadRight("BACKEND", backendW),
			PadLeft("CALLS", callsW),
			PadLeft(data.Tr("GESPART", "SAVED"), savW),
			PadLeft("%", pctW),
			PadLeft(data.Tr("KOSTEN", "COST"), costW),
			PadLeft(data.Tr("≈NETTO", "≈NET"), netW),
		)
	default:
		backendW, modelW, callsW, savW, pctW, costW, netW = 10, 9, 8, 8, 6, 7, 10
		extra := innerW - 66
		growUpTo(&extra, &callsW, needCalls)
		growUpTo(&extra, &savW, needSav)
		growUpTo(&extra, &pctW, needPct)
		growUpTo(&extra, &costW, needCost)
		growUpTo(&extra, &netW, needNet)
		growUpTo(&extra, &modelW, needModel)
		growUpTo(&extra, &backendW, needBackend)
		if m.overviewScope == ScopeAll {
			growUpTo(&extra, &callsW, 11)
		}
		distributeExtra(extra, &backendW, &modelW, &callsW, &savW, &pctW, &costW, &netW)
		callsHdr := "CALLS"
		if m.overviewScope == ScopeAll && callsW >= 11 {
			callsHdr = data.Tr("CALLS (HEU)", "CALLS (TOD)")
		}
		hdr = fmt.Sprintf("  %s %s %s %s %s %s %s",
			PadRight("BACKEND", backendW),
			PadRight(data.Tr("MODELL", "MODEL"), modelW),
			PadLeft(callsHdr, callsW),
			PadLeft(data.Tr("GESPART", "SAVED"), savW),
			PadLeft("%", pctW),
			PadLeft(data.Tr("KOSTEN", "COST"), costW),
			PadLeft(data.Tr("≈ NETTO", "≈ NET"), netW),
		)
	}

	lines := make([]string, 0, 5)
	lines = append(lines, m.styles.TableHeaderRow.Render(PadOrTruncateANSI(hdr, innerW)))

	for _, r := range rawRows {
		switch {
		case wide:
			cells := []styledCell{
				{text: r.backend, fg: m.providerColor(r.prov), bold: r.bold, w: backendW},
				{text: r.model, bold: r.bold, w: modelW},
				{text: r.callsTxt, bold: r.bold, align: 1, w: callsW},
				{text: r.rfTxt, fg: &m.styles.MutedColor, bold: r.bold, align: 1, w: rfW},
				{text: r.savTxt, fg: m.signedColor(float64(r.agg.SavedDirect)), bold: r.bold, align: 1, w: savW},
				{text: r.pctTxt, fg: m.savingsColor(r.agg.PctDirect), bold: r.bold, align: 1, w: pctW},
				{text: r.durTxt, fg: m.latencyColor(r.agg.AvgElapsedS), bold: r.bold, align: 1, w: durW},
				{text: r.costTxt, bold: r.bold, align: 1, w: costW},
				{text: r.netTxt, fg: m.signedColor(r.agg.NetDirect), bold: true, align: 1, w: netW},
			}
			lines = append(lines, m.renderStyledRow(cells, innerW, false))
		case ultraNarrow:
			narrowCalls := r.callsTxt
			if runewidth.StringWidth(narrowCalls) > callsW {
				compactPair := fmt.Sprintf("%d(%d)", r.agg.Calls, r.tod.Calls)
				if m.overviewScope == ScopeAll && runewidth.StringWidth(compactPair) <= callsW {
					narrowCalls = compactPair
				} else {
					narrowCalls = FormatCompactTokens(int64(r.agg.Calls))
				}
			}
			cells := []styledCell{
				{text: r.backend, fg: m.providerColor(r.prov), bold: r.bold, w: backendW},
				{text: narrowCalls, bold: r.bold, align: 1, w: callsW},
				{text: r.savTxt, fg: m.signedColor(float64(r.agg.SavedDirect)), bold: r.bold, align: 1, w: savW},
				{text: r.pctTxt, fg: m.savingsColor(r.agg.PctDirect), bold: r.bold, align: 1, w: pctW},
				{text: r.costTxt, bold: r.bold, align: 1, w: costW},
				{text: r.netTxt, fg: m.signedColor(r.agg.NetDirect), bold: true, align: 1, w: netW},
			}
			lines = append(lines, m.renderStyledRow(cells, innerW, false))
		default:
			cells := []styledCell{
				{text: r.backend, fg: m.providerColor(r.prov), bold: r.bold, w: backendW},
				{text: r.model, bold: r.bold, w: modelW},
				{text: r.callsTxt, bold: r.bold, align: 1, w: callsW},
				{text: r.savTxt, fg: m.signedColor(float64(r.agg.SavedDirect)), bold: r.bold, align: 1, w: savW},
				{text: r.pctTxt, fg: m.savingsColor(r.agg.PctDirect), bold: r.bold, align: 1, w: pctW},
				{text: r.costTxt, bold: r.bold, align: 1, w: costW},
				{text: r.netTxt, fg: m.signedColor(r.agg.NetDirect), bold: true, align: 1, w: netW},
			}
			lines = append(lines, m.renderStyledRow(cells, innerW, false))
		}
	}

	titleL := m.styles.Accent.Render(data.Tr("Backend-Vergleich (", "Backend Comparison (") + m.overviewScope.Label() + ")")
	titleR := m.styles.Muted.Render(data.Tr("[t] Gesamt / 7d / Heute", "[t] All / 7d / Today"))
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
	if m.audit.WindowDays > 0 {
		callsAvg = float64(m.audit.WindowTotal.Calls) / float64(m.audit.WindowDays)
	}
	cost7d = m.audit.WindowTotal.CostUSD
	p90_7d = m.audit.WindowTotal.CloudP90ElapsedS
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
		anomBadge = data.Tr("lädt…", "loading…")
	}

	if midH == 1 {
		spark := RenderSparkline(callsS, 7, m.styles.Sparkline)
		txt := fmt.Sprintf(data.Tr(" %dd: %s Ø%.0f/d · %s | Lokal map:%d strip:%d cache:%d pd:%d | Prestrip +%s | Anom: %s", " %dd: %s Ø%.0f/d · %s | Local map:%d strip:%d cache:%d pd:%d | Prestrip +%s | Anom: %s"),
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
				m.styles.Accent.Render(fmt.Sprintf(data.Tr("%dd-Trend & Lokal", "%dd Trend & Local"), m.auditDays)),
				m.styles.Muted.Render(data.Tr("[2] Aufrufe [3] Audit", "[2] Calls [3] Audit")),
				[]string{PadOrTruncateANSI(l1, innerW)},
				w, midH, false, m.styles,
			)
		}
		l1 := fmt.Sprintf(data.Tr("Calls/d %s Ø%.0f/d · Kosten %s %s · p90 %.1fs · Ersp 24h %.1f%%", "Calls/d %s Ø%.0f/d · Cost %s %s · p90 %.1fs · Sav 24h %.1f%%"),
			sparkCalls, callsAvg, sparkCost, FormatUSDAdaptive(cost7d), p90_7d, pct24h)
		l2 := fmt.Sprintf(data.Tr("Lokal map:%d strip:%d cache:%d pd:%d · Prestrip +%s (Heu +%s) · Anom %s", "Local map:%d strip:%d cache:%d pd:%d · Prestrip +%s (Tod +%s) · Anom %s"),
			lb.Map, lb.PassStrip, lb.CacheHit, lb.PassDirect,
			FormatCompactTokens(lb.PrestripTotalTokens), FormatCompactTokens(lb.PrestripTodayTokens),
			anomBadge)
		return RenderTitledBox(
			m.styles.Accent.Render(fmt.Sprintf(data.Tr("%dd-Trend & Lokal/Anomalien", "%dd Trend & Local/Anomalies"), m.auditDays)),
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

	dataN := maxInt(7, len(callsS))
	maxSparkW := 7
	if leftInner >= 60 {
		maxSparkW = minInt(30, leftInner-44)
	} else if leftInner >= 50 {
		maxSparkW = 10
	}
	sparkW := maxInt(7, minInt(dataN, maxSparkW))
	leftLines := []string{
		fmt.Sprintf(data.Tr("Calls/d  %s  %s heute · Ø %.0f/d", "Calls/d  %s  %s today · Ø %.0f/d"),
			RenderSparkline(callsS, sparkW, m.styles.Sparkline),
			m.styles.Bold.Render(FormatInt(int64(m.snap.Today.All.Calls))),
			callsAvg),
		fmt.Sprintf(data.Tr("Kosten   %s  %s heute · %s / %dd", "Cost     %s  %s today · %s / %dd"),
			RenderSparkline(costsS, sparkW, m.styles.Success),
			FormatUSDAdaptive(m.snap.Today.All.CostSum),
			FormatUSDAdaptive(cost7d),
			m.auditDays),
		fmt.Sprintf("p90 Lat  %s  %.1fs / %dd Cloud-p90",
			RenderSparkline(p90S, sparkW, m.styles.Warning),
			p90_7d, m.auditDays),
		fmt.Sprintf(data.Tr("Ersparn  %s  %.1f%% heute · %.1f%% / 24h", "Savings  %s  %.1f%% today · %.1f%% / 24h"),
			RenderSparkline(pctS, sparkW, m.styles.Success),
			m.snap.Today.All.PctDirect, pct24h),
	}
	for i := range leftLines {
		leftLines[i] = PadOrTruncateANSI(leftLines[i], leftInner)
	}
	leftPanel := RenderTitledBox(
		m.styles.Accent.Render(fmt.Sprintf(data.Tr("%d-Tage-Trend (Sparklines)", "%d-Day Trend (Sparklines)"), m.auditDays)),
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
	tightRight := rightInner < 56
	anomLine := m.styles.Muted.Render(data.Tr("Anom 24h  lädt…", "Anom 24h  loading…"))
	if m.hasAudit {
		a := m.audit.Anomalies24h
		if len(a.LargePayloads) > 0 || len(a.SlowCalls) > 0 || len(a.LowSavings) > 0 || a.DuplicateSuspects > 0 {
			if tightRight {
				anomLine = fmt.Sprintf("%s %s",
					m.styles.Warning.Render("Anom 24h!"),
					fmt.Sprintf(">60k:%d >20s:%d <20%%:%d Dup:%d T:%d",
						len(a.LargePayloads), len(a.SlowCalls), len(a.LowSavings), a.DuplicateSuspects, len(m.audit.TeeFiles)),
				)
			} else {
				anomLine = fmt.Sprintf("%s %s",
					m.styles.Warning.Render("Anom 24h !"),
					fmt.Sprintf(">60k:%d · >20s:%d · <20%%:%d · Dupl:%d · Tee:%d",
						len(a.LargePayloads), len(a.SlowCalls), len(a.LowSavings), a.DuplicateSuspects, len(m.audit.TeeFiles)),
				)
			}
		} else {
			anomLine = fmt.Sprintf(data.Tr("%s keine Ausreißer · Tee:%d", "%s no outliers · Tee:%d"),
				m.styles.Success.Render("Anom 24h ✓"), len(m.audit.TeeFiles))
		}
	}

	lokalLine := fmt.Sprintf(data.Tr("Lokal     map:%d · strip:%d · cache:%d · direct:%d", "Local     map:%d · strip:%d · cache:%d · direct:%d"),
		lb.Map, lb.PassStrip, lb.CacheHit, lb.PassDirect)
	prestripLine := fmt.Sprintf(data.Tr("Prestrip  %s gesamt · %s heute (vor API)", "Prestrip  %s total · %s today (pre-API)"),
		m.styles.Cyan.Render("+"+FormatCompactTokens(lb.PrestripTotalTokens)),
		"+"+FormatCompactTokens(lb.PrestripTodayTokens))
	if tightRight {
		lokalLine = fmt.Sprintf(data.Tr("Lokal     map:%d · strip:%d · cache:%d · pd:%d", "Local     map:%d · strip:%d · cache:%d · pd:%d"),
			lb.Map, lb.PassStrip, lb.CacheHit, lb.PassDirect)
		prestripLine = fmt.Sprintf(data.Tr("Prestrip  %s ges. · %s heute", "Prestrip  %s tot. · %s today"),
			m.styles.Cyan.Render("+"+FormatCompactTokens(lb.PrestripTotalTokens)),
			"+"+FormatCompactTokens(lb.PrestripTodayTokens))
	}

	rightLines := []string{
		lokalLine,
		prestripLine,
		anomLine,
		fmt.Sprintf(data.Tr("Top-Modi  %s", "Top Modes %s"), m.styles.Muted.Render(modeStr)),
	}
	for i := range rightLines {
		rightLines[i] = PadOrTruncateANSI(rightLines[i], rightInner)
	}
	rightPanel := RenderTitledBox(
		m.styles.Accent.Render(data.Tr("Lokal, Cache & 24h-Anomalien", "Local, Cache & 24h Anomalies")),
		"",
		rightLines, rightW, midH, false, m.styles,
	)

	return lipgloss.JoinHorizontal(lipgloss.Top, leftPanel, rightPanel)
}

func (m Model) renderOverviewPreviewPanel(outerW, innerW, outerH, page int) string {
	calls := m.filteredCalls()
	limit := minInt(page, len(calls))

	lines := make([]string, 0, page+1)
	cols := callsColsSpec(innerW, false, false)
	lines = append(lines, m.renderCallsTableHeader(cols.contentMax, cols, false))

	if len(calls) == 0 {
		lines = append(lines, m.styles.Muted.Render(data.Tr("  (keine gefilterten Aufrufe — [p] für pass-direct)", "  (no filtered calls — [p] for pass-direct)")))
	} else {
		for i := 0; i < limit; i++ {
			lines = append(lines, m.renderCallTableRow(calls[i], cols.contentMax, cols, i == m.overviewCursor))
		}
	}

	titleL := m.styles.Accent.Render(data.Tr("Neueste Aufrufe (Enter = Details · [2] alle)", "Latest Calls (Enter = Details · [2] all)"))
	posTxt := "0 / 0"
	if limit > 0 {
		posTxt = fmt.Sprintf("1–%d / %d", limit, len(calls))
	}
	titleR := m.styles.Muted.Render(posTxt)
	if !m.showPassDirect && m.snap.RecentHiddenPassDirect > 0 {
		titleR = m.styles.Muted.Render(fmt.Sprintf(data.Tr("%d/%d (+%d PD aus)", "%d/%d (+%d PD off)"), limit, len(calls), m.snap.RecentHiddenPassDirect))
	}
	return RenderTitledBox(titleL, titleR, lines, outerW, outerH, false, m.styles)
}

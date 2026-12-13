package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

func (m Model) renderCallsTab() string {
	lay := m.computeLayout()
	calls := m.filteredCalls()
	inspOpen := m.inspectorVisible()

	// Top filter / search bar (1 line)
	var filterBar string
	if m.searching {
		filterBar = " " + m.styles.Accent.Render(data.Tr("Suche: ", "Search: ")) + m.searchInput.View() +
			m.styles.Muted.Render(data.Tr("  [Enter] übernehmen · [Esc] leeren", "  [Enter] apply · [Esc] clear"))
	} else {
		chip := func(label, val string, active bool) string {
			txt := label + ":" + val
			if active {
				return m.styles.ChipActive.Render(txt)
			}
			return m.styles.ChipInactive.Render(txt)
		}
		allLbl := data.Tr("alle", "all")
		be := m.callBackend
		if be == "" {
			be = allLbl
		}
		mo := m.callMode
		if mo == "" {
			mo = allLbl
		}
		ws := m.callWs
		if ws == "" {
			ws = allLbl
		}
		q := m.callSearch
		if q == "" {
			q = "—"
		}
		inspVal := data.Tr("aus", "off")
		if inspOpen {
			inspVal = data.Tr("an", "on")
		}
		sortChip := m.styles.Cyan.Render("[s/S] " + m.callSort.LabelWithArrow(m.callSortRev))
		hitsStr := m.styles.Bold.Render(fmt.Sprintf(data.Tr("%d Treffer", "%d hits"), len(calls)))

		if m.width >= 135 {
			chipsStr := " " + strings.Join([]string{
				chip("[b]", be, m.callBackend != ""),
				chip("[o]", Truncate(mo, 14), m.callMode != ""),
				chip("[w]", Truncate(ws, 24), m.callWs != ""),
				chip("[/]", Truncate(q, 20), m.callSearch != ""),
				sortChip,
				chip("[i] Insp", inspVal, inspOpen),
			}, "  ")
			filterBar = joinLeftRight(chipsStr, hitsStr+" ", m.width)
		} else if m.width >= 115 {
			chipsStr := " " + strings.Join([]string{
				chip("[b]", be, m.callBackend != ""),
				chip("[o]", Truncate(mo, 10), m.callMode != ""),
				chip("[w]", Truncate(ws, 16), m.callWs != ""),
				chip("[/]", Truncate(q, 14), m.callSearch != ""),
				sortChip,
				chip("[i] Insp", inspVal, inspOpen),
			}, "  ")
			filterBar = joinLeftRight(chipsStr, hitsStr+" ", m.width)
		} else {
			parts := []string{
				chip("[b]", be, m.callBackend != ""),
				chip("[o]", Truncate(mo, 7), m.callMode != ""),
				chip("[w]", Truncate(ws, 9), m.callWs != ""),
				chip("[/]", Truncate(q, 8), m.callSearch != ""),
				sortChip,
			}
			if m.width >= 96 {
				parts = append(parts, chip("[i]", inspVal, inspOpen))
			}
			chipsStr := " " + strings.Join(parts, " ")
			hitsCompact := m.styles.Bold.Render(fmt.Sprintf("(%d)", len(calls))) + " "
			filterBar = joinLeftRight(chipsStr, hitsCompact, m.width)
		}
	}
	filterBar = PadOrTruncateANSI(filterBar, m.width)

	leftInnerW := maxInt(20, lay.callsLeftW-4)
	cols := callsColsSpec(leftInnerW, inspOpen, true)
	cursor, scroll := clampCursorAndScroll(m.callCursor, m.callScroll, len(calls), lay.callsPage)

	lines := make([]string, 0, lay.callsPage+1)
	lines = append(lines, PadOrTruncateANSI(m.renderCallsTableHeader(cols.contentMax, cols, true)+" ", leftInnerW))

	sb := RenderScrollbar(len(calls), lay.callsPage, scroll, m.styles)
	if len(calls) == 0 {
		lines = append(lines, m.styles.Muted.Render(data.Tr("  Keine passenden Aufrufe — [Esc] Filter zurücksetzen oder [p] pass-direct umschalten.", "  No matching calls — [Esc] reset filters or [p] toggle pass-direct.")))
	} else {
		end := minInt(len(calls), scroll+lay.callsPage)
		for rowIdx := 0; rowIdx < lay.callsPage; rowIdx++ {
			idx := scroll + rowIdx
			if idx >= end {
				lines = append(lines, strings.Repeat(" ", cols.contentMax+1)+sb[rowIdx])
				continue
			}
			rowStr := m.renderCallTableRow(calls[idx], cols.contentMax, cols, idx == cursor)
			lines = append(lines, rowStr+" "+sb[rowIdx])
		}
	}

	posLabel := "0 / 0"
	if len(calls) > 0 {
		endPos := minInt(len(calls), scroll+lay.callsPage)
		posLabel = fmt.Sprintf("%d–%d / %d", scroll+1, endPos, len(calls))
	}
	leftPanel := RenderTitledBox(
		m.styles.Accent.Render(data.Tr("Aufrufe", "Calls")),
		m.styles.Muted.Render(posLabel),
		lines, lay.callsLeftW, lay.callsPanelH, true, m.styles,
	)

	var bodyPanel string
	if inspOpen {
		var sel *data.CallEntry
		if cursor >= 0 && cursor < len(calls) {
			c := calls[cursor]
			sel = &c
		}
		inspPanel := m.renderCallInspectorPane(sel, lay.callsInspW, lay.callsPanelH)
		bodyPanel = lipgloss.JoinHorizontal(lipgloss.Top, leftPanel, inspPanel)
	} else {
		bodyPanel = leftPanel
	}

	return lipgloss.JoinVertical(lipgloss.Left, filterBar, bodyPanel)
}

func (m Model) renderCallsTableHeader(availW int, cols callsTableCols, showSortArrow bool) string {
	colTitle := func(name string, s CallSort, right bool) string {
		txt := name
		if showSortArrow && m.callSort == s {
			txt = name + m.callSort.Arrow(m.callSortRev)
		}
		if right {
			return PadLeft(txt, colWidthForCallSort(cols, s))
		}
		return PadRight(txt, colWidthForCallSort(cols, s))
	}

	slugHdr := data.Tr("MODUS / SLUG", "MODE / SLUG")
	if cols.slugW < 9 {
		slugHdr = data.Tr("MODUS", "MODE")
	} else if cols.slugW < 12 {
		slugHdr = "MOD/SLUG"
	}
	savTitle := data.Tr("GESPART", "SAVED")
	if showSortArrow && m.callSort == SortSaved && cols.savW < 8 {
		savTitle = data.Tr("GESP", "SAV.")
	}
	durTitle := data.Tr("DAUER", "DUR.")
	if showSortArrow && m.callSort == SortDuration && cols.durW < 6 {
		durTitle = data.Tr("DAU", "DUR")
	}

	parts := []string{
		colTitle(data.Tr("ZEIT", "TIME"), SortTime, false),
		PadRight("PROV", cols.provW),
		PadRight(slugHdr, cols.slugW),
	}
	if cols.showWS {
		parts = append(parts, colTitle("WORKSPACE", SortWorkspace, false))
	}
	parts = append(parts,
		colTitle(savTitle, SortSaved, true),
		PadLeft("%", cols.pctW),
		colTitle(durTitle, SortDuration, true),
	)
	if cols.showCost {
		parts = append(parts, colTitle(data.Tr("KOSTEN", "COST"), SortCost, true))
	}
	if cols.showTier {
		parts = append(parts, PadRight("TIER", cols.tierW))
	}
	if cols.showRF {
		parts = append(parts, colTitle(data.Tr("ROH → FILTER", "RAW → FILT."), SortRaw, true))
	}
	if cols.showSpool {
		parts = append(parts, "SP")
	}

	hdr := "  " + strings.Join(parts, " ")
	return m.styles.TableHeaderRow.Render(PadOrTruncateANSI(hdr, availW))
}

func colWidthForCallSort(cols callsTableCols, s CallSort) int {
	switch s {
	case SortTime:
		return cols.tsW
	case SortWorkspace:
		return cols.wsW
	case SortSaved:
		return cols.savW
	case SortDuration:
		return cols.durW
	case SortCost:
		return cols.costW
	case SortRaw:
		return cols.rfW
	default:
		return 8
	}
}

func (m Model) renderCallTableRow(c data.CallEntry, availW int, cols callsTableCols, selected bool) string {
	ts := c.TSShort
	if ts == "" {
		ts = c.TS
		if len(ts) >= 19 && ts[10] == 'T' {
			ts = strings.Replace(ts[5:19], "T", " ", 1)
		}
	}
	if cols.compactTS && len(ts) >= 11 {
		ts = ts[:11]
	}

	slug := FormatCallSlug(c.Mode, c.CmdSlug)
	savTxt := FormatSignedCompactTokens(c.SavedTokens)
	pctTxt := FormatPct(c.SavedPct)
	durTxt := FormatDurationSmart(c.ElapsedS)
	costTxt := FormatUSDAdaptive(c.CostUSD)

	cells := []styledCell{
		{text: ts, fg: &m.styles.MutedColor, w: cols.tsW},
		{text: c.Provider, fg: m.providerColor(c.Provider), bold: true, w: cols.provW},
		{text: slug, fg: &m.styles.CyanColor, w: cols.slugW},
	}
	if cols.showWS {
		cells = append(cells, styledCell{text: c.Workspace, w: cols.wsW})
	}
	cells = append(cells,
		styledCell{text: savTxt, fg: m.signedColor(float64(c.SavedTokens)), align: 1, w: cols.savW},
		styledCell{text: pctTxt, fg: m.savingsColor(c.SavedPct), align: 1, w: cols.pctW},
		styledCell{text: durTxt, fg: m.latencyColor(c.ElapsedS), align: 1, w: cols.durW},
	)
	if cols.showCost {
		cells = append(cells, styledCell{text: costTxt, align: 1, w: cols.costW})
	}
	if cols.showTier {
		tierFG := &m.styles.MutedColor
		if c.Provider == "local" && c.Tier == "cache-hit" {
			tierFG = &m.styles.GreenColor
		} else if c.Provider == "openrouter" {
			if c.Tier != "" && c.Tier != "-" {
				tierFG = &m.styles.CyanColor
			}
		} else if c.Provider == "deepseek" {
			if c.Tier == "Peak" {
				tierFG = &m.styles.YellowColor
			} else {
				tierFG = &m.styles.GreenColor
			}
		} else if c.Provider == "openai" {
			if strings.HasPrefix(c.Tier, "flex") {
				tierFG = &m.styles.GreenColor
			} else {
				tierFG = &m.styles.CyanColor
			}
		}
		cells = append(cells, styledCell{text: c.Tier, fg: tierFG, w: cols.tierW})
	}
	if cols.showRF {
		rf := fmt.Sprintf("%s→%s", FormatCompactTokens(c.RawTokens), FormatCompactTokens(c.FilteredTokens))
		cells = append(cells, styledCell{text: rf, fg: &m.styles.MutedColor, align: 1, w: cols.rfW})
	}
	if cols.showSpool {
		sp := "  "
		var spFG *lipgloss.AdaptiveColor
		if c.FromSpool {
			sp = "SP"
			spFG = &m.styles.YellowColor
		}
		cells = append(cells, styledCell{text: sp, fg: spFG, bold: c.FromSpool, w: 2})
	}

	return m.renderStyledRow(cells, availW, selected)
}

func (m Model) renderCallInspectorPane(c *data.CallEntry, outerW, outerH int) string {
	innerW := maxInt(18, outerW-4)
	if c == nil {
		return RenderTitledBox(
			m.styles.Accent.Render(data.Tr("Aufruf-Inspector", "Call Inspector")),
			m.styles.Muted.Render(data.Tr("[i] aus", "[i] off")),
			[]string{"", m.styles.Muted.Render(data.Tr("  Kein Aufruf ausgewählt.", "  No call selected."))},
			outerW, outerH, false, m.styles,
		)
	}

	slug := FormatCallSlug(c.Mode, c.CmdSlug)
	spoolStr := m.styles.Muted.Render(data.Tr("nein", "no"))
	if c.FromSpool {
		spoolStr = m.styles.Warning.Render(data.Tr("ja (Spool)", "yes (spool)"))
	}
	barW := maxInt(8, innerW-8)
	bar := RenderPipelineBar(c.RawTokens, c.PrestripSavedTokens, c.FilteredTokens, barW, m.styles)
	netDirect := callNetDirectUSD(*c, m.snap.FrontierPricePerM)

	tsDisp := c.TS
	if len(tsDisp) >= 19 && tsDisp[10] == 'T' {
		if innerW < 32 {
			tsDisp = strings.Replace(tsDisp[5:19], "T", " ", 1)
		} else {
			tsDisp = strings.Replace(tsDisp[:19], "T", " ", 1)
		}
	}
	enterHint := data.Tr("[Enter] Vollbild", "[Enter] Fullscreen")
	if innerW < 36 {
		enterHint = "[Enter] Det"
	}
	showDividers := outerH-2 >= 14

	lines := []string{
		fmt.Sprintf("%s · %s", m.styles.Muted.Render(tsDisp), m.styleProvider(c.Provider, c.Provider, true)),
		fmt.Sprintf("Backend  %s", m.styles.Bold.Render(c.Backend)),
		fmt.Sprintf(data.Tr("Modus    %s", "Mode     %s"), m.styles.Cyan.Render(slug)),
		fmt.Sprintf("Tier     %s · Spool %s", c.Tier, spoolStr),
		fmt.Sprintf("Repo     %s", m.styles.Bold.Render(Truncate(c.Workspace, maxInt(10, innerW-9)))),
		fmt.Sprintf("CWD      %s", m.styles.Muted.Render(Truncate(c.CWD, maxInt(10, innerW-9)))),
	}
	if showDividers {
		lines = append(lines, m.styles.Divider.Render(strings.Repeat("─", innerW)))
	}
	lines = append(lines,
		fmt.Sprintf(data.Tr("Roh      %s   Prestrip %s", "Raw      %s   Prestrip %s"),
			PadLeft(FormatCompactTokens(c.RawTokens), 7),
			m.styles.Cyan.Render(FormatCompactTokens(c.PrestripSavedTokens))),
		fmt.Sprintf(data.Tr("Filter   %s   Gespart  %s", "Filtered %s   Saved    %s"),
			PadLeft(FormatCompactTokens(c.FilteredTokens), 7),
			m.styleSavingsPct(c.SavedPct, FormatPct(c.SavedPct), true)),
		fmt.Sprintf("%s %s", bar, m.styleSavingsPct(c.SavedPct, FormatPct(c.SavedPct), false)),
		fmt.Sprintf("API-Tok  P:%s O:%s R:%s C:%s",
			FormatCompactTokens(c.PromptTokens),
			FormatCompactTokens(c.CompletionTokens),
			FormatCompactTokens(c.ReasoningTokens),
			FormatCompactTokens(c.CacheHitTokens)),
	)
	if showDividers {
		lines = append(lines, m.styles.Divider.Render(strings.Repeat("─", innerW)))
	}
	lines = append(lines,
		fmt.Sprintf(data.Tr("Dauer    %s   Kosten %s", "Dur.     %s   Cost   %s"),
			m.styleLatency(c.ElapsedS, FormatDuration(c.ElapsedS)),
			FormatUSD(c.CostUSD)),
		fmt.Sprintf(data.Tr("≈Netto  %s   %s", "≈Net    %s   %s"), m.renderSignedUSDStyled(netDirect), enterHint),
	)
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], innerW, "…")
	}

	return RenderTitledBox(
		m.styles.Accent.Render(data.Tr("Aufruf-Inspector", "Call Inspector")),
		m.styles.Muted.Render(data.Tr("[i] aus", "[i] off")),
		lines, outerW, outerH, false, m.styles,
	)
}

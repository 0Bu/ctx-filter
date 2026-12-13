package ui

type rect struct {
	x, y, w, h int
}

func (r rect) contains(x, y int) bool {
	return r.w > 0 && r.h > 0 && x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

type colHit struct {
	startX  int
	endX    int
	sortKey int
}

type layoutMetrics struct {
	headerH int
	tabY    int
	bodyY   int
	bodyH   int
	footerH int

	// Tab 1: Overview
	ovCompH           int
	ovMidH            int
	ovPreviewH        int
	ovPreviewRowsRect rect
	ovPreviewPage     int

	// Tab 2: Calls
	callsFilterY      int
	callsPanelY       int
	callsPanelH       int
	callsLeftW        int
	callsInspW        int
	callsHeaderY      int
	callsRowsRect     rect
	callsPage         int
	callsColHits      []colHit
	callsInspectorBox rect

	// Tab 3: Audit & Trends
	auditBarY      int
	auditBodyY     int
	auditBodyH     int
	auditWide      bool
	auditPanelRect [4]rect
	auditRowsRect  [4]rect
	auditPage      [4]int

	// Tab 4: Workspaces & Health
	wsWide           bool
	wsPanelRect      rect
	healthPanelRect  rect
	wsHeaderY        int
	wsRowsRect       rect
	wsPage           int
	wsColHits        []colHit
	healthContentCap int
	healthRowsRect   rect
}

type callsTableCols struct {
	tsW        int
	provW      int
	slugW      int
	wsW        int
	savW       int
	pctW       int
	durW       int
	costW      int
	tierW      int
	rfW        int
	showWS     bool
	showCost   bool
	showTier   bool
	showRF     bool
	showSpool  bool
	compactTS  bool
	hasScroll  bool
	contentMax int
}

func distributeExtra(extra int, cols ...*int) {
	if extra <= 0 || len(cols) == 0 {
		return
	}
	base := extra / len(cols)
	rem := extra % len(cols)
	for i, c := range cols {
		*c += base
		if i < rem {
			*c++
		}
	}
}

func (c callsTableCols) totalWidth() int {
	w := 2 + c.tsW + 1 + c.provW + 1 + c.slugW + 1 + c.savW + 1 + c.pctW + 1 + c.durW
	if c.showWS {
		w += 1 + c.wsW
	}
	if c.showCost {
		w += 1 + c.costW
	}
	if c.showTier {
		w += 1 + c.tierW
	}
	if c.showRF {
		w += 1 + c.rfW
	}
	if c.showSpool {
		w += 1 + 2
	}
	return w
}

func callsColsSpec(innerW int, inspectorOpen, hasScroll bool) callsTableCols {
	avail := maxInt(20, innerW)
	if hasScroll {
		// Reserve 1 char on the right for scrollbar + 1 space gap
		avail = maxInt(16, innerW-2)
	}
	c := callsTableCols{
		tsW:        11,
		provW:      10,
		slugW:      9,
		wsW:        10,
		savW:       7,
		pctW:       6,
		durW:       5,
		costW:      7,
		tierW:      11,
		rfW:        13,
		compactTS:  true,
		hasScroll:  hasScroll,
		contentMax: avail,
	}
	if avail >= 68 {
		c.showWS = true
	}
	if avail >= 73 {
		c.showCost = true
	}
	if avail >= 80 {
		c.savW = 8
		c.durW = 6
	}
	if avail >= 92 && (!inspectorOpen || avail >= 112) {
		c.tsW = 14
		c.compactTS = false
		c.savW = 9
	}
	if avail >= 108 {
		c.showTier = true
	}
	if avail >= 124 {
		c.showRF = true
	}
	if avail >= 136 {
		c.showSpool = true
	}

	extra := avail - c.totalWidth()
	if extra < 0 {
		c.slugW = maxInt(4, c.slugW+extra)
		return c
	}
	if extra > 0 {
		if c.showTier && extra >= 16 {
			c.tierW++
			extra--
		}
		if c.showCost && extra >= 26 {
			c.costW++
			extra--
		}
		if c.showRF && extra >= 26 {
			c.rfW++
			extra--
		}
		if c.showRF && extra >= 30 {
			c.rfW++
			extra--
		}
		if c.showCost && extra >= 36 {
			c.costW++
			extra--
		}
		if c.showTier && extra >= 34 {
			add := minInt(2, extra)
			c.tierW += add
			extra -= add
		}
	}
	if extra > 0 {
		if c.showWS {
			diff := minInt(extra, c.wsW-c.slugW)
			if diff > 0 {
				c.slugW += diff
				extra -= diff
			}
			distributeExtra(extra, &c.slugW, &c.wsW)
		} else {
			c.slugW += extra
		}
	}
	return c
}

type wsTableCols struct {
	nameW      int
	callsW     int
	todayW     int
	savW       int
	barW       int
	pctW       int
	costW      int
	netW       int
	showToday  bool
	showBar    bool
	showCost   bool
	contentMax int
}

func wsColsSpec(innerW int) wsTableCols {
	avail := maxInt(20, innerW-2) // reserve scrollbar col
	c := wsTableCols{
		callsW:     6,
		todayW:     5,
		savW:       8,
		barW:       6,
		pctW:       6,
		costW:      7,
		netW:       11,
		contentMax: avail,
	}
	fixed := c.callsW + 1 + c.savW + 1 + c.netW
	if avail >= 56 {
		c.showToday = true
		fixed += 1 + c.todayW
	}
	if avail >= 66 {
		c.showCost = true
		fixed += 1 + c.costW
	}
	if avail >= 78 {
		c.showBar = true
		fixed += 1 + c.barW + 1 + c.pctW
	}
	c.nameW = maxInt(10, avail-fixed-3)
	if c.showBar && c.nameW > 40 {
		surplus := c.nameW - 40
		addBar := minInt(4, surplus)
		c.barW += addBar
		c.nameW -= addBar
		surplus -= addBar
		if c.showCost && surplus > 0 {
			addCost := minInt(2, surplus)
			c.costW += addCost
			c.nameW -= addCost
		}
	}
	return c
}

func (m Model) inspectorVisible() bool {
	if m.width < 96 {
		return false
	}
	if m.inspectorPref < 0 {
		return false
	}
	if m.inspectorPref > 0 {
		return true
	}
	return m.width >= 135
}

func (m Model) computeLayout() layoutMetrics {
	w := maxInt(60, m.width)
	h := maxInt(16, m.height)

	const headerH = 3
	const tabY = 3
	const bodyY = 4
	const footerH = 2
	bodyH := maxInt(6, h-headerH-1-footerH)

	lay := layoutMetrics{
		headerH: headerH,
		tabY:    tabY,
		bodyY:   bodyY,
		bodyH:   bodyH,
		footerH: footerH,
	}

	// Tab 1: Overview
	lay.ovCompH = 7 // top border + table header + 4 rows + bottom border
	switch {
	case bodyH < 11:
		// e.g. 60x16 (bodyH=10): show 3-line summary box instead of an empty preview table
		lay.ovMidH = bodyH - lay.ovCompH
		lay.ovPreviewH = 0
	case bodyH < 13:
		lay.ovMidH = 0
		lay.ovPreviewH = bodyH - lay.ovCompH
	case bodyH < 17:
		lay.ovMidH = 1
		lay.ovPreviewH = bodyH - lay.ovCompH - lay.ovMidH
	case w < 100 || bodyH < 21:
		lay.ovMidH = 4
		lay.ovPreviewH = bodyH - lay.ovCompH - lay.ovMidH
	default:
		lay.ovMidH = 6
		lay.ovPreviewH = bodyH - lay.ovCompH - lay.ovMidH
	}
	if lay.ovPreviewH >= 4 {
		lay.ovPreviewPage = lay.ovPreviewH - 3 // top border + table header + bottom border
		previewY := bodyY + lay.ovCompH + lay.ovMidH
		lay.ovPreviewRowsRect = rect{
			x: 1,
			y: previewY + 2,
			w: maxInt(1, w-2),
			h: lay.ovPreviewPage,
		}
	} else {
		lay.ovPreviewPage = 0
		lay.ovPreviewRowsRect = rect{}
	}

	// Tab 2: Calls
	lay.callsFilterY = bodyY
	lay.callsPanelY = bodyY + 1
	lay.callsPanelH = maxInt(4, bodyH-1)
	lay.callsHeaderY = lay.callsPanelY + 1
	lay.callsPage = maxInt(1, lay.callsPanelH-3) // top border + header + bottom border

	if m.inspectorVisible() {
		lay.callsLeftW = maxInt(56, (w*62)/100)
		lay.callsInspW = w - lay.callsLeftW
		if lay.callsInspW < 34 {
			lay.callsLeftW = w - 34
			lay.callsInspW = 34
		}
		lay.callsInspectorBox = rect{
			x: lay.callsLeftW,
			y: lay.callsPanelY,
			w: lay.callsInspW,
			h: lay.callsPanelH,
		}
	} else {
		lay.callsLeftW = w
		lay.callsInspW = 0
	}
	lay.callsRowsRect = rect{
		x: 1,
		y: lay.callsPanelY + 2,
		w: maxInt(1, lay.callsLeftW-3), // inside borders + scrollbar
		h: lay.callsPage,
	}
	lay.callsColHits = computeCallsColHits(maxInt(20, lay.callsLeftW-4), m.inspectorVisible())

	// Tab 3: Audit & Trends
	lay.auditBarY = bodyY
	lay.auditBodyY = bodyY + 1
	lay.auditBodyH = maxInt(5, bodyH-1)
	lay.auditWide = w >= 115 && lay.auditBodyH >= 14
	if lay.auditWide {
		leftW := w / 2
		rightW := w - leftW
		topH := lay.auditBodyH / 2
		botH := lay.auditBodyH - topH
		rects := [4]rect{
			{x: 0, y: lay.auditBodyY, w: leftW, h: topH},
			{x: leftW, y: lay.auditBodyY, w: rightW, h: topH},
			{x: 0, y: lay.auditBodyY + topH, w: leftW, h: botH},
			{x: leftW, y: lay.auditBodyY + topH, w: rightW, h: botH},
		}
		lay.auditPanelRect = rects
		for i := 0; i < 4; i++ {
			// Panels 0,1,2 have a 1-line table header inside; panel 3 has plain lines
			hdrLines := 1
			if i == 3 {
				hdrLines = 0
			}
			pg := maxInt(1, rects[i].h-2-hdrLines)
			lay.auditPage[i] = pg
			lay.auditRowsRect[i] = rect{
				x: rects[i].x + 1,
				y: rects[i].y + 1 + hdrLines,
				w: maxInt(1, rects[i].w-3),
				h: pg,
			}
		}
	} else {
		r := rect{x: 0, y: lay.auditBodyY, w: w, h: lay.auditBodyH}
		for i := 0; i < 4; i++ {
			lay.auditPanelRect[i] = r
			hdrLines := 1
			if i == 3 {
				hdrLines = 0
			}
			pg := maxInt(1, r.h-2-hdrLines)
			lay.auditPage[i] = pg
			lay.auditRowsRect[i] = rect{
				x: 1,
				y: r.y + 1 + hdrLines,
				w: maxInt(1, r.w-3),
				h: pg,
			}
		}
	}

	// Tab 4: Workspaces & Health
	lay.wsWide = w >= 115
	if lay.wsWide {
		wsW := (w * 60) / 100
		hlW := w - wsW
		lay.wsPanelRect = rect{x: 0, y: bodyY, w: wsW, h: bodyH}
		lay.healthPanelRect = rect{x: wsW, y: bodyY, w: hlW, h: bodyH}
	} else {
		hlH := minInt(9, maxInt(4, bodyH/3))
		if bodyH-hlH < 5 {
			hlH = maxInt(4, bodyH-5)
		}
		wsH := maxInt(4, bodyH-hlH)
		lay.healthPanelRect = rect{x: 0, y: bodyY, w: w, h: hlH}
		lay.wsPanelRect = rect{x: 0, y: bodyY + hlH, w: w, h: wsH}
	}
	lay.wsHeaderY = lay.wsPanelRect.y + 1
	lay.wsPage = maxInt(1, lay.wsPanelRect.h-3) // top border + header + bottom border
	lay.wsRowsRect = rect{
		x: lay.wsPanelRect.x + 1,
		y: lay.wsPanelRect.y + 2,
		w: maxInt(1, lay.wsPanelRect.w-3),
		h: lay.wsPage,
	}
	lay.wsColHits = computeWsColHits(lay.wsPanelRect.x+2, maxInt(20, lay.wsPanelRect.w-4))
	lay.healthContentCap = maxInt(1, lay.healthPanelRect.h-2)
	lay.healthRowsRect = rect{
		x: lay.healthPanelRect.x + 1,
		y: lay.healthPanelRect.y + 1,
		w: maxInt(1, lay.healthPanelRect.w-3),
		h: lay.healthContentCap,
	}

	return lay
}

func computeCallsColHits(innerW int, inspectorOpen bool) []colHit {
	cols := callsColsSpec(innerW, inspectorOpen, true)
	// Prefix of 2 chars ("▌ " or "  ") inside panel content starting at X=2
	x := 4
	hits := make([]colHit, 0, 6)
	add := func(w, sortKey int) {
		if sortKey >= 0 {
			hits = append(hits, colHit{startX: x, endX: x + w, sortKey: sortKey})
		}
		x += w + 1
	}
	add(cols.tsW, int(SortTime))
	add(cols.provW, -1)
	add(cols.slugW, -1)
	if cols.showWS {
		add(cols.wsW, int(SortWorkspace))
	}
	add(cols.savW, int(SortSaved))
	add(cols.pctW, -1)
	add(cols.durW, int(SortDuration))
	if cols.showCost {
		add(cols.costW, int(SortCost))
	}
	if cols.showTier {
		add(cols.tierW, -1)
	}
	if cols.showRF {
		add(cols.rfW, int(SortRaw))
	}
	return hits
}

func computeWsColHits(contentStartX, innerW int) []colHit {
	cols := wsColsSpec(innerW)
	x := contentStartX + 2 // leading "▌ " or "  "
	hits := make([]colHit, 0, 5)
	add := func(w, sortKey int) {
		if sortKey >= 0 {
			hits = append(hits, colHit{startX: x, endX: x + w, sortKey: sortKey})
		}
		x += w + 1
	}
	add(cols.nameW, int(WsSortName))
	add(cols.callsW, int(WsSortCalls))
	if cols.showToday {
		add(cols.todayW, int(WsSortToday))
	}
	add(cols.savW, int(WsSortSaved))
	if cols.showBar {
		add(cols.barW, -1)
		add(cols.pctW, -1)
	}
	if cols.showCost {
		add(cols.costW, int(WsSortCost))
	}
	add(cols.netW, int(WsSortNetDirect))
	return hits
}

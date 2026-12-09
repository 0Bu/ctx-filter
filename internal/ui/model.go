package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"ctx-filter/internal/data"
)

type Tab int

const (
	TabOverview Tab = iota
	TabCalls
	TabWorkspaces
)

type ModalKind int

const (
	ModalNone ModalKind = iota
	ModalDetail
	ModalConfirmCooldown
	ModalConfirmRepairCache
	ModalHelp
)

type ToastKind int

const (
	ToastInfo ToastKind = iota
	ToastSuccess
	ToastError
)

type Config struct {
	Interval       time.Duration
	Limit          int
	ShowPassDirect bool
	NoBalance      bool
}

type tickStatsMsg struct{}
type tickBalanceMsg struct{}

type statsFetchedMsg struct {
	snap              data.Snapshot
	err               error
	includePassDirect bool
}

type balanceFetchedMsg struct {
	bal data.Balance
	err error
}

type lockFetchedMsg struct {
	status data.RepairLockStatus
	err    error
}

type spoolDrainedMsg struct {
	res data.DrainResult
	err error
}

type cooldownClearedMsg struct {
	res data.ClearCooldownResult
	err error
}

type repairCacheClearedMsg struct {
	res data.ClearCacheResult
	err error
}

type Model struct {
	client data.Client
	cfg    Config
	styles Styles

	width  int
	height int

	activeTab    Tab
	modal        ModalKind
	mouseEnabled bool

	showPassDirect   bool
	hasSnap          bool
	snap             data.Snapshot
	snapErr          string
	hasLock          bool
	lockStatus       data.RepairLockStatus
	lockErr          string
	balance          *data.Balance
	lastUpdated      time.Time
	statsInFlight    bool
	pendingStatsPoll bool
	lockInFlight     bool
	balanceInFlight  bool
	actionInFlight   bool

	// Tab 2: Calls state
	callBackend string
	callMode    string
	callWs      string
	callSearch  string
	callSort    CallSort
	callCursor  int
	callScroll  int
	detailEntry *data.CallEntry

	// Tab 3: Workspaces state
	wsSearch string
	wsSort   WsSort
	wsCursor int
	wsScroll int

	// Help modal scroll
	helpScroll int

	// Incremental search
	searching   bool
	searchInput textinput.Model

	// Toast
	toastText  string
	toastKind  ToastKind
	toastUntil time.Time
}

func NewModel(client data.Client, cfg Config) Model {
	if cfg.Interval <= 0 {
		cfg.Interval = 2 * time.Second
	}
	if cfg.Limit <= 0 {
		cfg.Limit = 500
	}
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "Filtertext eingeben…"
	ti.CharLimit = 128

	return Model{
		client:          client,
		cfg:             cfg,
		styles:          NewStyles(),
		width:           100,
		height:          30,
		activeTab:       TabOverview,
		mouseEnabled:    true,
		showPassDirect:  cfg.ShowPassDirect,
		callSort:        SortTime,
		wsSort:          WsSortCalls,
		searchInput:     ti,
		statsInFlight:   true,
		lockInFlight:    true,
		balanceInFlight: !cfg.NoBalance,
	}
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		fetchStatsCmd(m.client, m.showPassDirect, m.cfg.Limit),
		fetchLockCmd(m.client),
		tickStatsCmd(m.cfg.Interval),
	}
	if !m.cfg.NoBalance {
		cmds = append(cmds, fetchBalanceCmd(m.client), tickBalanceCmd(5*time.Minute))
	}
	return tea.Batch(cmds...)
}

func tickStatsCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return tickStatsMsg{} })
}

func tickBalanceCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return tickBalanceMsg{} })
}

func fetchStatsCmd(c data.Client, includePassDirect bool, limit int) tea.Cmd {
	return func() tea.Msg {
		snap, err := c.FetchStats(context.Background(), includePassDirect, limit)
		return statsFetchedMsg{snap: snap, err: err, includePassDirect: includePassDirect}
	}
}

func fetchLockCmd(c data.Client) tea.Cmd {
	return func() tea.Msg {
		st, err := c.FetchRepairLock(context.Background())
		return lockFetchedMsg{status: st, err: err}
	}
}

func fetchBalanceCmd(c data.Client) tea.Cmd {
	return func() tea.Msg {
		bal, err := c.FetchBalance(context.Background())
		return balanceFetchedMsg{bal: bal, err: err}
	}
}

func drainSpoolCmd(c data.Client) tea.Cmd {
	return func() tea.Msg {
		res, err := c.DrainSpool(context.Background())
		return spoolDrainedMsg{res: res, err: err}
	}
}

func clearCooldownCmd(c data.Client, target string) tea.Cmd {
	return func() tea.Msg {
		res, err := c.ClearCooldown(context.Background(), target)
		return cooldownClearedMsg{res: res, err: err}
	}
}

func clearRepairCacheCmd(c data.Client) tea.Cmd {
	return func() tea.Msg {
		res, err := c.ClearRepairCache(context.Background())
		return repairCacheClearedMsg{res: res, err: err}
	}
}

func (m *Model) setToast(kind ToastKind, text string) {
	m.toastKind = kind
	m.toastText = text
	m.toastUntil = time.Now().Add(5 * time.Second)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.clampCursors()
		return m, nil

	case tickStatsMsg:
		cmds = append(cmds, tickStatsCmd(m.cfg.Interval))
		if !m.statsInFlight {
			m.statsInFlight = true
			cmds = append(cmds, fetchStatsCmd(m.client, m.showPassDirect, m.cfg.Limit))
		}
		if !m.lockInFlight {
			m.lockInFlight = true
			cmds = append(cmds, fetchLockCmd(m.client))
		}
		return m, tea.Batch(cmds...)

	case tickBalanceMsg:
		cmds = append(cmds, tickBalanceCmd(5*time.Minute))
		if !m.balanceInFlight {
			m.balanceInFlight = true
			cmds = append(cmds, fetchBalanceCmd(m.client))
		}
		return m, tea.Batch(cmds...)

	case statsFetchedMsg:
		m.statsInFlight = false
		if msg.err != nil {
			m.snapErr = msg.err.Error()
		} else {
			m.snapErr = ""
			if msg.includePassDirect == m.showPassDirect || !m.hasSnap {
				m.snap = msg.snap
				m.hasSnap = true
				m.lastUpdated = time.Now()
				m.clampCursors()
			}
		}
		if m.pendingStatsPoll {
			m.pendingStatsPoll = false
			m.statsInFlight = true
			cmds = append(cmds, fetchStatsCmd(m.client, m.showPassDirect, m.cfg.Limit))
		}
		return m, tea.Batch(cmds...)

	case lockFetchedMsg:
		m.lockInFlight = false
		if msg.err != nil {
			m.lockErr = msg.err.Error()
		} else {
			m.lockErr = ""
			m.lockStatus = msg.status
			m.hasLock = true
		}
		return m, nil

	case balanceFetchedMsg:
		m.balanceInFlight = false
		if msg.err != nil {
			errTxt := msg.err.Error()
			if m.balance != nil && m.balance.OK {
				cp := *m.balance
				cp.Error = &errTxt
				m.balance = &cp
			} else {
				m.balance = &data.Balance{OK: false, Currency: "USD", Error: &errTxt}
			}
			if strings.Contains(m.toastText, "aktualisiert") {
				m.setToast(ToastError, "Balance-Abruf fehlgeschlagen: "+errTxt)
			}
		} else {
			b := msg.bal
			if b.OK || m.balance == nil || !m.balance.OK {
				m.balance = &b
			} else if b.Error != nil {
				cp := *m.balance
				cp.Error = b.Error
				m.balance = &cp
			}
			if b.OK && b.Total != nil && strings.Contains(m.toastText, "DeepSeek-Balance wird") {
				m.setToast(ToastSuccess, fmt.Sprintf("DeepSeek-Balance aktualisiert: $%s %s", *b.Total, b.Currency))
			} else if !b.OK && b.Error != nil && strings.Contains(m.toastText, "DeepSeek-Balance wird") {
				m.setToast(ToastError, "Balance-Abruf fehlgeschlagen: "+*b.Error)
			}
		}
		return m, nil

	case spoolDrainedMsg:
		m.actionInFlight = false
		if msg.err != nil && !msg.res.OK {
			errTxt := msg.err.Error()
			if msg.res.Error != nil && *msg.res.Error != "" {
				errTxt = *msg.res.Error
			}
			m.setToast(ToastError, "Spool-Drain fehlgeschlagen: "+errTxt)
		} else if msg.res.OK {
			m.setToast(ToastSuccess, fmt.Sprintf("Spool gedrainet (%d Einträge übernommen).", msg.res.Drained))
		} else {
			m.setToast(ToastError, fmt.Sprintf("Spool-Drain unvollständig (%d offen).", msg.res.SpoolPending))
		}
		return m, m.triggerStatsPoll()

	case cooldownClearedMsg:
		m.actionInFlight = false
		if msg.err != nil || !msg.res.OK {
			errTxt := ""
			if msg.err != nil {
				errTxt = msg.err.Error()
			} else if msg.res.Error != nil {
				errTxt = *msg.res.Error
			}
			m.setToast(ToastError, "Cooldown löschen fehlgeschlagen: "+errTxt)
		} else {
			m.setToast(ToastSuccess, fmt.Sprintf("Quota-Cooldown gelöscht (%s).", msg.res.Cleared))
		}
		return m, m.triggerStatsPoll()

	case repairCacheClearedMsg:
		m.actionInFlight = false
		if msg.err != nil {
			m.setToast(ToastError, "Repair-Cache löschen fehlgeschlagen: "+msg.err.Error())
		} else {
			m.setToast(ToastSuccess, "Repair-Lock unfixable-Cache geleert.")
		}
		return m, m.triggerLockPoll()

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}

	return m, nil
}

func (m *Model) triggerStatsPoll() tea.Cmd {
	if m.statsInFlight {
		m.pendingStatsPoll = true
		return nil
	}
	m.statsInFlight = true
	return fetchStatsCmd(m.client, m.showPassDirect, m.cfg.Limit)
}

func (m *Model) triggerLockPoll() tea.Cmd {
	if m.lockInFlight {
		return nil
	}
	m.lockInFlight = true
	return fetchLockCmd(m.client)
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		return m, tea.Quit
	}

	// Modal handling has priority
	if m.modal != ModalNone {
		switch m.modal {
		case ModalDetail:
			switch k {
			case "esc", "enter", "q":
				m.modal = ModalNone
				m.detailEntry = nil
			case "?":
				m.modal = ModalHelp
				m.detailEntry = nil
				m.helpScroll = 0
			}
			return m, nil

		case ModalHelp:
			switch k {
			case "esc", "enter", "q", "?":
				m.modal = ModalNone
				m.helpScroll = 0
			case "j", "down":
				m.helpScroll++
				m.clampHelpScroll()
			case "k", "up":
				m.helpScroll--
				m.clampHelpScroll()
			case "pgdown", "ctrl+d", " ":
				m.helpScroll += m.helpPageSize()
				m.clampHelpScroll()
			case "pgup", "ctrl+u":
				m.helpScroll -= m.helpPageSize()
				m.clampHelpScroll()
			case "g", "home":
				m.helpScroll = 0
			case "G", "end":
				m.helpScroll = m.helpMaxScroll()
			}
			return m, nil

		case ModalConfirmCooldown:
			switch k {
			case "y", "Y", "j", "enter":
				m.modal = ModalNone
				if !m.actionInFlight {
					m.actionInFlight = true
					m.setToast(ToastInfo, "Quota-Cooldown wird gelöscht…")
					return m, clearCooldownCmd(m.client, "all")
				}
			case "n", "N", "esc", "q":
				m.modal = ModalNone
				m.setToast(ToastInfo, "Cooldown-Löschung abgebrochen.")
			}
			return m, nil

		case ModalConfirmRepairCache:
			switch k {
			case "y", "Y", "j", "enter":
				m.modal = ModalNone
				if !m.actionInFlight {
					m.actionInFlight = true
					m.setToast(ToastInfo, "Repair-Lock Cache wird geleert…")
					return m, clearRepairCacheCmd(m.client)
				}
			case "n", "N", "esc", "q":
				m.modal = ModalNone
				m.setToast(ToastInfo, "Cache-Löschung abgebrochen.")
			}
			return m, nil
		}
	}

	// Incremental search mode
	if m.searching {
		switch k {
		case "enter":
			m.searching = false
			m.searchInput.Blur()
			return m, nil
		case "esc":
			m.searching = false
			m.searchInput.Blur()
			m.searchInput.SetValue("")
			if m.activeTab == TabCalls {
				m.callSearch = ""
				m.callCursor = 0
				m.callScroll = 0
			} else if m.activeTab == TabWorkspaces {
				m.wsSearch = ""
				m.wsCursor = 0
				m.wsScroll = 0
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.searchInput, cmd = m.searchInput.Update(msg)
		val := m.searchInput.Value()
		if m.activeTab == TabCalls {
			m.callSearch = val
			m.callCursor = 0
			m.callScroll = 0
		} else if m.activeTab == TabWorkspaces {
			m.wsSearch = val
			m.wsCursor = 0
			m.wsScroll = 0
		}
		return m, cmd
	}

	// Global normal keys
	switch k {
	case "q":
		return m, tea.Quit
	case "?":
		m.modal = ModalHelp
		m.helpScroll = 0
		return m, nil
	case "1":
		m.activeTab = TabOverview
		return m, nil
	case "2":
		m.activeTab = TabCalls
		m.clampCursors()
		return m, nil
	case "3":
		m.activeTab = TabWorkspaces
		m.clampCursors()
		return m, nil
	case "tab":
		m.activeTab = (m.activeTab + 1) % 3
		m.clampCursors()
		return m, nil
	case "shift+tab":
		m.activeTab = (m.activeTab + 2) % 3
		m.clampCursors()
		return m, nil
	case "m":
		return m.toggleMouse()
	case "p":
		m.showPassDirect = !m.showPassDirect
		m.callCursor = 0
		m.callScroll = 0
		if m.showPassDirect {
			m.setToast(ToastInfo, "pass-direct eingeblendet.")
		} else {
			m.setToast(ToastInfo, "pass-direct ausgeblendet.")
		}
		return m, m.triggerStatsPoll()
	case "r":
		if !m.balanceInFlight {
			m.balanceInFlight = true
			m.setToast(ToastInfo, "DeepSeek-Balance wird aktualisiert…")
			return m, fetchBalanceCmd(m.client)
		}
		return m, nil
	case "d":
		if !m.actionInFlight {
			m.actionInFlight = true
			m.setToast(ToastInfo, "Spool wird gedrainet…")
			return m, drainSpoolCmd(m.client)
		}
		return m, nil
	case "c":
		if m.snap.Providers.OpenAI.Cooldown == nil && m.snap.Providers.DeepSeek.Cooldown == nil {
			m.setToast(ToastInfo, "Kein aktiver Quota-Cooldown vorhanden.")
			return m, nil
		}
		m.modal = ModalConfirmCooldown
		return m, nil
	case "x":
		m.modal = ModalConfirmRepairCache
		return m, nil
	}

	// Tab-specific keys
	switch m.activeTab {
	case TabCalls:
		return m.handleCallsTabKey(k)
	case TabWorkspaces:
		return m.handleWorkspacesTabKey(k)
	}
	return m, nil
}

func (m Model) toggleMouse() (Model, tea.Cmd) {
	m.mouseEnabled = !m.mouseEnabled
	if m.mouseEnabled {
		m.setToast(ToastInfo, "Maus aktiv (Scrollen & Klicks). [m] aus für Text-Auswahl.")
		return m, tea.EnableMouseCellMotion
	}
	m.setToast(ToastInfo, "Maus aus — Text-Auswahl im Terminal aktiv. [m] wieder ein.")
	return m, tea.DisableMouse
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if !m.mouseEnabled {
		return m, nil
	}

	// Absorb all wheel events so the terminal viewport stays fixed (k9s-style).
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		delta := 1
		if msg.Button == tea.MouseButtonWheelUp {
			delta = -1
		}
		if m.modal == ModalHelp {
			m.helpScroll += delta
			m.clampHelpScroll()
			return m, nil
		}
		if m.modal != ModalNone {
			return m, nil
		}
		switch m.activeTab {
		case TabCalls:
			calls := m.filteredCalls()
			if len(calls) > 0 {
				m.callCursor += delta
				m.clampCallsCursor(len(calls))
			}
		case TabWorkspaces:
			ws := m.filteredWorkspaces()
			if len(ws) > 0 {
				m.wsCursor += delta
				m.clampWsCursor(len(ws))
			}
		}
		return m, nil
	}

	if msg.Action != tea.MouseActionPress {
		return m, nil
	}

	if msg.Button == tea.MouseButtonRight {
		if m.modal == ModalDetail || m.modal == ModalHelp {
			if m.modal == ModalHelp {
				m.helpScroll = 0
			}
			m.modal = ModalNone
			m.detailEntry = nil
		}
		return m, nil
	}

	if msg.Button != tea.MouseButtonLeft || m.modal != ModalNone {
		return m, nil
	}

	if m.searching {
		m.searching = false
		m.searchInput.Blur()
	}

	// Tab bar row (header = 5 lines, tabs = line 5)
	if msg.Y == 5 {
		lay := m.tabBarLayout()
		for _, span := range lay.tabs {
			if msg.X >= span.startX && msg.X < span.endX {
				m.activeTab = span.tab
				m.clampCursors()
				return m, nil
			}
		}
		if msg.X >= lay.mouseStartX && msg.X < lay.mouseEndX {
			return m.toggleMouse()
		}
		if msg.X >= lay.passStartX && msg.X < lay.passEndX {
			m.showPassDirect = !m.showPassDirect
			m.callCursor = 0
			m.callScroll = 0
			if m.showPassDirect {
				m.setToast(ToastInfo, "pass-direct eingeblendet.")
			} else {
				m.setToast(ToastInfo, "pass-direct ausgeblendet.")
			}
			return m, m.triggerStatsPoll()
		}
		return m, nil
	}

	switch m.activeTab {
	case TabCalls:
		const firstRowY = 10
		page := m.callsPageSize()
		if msg.Y >= firstRowY && msg.Y < firstRowY+page && msg.X >= 1 && msg.X < m.width-1 {
			calls := m.filteredCalls()
			_, scroll := clampCursorAndScroll(m.callCursor, m.callScroll, len(calls), page)
			idx := scroll + (msg.Y - firstRowY)
			if idx >= 0 && idx < len(calls) {
				if idx == m.callCursor {
					c := calls[idx]
					m.detailEntry = &c
					m.modal = ModalDetail
				} else {
					m.callCursor = idx
					m.clampCallsCursor(len(calls))
				}
			}
		}
	case TabWorkspaces:
		firstRowY := 10
		panelMaxX := (m.width * 60) / 100
		if m.width < 115 {
			firstRowY = 17
			panelMaxX = m.width
		}
		page := m.wsPageSize()
		if msg.Y >= firstRowY && msg.Y < firstRowY+page && msg.X >= 1 && msg.X < panelMaxX-1 {
			ws := m.filteredWorkspaces()
			_, scroll := clampCursorAndScroll(m.wsCursor, m.wsScroll, len(ws), page)
			idx := scroll + (msg.Y - firstRowY)
			if idx >= 0 && idx < len(ws) {
				if idx == m.wsCursor {
					m.callWs = ws[idx].Name
					m.callCursor = 0
					m.callScroll = 0
					m.activeTab = TabCalls
					m.setToast(ToastInfo, "Gefiltert auf Workspace: "+m.callWs)
				} else {
					m.wsCursor = idx
					m.clampWsCursor(len(ws))
				}
			}
		}
	}
	return m, nil
}

func (m Model) handleCallsTabKey(k string) (tea.Model, tea.Cmd) {
	calls := m.filteredCalls()
	page := m.callsPageSize()

	switch k {
	case "j", "down":
		if len(calls) > 0 && m.callCursor < len(calls)-1 {
			m.callCursor++
		}
	case "k", "up":
		if m.callCursor > 0 {
			m.callCursor--
		}
	case "pgdown", "ctrl+d":
		if len(calls) > 0 {
			m.callCursor = minInt(len(calls)-1, m.callCursor+maxInt(1, page/2))
		}
	case "pgup", "ctrl+u":
		m.callCursor = maxInt(0, m.callCursor-maxInt(1, page/2))
	case "g", "home":
		m.callCursor = 0
	case "G", "end":
		if len(calls) > 0 {
			m.callCursor = len(calls) - 1
		}
	case "b":
		m.callBackend = NextBackend(m.callBackend)
		m.callCursor = 0
		m.callScroll = 0
	case "o":
		m.callMode = CycleString(m.callMode, AvailableModes(m.snap))
		m.callCursor = 0
		m.callScroll = 0
	case "w":
		m.callWs = CycleString(m.callWs, AvailableWorkspaces(m.snap))
		m.callCursor = 0
		m.callScroll = 0
	case "s":
		m.callSort = m.callSort.Next()
		m.callCursor = 0
		m.callScroll = 0
	case "/":
		m.searching = true
		m.searchInput.SetValue(m.callSearch)
		m.searchInput.CursorEnd()
		m.searchInput.Focus()
		return m, textinput.Blink
	case "esc":
		if m.callBackend != "" || m.callMode != "" || m.callWs != "" || m.callSearch != "" {
			m.callBackend = ""
			m.callMode = ""
			m.callWs = ""
			m.callSearch = ""
			m.callCursor = 0
			m.callScroll = 0
			m.setToast(ToastInfo, "Aufruf-Filter zurückgesetzt.")
		}
	case "enter":
		if m.callCursor >= 0 && m.callCursor < len(calls) {
			c := calls[m.callCursor]
			m.detailEntry = &c
			m.modal = ModalDetail
		}
	}
	m.clampCallsCursor(len(calls))
	return m, nil
}

func (m Model) handleWorkspacesTabKey(k string) (tea.Model, tea.Cmd) {
	ws := m.filteredWorkspaces()
	page := m.wsPageSize()

	switch k {
	case "j", "down":
		if len(ws) > 0 && m.wsCursor < len(ws)-1 {
			m.wsCursor++
		}
	case "k", "up":
		if m.wsCursor > 0 {
			m.wsCursor--
		}
	case "pgdown", "ctrl+d":
		if len(ws) > 0 {
			m.wsCursor = minInt(len(ws)-1, m.wsCursor+maxInt(1, page/2))
		}
	case "pgup", "ctrl+u":
		m.wsCursor = maxInt(0, m.wsCursor-maxInt(1, page/2))
	case "g", "home":
		m.wsCursor = 0
	case "G", "end":
		if len(ws) > 0 {
			m.wsCursor = len(ws) - 1
		}
	case "s":
		m.wsSort = m.wsSort.Next()
		m.wsCursor = 0
		m.wsScroll = 0
	case "/":
		m.searching = true
		m.searchInput.SetValue(m.wsSearch)
		m.searchInput.CursorEnd()
		m.searchInput.Focus()
		return m, textinput.Blink
	case "esc":
		if m.wsSearch != "" {
			m.wsSearch = ""
			m.wsCursor = 0
			m.wsScroll = 0
		}
	case "enter":
		if m.wsCursor >= 0 && m.wsCursor < len(ws) {
			m.callWs = ws[m.wsCursor].Name
			m.callCursor = 0
			m.callScroll = 0
			m.activeTab = TabCalls
			m.setToast(ToastInfo, "Gefiltert auf Workspace: "+m.callWs)
		}
	}
	m.clampWsCursor(len(ws))
	return m, nil
}

func (m Model) filteredCalls() []data.CallEntry {
	filtered := FilterCalls(m.snap.Recent, m.callBackend, m.callMode, m.callWs, m.callSearch)
	return SortCalls(filtered, m.callSort)
}

func (m Model) filteredWorkspaces() []data.WorkspaceStat {
	filtered := FilterWorkspaces(m.snap.Workspaces, m.wsSearch)
	return SortWorkspaces(filtered, m.wsSort)
}

func (m Model) bodyHeight() int {
	// header (5) + tabs (1) + footer (2) = 8
	return maxInt(6, m.height-8)
}

func (m Model) callsPageSize() int {
	// filterbar (1) + panel borders (2) + table header (1) + separator (1) = 5
	return maxInt(3, m.bodyHeight()-5)
}

func (m Model) wsPageSize() int {
	bodyH := m.bodyHeight()
	if m.width >= 115 {
		// side-by-side: panel borders (2) + title (1) + header (1) + sep (1) = 5
		return maxInt(3, bodyH-5)
	}
	// stacked: health box takes 7 lines, workspace panel chrome takes 5 lines
	return maxInt(3, bodyH-7-5)
}

func (m *Model) clampCursors() {
	m.clampCallsCursor(len(m.filteredCalls()))
	m.clampWsCursor(len(m.filteredWorkspaces()))
	m.clampHelpScroll()
}

func (m Model) helpPageSize() int {
	_, _, bodyCap := m.helpModalDims()
	return maxInt(1, bodyCap-1)
}

func (m Model) helpMaxScroll() int {
	_, innerW, bodyCap := m.helpModalDims()
	total := len(m.buildHelpLines(innerW))
	return maxInt(0, total-bodyCap)
}

func (m *Model) clampHelpScroll() {
	maxScroll := m.helpMaxScroll()
	if m.helpScroll > maxScroll {
		m.helpScroll = maxScroll
	}
	if m.helpScroll < 0 {
		m.helpScroll = 0
	}
}

func (m *Model) clampCallsCursor(total int) {
	m.callCursor, m.callScroll = clampCursorAndScroll(m.callCursor, m.callScroll, total, m.callsPageSize())
}

func (m *Model) clampWsCursor(total int) {
	m.wsCursor, m.wsScroll = clampCursorAndScroll(m.wsCursor, m.wsScroll, total, m.wsPageSize())
}

func clampCursorAndScroll(cursor, scroll, total, page int) (int, int) {
	if total <= 0 {
		return 0, 0
	}
	if cursor >= total {
		cursor = total - 1
	}
	if cursor < 0 {
		cursor = 0
	}
	if page < 1 {
		page = 1
	}
	if cursor < scroll {
		scroll = cursor
	}
	if cursor >= scroll+page {
		scroll = cursor - page + 1
	}
	maxScroll := maxInt(0, total-page)
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	return cursor, scroll
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

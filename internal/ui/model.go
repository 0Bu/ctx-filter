package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

type Tab int

const (
	TabOverview Tab = iota
	TabCalls
	TabAudit
	TabWorkspaces
	tabCount
)

type OverviewScope int

const (
	ScopeAll OverviewScope = iota
	Scope7d
	ScopeToday
	scopeCount
)

func (s OverviewScope) Label() string {
	switch s {
	case Scope7d:
		return data.Tr("7 Tage", "7 Days")
	case ScopeToday:
		return data.Tr("Heute", "Today")
	default:
		return data.Tr("Gesamt", "All Time")
	}
}

func (s OverviewScope) Next() OverviewScope {
	return (s + 1) % scopeCount
}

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
type tickAuditMsg struct{}
type resizeSettleMsg struct {
	seq int
}

type statsFetchedMsg struct {
	snap              data.Snapshot
	err               error
	includePassDirect bool
}

type auditFetchedMsg struct {
	rep  data.AuditReport
	err  error
	days int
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

	width     int
	height    int
	resizeSeq int

	activeTab    Tab
	modal        ModalKind
	mouseEnabled bool
	paused       bool

	showPassDirect   bool
	hasSnap          bool
	snap             data.Snapshot
	snapErr          string
	hasAudit         bool
	audit            data.AuditReport
	auditErr         string
	auditDays        int
	hasLock          bool
	lockStatus       data.RepairLockStatus
	lockErr          string
	balance          *data.Balance
	lastUpdated      time.Time
	statsInFlight    bool
	pendingStatsPoll bool
	auditInFlight    bool
	pendingAuditPoll bool
	lockInFlight     bool
	balanceInFlight  bool
	manualBalanceReq bool
	actionInFlight   bool

	// Tab 1: Overview state
	overviewScope  OverviewScope
	overviewCursor int

	// Tab 2: Calls state
	callBackend     string
	callMode        string
	callWs          string
	callSearch      string
	callSort        CallSort
	callSortRev     bool
	callCursor      int
	callScroll      int
	selectedCallKey string
	inspectorPref   int // 0=auto (>=135), 1=on (>=96), -1=off
	detailEntry     *data.CallEntry
	detailFromTab   Tab
	detailNavigable bool

	// Tab 3: Audit state
	auditSection int // 0=Daily, 1=TopByCost, 2=Anomalies, 3=Tee & Agent
	auditCursor  [4]int
	auditScroll  [4]int

	// Tab 4: Workspaces & Health state
	wsSearch       string
	wsFilter       WsFilter
	wsSort         WsSort
	wsSortRev      bool
	wsCursor       int
	wsScroll       int
	selectedWsName string
	wsFocusHealth  bool
	healthScroll   int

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
	if cfg.Limit < 0 {
		cfg.Limit = 500
	}
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = data.Tr("Filtertext eingeben…", "Enter filter text…")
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
		auditDays:       7,
		callSort:        SortTime,
		wsSort:          WsSortCalls,
		searchInput:     ti,
		statsInFlight:   true,
		auditInFlight:   true,
		lockInFlight:    true,
		balanceInFlight: !cfg.NoBalance,
	}
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		fetchStatsCmd(m.client, m.showPassDirect, m.cfg.Limit),
		fetchAuditCmd(m.client, m.auditDays),
		fetchLockCmd(m.client),
		tickStatsCmd(m.cfg.Interval),
		tickAuditCmd(30 * time.Second),
	}
	if !m.cfg.NoBalance {
		cmds = append(cmds, fetchBalanceCmd(m.client), tickBalanceCmd(5*time.Minute))
	}
	return tea.Batch(cmds...)
}

func tickStatsCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return tickStatsMsg{} })
}

func tickAuditCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return tickAuditMsg{} })
}

func tickBalanceCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return tickBalanceMsg{} })
}

func resizeSettleCmd(seq int) tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return resizeSettleMsg{seq: seq}
	})
}

func fetchStatsCmd(c data.Client, includePassDirect bool, limit int) tea.Cmd {
	return func() tea.Msg {
		snap, err := c.FetchStats(context.Background(), includePassDirect, limit)
		return statsFetchedMsg{snap: snap, err: err, includePassDirect: includePassDirect}
	}
}

func fetchAuditCmd(c data.Client, days int) tea.Cmd {
	return func() tea.Msg {
		rep, err := c.FetchAudit(context.Background(), days)
		return auditFetchedMsg{rep: rep, err: err, days: days}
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

func callKey(c data.CallEntry) string {
	return c.TS + "|" + c.Workspace + "|" + c.Mode + "|" + c.CmdSlug + "|" + strconv.FormatInt(c.RawTokens, 10)
}

func (m *Model) syncSelectedCallKey() {
	calls := m.filteredCalls()
	if m.callCursor >= 0 && m.callCursor < len(calls) {
		m.selectedCallKey = callKey(calls[m.callCursor])
	} else {
		m.selectedCallKey = ""
	}
}

func (m *Model) syncSelectedWsName() {
	ws := m.filteredWorkspaces()
	if m.wsCursor >= 0 && m.wsCursor < len(ws) {
		m.selectedWsName = ws[m.wsCursor].Name
	} else {
		m.selectedWsName = ""
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		wasSized := m.width > 0 && m.height > 0
		changed := msg.Width != m.width || msg.Height != m.height
		m.width = msg.Width
		m.height = msg.Height
		m.syncSearchInputWidth()
		m.clampCursors()
		if wasSized && changed {
			m.resizeSeq++
			return m, tea.Batch(tea.ClearScreen, resizeSettleCmd(m.resizeSeq))
		}
		return m, nil

	case resizeSettleMsg:
		if msg.seq != m.resizeSeq {
			return m, nil
		}
		return m, tea.Batch(tea.WindowSize(), tea.ClearScreen)

	case tickStatsMsg:
		cmds = append(cmds, tickStatsCmd(m.cfg.Interval))
		if m.paused {
			return m, tea.Batch(cmds...)
		}
		if !m.statsInFlight {
			m.statsInFlight = true
			cmds = append(cmds, fetchStatsCmd(m.client, m.showPassDirect, m.cfg.Limit))
		}
		if !m.lockInFlight {
			m.lockInFlight = true
			cmds = append(cmds, fetchLockCmd(m.client))
		}
		return m, tea.Batch(cmds...)

	case tickAuditMsg:
		cmds = append(cmds, tickAuditCmd(30*time.Second))
		if m.paused {
			return m, tea.Batch(cmds...)
		}
		if !m.auditInFlight {
			m.auditInFlight = true
			cmds = append(cmds, fetchAuditCmd(m.client, m.auditDays))
		}
		return m, tea.Batch(cmds...)

	case tickBalanceMsg:
		if m.cfg.NoBalance {
			return m, nil
		}
		cmds = append(cmds, tickBalanceCmd(5*time.Minute))
		if !m.paused && !m.balanceInFlight {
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
				prevCallKey := m.selectedCallKey
				prevWsName := m.selectedWsName
				m.snap = msg.snap
				m.hasSnap = true
				m.lastUpdated = time.Now()

				// Keep cursor pinned to the same call / workspace across live refreshes
				if prevCallKey != "" {
					calls := m.filteredCalls()
					for i, c := range calls {
						if callKey(c) == prevCallKey {
							m.callCursor = i
							break
						}
					}
				}
				if prevWsName != "" {
					ws := m.filteredWorkspaces()
					for i, w := range ws {
						if w.Name == prevWsName {
							m.wsCursor = i
							break
						}
					}
				}
				m.clampCursors()
				m.syncSelectedCallKey()
				m.syncSelectedWsName()
			}
		}
		if m.pendingStatsPoll {
			m.pendingStatsPoll = false
			m.statsInFlight = true
			cmds = append(cmds, fetchStatsCmd(m.client, m.showPassDirect, m.cfg.Limit))
		}
		return m, tea.Batch(cmds...)

	case auditFetchedMsg:
		m.auditInFlight = false
		if msg.err != nil {
			m.auditErr = msg.err.Error()
		} else {
			m.auditErr = ""
			if msg.days == m.auditDays || !m.hasAudit {
				m.audit = msg.rep
				m.hasAudit = true
				m.clampAuditCursors()
			}
		}
		if m.pendingAuditPoll {
			m.pendingAuditPoll = false
			m.auditInFlight = true
			cmds = append(cmds, fetchAuditCmd(m.client, m.auditDays))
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
		manual := m.manualBalanceReq
		m.manualBalanceReq = false
		if msg.err != nil {
			errTxt := msg.err.Error()
			if m.balance != nil && m.balance.OK {
				cp := *m.balance
				cp.Error = &errTxt
				m.balance = &cp
			} else {
				m.balance = &data.Balance{OK: false, Currency: "USD", Error: &errTxt}
			}
			if manual {
				m.setToast(ToastError, data.Tr("Balance-Abruf fehlgeschlagen: ", "Balance fetch failed: ")+errTxt)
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
			if manual {
				if b.OK && b.Total != nil {
					prefix := "$"
					if b.Currency != "" && !strings.EqualFold(b.Currency, "USD") {
						prefix = ""
					}
					m.setToast(ToastSuccess, fmt.Sprintf(data.Tr("OpenRouter-Balance aktualisiert: %s%s %s", "OpenRouter balance updated: %s%s %s"), prefix, *b.Total, b.Currency))
				} else if b.OK && b.UsageDaily != nil {
					m.setToast(ToastSuccess, fmt.Sprintf(data.Tr("OpenRouter-Usage aktualisiert: $%s heute", "OpenRouter usage updated: $%s today"), *b.UsageDaily))
				} else if b.OK {
					m.setToast(ToastSuccess, data.Tr("OpenRouter-Status aktualisiert.", "OpenRouter status updated."))
				} else if !b.OK && b.Error != nil {
					m.setToast(ToastError, data.Tr("Balance-Abruf fehlgeschlagen: ", "Balance fetch failed: ")+*b.Error)
				}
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
			m.setToast(ToastError, data.Tr("Spool-Drain fehlgeschlagen: ", "Spool drain failed: ")+errTxt)
		} else if msg.res.OK {
			m.setToast(ToastSuccess, fmt.Sprintf(data.Tr("Spool gedrainet (%d Einträge übernommen).", "Spool drained (%d entries merged)."), msg.res.Drained))
		} else {
			m.setToast(ToastError, fmt.Sprintf(data.Tr("Spool-Drain unvollständig (%d offen).", "Spool drain incomplete (%d pending)."), msg.res.SpoolPending))
		}
		return m, m.triggerAllPolls(false)

	case cooldownClearedMsg:
		m.actionInFlight = false
		if msg.err != nil || !msg.res.OK {
			errTxt := ""
			if msg.err != nil {
				errTxt = msg.err.Error()
			} else if msg.res.Error != nil {
				errTxt = *msg.res.Error
			}
			m.setToast(ToastError, data.Tr("Cooldown löschen fehlgeschlagen: ", "Failed to clear cooldown: ")+errTxt)
		} else {
			m.setToast(ToastSuccess, fmt.Sprintf(data.Tr("Quota-Cooldown gelöscht (%s).", "Quota cooldown cleared (%s)."), msg.res.Cleared))
		}
		return m, m.triggerAllPolls(false)

	case repairCacheClearedMsg:
		m.actionInFlight = false
		if msg.err != nil {
			m.setToast(ToastError, data.Tr("Repair-Cache löschen fehlgeschlagen: ", "Failed to clear repair cache: ")+msg.err.Error())
		} else {
			m.setToast(ToastSuccess, data.Tr("Repair-Lock unfixable-Cache geleert.", "Repair-lock unfixable cache cleared."))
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

func (m *Model) triggerAuditPoll() tea.Cmd {
	if m.auditInFlight {
		m.pendingAuditPoll = true
		return nil
	}
	m.auditInFlight = true
	return fetchAuditCmd(m.client, m.auditDays)
}

func (m *Model) triggerLockPoll() tea.Cmd {
	if m.lockInFlight {
		return nil
	}
	m.lockInFlight = true
	return fetchLockCmd(m.client)
}

func (m *Model) triggerAllPolls(withBalance bool) tea.Cmd {
	var cmds []tea.Cmd
	if cmd := m.triggerStatsPoll(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.triggerLockPoll(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.triggerAuditPoll(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if withBalance && !m.cfg.NoBalance && !m.balanceInFlight {
		m.balanceInFlight = true
		cmds = append(cmds, fetchBalanceCmd(m.client))
	}
	return tea.Batch(cmds...)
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
				m.detailNavigable = false
			case "?":
				m.modal = ModalHelp
				m.detailEntry = nil
				m.detailNavigable = false
				m.helpScroll = 0
			case "j", "down":
				m.stepDetailModal(1)
			case "k", "up":
				m.stepDetailModal(-1)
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
					m.setToast(ToastInfo, data.Tr("Quota-Cooldown wird gelöscht…", "Clearing quota cooldown…"))
					return m, clearCooldownCmd(m.client, "all")
				}
			case "n", "N", "esc", "q":
				m.modal = ModalNone
				m.setToast(ToastInfo, data.Tr("Cooldown-Löschung abgebrochen.", "Cooldown clear cancelled."))
			}
			return m, nil

		case ModalConfirmRepairCache:
			switch k {
			case "y", "Y", "j", "enter":
				m.modal = ModalNone
				if !m.actionInFlight {
					m.actionInFlight = true
					m.setToast(ToastInfo, data.Tr("Repair-Lock Cache wird geleert…", "Clearing repair-lock cache…"))
					return m, clearRepairCacheCmd(m.client)
				}
			case "n", "N", "esc", "q":
				m.modal = ModalNone
				m.setToast(ToastInfo, data.Tr("Cache-Löschung abgebrochen.", "Cache clear cancelled."))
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
			m.syncSelectedCallKey()
			m.syncSelectedWsName()
			return m, nil
		case "esc":
			m.searching = false
			m.searchInput.Blur()
			m.searchInput.SetValue("")
			if m.activeTab == TabCalls {
				m.callSearch = ""
				m.callCursor = 0
				m.callScroll = 0
				m.syncSelectedCallKey()
			} else if m.activeTab == TabWorkspaces {
				m.wsSearch = ""
				m.wsCursor = 0
				m.wsScroll = 0
				m.syncSelectedWsName()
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
			m.syncSelectedCallKey()
		} else if m.activeTab == TabWorkspaces {
			m.wsSearch = val
			m.wsCursor = 0
			m.wsScroll = 0
			m.syncSelectedWsName()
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
		m.clampCursors()
		return m, nil
	case "2":
		m.activeTab = TabCalls
		m.clampCursors()
		return m, nil
	case "3":
		m.activeTab = TabAudit
		m.clampCursors()
		return m, nil
	case "4":
		m.activeTab = TabWorkspaces
		m.clampCursors()
		return m, nil
	case "tab":
		m.activeTab = (m.activeTab + 1) % tabCount
		m.clampCursors()
		return m, nil
	case "shift+tab":
		m.activeTab = (m.activeTab + tabCount - 1) % tabCount
		m.clampCursors()
		return m, nil
	case " ":
		m.paused = !m.paused
		if m.paused {
			m.setToast(ToastInfo, data.Tr("Live-Refresh pausiert ([Space] zum Fortsetzen).", "Live refresh paused ([Space] to resume)."))
			return m, nil
		}
		m.setToast(ToastInfo, data.Tr("Live-Refresh fortgesetzt.", "Live refresh resumed."))
		return m, m.triggerAllPolls(false)
	case "R":
		m.setToast(ToastInfo, data.Tr("Daten werden aktualisiert…", "Refreshing data…"))
		return m, tea.Batch(tea.ClearScreen, m.triggerAllPolls(true))
	case "ctrl+l":
		return m, tea.Batch(tea.WindowSize(), tea.ClearScreen)
	case "m":
		return m.toggleMouse()
	case "p":
		m.showPassDirect = !m.showPassDirect
		m.callCursor = 0
		m.callScroll = 0
		m.overviewCursor = 0
		if m.showPassDirect {
			m.setToast(ToastInfo, data.Tr("pass-direct eingeblendet.", "pass-direct shown."))
		} else {
			m.setToast(ToastInfo, data.Tr("pass-direct ausgeblendet.", "pass-direct hidden."))
		}
		return m, m.triggerStatsPoll()
	case "r":
		if m.cfg.NoBalance {
			m.setToast(ToastInfo, data.Tr("Balance-Abruf per --no-balance deaktiviert.", "Balance fetch disabled via --no-balance."))
			return m, nil
		}
		if !m.balanceInFlight {
			m.balanceInFlight = true
			m.manualBalanceReq = true
			m.setToast(ToastInfo, data.Tr("OpenRouter-Balance wird aktualisiert…", "Refreshing OpenRouter balance…"))
			return m, fetchBalanceCmd(m.client)
		}
		return m, nil
	case "d":
		if !m.actionInFlight {
			m.actionInFlight = true
			m.setToast(ToastInfo, data.Tr("Spool wird gedrainet…", "Draining spool…"))
			return m, drainSpoolCmd(m.client)
		}
		return m, nil
	case "c":
		if m.snap.Providers.OpenAI.Cooldown == nil && m.snap.Providers.OpenRouter.Cooldown == nil {
			m.setToast(ToastInfo, data.Tr("Kein aktiver Quota-Cooldown vorhanden.", "No active quota cooldown."))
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
	case TabOverview:
		return m.handleOverviewTabKey(k)
	case TabCalls:
		return m.handleCallsTabKey(k)
	case TabAudit:
		return m.handleAuditTabKey(k)
	case TabWorkspaces:
		return m.handleWorkspacesTabKey(k)
	}
	return m, nil
}

func (m *Model) stepDetailModal(delta int) {
	if !m.detailNavigable {
		return
	}
	if m.detailFromTab == TabOverview {
		calls := m.filteredCalls()
		limit := minInt(m.computeLayout().ovPreviewPage, len(calls))
		if limit <= 0 {
			return
		}
		nextIdx := maxInt(0, minInt(limit-1, m.overviewCursor+delta))
		m.overviewCursor = nextIdx
		c := calls[nextIdx]
		m.detailEntry = &c
		return
	}
	if m.detailFromTab == TabCalls {
		calls := m.filteredCalls()
		if len(calls) == 0 {
			return
		}
		nextIdx := maxInt(0, minInt(len(calls)-1, m.callCursor+delta))
		m.callCursor = nextIdx
		m.clampCallsCursor(len(calls))
		m.syncSelectedCallKey()
		c := calls[nextIdx]
		m.detailEntry = &c
	}
}

func (m Model) toggleMouse() (Model, tea.Cmd) {
	m.mouseEnabled = !m.mouseEnabled
	if m.mouseEnabled {
		m.setToast(ToastInfo, data.Tr("Maus aktiv (Scrollen & Klicks). [m] aus für Text-Auswahl.", "Mouse enabled (scroll & clicks). [m] off for text selection."))
		return m, tea.EnableMouseCellMotion
	}
	m.setToast(ToastInfo, data.Tr("Maus aus — Text-Auswahl im Terminal aktiv. [m] wieder ein.", "Mouse off — terminal text selection active. [m] to re-enable."))
	return m, tea.DisableMouse
}

func (m *Model) closeDismissibleModal() bool {
	switch m.modal {
	case ModalDetail:
		m.modal = ModalNone
		m.detailEntry = nil
		m.detailNavigable = false
		return true
	case ModalHelp:
		m.modal = ModalNone
		m.helpScroll = 0
		return true
	default:
		return false
	}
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
		lay := m.computeLayout()
		switch m.activeTab {
		case TabOverview:
			calls := m.filteredCalls()
			limit := minInt(lay.ovPreviewPage, len(calls))
			if limit > 0 {
				m.overviewCursor = maxInt(0, minInt(limit-1, m.overviewCursor+delta))
			}
		case TabCalls:
			calls := m.filteredCalls()
			if len(calls) > 0 {
				m.callCursor += delta
				m.clampCallsCursor(len(calls))
				m.syncSelectedCallKey()
			}
		case TabAudit:
			sec := m.auditSection
			if lay.auditWide {
				for i := 0; i < 4; i++ {
					if lay.auditPanelRect[i].contains(msg.X, msg.Y) {
						sec = i
						m.auditSection = i
						break
					}
				}
			}
			m.scrollAuditSection(sec, delta)
		case TabWorkspaces:
			if lay.wsPanelRect.contains(msg.X, msg.Y) {
				m.wsFocusHealth = false
				ws := m.filteredWorkspaces()
				if len(ws) > 0 {
					m.wsCursor += delta
					m.clampWsCursor(len(ws))
					m.syncSelectedWsName()
				}
			} else if lay.healthPanelRect.contains(msg.X, msg.Y) || m.wsFocusHealth {
				m.wsFocusHealth = true
				m.healthScroll += delta
				m.clampHealthScroll()
			} else {
				ws := m.filteredWorkspaces()
				if len(ws) > 0 {
					m.wsCursor += delta
					m.clampWsCursor(len(ws))
					m.syncSelectedWsName()
				}
			}
		}
		return m, nil
	}

	if msg.Action != tea.MouseActionPress {
		return m, nil
	}

	if m.modal != ModalNone {
		if msg.Button == tea.MouseButtonLeft || msg.Button == tea.MouseButtonRight {
			m.closeDismissibleModal()
		}
		return m, nil
	}

	if msg.Button != tea.MouseButtonLeft {
		return m, nil
	}

	if m.searching {
		m.searching = false
		m.searchInput.Blur()
	}

	lay := m.computeLayout()

	// Dynamic tab bar row
	if msg.Y == lay.tabY {
		tLay := m.tabBarLayout()
		for _, span := range tLay.tabs {
			if msg.X >= span.startX && msg.X < span.endX {
				m.activeTab = span.tab
				m.clampCursors()
				return m, nil
			}
		}
		if msg.X >= tLay.mouseStartX && msg.X < tLay.mouseEndX {
			return m.toggleMouse()
		}
		if msg.X >= tLay.passStartX && msg.X < tLay.passEndX {
			m.showPassDirect = !m.showPassDirect
			m.callCursor = 0
			m.callScroll = 0
			m.overviewCursor = 0
			if m.showPassDirect {
				m.setToast(ToastInfo, data.Tr("pass-direct eingeblendet.", "pass-direct shown."))
			} else {
				m.setToast(ToastInfo, data.Tr("pass-direct ausgeblendet.", "pass-direct hidden."))
			}
			return m, m.triggerStatsPoll()
		}
		return m, nil
	}

	switch m.activeTab {
	case TabOverview:
		if lay.ovPreviewRowsRect.contains(msg.X, msg.Y) {
			calls := m.filteredCalls()
			limit := minInt(lay.ovPreviewPage, len(calls))
			idx := msg.Y - lay.ovPreviewRowsRect.y
			if idx >= 0 && idx < limit {
				if idx == m.overviewCursor {
					c := calls[idx]
					m.detailEntry = &c
					m.detailFromTab = TabOverview
					m.detailNavigable = true
					m.modal = ModalDetail
				} else {
					m.overviewCursor = idx
				}
			}
		}

	case TabCalls:
		if msg.Y == lay.callsHeaderY && msg.X >= 1 && msg.X < lay.callsLeftW-1 {
			for _, ch := range lay.callsColHits {
				if msg.X >= ch.startX && msg.X < ch.endX {
					target := CallSort(ch.sortKey)
					if m.callSort == target {
						m.callSortRev = !m.callSortRev
					} else {
						m.callSort = target
						m.callSortRev = false
					}
					m.callCursor = 0
					m.callScroll = 0
					m.syncSelectedCallKey()
					return m, nil
				}
			}
		}
		if lay.callsRowsRect.contains(msg.X, msg.Y) {
			calls := m.filteredCalls()
			_, scroll := clampCursorAndScroll(m.callCursor, m.callScroll, len(calls), lay.callsPage)
			idx := scroll + (msg.Y - lay.callsRowsRect.y)
			if idx >= 0 && idx < len(calls) {
				if idx == m.callCursor {
					c := calls[idx]
					m.detailEntry = &c
					m.detailFromTab = TabCalls
					m.detailNavigable = true
					m.modal = ModalDetail
				} else {
					m.callCursor = idx
					m.clampCallsCursor(len(calls))
					m.syncSelectedCallKey()
				}
			}
		}

	case TabAudit:
		if msg.Y == lay.auditBarY {
			aLay := m.auditBarLayout()
			if msg.X >= aLay.winStartX && msg.X < aLay.winEndX {
				return m.handleAuditTabKey("t")
			}
			for i, span := range aLay.secs {
				if msg.X >= span.startX && msg.X < span.endX {
					m.auditSection = i
					return m, nil
				}
			}
			return m, nil
		}
		for i := 0; i < 4; i++ {
			if !lay.auditWide && i != m.auditSection {
				continue
			}
			if lay.auditPanelRect[i].contains(msg.X, msg.Y) {
				m.auditSection = i
				if lay.auditRowsRect[i].contains(msg.X, msg.Y) {
					total := m.auditSectionLen(i)
					scroll := m.auditScroll[i]
					if i != 3 {
						_, scroll = clampCursorAndScroll(m.auditCursor[i], m.auditScroll[i], total, lay.auditPage[i])
					}
					idx := scroll + (msg.Y - lay.auditRowsRect[i].y)
					if idx >= 0 && idx < total {
						if idx == m.auditCursor[i] {
							m.activateAuditItem(i)
						} else {
							m.auditCursor[i] = idx
							m.clampAuditCursors()
						}
					}
				}
				break
			}
		}

	case TabWorkspaces:
		if lay.healthPanelRect.contains(msg.X, msg.Y) {
			m.wsFocusHealth = true
			return m, nil
		}
		if lay.wsPanelRect.contains(msg.X, msg.Y) {
			m.wsFocusHealth = false
			if msg.Y == lay.wsHeaderY {
				for _, ch := range lay.wsColHits {
					if msg.X >= ch.startX && msg.X < ch.endX {
						target := WsSort(ch.sortKey)
						if m.wsSort == target {
							m.wsSortRev = !m.wsSortRev
						} else {
							m.wsSort = target
							m.wsSortRev = false
						}
						m.wsCursor = 0
						m.wsScroll = 0
						m.syncSelectedWsName()
						return m, nil
					}
				}
			}
			if lay.wsRowsRect.contains(msg.X, msg.Y) {
				ws := m.filteredWorkspaces()
				_, scroll := clampCursorAndScroll(m.wsCursor, m.wsScroll, len(ws), lay.wsPage)
				idx := scroll + (msg.Y - lay.wsRowsRect.y)
				if idx >= 0 && idx < len(ws) {
					if idx == m.wsCursor {
						m.jumpToWorkspaceCalls(ws[idx].Name)
					} else {
						m.wsCursor = idx
						m.clampWsCursor(len(ws))
						m.syncSelectedWsName()
					}
				}
			}
		}
	}
	return m, nil
}

func (m Model) handleOverviewTabKey(k string) (tea.Model, tea.Cmd) {
	calls := m.filteredCalls()
	limit := minInt(m.computeLayout().ovPreviewPage, len(calls))
	switch k {
	case "t":
		m.overviewScope = m.overviewScope.Next()
		m.setToast(ToastInfo, data.Tr("Zeitraum: ", "Range: ")+m.overviewScope.Label())
	case "j", "down":
		if limit > 0 && m.overviewCursor < limit-1 {
			m.overviewCursor++
		}
	case "k", "up":
		if m.overviewCursor > 0 {
			m.overviewCursor--
		}
	case "g", "home":
		m.overviewCursor = 0
	case "G", "end":
		if limit > 0 {
			m.overviewCursor = limit - 1
		}
	case "enter":
		if m.overviewCursor >= 0 && m.overviewCursor < limit {
			c := calls[m.overviewCursor]
			m.detailEntry = &c
			m.detailFromTab = TabOverview
			m.detailNavigable = true
			m.modal = ModalDetail
		}
	}
	m.clampOverviewCursor()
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
		m.callSortRev = false
		m.callCursor = 0
		m.callScroll = 0
	case "S":
		m.callSortRev = !m.callSortRev
		m.callCursor = 0
		m.callScroll = 0
	case "i":
		if m.width < 96 {
			m.setToast(ToastInfo, data.Tr("Split-Inspector benötigt mindestens 96 Spalten Breite.", "Split inspector requires at least 96 columns."))
			return m, nil
		}
		if m.inspectorVisible() {
			m.inspectorPref = -1
		} else {
			m.inspectorPref = 1
		}
	case "/":
		m.searching = true
		m.syncSearchInputWidth()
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
			m.setToast(ToastInfo, data.Tr("Aufruf-Filter zurückgesetzt.", "Call filters reset."))
		}
	case "enter":
		if m.callCursor >= 0 && m.callCursor < len(calls) {
			c := calls[m.callCursor]
			m.detailEntry = &c
			m.detailFromTab = TabCalls
			m.detailNavigable = true
			m.modal = ModalDetail
		}
	}
	calls = m.filteredCalls()
	m.clampCallsCursor(len(calls))
	m.syncSelectedCallKey()
	return m, nil
}

type auditAnomalyItem struct {
	tag     string
	outlier data.AuditOutlier
}

func (m Model) auditAnomalyItems() []auditAnomalyItem {
	if !m.hasAudit {
		return nil
	}
	a := m.audit.Anomalies24h
	items := make([]auditAnomalyItem, 0, len(a.LargePayloads)+len(a.SlowCalls)+len(a.LowSavings))
	for _, o := range a.LargePayloads {
		items = append(items, auditAnomalyItem{tag: ">60k", outlier: o})
	}
	for _, o := range a.SlowCalls {
		items = append(items, auditAnomalyItem{tag: ">20s", outlier: o})
	}
	for _, o := range a.LowSavings {
		items = append(items, auditAnomalyItem{tag: "<20%", outlier: o})
	}
	return items
}

func (m Model) auditSectionLen(sec int) int {
	if !m.hasAudit {
		return 0
	}
	switch sec {
	case 0:
		return len(m.audit.Daily)
	case 1:
		return len(m.audit.TopByCost)
	case 2:
		return len(m.auditAnomalyItems())
	case 3:
		avail := maxInt(16, maxInt(20, m.computeLayout().auditPanelRect[3].w-4)-2)
		return len(m.auditPanel3Lines(avail))
	default:
		return 0
	}
}

func (m *Model) scrollAuditSection(sec, delta int) {
	if sec < 0 || sec > 3 {
		return
	}
	total := m.auditSectionLen(sec)
	if total <= 0 {
		m.auditCursor[sec] = 0
		m.auditScroll[sec] = 0
		return
	}
	if sec == 3 {
		pg := m.computeLayout().auditPage[sec]
		maxS := maxInt(0, total-pg)
		m.auditScroll[sec] = maxInt(0, minInt(maxS, m.auditScroll[sec]+delta))
		return
	}
	m.auditCursor[sec] += delta
	m.clampAuditCursors()
}

func (m *Model) activateAuditItem(sec int) {
	if !m.hasAudit {
		return
	}
	switch sec {
	case 1:
		idx := m.auditCursor[1]
		if idx >= 0 && idx < len(m.audit.TopByCost) {
			slug := m.audit.TopByCost[idx]
			m.callBackend = ""
			m.callWs = ""
			m.callMode = slug.Mode
			m.callSearch = slug.CmdSlug
			m.callCursor = 0
			m.callScroll = 0
			m.activeTab = TabCalls
			m.clampCursors()
			m.syncSelectedCallKey()
			m.setToast(ToastInfo, data.Tr("Gefiltert auf Kostentreiber: ", "Filtered by cost driver: ")+slug.Key)
		}
	case 2:
		items := m.auditAnomalyItems()
		idx := m.auditCursor[2]
		if idx >= 0 && idx < len(items) {
			o := items[idx].outlier
			raw := o.RawTokens
			saved := raw - o.FilteredTokens
			pre := raw - o.PostPrestripTokens
			if pre < 0 {
				pre = 0
			}
			tsShort := o.TS
			if len(o.TS) >= 19 {
				tsShort = strings.Replace(o.TS[5:19], "T", " ", 1)
			}
			c := data.CallEntry{
				TS:                  o.TS,
				TSShort:             tsShort,
				Provider:            o.Provider,
				Backend:             o.Backend,
				Mode:                o.Mode,
				CmdSlug:             o.CmdSlug,
				Workspace:           o.Workspace,
				RawTokens:           raw,
				FilteredTokens:      o.FilteredTokens,
				SavedTokens:         saved,
				SavedPct:            o.SavedPct,
				PrestripSavedTokens: pre,
				ElapsedS:            o.ElapsedS,
				Tier:                o.Tier,
				CostUSD:             o.CostUSD,
			}
			m.detailEntry = &c
			m.detailFromTab = TabAudit
			m.detailNavigable = false
			m.modal = ModalDetail
		}
	}
}

func (m Model) handleAuditTabKey(k string) (tea.Model, tea.Cmd) {
	sec := m.auditSection
	pg := m.computeLayout().auditPage[sec]
	switch k {
	case "t":
		switch m.auditDays {
		case 7:
			m.auditDays = 14
		case 14:
			m.auditDays = 30
		default:
			m.auditDays = 7
		}
		m.auditCursor = [4]int{}
		m.auditScroll = [4]int{}
		m.setToast(ToastInfo, fmt.Sprintf(data.Tr("Audit-Fenster: %d Tage (lädt…)", "Audit window: %d days (loading…)"), m.auditDays))
		return m, m.triggerAuditPoll()
	case "h", "left":
		m.auditSection = (m.auditSection + 3) % 4
	case "l", "right", "a":
		m.auditSection = (m.auditSection + 1) % 4
	case "j", "down":
		m.scrollAuditSection(sec, 1)
	case "k", "up":
		m.scrollAuditSection(sec, -1)
	case "pgdown", "ctrl+d":
		m.scrollAuditSection(sec, maxInt(1, pg/2))
	case "pgup", "ctrl+u":
		m.scrollAuditSection(sec, -maxInt(1, pg/2))
	case "g", "home":
		m.auditCursor[sec] = 0
		m.auditScroll[sec] = 0
	case "G", "end":
		total := m.auditSectionLen(sec)
		if sec == 3 {
			m.auditScroll[sec] = maxInt(0, total-pg)
		} else if total > 0 {
			m.auditCursor[sec] = total - 1
			m.clampAuditCursors()
		}
	case "enter":
		m.activateAuditItem(sec)
	}
	return m, nil
}

func (m *Model) jumpToWorkspaceCalls(wsName string) {
	m.callWs = wsName
	m.callCursor = 0
	m.callScroll = 0
	m.activeTab = TabCalls
	m.clampCursors()
	m.syncSelectedCallKey()
	m.setToast(ToastInfo, data.Tr("Gefiltert auf Workspace: ", "Filtered by workspace: ")+m.callWs)
}

func (m Model) handleWorkspacesTabKey(k string) (tea.Model, tea.Cmd) {
	ws := m.filteredWorkspaces()
	page := m.wsPageSize()

	switch k {
	case "h", "left", "l", "right":
		m.wsFocusHealth = !m.wsFocusHealth
	case "j", "down":
		if m.wsFocusHealth {
			m.healthScroll++
		} else if len(ws) > 0 && m.wsCursor < len(ws)-1 {
			m.wsCursor++
		}
	case "k", "up":
		if m.wsFocusHealth {
			m.healthScroll--
		} else if m.wsCursor > 0 {
			m.wsCursor--
		}
	case "pgdown", "ctrl+d":
		if m.wsFocusHealth {
			m.healthScroll += maxInt(1, m.computeLayout().healthContentCap/2)
		} else if len(ws) > 0 {
			m.wsCursor = minInt(len(ws)-1, m.wsCursor+maxInt(1, page/2))
		}
	case "pgup", "ctrl+u":
		if m.wsFocusHealth {
			m.healthScroll -= maxInt(1, m.computeLayout().healthContentCap/2)
		} else {
			m.wsCursor = maxInt(0, m.wsCursor-maxInt(1, page/2))
		}
	case "g", "home":
		if m.wsFocusHealth {
			m.healthScroll = 0
		} else {
			m.wsCursor = 0
		}
	case "G", "end":
		if m.wsFocusHealth {
			m.healthScroll = 9999
		} else if len(ws) > 0 {
			m.wsCursor = len(ws) - 1
		}
	case "f":
		m.wsFilter = m.wsFilter.Next()
		m.wsCursor = 0
		m.wsScroll = 0
		m.setToast(ToastInfo, data.Tr("Workspace-Filter: ", "Workspace filter: ")+m.wsFilter.Label())
	case "s":
		m.wsSort = m.wsSort.Next()
		m.wsSortRev = false
		m.wsCursor = 0
		m.wsScroll = 0
	case "S":
		m.wsSortRev = !m.wsSortRev
		m.wsCursor = 0
		m.wsScroll = 0
	case "/":
		m.wsFocusHealth = false
		m.searching = true
		m.syncSearchInputWidth()
		m.searchInput.SetValue(m.wsSearch)
		m.searchInput.CursorEnd()
		m.searchInput.Focus()
		return m, textinput.Blink
	case "esc":
		if m.wsSearch != "" || m.wsFilter != WsFilterAll {
			m.wsSearch = ""
			m.wsFilter = WsFilterAll
			m.wsCursor = 0
			m.wsScroll = 0
			m.setToast(ToastInfo, data.Tr("Workspace-Filter zurückgesetzt.", "Workspace filters reset."))
		}
	case "enter":
		if !m.wsFocusHealth && m.wsCursor >= 0 && m.wsCursor < len(ws) {
			m.jumpToWorkspaceCalls(ws[m.wsCursor].Name)
		}
	}
	ws = m.filteredWorkspaces()
	m.clampWsCursor(len(ws))
	m.syncSelectedWsName()
	m.clampHealthScroll()
	return m, nil
}

func (m Model) filteredCalls() []data.CallEntry {
	filtered := FilterCalls(m.snap.Recent, m.callBackend, m.callMode, m.callWs, m.callSearch)
	return SortCallsDir(filtered, m.callSort, m.callSortRev)
}

func (m Model) filteredWorkspaces() []data.WorkspaceStat {
	filtered := FilterWorkspacesByMode(m.snap.Workspaces, m.wsFilter, m.wsSearch)
	return SortWorkspacesDir(filtered, m.wsSort, m.wsSortRev)
}

func (m Model) bodyHeight() int {
	return m.computeLayout().bodyH
}

func (m Model) callsPageSize() int {
	return m.computeLayout().callsPage
}

func (m Model) wsPageSize() int {
	return m.computeLayout().wsPage
}

func (m *Model) clampCursors() {
	m.clampOverviewCursor()
	m.clampCallsCursor(len(m.filteredCalls()))
	m.clampWsCursor(len(m.filteredWorkspaces()))
	m.clampAuditCursors()
	m.clampHealthScroll()
	m.clampHelpScroll()
}

func (m *Model) clampOverviewCursor() {
	limit := minInt(m.computeLayout().ovPreviewPage, len(m.filteredCalls()))
	if limit <= 0 {
		m.overviewCursor = 0
		return
	}
	if m.overviewCursor >= limit {
		m.overviewCursor = limit - 1
	}
	if m.overviewCursor < 0 {
		m.overviewCursor = 0
	}
}

func (m *Model) clampAuditCursors() {
	lay := m.computeLayout()
	for i := 0; i < 4; i++ {
		total := m.auditSectionLen(i)
		pg := lay.auditPage[i]
		if i == 3 {
			maxS := maxInt(0, total-pg)
			if m.auditScroll[i] > maxS {
				m.auditScroll[i] = maxS
			}
			if m.auditScroll[i] < 0 {
				m.auditScroll[i] = 0
			}
			continue
		}
		m.auditCursor[i], m.auditScroll[i] = clampCursorAndScroll(m.auditCursor[i], m.auditScroll[i], total, pg)
	}
}

func (m *Model) syncSearchInputWidth() {
	if m.activeTab == TabWorkspaces {
		lay := m.computeLayout()
		m.searchInput.Width = maxInt(10, minInt(36, lay.wsPanelRect.w-32))
		return
	}
	m.searchInput.Width = maxInt(12, minInt(48, m.width-44))
}

func (m *Model) clampHealthScroll() {
	lay := m.computeLayout()
	avail := maxInt(16, maxInt(20, lay.healthPanelRect.w-4)-2)
	lines := m.buildHealthLines(avail)
	maxS := maxInt(0, len(lines)-lay.healthContentCap)
	if m.healthScroll > maxS {
		m.healthScroll = maxS
	}
	if m.healthScroll < 0 {
		m.healthScroll = 0
	}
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

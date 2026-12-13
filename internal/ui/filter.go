package ui

import (
	"sort"
	"strings"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

type CallSort int

const (
	SortTime CallSort = iota
	SortSaved
	SortRaw
	SortCost
	SortDuration
	SortWorkspace
	callSortCount
)

func (s CallSort) Label() string {
	switch s {
	case SortTime:
		return data.Tr("Zeit", "Time")
	case SortSaved:
		return data.Tr("Gespart", "Saved")
	case SortRaw:
		return data.Tr("Roh", "Raw")
	case SortCost:
		return data.Tr("Kosten", "Cost")
	case SortDuration:
		return data.Tr("Dauer", "Dur.")
	case SortWorkspace:
		return "Workspace"
	default:
		return data.Tr("Zeit", "Time")
	}
}

func (s CallSort) DefaultAsc() bool {
	return s == SortWorkspace
}

func (s CallSort) Arrow(rev bool) string {
	asc := s.DefaultAsc()
	if rev {
		asc = !asc
	}
	if asc {
		return "▲"
	}
	return "▼"
}

func (s CallSort) LabelWithArrow(rev bool) string {
	return s.Label() + " " + s.Arrow(rev)
}

func (s CallSort) Next() CallSort {
	return (s + 1) % callSortCount
}

type WsSort int

const (
	WsSortCalls WsSort = iota
	WsSortToday
	WsSortSaved
	WsSortCost
	WsSortNetDirect
	WsSortName
	wsSortCount
)

func (s WsSort) Label() string {
	switch s {
	case WsSortCalls:
		return "Calls"
	case WsSortToday:
		return data.Tr("Heute", "Today")
	case WsSortSaved:
		return data.Tr("Gespart", "Saved")
	case WsSortCost:
		return data.Tr("Kosten", "Cost")
	case WsSortNetDirect:
		return data.Tr("≈ Netto", "≈ Net")
	case WsSortName:
		return "Name"
	default:
		return "Calls"
	}
}

func (s WsSort) DefaultAsc() bool {
	return s == WsSortName
}

func (s WsSort) Arrow(rev bool) string {
	asc := s.DefaultAsc()
	if rev {
		asc = !asc
	}
	if asc {
		return "▲"
	}
	return "▼"
}

func (s WsSort) LabelWithArrow(rev bool) string {
	return s.Label() + " " + s.Arrow(rev)
}

func (s WsSort) Next() WsSort {
	return (s + 1) % wsSortCount
}

type WsFilter int

const (
	WsFilterAll WsFilter = iota
	WsFilterToday
	WsFilterMin5
	wsFilterCount
)

func (f WsFilter) Label() string {
	switch f {
	case WsFilterToday:
		return data.Tr("heute", "today")
	case WsFilterMin5:
		return data.Tr("≥5 Calls", "≥5 calls")
	default:
		return data.Tr("alle", "all")
	}
}

func (f WsFilter) Next() WsFilter {
	return (f + 1) % wsFilterCount
}

var backendCycle = []string{"", "openai", "openrouter", "local", "deepseek"}

func NextBackend(cur string) string {
	for i, v := range backendCycle {
		if v == cur {
			return backendCycle[(i+1)%len(backendCycle)]
		}
	}
	return ""
}

func CycleString(cur string, options []string) string {
	if len(options) == 0 {
		return ""
	}
	all := make([]string, 0, len(options)+1)
	all = append(all, "")
	all = append(all, options...)
	for i, v := range all {
		if v == cur {
			return all[(i+1)%len(all)]
		}
	}
	return ""
}

func AvailableModes(snap data.Snapshot) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, m := range snap.Modes {
		if m.Mode != "" {
			if _, ok := seen[m.Mode]; !ok {
				seen[m.Mode] = struct{}{}
				out = append(out, m.Mode)
			}
		}
	}
	for _, c := range snap.Recent {
		if c.Mode != "" {
			if _, ok := seen[c.Mode]; !ok {
				seen[c.Mode] = struct{}{}
				out = append(out, c.Mode)
			}
		}
	}
	return out
}

func AvailableWorkspaces(snap data.Snapshot) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, w := range snap.Workspaces {
		if w.Name != "" {
			if _, ok := seen[w.Name]; !ok {
				seen[w.Name] = struct{}{}
				out = append(out, w.Name)
			}
		}
	}
	for _, c := range snap.Recent {
		if c.Workspace != "" {
			if _, ok := seen[c.Workspace]; !ok {
				seen[c.Workspace] = struct{}{}
				out = append(out, c.Workspace)
			}
		}
	}
	return out
}

func FilterCalls(calls []data.CallEntry, backend, mode, workspace, query string) []data.CallEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]data.CallEntry, 0, len(calls))
	for _, c := range calls {
		if backend != "" && c.Provider != backend {
			continue
		}
		if mode != "" && c.Mode != mode {
			continue
		}
		if workspace != "" && c.Workspace != workspace {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(c.Workspace), q) &&
				!strings.Contains(strings.ToLower(c.CWD), q) &&
				!strings.Contains(strings.ToLower(c.Mode), q) &&
				!strings.Contains(strings.ToLower(c.CmdSlug), q) &&
				!strings.Contains(strings.ToLower(c.Provider), q) &&
				!strings.Contains(strings.ToLower(c.Backend), q) &&
				!strings.Contains(strings.ToLower(c.Tier), q) &&
				!strings.Contains(strings.ToLower(c.TSShort), q) &&
				!strings.Contains(strings.ToLower(c.TS), q) {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func SortCalls(calls []data.CallEntry, sortBy CallSort) []data.CallEntry {
	return SortCallsDir(calls, sortBy, false)
}

func SortCallsDir(calls []data.CallEntry, sortBy CallSort, reverse bool) []data.CallEntry {
	out := make([]data.CallEntry, len(calls))
	copy(out, calls)
	// Parse once per unique timestamp for time sorting and metric tie-breakers.
	timestamps := make(map[string]time.Time)
	for _, call := range out {
		if _, ok := timestamps[call.TS]; !ok {
			timestamps[call.TS], _ = time.Parse(time.RFC3339, call.TS)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		cmp := 0
		switch sortBy {
		case SortSaved:
			if a.SavedTokens != b.SavedTokens {
				if a.SavedTokens > b.SavedTokens {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case SortRaw:
			if a.RawTokens != b.RawTokens {
				if a.RawTokens > b.RawTokens {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case SortCost:
			if a.CostUSD != b.CostUSD {
				if a.CostUSD > b.CostUSD {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case SortDuration:
			if a.ElapsedS != b.ElapsedS {
				if a.ElapsedS > b.ElapsedS {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case SortWorkspace:
			la, lb := strings.ToLower(a.Workspace), strings.ToLower(b.Workspace)
			if la != lb {
				if la < lb {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case SortTime:
			fallthrough
		default:
			cmp = timestamps[b.TS].Compare(timestamps[a.TS])
		}
		if cmp != 0 {
			if reverse {
				return cmp > 0
			}
			return cmp < 0
		}
		return timestamps[a.TS].After(timestamps[b.TS])
	})
	return out
}

func FilterWorkspaces(ws []data.WorkspaceStat, query string) []data.WorkspaceStat {
	return FilterWorkspacesByMode(ws, WsFilterAll, query)
}

func FilterWorkspacesByMode(ws []data.WorkspaceStat, mode WsFilter, query string) []data.WorkspaceStat {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]data.WorkspaceStat, 0, len(ws))
	for _, w := range ws {
		switch mode {
		case WsFilterToday:
			if w.TodayCalls <= 0 {
				continue
			}
		case WsFilterMin5:
			if w.Calls < 5 {
				continue
			}
		}
		if q != "" && !strings.Contains(strings.ToLower(w.Name), q) {
			continue
		}
		out = append(out, w)
	}
	return out
}

func SortWorkspaces(ws []data.WorkspaceStat, sortBy WsSort) []data.WorkspaceStat {
	return SortWorkspacesDir(ws, sortBy, false)
}

func SortWorkspacesDir(ws []data.WorkspaceStat, sortBy WsSort, reverse bool) []data.WorkspaceStat {
	out := make([]data.WorkspaceStat, len(ws))
	copy(out, ws)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		cmp := 0
		switch sortBy {
		case WsSortToday:
			if a.TodayCalls != b.TodayCalls {
				if a.TodayCalls > b.TodayCalls {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case WsSortSaved:
			if a.SavedDirect != b.SavedDirect {
				if a.SavedDirect > b.SavedDirect {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case WsSortCost:
			if a.CostSum != b.CostSum {
				if a.CostSum > b.CostSum {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case WsSortNetDirect:
			if a.NetDirect != b.NetDirect {
				if a.NetDirect > b.NetDirect {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case WsSortName:
			la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if la != lb {
				if la < lb {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		case WsSortCalls:
			fallthrough
		default:
			if a.Calls != b.Calls {
				if a.Calls > b.Calls {
					cmp = -1
				} else {
					cmp = 1
				}
			}
		}
		if cmp != 0 {
			if reverse {
				return cmp > 0
			}
			return cmp < 0
		}
		if a.Calls != b.Calls {
			return a.Calls > b.Calls
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out
}

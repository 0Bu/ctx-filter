package ui

import (
	"sort"
	"strings"

	"agy-filter-tui/internal/data"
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
		return "Zeit ↓"
	case SortSaved:
		return "Gespart ↓"
	case SortRaw:
		return "Roh ↓"
	case SortCost:
		return "Cost ↓"
	case SortDuration:
		return "Dauer ↓"
	case SortWorkspace:
		return "Workspace ↑"
	default:
		return "Zeit ↓"
	}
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
	WsSortNet5x
	WsSortName
	wsSortCount
)

func (s WsSort) Label() string {
	switch s {
	case WsSortCalls:
		return "Calls ↓"
	case WsSortToday:
		return "Heute ↓"
	case WsSortSaved:
		return "Gespart ↓"
	case WsSortCost:
		return "Cost ↓"
	case WsSortNet5x:
		return "Netto ×5 ↓"
	case WsSortName:
		return "Name ↑"
	default:
		return "Calls ↓"
	}
}

func (s WsSort) Next() WsSort {
	return (s + 1) % wsSortCount
}

var backendCycle = []string{"", "deepseek", "openai", "local"}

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
	out := make([]data.CallEntry, len(calls))
	copy(out, calls)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch sortBy {
		case SortSaved:
			if a.SavedTokens != b.SavedTokens {
				return a.SavedTokens > b.SavedTokens
			}
		case SortRaw:
			if a.RawTokens != b.RawTokens {
				return a.RawTokens > b.RawTokens
			}
		case SortCost:
			if a.CostUSD != b.CostUSD {
				return a.CostUSD > b.CostUSD
			}
		case SortDuration:
			if a.ElapsedS != b.ElapsedS {
				return a.ElapsedS > b.ElapsedS
			}
		case SortWorkspace:
			la, lb := strings.ToLower(a.Workspace), strings.ToLower(b.Workspace)
			if la != lb {
				return la < lb
			}
		case SortTime:
			fallthrough
		default:
			if a.TS != b.TS {
				return a.TS > b.TS
			}
		}
		return a.TS > b.TS
	})
	return out
}

func FilterWorkspaces(ws []data.WorkspaceStat, query string) []data.WorkspaceStat {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		out := make([]data.WorkspaceStat, len(ws))
		copy(out, ws)
		return out
	}
	out := make([]data.WorkspaceStat, 0, len(ws))
	for _, w := range ws {
		if strings.Contains(strings.ToLower(w.Name), q) {
			out = append(out, w)
		}
	}
	return out
}

func SortWorkspaces(ws []data.WorkspaceStat, sortBy WsSort) []data.WorkspaceStat {
	out := make([]data.WorkspaceStat, len(ws))
	copy(out, ws)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch sortBy {
		case WsSortToday:
			if a.TodayCalls != b.TodayCalls {
				return a.TodayCalls > b.TodayCalls
			}
		case WsSortSaved:
			if a.SavedDirect != b.SavedDirect {
				return a.SavedDirect > b.SavedDirect
			}
		case WsSortCost:
			if a.CostSum != b.CostSum {
				return a.CostSum > b.CostSum
			}
		case WsSortNet5x:
			if a.Net5x != b.Net5x {
				return a.Net5x > b.Net5x
			}
		case WsSortName:
			la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if la != lb {
				return la < lb
			}
		case WsSortCalls:
			fallthrough
		default:
			if a.Calls != b.Calls {
				return a.Calls > b.Calls
			}
		}
		if a.Calls != b.Calls {
			return a.Calls > b.Calls
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out
}

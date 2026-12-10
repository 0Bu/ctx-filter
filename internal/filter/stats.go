package filter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ctx-filter/internal/data"
)

// RawEntry represents one JSONL log record from stats.jsonl or spool/*.jsonl.
type RawEntry struct {
	TS                  string   `json:"ts"`
	Date                string   `json:"date"`
	CWD                 string   `json:"cwd"`
	Mode                string   `json:"mode"`
	Backend             string   `json:"backend"`
	Tier                *string  `json:"tier,omitempty"`
	ElapsedS            float64  `json:"elapsed_s"`
	RawTokens           int64    `json:"raw_tokens"`
	FilteredTokens      int64    `json:"filtered_tokens"`
	SavedTokens         int64    `json:"saved_tokens"`
	SavedPct            float64  `json:"saved_pct"`
	PromptTokens        int64    `json:"prompt_tokens"`
	CompletionTokens    int64    `json:"completion_tokens"`
	ReasoningTokens     int64    `json:"reasoning_tokens"`
	CacheHitTokens      int64    `json:"cache_hit_tokens"`
	CostUSD             float64  `json:"cost_usd"`
	PrestripSavedTokens int64    `json:"prestrip_saved_tokens,omitempty"`
	IsLocal             bool     `json:"is_local,omitempty"`
	RawIncludesPrestrip bool     `json:"raw_includes_prestrip,omitempty"`
	SpoolID             string   `json:"spool_id,omitempty"`
	CmdSlug             string   `json:"cmd_slug,omitempty"`

	// Internal runtime metadata (not serialized to stats.jsonl)
	provider  string
	fromSpool bool
}

func formatCommaInt64(v int64) string {
	neg := v < 0
	var abs uint64
	if neg {
		abs = uint64(-v)
	} else {
		abs = uint64(v)
	}
	s := strconv.FormatUint(abs, 10)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func formatSignedCommaInt64(v int64) string {
	if v > 0 {
		return "+" + formatCommaInt64(v)
	}
	if v == 0 {
		return "+0"
	}
	return formatCommaInt64(v)
}

func roundTo(v float64, decimals int) float64 {
	pow := math.Pow(10, float64(decimals))
	return math.Round(v*pow) / pow
}

// ShortWorkspace returns the workspace directory basename or "unknown".
func ShortWorkspace(cwd string) string {
	if cwd == "" {
		return "unknown"
	}
	trimmed := strings.TrimRight(cwd, "/")
	if trimmed == "" {
		return cwd
	}
	base := filepath.Base(trimmed)
	if base == "" {
		return cwd
	}
	return base
}

// ClassifyProvider determines the canonical provider ("openai", "deepseek", "local") for an entry.
func ClassifyProvider(e RawEntry, sourceProvider string) string {
	if e.IsLocal || strings.Contains(e.Backend, "local") {
		return "local"
	}
	low := strings.ToLower(e.Backend)
	if strings.Contains(low, "gpt-") || strings.Contains(low, "luna") || strings.Contains(low, "openai") {
		return "openai"
	}
	if strings.Contains(low, "deepseek") {
		return "deepseek"
	}
	return sourceProvider
}

// EntryCostUSD returns actual USD cost, adjusting legacy DeepSeek entries lacking "tier" for Off-Peak.
func EntryCostUSD(e RawEntry) float64 {
	cost := e.CostUSD
	if cost <= 0.0 || e.Tier != nil || e.provider != "deepseek" {
		return cost
	}
	t, err := time.Parse(time.RFC3339, e.TS)
	if err != nil {
		return cost
	}
	if IsDeepSeekPeak(t.UTC()) {
		return cost
	}
	return cost * 0.5
}

// EntryRawTokens returns total raw tokens including prestrip savings when not already counted.
func EntryRawTokens(e RawEntry) int64 {
	if e.RawIncludesPrestrip {
		return e.RawTokens
	}
	return e.RawTokens + e.PrestripSavedTokens
}

// EntrySavedTokens returns net tokens saved for an entry.
func EntrySavedTokens(e RawEntry) int64 {
	return EntryRawTokens(e) - e.FilteredTokens
}

// IsPassDirectEntry returns true for local pass-through entries with tier "pass-direct".
func IsPassDirectEntry(e RawEntry) bool {
	return e.provider == "local" && e.Tier != nil && *e.Tier == "pass-direct"
}

// ResolveEntryTier resolves the display tier label for an entry.
func ResolveEntryTier(e RawEntry) string {
	if e.provider == "local" {
		rawTier := "local"
		if e.Tier != nil && *e.Tier != "" {
			rawTier = *e.Tier
		}
		if rawTier == "pass (strip)" {
			return "pass-strip"
		}
		return rawTier
	}
	if e.Tier != nil {
		return *e.Tier
	}
	if e.provider == "deepseek" {
		t, err := time.Parse(time.RFC3339, e.TS)
		if err != nil {
			return "-"
		}
		if IsDeepSeekPeak(t.UTC()) {
			return "Peak"
		}
		return "Off-Peak"
	}
	return "-"
}

// AggregateEntries aggregates token, cost, and duration metrics across entries.
func AggregateEntries(entries []RawEntry) data.Aggregate {
	var rawSum, filteredSum, prestripSum int64
	var costSum, elapsedSum float64
	for _, e := range entries {
		rawSum += EntryRawTokens(e)
		filteredSum += e.FilteredTokens
		prestripSum += e.PrestripSavedTokens
		costSum += EntryCostUSD(e)
		elapsedSum += e.ElapsedS
	}
	savedDirect := rawSum - filteredSum
	pctDirect := 0.0
	if rawSum > 0 {
		pctDirect = float64(savedDirect) / float64(rawSum) * 100.0
	}
	saved5x := savedDirect * 5
	frontierDirect := float64(savedDirect) * FrontierInputPricePerM / 1_000_000.0
	frontier5x := float64(saved5x) * FrontierInputPricePerM / 1_000_000.0
	avgElapsed := 0.0
	if len(entries) > 0 {
		avgElapsed = elapsedSum / float64(len(entries))
	}
	return data.Aggregate{
		Calls:          len(entries),
		RawSum:         rawSum,
		FilteredSum:    filteredSum,
		PrestripSum:    prestripSum,
		SavedDirect:    savedDirect,
		PctDirect:      pctDirect,
		Saved5x:        saved5x,
		CostSum:        costSum,
		ElapsedSum:     elapsedSum,
		AvgElapsedS:    avgElapsed,
		FrontierDirect: frontierDirect,
		Frontier5x:     frontier5x,
		NetDirect:      frontierDirect - costSum,
		Net5x:          frontier5x - costSum,
	}
}

func appendPrimaryStats(provider string, entry RawEntry) bool {
	p := StatsPathFor(provider)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return false
	}
	line := append(raw, '\n')
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return false
	}
	defer f.Close()

	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	if _, err := f.Write(line); err != nil {
		return false
	}
	_ = f.Sync()
	return true
}

func appendSpoolStats(provider string, entry RawEntry) (bool, error) {
	if entry.SpoolID == "" {
		entry.SpoolID = fmt.Sprintf("%x-%x-%s", time.Now().UnixNano(), os.Getpid(), randomHex(4))
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return false, err
	}
	rawLine := append(raw, '\n')
	var lastErr error
	for _, cand := range CandidateSpoolDirs() {
		if !EnsurePrivateDir(cand.Dir, cand.IsTmp) {
			continue
		}
		lockPath := filepath.Join(cand.Dir, ".lock")
		lockF, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			lastErr = err
			continue
		}
		func() {
			defer lockF.Close()
			if err := syscall.Flock(int(lockF.Fd()), syscall.LOCK_EX); err != nil {
				lastErr = err
				return
			}
			defer func() { _ = syscall.Flock(int(lockF.Fd()), syscall.LOCK_UN) }()

			spoolFile := filepath.Join(cand.Dir, provider+".jsonl")
			sf, err := os.OpenFile(spoolFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				lastErr = err
				return
			}
			defer sf.Close()
			if _, err := sf.Write(rawLine); err != nil {
				lastErr = err
				return
			}
			lastErr = nil
		}()
		if lastErr == nil {
			return true, nil
		}
	}
	return false, lastErr
}

func drainProviderInLockedDir(spoolDir, provider string) {
	dirEntries, err := os.ReadDir(spoolDir)
	if err != nil {
		return
	}
	activeName := provider + ".jsonl"
	orphanPrefix := provider + ".draining."
	hasActive := false
	var orphans []string
	for _, de := range dirEntries {
		name := de.Name()
		if name == activeName {
			hasActive = true
		} else if strings.HasPrefix(name, orphanPrefix) {
			orphans = append(orphans, filepath.Join(spoolDir, name))
		}
	}
	sort.Strings(orphans)
	if !hasActive && len(orphans) == 0 {
		return
	}

	primaryPath := StatsPathFor(provider)
	if err := os.MkdirAll(filepath.Dir(primaryPath), 0o755); err != nil {
		return
	}
	primF, err := os.OpenFile(primaryPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return
	}
	defer primF.Close()

	_ = syscall.Flock(int(primF.Fd()), syscall.LOCK_EX)
	defer func() { _ = syscall.Flock(int(primF.Fd()), syscall.LOCK_UN) }()

	batchFiles := append([]string(nil), orphans...)
	if hasActive {
		activePath := filepath.Join(spoolDir, activeName)
		claimPath := filepath.Join(spoolDir, fmt.Sprintf("%s%d.%x", orphanPrefix, os.Getpid(), time.Now().UnixNano()))
		if err := os.Rename(activePath, claimPath); err == nil {
			batchFiles = append(batchFiles, claimPath)
		} else if !os.IsNotExist(err) {
			return
		}
	}
	if len(batchFiles) == 0 {
		return
	}

	existingBytes, _ := io.ReadAll(primF)
	existingText := DecodeUTF8Replace(existingBytes)
	needsLeadingNL := len(existingText) > 0 && !strings.HasSuffix(existingText, "\n")

	seenIDs := make(map[string]bool)
	for _, ln := range splitLinesLikePython(existingText) {
		if strings.Contains(ln, `"spool_id"`) {
			var obj map[string]any
			if json.Unmarshal([]byte(ln), &obj) == nil {
				if sid, ok := obj["spool_id"].(string); ok && sid != "" {
					seenIDs[sid] = true
				}
			}
		}
	}

	var toWrite strings.Builder
	for _, bf := range batchFiles {
		raw, err := os.ReadFile(bf)
		if err != nil {
			continue
		}
		for _, ln := range splitLinesLikePython(DecodeUTF8Replace(raw)) {
			sLn := strings.TrimSpace(ln)
			if sLn == "" {
				continue
			}
			var entry RawEntry
			if json.Unmarshal([]byte(sLn), &entry) != nil {
				continue
			}
			if entry.SpoolID != "" {
				if seenIDs[entry.SpoolID] {
					continue
				}
				seenIDs[entry.SpoolID] = true
			}
			norm, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			toWrite.Write(norm)
			toWrite.WriteByte('\n')
		}
	}

	if toWrite.Len() > 0 {
		if _, err := primF.Seek(0, io.SeekEnd); err == nil {
			if needsLeadingNL {
				_, _ = primF.WriteString("\n")
			}
			_, _ = primF.WriteString(toWrite.String())
			_ = primF.Sync()
		}
	}

	for _, bf := range batchFiles {
		_ = os.Remove(bf)
	}
}

// DrainSpool merges any sandbox spool entries back into the primary stats JSONL files.
func DrainSpool() {
	for _, cand := range CandidateSpoolDirs() {
		if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
			continue
		}
		dirEntries, err := os.ReadDir(cand.Dir)
		if err != nil {
			continue
		}
		hasWork := false
		for _, de := range dirEntries {
			name := de.Name()
			if strings.HasSuffix(name, ".jsonl") || strings.Contains(name, ".draining.") {
				hasWork = true
				break
			}
		}
		if !hasWork {
			continue
		}

		lockF, err := os.OpenFile(filepath.Join(cand.Dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		func() {
			defer lockF.Close()
			if err := syscall.Flock(int(lockF.Fd()), syscall.LOCK_EX); err != nil {
				return
			}
			defer func() { _ = syscall.Flock(int(lockF.Fd()), syscall.LOCK_UN) }()
			for _, prov := range StatsProviders {
				drainProviderInLockedDir(cand.Dir, prov)
			}
		}()
	}
}

// LoadStatsFile parses one JSONL file into RawEntry slices.
func LoadStatsFile(path, sourceProvider string) []RawEntry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := splitLinesLikePython(DecodeUTF8Replace(raw))
	entries := make([]RawEntry, 0, len(lines))
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if s == "" {
			continue
		}
		var entry RawEntry
		if json.Unmarshal([]byte(s), &entry) != nil {
			continue
		}
		entry.provider = ClassifyProvider(entry, sourceProvider)
		entries = append(entries, entry)
	}
	return entries
}

func loadUndrainedSpoolEntries() []RawEntry {
	var entries []RawEntry
	for _, cand := range CandidateSpoolDirs() {
		if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
			continue
		}
		dirEntries, err := os.ReadDir(cand.Dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(dirEntries))
		for _, de := range dirEntries {
			names = append(names, de.Name())
		}
		sort.Strings(names)

		var lockF *os.File
		lockPath := filepath.Join(cand.Dir, ".lock")
		if f, err := os.Open(lockPath); err == nil {
			if syscall.Flock(int(f.Fd()), syscall.LOCK_SH) == nil {
				lockF = f
			} else {
				_ = f.Close()
			}
		}

		for _, prov := range StatsProviders {
			active := prov + ".jsonl"
			drainPref := prov + ".draining."
			for _, n := range names {
				if n == active || strings.HasPrefix(n, drainPref) {
					entries = append(entries, LoadStatsFile(filepath.Join(cand.Dir, n), prov)...)
				}
			}
		}

		if lockF != nil {
			_ = syscall.Flock(int(lockF.Fd()), syscall.LOCK_UN)
			_ = lockF.Close()
		}
	}
	return entries
}

// LoadAllStatsWithMeta loads primary and undrained spool entries, deduplicating by spool_id.
func LoadAllStatsWithMeta(drain bool) ([]RawEntry, data.SpoolInfo) {
	if drain {
		DrainSpool()
	}
	var primary []RawEntry
	primary = append(primary, LoadStatsFile(StatsPathFor("openai"), "openai")...)
	primary = append(primary, LoadStatsFile(StatsPathFor("deepseek"), "deepseek")...)
	primary = append(primary, LoadStatsFile(StatsPathFor("local"), "local")...)

	spooled := loadUndrainedSpoolEntries()
	merged := make([]RawEntry, 0, len(primary)+len(spooled))
	seenIDs := make(map[string]bool)

	for _, e := range primary {
		if e.SpoolID != "" {
			if seenIDs[e.SpoolID] {
				continue
			}
			seenIDs[e.SpoolID] = true
		}
		merged = append(merged, e)
	}

	byProv := map[string]int{"openai": 0, "deepseek": 0, "local": 0}
	pending := 0
	for _, e := range spooled {
		if e.SpoolID != "" {
			if seenIDs[e.SpoolID] {
				continue
			}
			seenIDs[e.SpoolID] = true
		}
		e.fromSpool = true
		merged = append(merged, e)
		pending++
		if _, ok := byProv[e.provider]; ok {
			byProv[e.provider]++
		}
	}

	sort.SliceStable(merged, func(i, j int) bool {
		return merged[i].TS < merged[j].TS
	})
	return merged, data.SpoolInfo{Pending: pending, ByProvider: byProv}
}

// LoadAllStats loads all stats after attempting to drain the spool.
func LoadAllStats() []RawEntry {
	entries, _ := LoadAllStatsWithMeta(true)
	return entries
}

// RecordStats writes a backend or local call entry to primary stats (or spool fallback).
func RecordStats(mode string, res CallResult, prestripSavedTokens int, cwdOverride string, stderr io.Writer) {
	raw := int64(res.RawTokens)
	filtered := int64(res.FilteredTokens)
	saved := raw - filtered
	pct := 0.0
	if raw > 0 {
		pct = float64(saved) / float64(raw) * 100.0
	}
	now := time.Now()
	cwd := cwdOverride
	if cwd == "" {
		cwd = SafeGetcwd()
	}
	tier := res.Tier
	if tier == "" {
		tier = "-"
	}
	entry := RawEntry{
		TS:                  now.Format(time.RFC3339),
		Date:                now.Format("2006-01-02"),
		CWD:                 cwd,
		Mode:                mode,
		Backend:             res.Backend,
		Tier:                &tier,
		ElapsedS:            roundTo(res.ElapsedS, 3),
		RawTokens:           raw,
		FilteredTokens:      filtered,
		SavedTokens:         saved,
		SavedPct:            roundTo(pct, 2),
		PromptTokens:        int64(res.PromptTokens),
		CompletionTokens:    int64(res.CompletionTokens),
		ReasoningTokens:     int64(res.ReasoningTokens),
		CacheHitTokens:      int64(res.CacheHitTokens),
		CostUSD:             roundTo(res.CostUSD, 6),
		PrestripSavedTokens: int64(maxInt(0, prestripSavedTokens)),
		IsLocal:             res.Provider == "local",
		CmdSlug:             res.CmdSlug,
	}

	if appendPrimaryStats(res.Provider, entry) {
		DrainSpool()
		return
	}
	ok, err := appendSpoolStats(res.Provider, entry)
	if !ok && err != nil && stderr != nil && !isPermissionError(err) {
		fmt.Fprintf(stderr, "[ctx] Konnte Statistik nicht schreiben: %v\n", err)
	}
}

func isPermissionError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, os.ErrPermission) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EROFS)
}

// RecordLocalStats writes a 0-API local stat entry (map, pass-direct, pass-strip).
func RecordLocalStats(mode string, rawBytesLen, outBytesLen int, elapsedS float64, tier, cwdOverride string, stderr io.Writer) {
	RecordLocalStatsWithSlug(mode, rawBytesLen, outBytesLen, elapsedS, tier, cwdOverride, "", stderr)
}

// RecordLocalStatsWithSlug writes a 0-API local stat entry with an optional command slug.
func RecordLocalStatsWithSlug(mode string, rawBytesLen, outBytesLen int, elapsedS float64, tier, cwdOverride, cmdSlug string, stderr io.Writer) {
	var rawTok, filtTok int
	if tier == "pass-direct" {
		tok := 0
		if rawBytesLen > 0 {
			tok = maxInt(1, rawBytesLen/4)
		}
		rawTok = tok
		filtTok = tok
	} else {
		rawTok = maxInt(1, rawBytesLen/4)
		filtTok = 0
		if outBytesLen > 0 {
			filtTok = maxInt(1, outBytesLen/4)
		}
	}
	RecordStats(mode, CallResult{
		Provider:         "local",
		Backend:          "ctx (local)",
		Tier:             tier,
		CmdSlug:          cmdSlug,
		ElapsedS:         elapsedS,
		RawTokens:        rawTok,
		FilteredTokens:   filtTok,
		PromptTokens:     rawTok,
		CompletionTokens: filtTok,
		CostUSD:          0.0,
	}, 0, cwdOverride, stderr)
}

// BuildStatsSnapshot builds the full schema_version=1 Snapshot matching data.Snapshot.
func BuildStatsSnapshot(ctx context.Context, withBalance, includePassDirect bool, limit int) data.Snapshot {
	entries, spoolMeta := LoadAllStatsWithMeta(false)
	nowUTC := time.Now().UTC()
	nowLocal := time.Now()
	today := nowLocal.Format("2006-01-02")
	cutoff7d := nowLocal.AddDate(0, 0, -6).Format("2006-01-02")

	envBackend := strings.ToLower(getEnvTrim("CTX_FILTER_BACKEND"))
	defaultBackend := DefaultBackend
	switch envBackend {
	case "deepseek":
		defaultBackend = "deepseek"
	case "openai", "flex", "openai-flex", "luna", "openai-std":
		defaultBackend = "openai"
	}
	fallbackEnabled := getEnvTrim("CTX_FILTER_FALLBACK") != "0"
	peakNow := IsDeepSeekPeak(nowUTC)

	byProv := map[string][]RawEntry{"openai": nil, "deepseek": nil, "local": nil}
	todayEntries := make([]RawEntry, 0)
	todayByProv := map[string][]RawEntry{"openai": nil, "deepseek": nil, "local": nil}
	last7dEntries := make([]RawEntry, 0)
	last7dByProv := map[string][]RawEntry{"openai": nil, "deepseek": nil, "local": nil}

	for _, e := range entries {
		byProv[e.provider] = append(byProv[e.provider], e)
		if e.Date == today {
			todayEntries = append(todayEntries, e)
			todayByProv[e.provider] = append(todayByProv[e.provider], e)
		}
		if e.Date >= cutoff7d && e.Date <= today {
			last7dEntries = append(last7dEntries, e)
			last7dByProv[e.provider] = append(last7dByProv[e.provider], e)
		}
	}

	totalsAll := AggregateEntries(entries)
	totalsOA := AggregateEntries(byProv["openai"])
	totalsDS := AggregateEntries(byProv["deepseek"])
	totalsLoc := AggregateEntries(byProv["local"])
	todayAll := AggregateEntries(todayEntries)

	locMapN, locPassDirectN, locPassStripN, locCacheHitN := 0, 0, 0, 0
	for _, e := range byProv["local"] {
		tierStr := ""
		if e.Tier != nil {
			tierStr = *e.Tier
		}
		if e.Mode == "map" {
			locMapN++
		} else if tierStr == "cache-hit" {
			locCacheHitN++
		} else if tierStr == "pass-direct" {
			locPassDirectN++
		} else if strings.HasPrefix(tierStr, "pass") {
			locPassStripN++
		}
	}
	locLegacyN := len(byProv["local"]) - locMapN - locPassStripN - locPassDirectN - locCacheHitN

	modeBuckets := make(map[string]*data.ModeStat)
	wsBuckets := make(map[string][]RawEntry)
	for _, e := range entries {
		m := e.Mode
		if m == "" {
			m = "unknown"
		}
		mb, ok := modeBuckets[m]
		if !ok {
			mb = &data.ModeStat{Mode: m}
			modeBuckets[m] = mb
		}
		mb.Total++
		switch e.provider {
		case "openai":
			mb.OpenAI++
		case "deepseek":
			mb.DeepSeek++
		case "local":
			mb.Local++
		}
		ws := ShortWorkspace(e.CWD)
		wsBuckets[ws] = append(wsBuckets[ws], e)
	}

	modes := make([]data.ModeStat, 0, len(modeBuckets))
	for _, mb := range modeBuckets {
		modes = append(modes, *mb)
	}
	sort.Slice(modes, func(i, j int) bool {
		if modes[i].Total != modes[j].Total {
			return modes[i].Total > modes[j].Total
		}
		return modes[i].Mode < modes[j].Mode
	})

	workspaces := make([]data.WorkspaceStat, 0, len(wsBuckets))
	for wsName, bucket := range wsBuckets {
		agg := AggregateEntries(bucket)
		todayCalls, oaCnt, dsCnt, locCnt := 0, 0, 0, 0
		for _, e := range bucket {
			if e.Date == today {
				todayCalls++
			}
			switch e.provider {
			case "openai":
				oaCnt++
			case "deepseek":
				dsCnt++
			case "local":
				locCnt++
			}
		}
		workspaces = append(workspaces, data.WorkspaceStat{
			Name:        wsName,
			Calls:       agg.Calls,
			TodayCalls:  todayCalls,
			RawSum:      agg.RawSum,
			FilteredSum: agg.FilteredSum,
			SavedDirect: agg.SavedDirect,
			PctDirect:   roundTo(agg.PctDirect, 2),
			CostSum:     roundTo(agg.CostSum, 6),
			Net5x:       roundTo(agg.Net5x, 6),
			OpenAI:      oaCnt,
			DeepSeek:    dsCnt,
			Local:       locCnt,
		})
	}
	sort.Slice(workspaces, func(i, j int) bool {
		if workspaces[i].Calls != workspaces[j].Calls {
			return workspaces[i].Calls > workspaces[j].Calls
		}
		return workspaces[i].Name < workspaces[j].Name
	})

	oaCD := GetQuotaCooldown("openai")
	dsCD := GetQuotaCooldown("deepseek")
	var balPtr *data.Balance
	if withBalance {
		bal := FetchDeepSeekBalanceDetailed(ctx, 4*time.Second)
		balPtr = &bal
	}

	recentPool := make([]RawEntry, 0, len(entries))
	if includePassDirect {
		recentPool = append(recentPool, entries...)
	} else {
		for _, e := range entries {
			if !IsPassDirectEntry(e) {
				recentPool = append(recentPool, e)
			}
		}
	}

	clampedLimit := limit
	if clampedLimit < 0 {
		clampedLimit = 0
	} else if clampedLimit > 5000 {
		clampedLimit = 5000
	}

	startIdx := 0
	if len(recentPool) > clampedLimit {
		startIdx = len(recentPool) - clampedLimit
	}
	recent := make([]data.CallEntry, 0, len(recentPool)-startIdx)
	if clampedLimit > 0 {
		for i := len(recentPool) - 1; i >= startIdx; i-- {
			e := recentPool[i]
			tsShort := e.TS
			if len(e.TS) >= 19 {
				tsShort = strings.Replace(e.TS[5:19], "T", " ", 1)
			}
			rawTok := EntryRawTokens(e)
			savedTok := rawTok - e.FilteredTokens
			savedPct := 0.0
			if rawTok > 0 {
				savedPct = roundTo(float64(savedTok)/float64(rawTok)*100.0, 2)
			}
			prov := e.provider
			if prov == "" {
				prov = "unknown"
			}
			mode := e.Mode
			if mode == "" {
				mode = "unknown"
			}
			recent = append(recent, data.CallEntry{
				TS:                  e.TS,
				TSShort:             tsShort,
				Date:                e.Date,
				Provider:            prov,
				Backend:             e.Backend,
				Mode:                mode,
				CmdSlug:             e.CmdSlug,
				CWD:                 e.CWD,
				Workspace:           ShortWorkspace(e.CWD),
				RawTokens:           rawTok,
				FilteredTokens:      e.FilteredTokens,
				SavedTokens:         savedTok,
				SavedPct:            savedPct,
				PrestripSavedTokens: e.PrestripSavedTokens,
				PromptTokens:        e.PromptTokens,
				CompletionTokens:    e.CompletionTokens,
				ReasoningTokens:     e.ReasoningTokens,
				CacheHitTokens:      e.CacheHitTokens,
				ElapsedS:            e.ElapsedS,
				Tier:                ResolveEntryTier(e),
				CostUSD:             roundTo(EntryCostUSD(e), 6),
				FromSpool:           e.fromSpool,
			})
		}
	}

	dsLabel := "OFF-PEAK (50%)"
	if peakNow {
		dsLabel = "PEAK"
	}

	return data.Snapshot{
		SchemaVersion:     1,
		GeneratedAt:       nowUTC.Format("2006-01-02T15:04:05Z"),
		GeneratedLocal:    nowLocal.Format("15:04:05"),
		Date:              today,
		FrontierPricePerM: FrontierInputPricePerM,
		DefaultBackend:    defaultBackend,
		FallbackEnabled:   fallbackEnabled,
		Badges: data.Badges{
			OpenAI:        OpenAIBadgeLabel(),
			DeepSeekPeak:  peakNow,
			DeepSeekLabel: dsLabel,
			Local:         "0-API",
		},
		Totals: data.TotalsSection{
			All:      totalsAll,
			OpenAI:   totalsOA,
			DeepSeek: totalsDS,
			Local:    totalsLoc,
		},
		Today: data.TodaySection{
			Date:     today,
			All:      todayAll,
			OpenAI:   AggregateEntries(todayByProv["openai"]),
			DeepSeek: AggregateEntries(todayByProv["deepseek"]),
			Local:    AggregateEntries(todayByProv["local"]),
		},
		Last7d: data.TotalsSection{
			All:      AggregateEntries(last7dEntries),
			OpenAI:   AggregateEntries(last7dByProv["openai"]),
			DeepSeek: AggregateEntries(last7dByProv["deepseek"]),
			Local:    AggregateEntries(last7dByProv["local"]),
		},
		LocalBreakdown: data.LocalBreakdown{
			Map:                 locMapN,
			PassStrip:           locPassStripN,
			PassDirect:          locPassDirectN,
			CacheHit:            locCacheHitN,
			LegacyLocal:         locLegacyN,
			LocalSavedTokens:    totalsLoc.SavedDirect,
			PrestripTotalTokens: totalsAll.PrestripSum,
			PrestripTodayTokens: todayAll.PrestripSum,
		},
		Providers: data.Providers{
			OpenAI: data.ProviderStatus{
				KeyOK:          GetAPIKey("OPENAI_API_KEY") != "",
				Cooldown:       ToDataCooldown("openai", oaCD),
				FrontierDirect: totalsOA.FrontierDirect,
				Frontier5x:     totalsOA.Frontier5x,
			},
			DeepSeek: data.ProviderStatus{
				KeyOK:          GetAPIKey("DEEPSEEK_API_KEY") != "",
				Cooldown:       ToDataCooldown("deepseek", dsCD),
				Balance:        balPtr,
				FrontierDirect: totalsDS.FrontierDirect,
				Frontier5x:     totalsDS.Frontier5x,
			},
		},
		Spool:                   spoolMeta,
		Modes:                   modes,
		Workspaces:              workspaces,
		RecentIncludePassDirect: includePassDirect,
		RecentHiddenPassDirect:  len(entries) - len(recentPool),
		RecentTotalMatching:     len(recentPool),
		RecentLimit:             clampedLimit,
		Recent:                  recent,
	}
}

// DrainSpoolReport runs DrainSpool and reports drained/remaining counts.
func DrainSpoolReport() data.DrainResult {
	_, beforeMeta := LoadAllStatsWithMeta(false)
	before := beforeMeta.Pending
	DrainSpool()
	_, afterMeta := LoadAllStatsWithMeta(false)
	after := afterMeta.Pending
	drained := maxInt(0, before-after)
	ok := after == 0
	var errPtr *string
	if !ok {
		errPtr = strPtr("Primäres Statistik-Verzeichnis nicht schreibbar")
	}
	return data.DrainResult{
		OK:           ok,
		Drained:      drained,
		SpoolPending: after,
		Error:        errPtr,
	}
}

// ClearCooldownReport clears quota cooldowns for target ("openai", "deepseek", "all").
func ClearCooldownReport(target string) (data.ClearCooldownResult, int) {
	t := strings.TrimSpace(strings.ToLower(target))
	if t == "" {
		t = "all"
	}
	if t != "openai" && t != "deepseek" && t != "all" {
		return data.ClearCooldownResult{
			OK:    false,
			Error: strPtr("Ungültiger Provider für --clear-cooldown (erlaubt: openai, deepseek, all)"),
		}, 1
	}
	targets := []string{t}
	if t == "all" {
		targets = []string{"openai", "deepseek"}
	}
	for _, prov := range targets {
		ClearQuotaCooldown(prov)
	}
	return data.ClearCooldownResult{
		OK:      true,
		Cleared: t,
		Cooldowns: map[string]*data.Cooldown{
			"openai":   ToDataCooldown("openai", GetQuotaCooldown("openai")),
			"deepseek": ToDataCooldown("deepseek", GetQuotaCooldown("deepseek")),
		},
	}, 0
}

// ResetStats deletes primary and spool statistics files for target.
func ResetStats(target string, stdout, stderr io.Writer) int {
	type resetTarget struct {
		label string
		prov  string
		path  string
	}
	var targets []resetTarget
	if target == "openai" || target == "all" {
		targets = append(targets, resetTarget{"OpenAI", "openai", StatsPathFor("openai")})
	}
	if target == "deepseek" || target == "all" {
		targets = append(targets, resetTarget{"DeepSeek", "deepseek", StatsPathFor("deepseek")})
	}
	if target == "local" || target == "all" {
		targets = append(targets, resetTarget{"Lokal", "local", StatsPathFor("local")})
	}
	if len(targets) == 0 {
		fmt.Fprintln(stderr, "Usage: ctx stats --reset [deepseek|openai|local|all]")
		return 1
	}

	removed := false
	hadErr := false
	for _, rt := range targets {
		if _, err := os.Stat(rt.path); err == nil {
			if err := os.Remove(rt.path); err != nil {
				fmt.Fprintf(stderr, "[ctx] Konnte %s-Statistik nicht löschen (%s): %v\n", rt.label, rt.path, err)
				hadErr = true
			} else {
				fmt.Fprintf(stdout, "%s-Statistik zurückgesetzt (%s gelöscht).\n", rt.label, rt.path)
				removed = true
			}
		}
		for _, cand := range CandidateSpoolDirs() {
			if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
				continue
			}
			dirEntries, err := os.ReadDir(cand.Dir)
			if err != nil {
				continue
			}
			for _, de := range dirEntries {
				n := de.Name()
				if n == rt.prov+".jsonl" || strings.HasPrefix(n, rt.prov+".draining.") {
					sp := filepath.Join(cand.Dir, n)
					if os.Remove(sp) == nil {
						fmt.Fprintf(stdout, "%s-Spool zurückgesetzt (%s gelöscht).\n", rt.label, sp)
						removed = true
					}
				}
			}
		}
	}
	if !removed && !hadErr {
		fmt.Fprintln(stdout, "Keine passende Statistik-Datei vorhanden.")
	}
	if hadErr {
		return 1
	}
	return 0
}

// FormatFooter renders the compact 2-line token & cost summary printed after filtered outputs.
func FormatFooter(res CallResult, prestripSavedTokens int) string {
	effRaw := int64(res.RawTokens + prestripSavedTokens)
	filtered := int64(res.FilteredTokens)
	saved := effRaw - filtered
	pct := 0.0
	if effRaw > 0 {
		pct = float64(saved) / float64(effRaw) * 100.0
	}
	tier := res.Tier
	if tier == "" {
		tier = "-"
	}
	prestripNote := ""
	if prestripSavedTokens > 0 {
		prestripNote = fmt.Sprintf(" (Prestrip: -%s)", formatCommaInt64(int64(prestripSavedTokens)))
	}
	line1 := fmt.Sprintf(
		"[ctx: %s/%s (%s) | %.1fs | Roh: %s → Filter: %s Tok%s | Gespart: %s Tok (%.1f%%) | Cost: $%.4f]",
		res.Provider, res.Backend, tier, res.ElapsedS,
		formatCommaInt64(effRaw), formatCommaInt64(filtered), prestripNote,
		formatSignedCommaInt64(saved), pct, res.CostUSD,
	)

	entries, _ := LoadAllStatsWithMeta(false)
	if len(entries) == 0 {
		return line1
	}
	today := time.Now().Format("2006-01-02")
	var todayEntries, oaToday, dsToday []RawEntry
	for _, e := range entries {
		if e.Date == today {
			todayEntries = append(todayEntries, e)
			switch e.provider {
			case "openai":
				oaToday = append(oaToday, e)
			case "deepseek":
				dsToday = append(dsToday, e)
			}
		}
	}
	totalAgg := AggregateEntries(entries)
	todayAgg := AggregateEntries(todayEntries)
	oaAgg := AggregateEntries(oaToday)
	dsAgg := AggregateEntries(dsToday)

	label := "Aufrufe"
	if todayAgg.Calls == 1 {
		label = "Aufruf"
	}
	line2 := fmt.Sprintf(
		"[Daily Cost: $%.4f (O: $%.4f / D: $%.4f, %d %s) | Heute gespart: %s Tok (~%s Tok ×5 Turns) | Netto (×5): $%+.4f",
		todayAgg.CostSum, oaAgg.CostSum, dsAgg.CostSum, todayAgg.Calls, label,
		formatSignedCommaInt64(todayAgg.SavedDirect), formatSignedCommaInt64(todayAgg.Saved5x), todayAgg.Net5x,
	)
	if totalAgg.Calls > todayAgg.Calls {
		line2 += fmt.Sprintf(" | Gesamt (%d): %s Tok", totalAgg.Calls, formatSignedCommaInt64(totalAgg.SavedDirect))
	}
	line2 += "]"
	return line1 + "\n" + line2
}

// ResolveColor returns whether ANSI colors should be used.
func ResolveColor(forceColor *bool, stdoutIsTTY bool) bool {
	if forceColor != nil {
		return *forceColor
	}
	return stdoutIsTTY && os.Getenv("NO_COLOR") == ""
}

func ansiColor(useColor bool, text string, codes ...string) string {
	if !useColor || len(codes) == 0 {
		return text
	}
	return "\033[" + strings.Join(codes, ";") + "m" + text + "\033[0m"
}

func providerStatusBadge(useColor bool, keyOK bool, cd *QuotaCooldown) string {
	if cd != nil {
		return ansiColor(useColor, fmt.Sprintf("● Quota-Cooldown (noch %s)", FormatCooldownRemaining(cd.RemainingS)), "1", "33")
	}
	if keyOK {
		return ansiColor(useColor, "● Key aktiv", "1", "92")
	}
	return ansiColor(useColor, "● Key fehlt", "1", "31")
}

// RenderStats renders the plain/ANSI text statistics table for `ctx stats` and non-TTY `watch`.
func RenderStats(useColor bool, balance *data.Balance, includePassDirect bool) string {
	c := func(text string, codes ...string) string {
		return ansiColor(useColor, text, codes...)
	}

	entries, _ := LoadAllStatsWithMeta(false)
	oaCD := GetQuotaCooldown("openai")
	dsCD := GetQuotaCooldown("deepseek")
	if len(entries) == 0 {
		msg := "Noch keine Vorfilter-Aufrufe (OpenAI / DeepSeek / Lokal) protokolliert."
		var lines []string
		lines = append(lines, msg)
		if oaCD != nil {
			lines = append(lines, "OpenAI API: "+providerStatusBadge(useColor, true, oaCD))
		}
		if dsCD != nil {
			lines = append(lines, "DeepSeek API: "+providerStatusBadge(useColor, true, dsCD))
		}
		return strings.Join(lines, "\n")
	}

	var out []string
	today := time.Now().Format("2006-01-02")
	var todayEntries, oaEntries, dsEntries, locEntries []RawEntry
	var oaToday, dsToday, locToday []RawEntry
	byMode := make(map[string]int)
	byWS := make(map[string]int)
	byModeOA := make(map[string]int)
	byModeDS := make(map[string]int)
	byModeLoc := make(map[string]int)

	for _, e := range entries {
		m := e.Mode
		if m == "" {
			m = "unknown"
		}
		ws := ShortWorkspace(e.CWD)
		byMode[m]++
		byWS[ws]++

		if e.Date == today {
			todayEntries = append(todayEntries, e)
		}
		switch e.provider {
		case "openai":
			oaEntries = append(oaEntries, e)
			byModeOA[m]++
			if e.Date == today {
				oaToday = append(oaToday, e)
			}
		case "deepseek":
			dsEntries = append(dsEntries, e)
			byModeDS[m]++
			if e.Date == today {
				dsToday = append(dsToday, e)
			}
		case "local":
			locEntries = append(locEntries, e)
			byModeLoc[m]++
			if e.Date == today {
				locToday = append(locToday, e)
			}
		}
	}

	totalAgg := AggregateEntries(entries)
	todayAgg := AggregateEntries(todayEntries)

	peakNow := IsDeepSeekPeak(time.Now().UTC())
	dsBadge := c("DeepSeek: OFF-PEAK (50%)", "1", "92")
	if peakNow {
		dsBadge = c("DeepSeek: PEAK", "1", "33")
	}
	oaBadge := c("OpenAI: "+OpenAIBadgeLabel(), "1", "96")
	locBadge := c("Lokal: 0-API", "1", "90")

	section := func(title string) {
		out = append(out, "\n"+c(title, "1", "36"))
		out = append(out, c(strings.Repeat("─", 124), "90"))
	}

	out = append(out, fmt.Sprintf("%s  [%s · %s · %s]", c("━━ ctx-filter Statistik (OpenAI + DeepSeek + Lokal) ━━", "1", "96"), oaBadge, dsBadge, locBadge))

	section("1. Backend-Vergleich")
	hdr := fmt.Sprintf("  %-21s │ %11s │ %19s │ %19s │ %6s │ %8s │ %8s │ %10s",
		"Backend", "Calls (Heu)", "Roh → Filter", "Gespart", "Ø Zeit", "Heute $", "Gesamt $", "Netto (×5)")
	out = append(out, c(hdr, "2"))
	sepRow := c(fmt.Sprintf("  %s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s",
		strings.Repeat("─", 21), strings.Repeat("─", 11), strings.Repeat("─", 19),
		strings.Repeat("─", 19), strings.Repeat("─", 6), strings.Repeat("─", 8),
		strings.Repeat("─", 8), strings.Repeat("─", 10)), "90")
	out = append(out, sepRow)

	pipe := c("│", "90")
	formatCompRow := func(label string, sub []RawEntry, colorCode string, bold bool) string {
		agg := AggregateEntries(sub)
		var subToday []RawEntry
		for _, e := range sub {
			if e.Date == today {
				subToday = append(subToday, e)
			}
		}
		tAgg := AggregateEntries(subToday)
		callsStr := fmt.Sprintf("%d (%d)", agg.Calls, tAgg.Calls)
		rfStr := fmt.Sprintf("%s → %s", formatCommaInt64(agg.RawSum), formatCommaInt64(agg.FilteredSum))
		savedStr := fmt.Sprintf("%s (%.1f%%)", formatSignedCommaInt64(agg.SavedDirect), agg.PctDirect)
		avgStr := fmt.Sprintf("%.1fs", agg.AvgElapsedS)
		dailyStr := fmt.Sprintf("$%.4f", tAgg.CostSum)
		totalStr := fmt.Sprintf("$%.4f", agg.CostSum)
		netStr := fmt.Sprintf("$%+.4f", agg.Net5x)

		lblCol := c(fmt.Sprintf("%-21s", label), colorCode)
		netCode := "92"
		if agg.Net5x < 0 {
			netCode = "31"
		}
		netCol := c(fmt.Sprintf("%10s", netStr), netCode)
		if bold {
			lblCol = c(fmt.Sprintf("%-21s", label), "1", colorCode)
			netCol = c(fmt.Sprintf("%10s", netStr), "1", netCode)
		}
		savCode := "92"
		if agg.SavedDirect < 0 {
			savCode = "31"
		}
		savCol := c(fmt.Sprintf("%19s", savedStr), savCode)
		return fmt.Sprintf("  %s %s %11s %s %19s %s %s %s %6s %s %8s %s %8s %s %s",
			lblCol, pipe, callsStr, pipe, rfStr, pipe, savCol, pipe, avgStr, pipe, dailyStr, pipe, totalStr, pipe, netCol)
	}

	out = append(out, formatCompRow("openai (gpt-6-luna)", oaEntries, "96", false))
	out = append(out, formatCompRow("deepseek (flash)", dsEntries, "33", false))
	out = append(out, formatCompRow("local (prestrip/map)", locEntries, "90", false))
	out = append(out, sepRow)
	out = append(out, formatCompRow("GESAMT", entries, "97", true))

	section("2. Tagesbilanz & Kontext (OpenAI + DeepSeek + Lokal)")
	tHdr := fmt.Sprintf("  %-21s │ %5s │ %18s │ %14s │ %11s │ %8s │ %10s",
		"Heute / Backend", "Calls", "Gespart (direkt)", "Session (×5)", "Frontier ×5", "Heute $", "Netto (×5)")
	out = append(out, c(tHdr, "2"))
	tSep := c(fmt.Sprintf("  %s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s",
		strings.Repeat("─", 21), strings.Repeat("─", 5), strings.Repeat("─", 18),
		strings.Repeat("─", 14), strings.Repeat("─", 11), strings.Repeat("─", 8), strings.Repeat("─", 10)), "90")
	out = append(out, tSep)

	formatTodayRow := func(label string, sub []RawEntry, colorCode string, bold bool) string {
		agg := AggregateEntries(sub)
		savStr := fmt.Sprintf("%s (%.1f%%)", formatSignedCommaInt64(agg.SavedDirect), agg.PctDirect)
		s5xStr := "~" + formatSignedCommaInt64(agg.Saved5x)
		f5xStr := fmt.Sprintf("$%.4f", agg.Frontier5x)
		costStr := fmt.Sprintf("$%.4f", agg.CostSum)
		netStr := fmt.Sprintf("$%+.4f", agg.Net5x)

		lblCol := c(fmt.Sprintf("%-21s", label), colorCode)
		netCode := "92"
		if agg.Net5x < 0 {
			netCode = "31"
		}
		netCol := c(fmt.Sprintf("%10s", netStr), netCode)
		if bold {
			lblCol = c(fmt.Sprintf("%-21s", label), "1", colorCode)
			netCol = c(fmt.Sprintf("%10s", netStr), "1", netCode)
		}
		savCode := "92"
		if agg.SavedDirect < 0 {
			savCode = "31"
		}
		savCol := c(fmt.Sprintf("%18s", savStr), savCode)
		return fmt.Sprintf("  %s %s %5d %s %s %s %14s %s %11s %s %8s %s %s",
			lblCol, pipe, agg.Calls, pipe, savCol, pipe, s5xStr, pipe, f5xStr, pipe, costStr, pipe, netCol)
	}

	out = append(out, formatTodayRow("openai (gpt-6-luna)", oaToday, "96", false))
	out = append(out, formatTodayRow("deepseek (flash)", dsToday, "33", false))
	out = append(out, formatTodayRow("local (prestrip/map)", locToday, "90", false))
	out = append(out, tSep)
	out = append(out, formatTodayRow("GESAMT (Heute)", todayEntries, "97", true))

	oaTot := AggregateEntries(oaEntries)
	dsTot := AggregateEntries(dsEntries)
	locTot := AggregateEntries(locEntries)
	oaKeyOK := GetAPIKey("OPENAI_API_KEY") != ""
	dsKeyOK := GetAPIKey("DEEPSEEK_API_KEY") != ""

	oaInfo := fmt.Sprintf("%s %s · Gesamt-Frontier: $%.4f direkt / $%.4f (×5)",
		providerStatusBadge(useColor, oaKeyOK, oaCD),
		c("· Pay-as-you-go (kein Balance-Endpunkt)", "90"),
		oaTot.FrontierDirect, oaTot.Frontier5x,
	)

	var dsInfo string
	dsStatus := providerStatusBadge(useColor, dsKeyOK, dsCD)
	if balance != nil && balance.OK && balance.Total != nil {
		balTxt := fmt.Sprintf("$%s %s", *balance.Total, balance.Currency)
		if balance.Currency != "" && !strings.EqualFold(balance.Currency, "USD") {
			balTxt = fmt.Sprintf("%s %s", *balance.Total, balance.Currency)
		}
		balVal := c(balTxt, "1", "96")
		fetched := ""
		if balance.FetchedAt != nil {
			fetched = *balance.FetchedAt
		}
		toppedUp := "0.00"
		if balance.ToppedUp != nil {
			toppedUp = *balance.ToppedUp
		}
		granted := "0.00"
		if balance.Granted != nil {
			granted = *balance.Granted
		}
		dsInfo = fmt.Sprintf("%s · Balance: %s %s · Gesamt-Frontier: $%.4f direkt / $%.4f (×5)",
			dsStatus, balVal,
			c(fmt.Sprintf("(Stand %s · Top-up: $%s · Bonus: $%s)", fetched, toppedUp, granted), "90"),
			dsTot.FrontierDirect, dsTot.Frontier5x,
		)
	} else {
		dsInfo = fmt.Sprintf("%s %s · Gesamt-Frontier: $%.4f direkt / $%.4f (×5)",
			dsStatus, c("· Balance nicht abgerufen", "90"),
			dsTot.FrontierDirect, dsTot.Frontier5x,
		)
	}

	locMapN, locPDN, locPSN, locCacheN := 0, 0, 0, 0
	for _, e := range locEntries {
		t := ""
		if e.Tier != nil {
			t = *e.Tier
		}
		if e.Mode == "map" {
			locMapN++
		} else if t == "cache-hit" {
			locCacheN++
		} else if t == "pass-direct" {
			locPDN++
		} else if strings.HasPrefix(t, "pass") {
			locPSN++
		}
	}
	locLegacyN := len(locEntries) - locMapN - locPSN - locPDN - locCacheN
	legacyStr := ""
	if locLegacyN > 0 {
		legacyStr = fmt.Sprintf(" · legacy-local: %d", locLegacyN)
	}
	locInfo := fmt.Sprintf("%s · map: %d · cache-hit: %d · pass-strip: %d · pass-direct: %d%s · Lokal-Calls: %s Tok · Prestrip vor API: +%s Tok (Heute: +%s)",
		c("● Aktiv", "1", "92"), locMapN, locCacheN, locPSN, locPDN, legacyStr,
		formatSignedCommaInt64(locTot.SavedDirect),
		formatCommaInt64(totalAgg.PrestripSum),
		formatCommaInt64(todayAgg.PrestripSum),
	)

	type kvCount struct {
		name  string
		count int
	}
	var modeList []kvCount
	for k, v := range byMode {
		modeList = append(modeList, kvCount{k, v})
	}
	sort.Slice(modeList, func(i, j int) bool {
		if modeList[i].count != modeList[j].count {
			return modeList[i].count > modeList[j].count
		}
		return modeList[i].name < modeList[j].name
	})
	var modesParts []string
	for _, mc := range modeList {
		modesParts = append(modesParts, fmt.Sprintf("%s: %d (%d/%d/%d)", mc.name, mc.count, byModeOA[mc.name], byModeDS[mc.name], byModeLoc[mc.name]))
	}

	var wsList []kvCount
	for k, v := range byWS {
		wsList = append(wsList, kvCount{k, v})
	}
	sort.Slice(wsList, func(i, j int) bool {
		if wsList[i].count != wsList[j].count {
			return wsList[i].count > wsList[j].count
		}
		return wsList[i].name < wsList[j].name
	})
	var wsParts []string
	for _, wc := range wsList {
		wsParts = append(wsParts, fmt.Sprintf("%s: %d", wc.name, wc.count))
	}

	out = append(out, "")
	out = append(out, c(fmt.Sprintf("  %-16s │ %s", "Kontext / Status", "Details"), "2"))
	out = append(out, c(fmt.Sprintf("  %s─┼─%s", strings.Repeat("─", 16), strings.Repeat("─", 103)), "90"))
	frontierSummary := fmt.Sprintf("$%.4f direkt · $%.4f (×5 Turns) @$%.2f/1M", totalAgg.FrontierDirect, totalAgg.Frontier5x, FrontierInputPricePerM)
	for _, row := range [][2]string{
		{"OpenAI API", oaInfo},
		{"DeepSeek API", dsInfo},
		{"Lokal / Prestrip", locInfo},
		{"Frontier (Ges.)", frontierSummary},
		{"Modi (O/D/L)", strings.Join(modesParts, " · ")},
		{"Workspaces", strings.Join(wsParts, " · ")},
	} {
		out = append(out, fmt.Sprintf("  %s %s %s", c(fmt.Sprintf("%-16s", row[0]), "2", "37"), pipe, row[1]))
	}

	var recentPool []RawEntry
	if includePassDirect {
		recentPool = entries
	} else {
		for _, e := range entries {
			if !IsPassDirectEntry(e) {
				recentPool = append(recentPool, e)
			}
		}
	}
	hiddenPD := len(entries) - len(recentPool)
	sec3Title := "3. Letzte 10 Aufrufe (neueste oben)"
	if includePassDirect {
		sec3Title = "3. Letzte 10 Aufrufe (neueste oben · inkl. pass-direct)"
	} else if hiddenPD > 0 {
		sec3Title = fmt.Sprintf("3. Letzte 10 Aufrufe (neueste oben · ohne pass-direct; %s ausgeblendet)", formatCommaInt64(int64(hiddenPD)))
	}
	section(sec3Title)

	hdr2 := fmt.Sprintf("  %-14s │ %-8s │ %-7s │ %-22s │ %13s │ %6s │ %-11s │ %7s",
		"Zeit", "Backend", "Modus", "Workspace", "Gespart", "Dauer", "Tier/Effort", "Cost")
	out = append(out, c(hdr2, "2"))
	sep2 := c(fmt.Sprintf("  %s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s─┼─%s",
		strings.Repeat("─", 14), strings.Repeat("─", 8), strings.Repeat("─", 7),
		strings.Repeat("─", 22), strings.Repeat("─", 13), strings.Repeat("─", 6),
		strings.Repeat("─", 11), strings.Repeat("─", 7)), "90")
	out = append(out, sep2)

	if len(recentPool) == 0 {
		out = append(out, c("  (keine gefilterten Aufrufe — --all bzw. Taste p zeigt pass-direct)", "90"))
	}
	startIdx := 0
	if len(recentPool) > 10 {
		startIdx = len(recentPool) - 10
	}
	for i := len(recentPool) - 1; i >= startIdx; i-- {
		e := recentPool[i]
		tsShort := e.TS
		if len(e.TS) >= 19 {
			tsShort = strings.Replace(e.TS[5:19], "T", " ", 1)
		}
		prov := e.provider
		if prov == "" {
			prov = "?"
		}
		provCode := "90"
		if prov == "openai" {
			provCode = "96"
		} else if prov == "deepseek" {
			provCode = "33"
		}
		provCol := c(fmt.Sprintf("%-8s", prov), provCode)
		ws := ShortWorkspace(e.CWD)
		wsRunes := []rune(ws)
		if len(wsRunes) > 22 {
			ws = string(wsRunes[:21]) + "…"
		}
		saved := EntrySavedTokens(e)
		cost := EntryCostUSD(e)
		tier := ResolveEntryTier(e)
		tierRunes := []rune(tier)
		if len(tierRunes) > 11 {
			tier = string(tierRunes[:11])
		}
		tierCol := fmt.Sprintf("%-11s", tier)
		if prov == "local" {
			if tier == "cache-hit" {
				tierCol = c(tierCol, "32")
			} else {
				tierCol = c(tierCol, "90")
			}
		} else if prov == "deepseek" {
			if tier == "Peak" {
				tierCol = c(tierCol, "33")
			} else {
				tierCol = c(tierCol, "32")
			}
		} else if prov == "openai" && strings.HasPrefix(tier, "flex") {
			tierCol = c(tierCol, "32")
		} else if tier != "-" {
			tierCol = c(tierCol, "36")
		}
		savTxt := fmt.Sprintf("%s Tok", formatSignedCommaInt64(saved))
		savCode := "92"
		if saved < 0 {
			savCode = "31"
		}
		savCol := c(fmt.Sprintf("%13s", savTxt), savCode)
		modeCol := c(fmt.Sprintf("%-7s", e.Mode), "36")
		tsCol := c(fmt.Sprintf("%-14s", tsShort), "90")
		out = append(out, fmt.Sprintf("  %s %s %s %s %s %s %-22s %s %s %s %5.1fs %s %s %s $%6.4f",
			tsCol, pipe, provCol, pipe, modeCol, pipe, ws, pipe, savCol, pipe, e.ElapsedS, pipe, tierCol, pipe, cost))
	}

	out = append(out, fmt.Sprintf("\n%s  %s  %s",
		c("Logs: ~/.local/state/ctx-filter/stats/{openai,deepseek,local}.jsonl", "90"),
		c("·  --all inkl. pass-direct", "90"),
		c("·  ctx stats --reset [openai|deepseek|local|all]", "90"),
	))
	return strings.Join(out, "\n")
}

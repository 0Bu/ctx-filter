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

	"github.com/0Bu/ctx-filter/v3/internal/data"
	"github.com/mattn/go-runewidth"
)

// RawEntry represents one JSONL log record from stats.jsonl or spool/*.jsonl.
type RawEntry struct {
	TS                  string  `json:"ts"`
	Date                string  `json:"date"`
	CWD                 string  `json:"cwd"`
	Mode                string  `json:"mode"`
	Backend             string  `json:"backend"`
	Tier                *string `json:"tier,omitempty"`
	ElapsedS            float64 `json:"elapsed_s"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedTokens         int64   `json:"saved_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PromptTokens        int64   `json:"prompt_tokens"`
	CompletionTokens    int64   `json:"completion_tokens"`
	ReasoningTokens     int64   `json:"reasoning_tokens"`
	CacheHitTokens      int64   `json:"cache_hit_tokens"`
	CostUSD             float64 `json:"cost_usd"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens,omitempty"`
	IsLocal             bool    `json:"is_local,omitempty"`
	RawIncludesPrestrip bool    `json:"raw_includes_prestrip,omitempty"`
	SpoolID             string  `json:"spool_id,omitempty"`
	CmdSlug             string  `json:"cmd_slug,omitempty"`
	Queried             bool    `json:"queried,omitempty"`
	PrestripApplied     bool    `json:"prestrip_applied,omitempty"`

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

// ClassifyProvider determines the canonical provider ("openai", "openrouter", "deepseek", "local") for an entry.
func ClassifyProvider(e RawEntry, sourceProvider string) string {
	if e.IsLocal || strings.Contains(e.Backend, "local") {
		return "local"
	}
	if sourceProvider == "openrouter" {
		return "openrouter"
	}
	if strings.Contains(e.Backend, "/") {
		return "openrouter"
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

// EntryCostUSD returns the reported or estimated USD cost, adjusting legacy DeepSeek entries lacking "tier" for Off-Peak.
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

// A zero price is valid for an unmetered target model. Reject non-finite
// values and rates that could overflow the estimate for an int64 token count.
func targetInputPricePerM() float64 {
	price, err := strconv.ParseFloat(getEnvTrim("CTX_FILTER_TARGET_INPUT_PER_M"), 64)
	if err != nil || !(price >= 0 && price <= math.MaxFloat64/math.MaxInt64) {
		return FrontierInputPricePerM
	}
	return price
}

// AggregateEntries estimates avoided input for one full-output turn.
// Retain the five-turn scenario in the v1 JSON API for compatibility.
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
	price := targetInputPricePerM()
	frontierDirect := float64(savedDirect) * price / 1_000_000.0
	frontier5x := float64(saved5x) * price / 1_000_000.0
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
	if !EnsurePrivateDir(filepath.Dir(p), false) {
		return false
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return false
	}
	line := append(raw, '\n')
	f, err := openRegularFile(p, os.O_CREATE|os.O_RDWR|os.O_APPEND)
	if err != nil {
		return false
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return false
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	return appendStatsBatch(f, string(line)) == nil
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
		lockF, err := openRegularFile(lockPath, os.O_CREATE|os.O_RDWR)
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
			sf, err := openRegularFile(spoolFile, os.O_CREATE|os.O_RDWR|os.O_APPEND)
			if err != nil {
				lastErr = err
				return
			}
			defer sf.Close()
			if err := appendStatsBatch(sf, string(rawLine)); err != nil {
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

func drainProviderInLockedDir(spoolDir, provider string) error {
	dirEntries, err := os.ReadDir(spoolDir)
	if err != nil {
		return err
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
		return nil
	}

	primaryPath := StatsPathFor(provider)
	if !EnsurePrivateDir(filepath.Dir(primaryPath), false) {
		return fmt.Errorf("cannot secure stats directory: %s", filepath.Dir(primaryPath))
	}
	primF, err := openRegularFile(primaryPath, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return err
	}
	defer primF.Close()

	if err := syscall.Flock(int(primF.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(primF.Fd()), syscall.LOCK_UN) }()

	batchFiles := append([]string(nil), orphans...)
	if hasActive {
		activePath := filepath.Join(spoolDir, activeName)
		claimPath := filepath.Join(spoolDir, fmt.Sprintf("%s%d.%x", orphanPrefix, os.Getpid(), time.Now().UnixNano()))
		if err := os.Rename(activePath, claimPath); err == nil {
			batchFiles = append(batchFiles, claimPath)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if len(batchFiles) == 0 {
		return nil
	}

	existingBytes, err := io.ReadAll(primF)
	if err != nil {
		return err
	}
	existingText := DecodeUTF8Replace(existingBytes)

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
	var readyFiles []string
	var batchErrors error
	for _, path := range batchFiles {
		records, err := readSpoolBatch(path)
		if err != nil {
			batchErrors = errors.Join(batchErrors, err)
			continue
		}
		for _, record := range records {
			id := record.id
			if id != "" {
				if seenIDs[id] {
					continue
				}
				seenIDs[id] = true
			}
			toWrite.WriteString(record.line)
			toWrite.WriteByte('\n')
		}
		readyFiles = append(readyFiles, path)
	}

	if len(readyFiles) == 0 {
		return batchErrors
	}
	if toWrite.Len() > 0 {
		if err := appendStatsBatch(primF, toWrite.String()); err != nil {
			return errors.Join(batchErrors, err)
		}
	} else if err := primF.Sync(); err != nil {
		return errors.Join(batchErrors, err)
	}

	for _, path := range readyFiles {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			batchErrors = errors.Join(batchErrors, err)
		}
	}
	return batchErrors
}

func readStatsBytes(path string) ([]byte, error) {
	f, err := openRegularFile(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

type spoolRecord struct {
	line string
	id   string
}

func readSpoolBatch(path string) ([]spoolRecord, error) {
	raw, err := readStatsBytes(path)
	if err != nil {
		return nil, err
	}
	var records []spoolRecord
	for i, line := range splitLinesLikePython(string(raw)) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry RawEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, fmt.Errorf(data.Tr("ungültiger Spool-Eintrag in %s, Zeile %d: %w", "invalid spool entry in %s, line %d: %w"), path, i+1, err)
		}
		records = append(records, spoolRecord{line: line, id: entry.SpoolID})
	}
	return records, nil
}

func appendStatsBatch(file *os.File, payload string) error {
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if offset > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], offset-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			payload = "\n" + payload
		}
	}
	if _, err = file.WriteString(payload); err == nil {
		err = file.Sync()
	}
	if err != nil {
		// Keep the spool batch and undo any partial append before the next retry.
		if rollbackErr := file.Truncate(offset); rollbackErr != nil {
			return errors.Join(err, rollbackErr)
		}
		return errors.Join(err, file.Sync())
	}
	return nil
}

// DrainSpool merges any sandbox spool entries back into the primary stats JSONL files.
func DrainSpool() error {
	var drainErrors error
	for _, cand := range CandidateSpoolDirs() {
		if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
			continue
		}
		dirEntries, err := os.ReadDir(cand.Dir)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				drainErrors = errors.Join(drainErrors, err)
			}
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

		lockF, err := openRegularFile(filepath.Join(cand.Dir, ".lock"), os.O_CREATE|os.O_RDWR)
		if err != nil {
			drainErrors = errors.Join(drainErrors, err)
			continue
		}
		func() {
			defer lockF.Close()
			if err := syscall.Flock(int(lockF.Fd()), syscall.LOCK_EX); err != nil {
				drainErrors = errors.Join(drainErrors, err)
				return
			}
			defer func() { _ = syscall.Flock(int(lockF.Fd()), syscall.LOCK_UN) }()
			for _, prov := range AllReadableStatsProviders {
				if err := drainProviderInLockedDir(cand.Dir, prov); err != nil {
					drainErrors = errors.Join(drainErrors, fmt.Errorf("%s: %w", prov, err))
				}
			}
		}()
	}
	return drainErrors
}

// LoadStatsFile parses one JSONL file into RawEntry slices.
func LoadStatsFile(path, sourceProvider string) []RawEntry {
	raw, err := readStatsBytes(path)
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
		// Older local records copied the estimated payload into API usage.
		if entry.IsLocal || sourceProvider == "local" {
			entry.PromptTokens, entry.CompletionTokens = 0, 0
		}
		entries = append(entries, entry)
	}
	return entries
}

// readStatsSnapshot keeps existing spool locks held across both reads so a
// drain cannot move entries between the spool and primary reads.
func readStatsSnapshot(load func(string, string) []RawEntry) (primary, spooled []RawEntry) {
	for _, cand := range CandidateSpoolDirs() {
		if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
			continue
		}
		if lock, err := openRegularFile(filepath.Join(cand.Dir, ".lock"), os.O_RDONLY); err == nil {
			if syscall.Flock(int(lock.Fd()), syscall.LOCK_SH) == nil {
				defer lock.Close()
			} else {
				_ = lock.Close()
			}
		}

		// List only after locking. A drain can rename an active spool file.
		dirEntries, err := os.ReadDir(cand.Dir)
		if err != nil {
			continue
		}
		for _, prov := range AllReadableStatsProviders {
			active := prov + ".jsonl"
			drainPref := prov + ".draining."
			for _, entry := range dirEntries {
				name := entry.Name()
				if name == active || strings.HasPrefix(name, drainPref) {
					spooled = append(spooled, load(filepath.Join(cand.Dir, name), prov)...)
				}
			}
		}
	}

	// Read primary last so entries from newly created spool directories are
	// still visible if a drain has already moved them.
	for _, prov := range AllReadableStatsProviders {
		primary = append(primary, load(StatsPathFor(prov), prov)...)
	}
	return primary, spooled
}

// LoadAllStatsWithMeta loads primary and undrained spool entries, deduplicating by spool_id.
func LoadAllStatsWithMeta(drain bool) ([]RawEntry, data.SpoolInfo) {
	if drain {
		_ = DrainSpool()
	}
	primary, spooled := readStatsSnapshot(LoadStatsFile)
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

	byProv := map[string]int{"openai": 0, "openrouter": 0, "local": 0}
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
		} else if e.provider == "deepseek" {
			byProv["deepseek"]++
		}
	}

	timestamps := make(map[string]time.Time)
	for _, entry := range merged {
		if _, ok := timestamps[entry.TS]; !ok {
			timestamps[entry.TS], _ = time.Parse(time.RFC3339, entry.TS)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool {
		return timestamps[merged[i].TS].Before(timestamps[merged[j].TS])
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
	switch strings.ToLower(getEnvTrim("CTX_FILTER_STATS")) {
	case "0", "false", "off", "no":
		return
	}
	raw := int64(res.RawTokens) + int64(maxInt(0, prestripSavedTokens))
	filtered := int64(res.FilteredTokens)
	if res.Provider == "local" {
		res.PromptTokens, res.CompletionTokens = 0, 0
	}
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
		RawIncludesPrestrip: prestripSavedTokens > 0,
		IsLocal:             res.Provider == "local",
		CmdSlug:             res.CmdSlug,
		Queried:             res.Queried,
		PrestripApplied:     res.PrestripApplied,
	}

	if appendPrimaryStats(res.Provider, entry) {
		_ = DrainSpool()
		return
	}
	ok, err := appendSpoolStats(res.Provider, entry)
	if !ok && err != nil && stderr != nil && !isPermissionError(err) {
		fmt.Fprintf(stderr, data.Tr("[ctx] Konnte Statistik nicht schreiben: %v\n", "[ctx] Failed to write stats: %v\n"), err)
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
		Provider:       "local",
		Backend:        "ctx (local)",
		Tier:           tier,
		CmdSlug:        cmdSlug,
		ElapsedS:       elapsedS,
		RawTokens:      rawTok,
		FilteredTokens: filtTok,
		CostUSD:        0.0,
	}, 0, cwdOverride, stderr)
}

// BuildStatsSnapshot builds the full schema_version=1 Snapshot matching data.Snapshot.
func BuildStatsSnapshot(ctx context.Context, withBalance, includePassDirect bool, limit int) data.Snapshot {
	return buildStatsSnapshot(ctx, withBalance, includePassDirect, limit, envFlagTrue("CTX_FILTER_LOCAL_ONLY"))
}

func buildStatsSnapshot(ctx context.Context, withBalance, includePassDirect bool, limit int, localOnly bool) data.Snapshot {
	entries, spoolMeta := LoadAllStatsWithMeta(false)
	nowUTC := time.Now().UTC()
	nowLocal := time.Now()
	today := nowLocal.Format("2006-01-02")
	cutoff7d := nowLocal.AddDate(0, 0, -6).Format("2006-01-02")

	envBackend := strings.ToLower(getEnvTrim("CTX_FILTER_BACKEND"))
	defaultBackend := DefaultBackend
	switch envBackend {
	case "openrouter", "or":
		defaultBackend = "openrouter"
	case "openai", "flex", "openai-flex", "luna", "openai-std":
		defaultBackend = "openai"
	}
	if localOnly {
		defaultBackend = "local"
	}
	fallbackEnabled := !localOnly && getEnvTrim("CTX_FILTER_FALLBACK") == "1"

	byProv := map[string][]RawEntry{"openai": nil, "openrouter": nil, "deepseek": nil, "local": nil}
	todayEntries := make([]RawEntry, 0)
	todayByProv := map[string][]RawEntry{"openai": nil, "openrouter": nil, "deepseek": nil, "local": nil}
	last7dEntries := make([]RawEntry, 0)
	last7dByProv := map[string][]RawEntry{"openai": nil, "openrouter": nil, "deepseek": nil, "local": nil}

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
	totalsOR := AggregateEntries(byProv["openrouter"])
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
		case "openrouter":
			mb.OpenRouter++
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
		todayCalls, oaCnt, orCnt, dsCnt, locCnt := 0, 0, 0, 0, 0
		for _, e := range bucket {
			if e.Date == today {
				todayCalls++
			}
			switch e.provider {
			case "openai":
				oaCnt++
			case "openrouter":
				orCnt++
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
			NetDirect:   roundTo(agg.NetDirect, 6),
			Net5x:       roundTo(agg.Net5x, 6),
			OpenAI:      oaCnt,
			OpenRouter:  orCnt,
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
	orCD := GetQuotaCooldown("openrouter")
	var balPtr *data.Balance
	if withBalance && !localOnly {
		bal := FetchOpenRouterBalanceDetailed(ctx, 4*time.Second)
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

	return data.Snapshot{
		SchemaVersion:     1,
		GeneratedAt:       nowUTC.Format("2006-01-02T15:04:05Z"),
		GeneratedLocal:    nowLocal.Format("15:04:05"),
		Date:              today,
		FrontierPricePerM: targetInputPricePerM(),
		SavingsEstimated:  true,
		DefaultBackend:    defaultBackend,
		FallbackEnabled:   fallbackEnabled,
		Badges: data.Badges{
			OpenAI:      OpenAIBadgeLabel(),
			OpenAIModel: ResolveOpenAIModel(),
			OpenRouter:  OpenRouterBadgeLabel(),
			Local:       "0-API",
		},
		Totals: data.TotalsSection{
			All:        totalsAll,
			OpenAI:     totalsOA,
			OpenRouter: totalsOR,
			DeepSeek:   totalsDS,
			Local:      totalsLoc,
		},
		Today: data.TodaySection{
			Date:       today,
			All:        todayAll,
			OpenAI:     AggregateEntries(todayByProv["openai"]),
			OpenRouter: AggregateEntries(todayByProv["openrouter"]),
			DeepSeek:   AggregateEntries(todayByProv["deepseek"]),
			Local:      AggregateEntries(todayByProv["local"]),
		},
		Last7d: data.TotalsSection{
			All:        AggregateEntries(last7dEntries),
			OpenAI:     AggregateEntries(last7dByProv["openai"]),
			OpenRouter: AggregateEntries(last7dByProv["openrouter"]),
			DeepSeek:   AggregateEntries(last7dByProv["deepseek"]),
			Local:      AggregateEntries(last7dByProv["local"]),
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
				KeyOK:          !localOnly && GetAPIKey("OPENAI_API_KEY") != "",
				Cooldown:       ToDataCooldown("openai", oaCD),
				FrontierDirect: totalsOA.FrontierDirect,
				Frontier5x:     totalsOA.Frontier5x,
			},
			OpenRouter: data.ProviderStatus{
				KeyOK:          !localOnly && GetAPIKey("OPENROUTER_API_KEY") != "",
				Cooldown:       ToDataCooldown("openrouter", orCD),
				Balance:        balPtr,
				FrontierDirect: totalsOR.FrontierDirect,
				Frontier5x:     totalsOR.Frontier5x,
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
	err := DrainSpool()
	_, afterMeta := LoadAllStatsWithMeta(false)
	after := afterMeta.Pending
	drained := maxInt(0, before-after)
	ok := after == 0 && err == nil
	var errPtr *string
	if err != nil {
		errPtr = strPtr(err.Error())
	} else if !ok {
		errPtr = strPtr(data.Tr("Spool-Drain unvollständig", "Spool drain incomplete"))
	}
	return data.DrainResult{
		OK:           ok,
		Drained:      drained,
		SpoolPending: after,
		Error:        errPtr,
	}
}

// ClearCooldownReport clears quota cooldowns for target ("openai", "openrouter", "all").
func ClearCooldownReport(target string) (data.ClearCooldownResult, int) {
	t := strings.TrimSpace(strings.ToLower(target))
	if t == "" {
		t = "all"
	}
	if t != "openai" && t != "openrouter" && t != "deepseek" && t != "all" {
		return data.ClearCooldownResult{
			OK:    false,
			Error: strPtr(data.Tr("Ungültiger Provider für --clear-cooldown (erlaubt: openai, openrouter, all)", "Invalid provider for --clear-cooldown (allowed: openai, openrouter, all)")),
		}, 1
	}
	targets := []string{t}
	if t == "all" {
		targets = []string{"openai", "openrouter", "deepseek"}
	}
	var failures error
	for _, prov := range targets {
		failures = errors.Join(failures, ClearQuotaCooldown(prov))
	}
	if failures != nil {
		return data.ClearCooldownResult{OK: false, Error: strPtr(failures.Error())}, 1
	}
	return data.ClearCooldownResult{
		OK:      true,
		Cleared: t,
		Cooldowns: map[string]*data.Cooldown{
			"openai":     ToDataCooldown("openai", GetQuotaCooldown("openai")),
			"openrouter": ToDataCooldown("openrouter", GetQuotaCooldown("openrouter")),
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
	if target == "openrouter" || target == "all" {
		targets = append(targets, resetTarget{"OpenRouter", "openrouter", StatsPathFor("openrouter")})
	}
	if target == "deepseek" || target == "all" {
		targets = append(targets, resetTarget{"DeepSeek", "deepseek", StatsPathFor("deepseek")})
	}
	if target == "local" || target == "all" {
		targets = append(targets, resetTarget{data.Tr("Lokal", "Local"), "local", StatsPathFor("local")})
	}
	if len(targets) == 0 {
		fmt.Fprintln(stderr, "Usage: ctx stats --reset [openai|openrouter|deepseek|local|all]")
		return 1
	}

	removed := false
	hadErr := false
	for _, rt := range targets {
		remove := func(path, kind string, checkOwner bool) {
			if err := removeStateFile(path, checkOwner); err == nil {
				fmt.Fprintf(stdout, data.Tr("%s-%s zurückgesetzt (%s gelöscht).\n", "%s %s reset (%s deleted).\n"), rt.label, kind, path)
				removed = true
			} else if !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintf(stderr, "[ctx] Cannot reset %s: %v\n", path, err)
				hadErr = true
			}
		}
		remove(rt.path, data.Tr("Statistik", "stats"), false)
		for _, cand := range CandidateSpoolDirs() {
			if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
				if _, err := os.Lstat(cand.Dir); !errors.Is(err, os.ErrNotExist) {
					fmt.Fprintf(stderr, "[ctx] Cannot access spool directory: %s\n", cand.Dir)
					hadErr = true
				}
				continue
			}
			dirEntries, err := os.ReadDir(cand.Dir)
			if err != nil {
				fmt.Fprintf(stderr, "[ctx] %v\n", err)
				hadErr = true
				continue
			}
			for _, de := range dirEntries {
				n := de.Name()
				if n == rt.prov+".jsonl" || strings.HasPrefix(n, rt.prov+".draining.") {
					remove(filepath.Join(cand.Dir, n), "Spool", cand.IsTmp)
				}
			}
		}
	}
	if !removed && !hadErr {
		fmt.Fprintln(stdout, data.Tr("Keine passende Statistik-Datei vorhanden.", "No matching stats file found."))
	}
	if hadErr {
		return 1
	}
	return 0
}

// FormatFooter shows per-call estimates only. Session totals belong in stats.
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
	return fmt.Sprintf(
		data.Tr(
			"[ctx: %s/%s (%s) | %.1fs | Schätzung · Roh: %s → Filter: %s Tok%s | Gespart: %s Tok (%.1f%%) | Kosten: $%.4f]",
			"[ctx: %s/%s (%s) | %.1fs | Estimate · Raw: %s → Filtered: %s tok%s | Saved: %s tok (%.1f%%) | Cost: $%.4f]",
		),
		res.Provider, res.Backend, tier, res.ElapsedS,
		formatCommaInt64(effRaw), formatCommaInt64(filtered), prestripNote,
		formatSignedCommaInt64(saved), pct, res.CostUSD,
	)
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
		return ansiColor(useColor, fmt.Sprintf(data.Tr("● Quota-Cooldown (noch %s)", "● Quota cooldown (%s left)"), FormatCooldownRemaining(cd.RemainingS)), "1", "33")
	}
	if keyOK {
		return ansiColor(useColor, data.Tr("● Key aktiv", "● Key active"), "1", "92")
	}
	return ansiColor(useColor, data.Tr("● Key fehlt", "● Key missing"), "1", "31")
}

func cleanSingleLine(s string) string {
	if !strings.ContainsAny(s, "\r\n\t") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return s
}

func padRightDisplay(s string, width int) string {
	s = cleanSingleLine(s)
	w := runewidth.StringWidth(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func padLeftDisplay(s string, width int) string {
	s = cleanSingleLine(s)
	w := runewidth.StringWidth(s)
	if w >= width {
		return s
	}
	return strings.Repeat(" ", width-w) + s
}

func truncDisplay(s string, maxCols int) string {
	s = cleanSingleLine(s)
	if maxCols <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	return runewidth.Truncate(s, maxCols, "…")
}

func formatOpenRouterBalanceText(c func(string, ...string) string, bal *data.Balance) string {
	if bal == nil || !bal.OK {
		return c(data.Tr("· Balance nicht abgerufen", "· Balance unavailable"), "90")
	}
	fetched := ""
	if bal.FetchedAt != nil {
		fetched = *bal.FetchedAt
	}
	switch bal.Mode {
	case "credits":
		tot := "0.00"
		if bal.Total != nil {
			tot = *bal.Total
		}
		lim := "0.00"
		if bal.Limit != nil {
			lim = *bal.Limit
		}
		usd := "0.00"
		if bal.Usage != nil {
			usd = *bal.Usage
		}
		return fmt.Sprintf("· Credits: %s %s",
			c("$"+tot+" USD", "1", "96"),
			c(fmt.Sprintf(data.Tr("(Stand %s · Gesamt: $%s · Used: $%s)", "(As of %s · Total: $%s · Used: $%s)"), fetched, lim, usd), "90"))
	case "key_limit":
		tot := "0.00"
		if bal.Total != nil {
			tot = *bal.Total
		}
		lim := "0.00"
		if bal.Limit != nil {
			lim = *bal.Limit
		}
		day := "0.00"
		if bal.UsageDaily != nil {
			day = *bal.UsageDaily
		}
		used := "0.00"
		if bal.Usage != nil {
			used = *bal.Usage
		}
		return fmt.Sprintf("· Key-Limit: %s %s",
			c("$"+tot+" USD", "1", "96"),
			c(fmt.Sprintf(data.Tr("(Stand %s · Limit: $%s · Heute: $%s · Ges.: $%s)", "(As of %s · Limit: $%s · Today: $%s · Total: $%s)"), fetched, lim, day, used), "90"))
	default:
		day := "0.00"
		if bal.UsageDaily != nil {
			day = *bal.UsageDaily
		}
		used := "0.00"
		if bal.Usage != nil {
			used = *bal.Usage
		}
		return fmt.Sprintf("· Usage: %s %s",
			c(data.Tr("$"+day+" heute / $"+used+" ges.", "$"+day+" today / $"+used+" total"), "1", "96"),
			c(fmt.Sprintf(data.Tr("(Stand %s · kein Key-Limit)", "(As of %s · no key limit)"), fetched), "90"))
	}
}

// RenderStats renders the plain/ANSI text statistics table for `ctx stats` and non-TTY `watch`.
func RenderStats(useColor bool, balance *data.Balance, includePassDirect bool) string {
	return renderStats(useColor, balance, includePassDirect, envFlagTrue("CTX_FILTER_LOCAL_ONLY"))
}

func renderStats(useColor bool, balance *data.Balance, includePassDirect, localOnly bool) string {
	c := func(text string, codes ...string) string {
		return ansiColor(useColor, text, codes...)
	}

	entries, _ := LoadAllStatsWithMeta(false)
	oaCD := GetQuotaCooldown("openai")
	orCD := GetQuotaCooldown("openrouter")
	if len(entries) == 0 {
		msg := data.Tr("Noch keine Vorfilter-Aufrufe (OpenAI / OpenRouter / Lokal) protokolliert.", "No pre-filter calls (OpenAI / OpenRouter / Local) logged yet.")
		var lines []string
		lines = append(lines, msg)
		if oaCD != nil {
			lines = append(lines, "OpenAI API: "+providerStatusBadge(useColor, true, oaCD))
		}
		if orCD != nil {
			lines = append(lines, "OpenRouter API: "+providerStatusBadge(useColor, true, orCD))
		}
		return strings.Join(lines, "\n")
	}

	var out []string
	today := time.Now().Format("2006-01-02")
	var todayEntries, oaEntries, orEntries, locEntries []RawEntry
	var oaToday, orToday, locToday []RawEntry
	byMode := make(map[string]int)
	byWS := make(map[string]int)
	byModeOA := make(map[string]int)
	byModeOR := make(map[string]int)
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
		case "openrouter":
			orEntries = append(orEntries, e)
			byModeOR[m]++
			if e.Date == today {
				orToday = append(orToday, e)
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

	orBadge := c("OpenRouter: "+OpenRouterBadgeLabel(), "1", "33")
	oaBadge := c("OpenAI: "+OpenAIBadgeLabel(), "1", "96")
	locBadge := c(data.Tr("Lokal: 0-API", "Local: 0-API"), "1", "90")

	section := func(title string, ruleW int) {
		out = append(out, "\n"+c(title, "1", "36"))
		out = append(out, c(strings.Repeat("─", maxInt(124, ruleW)), "90"))
	}
	makeSep := func(widths []int) string {
		segs := make([]string, len(widths))
		for i, w := range widths {
			segs[i] = strings.Repeat("─", w)
		}
		return c("  "+strings.Join(segs, "─┼─"), "90")
	}
	tableWidth := func(widths []int) int {
		if len(widths) == 0 {
			return 0
		}
		total := 2 + (len(widths)-1)*3
		for _, w := range widths {
			total += w
		}
		return total
	}

	out = append(out, fmt.Sprintf("%s  [%s · %s · %s]", c(data.Tr("━━ ctx-filter Statistik (OpenAI + OpenRouter + Lokal) ━━", "━━ ctx-filter Statistics (OpenAI + OpenRouter + Local) ━━"), "1", "96"), oaBadge, orBadge, locBadge))
	out = append(out, fmt.Sprintf(data.Tr(
		"Schätzung für einen Modellaufruf mit vollständiger Ausgabe zu $%g/1M Tokens. Netto ≈ vermiedene Eingabekosten minus Filterkosten.",
		"Estimate for one turn with full output at $%g/1M tokens. Net ≈ avoided input cost minus filter cost.",
	), targetInputPricePerM()))

	oaModel := ResolveOpenAIModel()
	orModel := ShortOpenRouterModelLabel(ResolveOpenRouterModel())
	if strings.TrimSpace(orModel) == "" {
		orModel = "—"
	}

	type compRowData struct {
		backend   string
		model     string
		callsStr  string
		rfStr     string
		savedStr  string
		avgStr    string
		dailyStr  string
		totalStr  string
		netStr    string
		colorCode string
		bold      bool
		savedNeg  bool
		netNeg    bool
	}
	buildCompRow := func(backend, model string, sub []RawEntry, colorCode string, bold bool) compRowData {
		agg := AggregateEntries(sub)
		var subToday []RawEntry
		for _, e := range sub {
			if e.Date == today {
				subToday = append(subToday, e)
			}
		}
		tAgg := AggregateEntries(subToday)
		return compRowData{
			backend:   backend,
			model:     model,
			callsStr:  fmt.Sprintf("%d (%d)", agg.Calls, tAgg.Calls),
			rfStr:     fmt.Sprintf("%s → %s", formatCommaInt64(agg.RawSum), formatCommaInt64(agg.FilteredSum)),
			savedStr:  fmt.Sprintf("%s (%.1f%%)", formatSignedCommaInt64(agg.SavedDirect), agg.PctDirect),
			avgStr:    fmt.Sprintf("%.1fs", agg.AvgElapsedS),
			dailyStr:  fmt.Sprintf("$%.4f", tAgg.CostSum),
			totalStr:  fmt.Sprintf("$%.4f", agg.CostSum),
			netStr:    fmt.Sprintf("$%+.4f", agg.NetDirect),
			colorCode: colorCode,
			bold:      bold,
			savedNeg:  agg.SavedDirect < 0,
			netNeg:    agg.NetDirect < 0,
		}
	}

	compRows := []compRowData{
		buildCompRow("openai", oaModel, oaEntries, "96", false),
		buildCompRow("openrouter", orModel, orEntries, "33", false),
		buildCompRow("local", "prestrip/map", locEntries, "90", false),
		buildCompRow(data.Tr("GESAMT", "TOTAL"), "", entries, "97", true),
	}

	hdrBackend := "Backend"
	hdrModel := data.Tr("Modell", "Model")
	hdrCalls := data.Tr("Calls (Heu)", "Calls (Tod)")
	hdrRF := data.Tr("Roh → Filter", "Raw → Filtered")
	hdrSaved := data.Tr("Gespart", "Saved")
	hdrAvg := data.Tr("Ø Zeit", "Avg Time")
	hdrToday := data.Tr("Heute $", "Today $")
	hdrTotal := data.Tr("Gesamt $", "Total $")
	hdrNet := data.Tr("≈ Netto", "≈ Net")

	w1 := []int{
		maxInt(10, runewidth.StringWidth(hdrBackend)),
		maxInt(12, runewidth.StringWidth(hdrModel)),
		maxInt(11, runewidth.StringWidth(hdrCalls)),
		maxInt(19, runewidth.StringWidth(hdrRF)),
		maxInt(19, runewidth.StringWidth(hdrSaved)),
		maxInt(6, runewidth.StringWidth(hdrAvg)),
		maxInt(8, runewidth.StringWidth(hdrToday)),
		maxInt(8, runewidth.StringWidth(hdrTotal)),
		maxInt(10, runewidth.StringWidth(hdrNet)),
	}
	for _, r := range compRows {
		w1[0] = maxInt(w1[0], runewidth.StringWidth(r.backend))
		w1[1] = maxInt(w1[1], runewidth.StringWidth(r.model))
		w1[2] = maxInt(w1[2], runewidth.StringWidth(r.callsStr))
		w1[3] = maxInt(w1[3], runewidth.StringWidth(r.rfStr))
		w1[4] = maxInt(w1[4], runewidth.StringWidth(r.savedStr))
		w1[5] = maxInt(w1[5], runewidth.StringWidth(r.avgStr))
		w1[6] = maxInt(w1[6], runewidth.StringWidth(r.dailyStr))
		w1[7] = maxInt(w1[7], runewidth.StringWidth(r.totalStr))
		w1[8] = maxInt(w1[8], runewidth.StringWidth(r.netStr))
	}

	section(data.Tr("1. Backend-Vergleich", "1. Backend Comparison"), tableWidth(w1))
	hdr := fmt.Sprintf("  %s │ %s │ %s │ %s │ %s │ %s │ %s │ %s │ %s",
		padRightDisplay(hdrBackend, w1[0]),
		padRightDisplay(hdrModel, w1[1]),
		padLeftDisplay(hdrCalls, w1[2]),
		padLeftDisplay(hdrRF, w1[3]),
		padLeftDisplay(hdrSaved, w1[4]),
		padLeftDisplay(hdrAvg, w1[5]),
		padLeftDisplay(hdrToday, w1[6]),
		padLeftDisplay(hdrTotal, w1[7]),
		padLeftDisplay(hdrNet, w1[8]),
	)
	out = append(out, c(hdr, "2"))
	sepRow := makeSep(w1)
	out = append(out, sepRow)

	pipe := c("│", "90")
	renderCompRow := func(r compRowData) string {
		lblText := padRightDisplay(r.backend, w1[0])
		mdlText := padRightDisplay(r.model, w1[1])
		lblCol := c(lblText, r.colorCode)
		netCode := "92"
		if r.netNeg {
			netCode = "31"
		}
		netCol := c(padLeftDisplay(r.netStr, w1[8]), netCode)
		if r.bold {
			lblCol = c(lblText, "1", r.colorCode)
			netCol = c(padLeftDisplay(r.netStr, w1[8]), "1", netCode)
		}
		savCode := "92"
		if r.savedNeg {
			savCode = "31"
		}
		savCol := c(padLeftDisplay(r.savedStr, w1[4]), savCode)
		return fmt.Sprintf("  %s %s %s %s %s %s %s %s %s %s %s %s %s %s %s %s %s",
			lblCol, pipe, mdlText, pipe,
			padLeftDisplay(r.callsStr, w1[2]), pipe,
			padLeftDisplay(r.rfStr, w1[3]), pipe,
			savCol, pipe,
			padLeftDisplay(r.avgStr, w1[5]), pipe,
			padLeftDisplay(r.dailyStr, w1[6]), pipe,
			padLeftDisplay(r.totalStr, w1[7]), pipe,
			netCol)
	}

	out = append(out, renderCompRow(compRows[0]))
	out = append(out, renderCompRow(compRows[1]))
	out = append(out, renderCompRow(compRows[2]))
	out = append(out, sepRow)
	out = append(out, renderCompRow(compRows[3]))

	type todayRowData struct {
		backend   string
		model     string
		callsStr  string
		savStr    string
		outStr    string
		grossStr  string
		costStr   string
		netStr    string
		colorCode string
		bold      bool
		savedNeg  bool
		netNeg    bool
	}
	buildTodayRow := func(backend, model string, sub []RawEntry, colorCode string, bold bool) todayRowData {
		agg := AggregateEntries(sub)
		return todayRowData{
			backend:   backend,
			model:     model,
			callsStr:  fmt.Sprintf("%d", agg.Calls),
			savStr:    fmt.Sprintf("%s (%.1f%%)", formatSignedCommaInt64(agg.SavedDirect), agg.PctDirect),
			outStr:    formatCommaInt64(agg.FilteredSum),
			grossStr:  fmt.Sprintf("$%.4f", agg.FrontierDirect),
			costStr:   fmt.Sprintf("$%.4f", agg.CostSum),
			netStr:    fmt.Sprintf("$%+.4f", agg.NetDirect),
			colorCode: colorCode,
			bold:      bold,
			savedNeg:  agg.SavedDirect < 0,
			netNeg:    agg.NetDirect < 0,
		}
	}

	todayRows := []todayRowData{
		buildTodayRow("openai", oaModel, oaToday, "96", false),
		buildTodayRow("openrouter", orModel, orToday, "33", false),
		buildTodayRow("local", "prestrip/map", locToday, "90", false),
		buildTodayRow(data.Tr("GESAMT (Heute)", "TOTAL (Today)"), "", todayEntries, "97", true),
	}

	w2 := []int{15, 12, 5, 18, 14, 11, 8, 10}
	for _, r := range todayRows {
		w2[0] = maxInt(w2[0], runewidth.StringWidth(r.backend))
		w2[1] = maxInt(w2[1], runewidth.StringWidth(r.model))
		w2[2] = maxInt(w2[2], runewidth.StringWidth(r.callsStr))
		w2[3] = maxInt(w2[3], runewidth.StringWidth(r.savStr))
		w2[4] = maxInt(w2[4], runewidth.StringWidth(r.outStr))
		w2[5] = maxInt(w2[5], runewidth.StringWidth(r.grossStr))
		w2[6] = maxInt(w2[6], runewidth.StringWidth(r.costStr))
		w2[7] = maxInt(w2[7], runewidth.StringWidth(r.netStr))
	}

	section(data.Tr("2. Tagesbilanz & Kontext (OpenAI + OpenRouter + Lokal)", "2. Daily Summary & Context (OpenAI + OpenRouter + Local)"), tableWidth(w2))
	tHdr := fmt.Sprintf("  %s │ %s │ %s │ %s │ %s │ %s │ %s │ %s",
		padRightDisplay(data.Tr("Heute / Backend", "Today / Backend"), w2[0]),
		padRightDisplay(data.Tr("Modell", "Model"), w2[1]),
		padLeftDisplay("Calls", w2[2]),
		padLeftDisplay(data.Tr("Gespart (direkt)", "Saved (direct)"), w2[3]),
		padLeftDisplay(data.Tr("Filter-Tokens", "Filtered tok"), w2[4]),
		padLeftDisplay(data.Tr("≈ Brutto", "≈ Gross"), w2[5]),
		padLeftDisplay(data.Tr("Heute $", "Today $"), w2[6]),
		padLeftDisplay(data.Tr("≈ Netto", "≈ Net"), w2[7]),
	)
	out = append(out, c(tHdr, "2"))
	tSep := makeSep(w2)
	out = append(out, tSep)

	renderTodayRow := func(r todayRowData) string {
		lblText := padRightDisplay(r.backend, w2[0])
		mdlText := padRightDisplay(r.model, w2[1])
		lblCol := c(lblText, r.colorCode)
		netCode := "92"
		if r.netNeg {
			netCode = "31"
		}
		netCol := c(padLeftDisplay(r.netStr, w2[7]), netCode)
		if r.bold {
			lblCol = c(lblText, "1", r.colorCode)
			netCol = c(padLeftDisplay(r.netStr, w2[7]), "1", netCode)
		}
		savCode := "92"
		if r.savedNeg {
			savCode = "31"
		}
		savCol := c(padLeftDisplay(r.savStr, w2[3]), savCode)
		return fmt.Sprintf("  %s %s %s %s %s %s %s %s %s %s %s %s %s %s %s",
			lblCol, pipe, mdlText, pipe,
			padLeftDisplay(r.callsStr, w2[2]), pipe,
			savCol, pipe,
			padLeftDisplay(r.outStr, w2[4]), pipe,
			padLeftDisplay(r.grossStr, w2[5]), pipe,
			padLeftDisplay(r.costStr, w2[6]), pipe,
			netCol)
	}

	out = append(out, renderTodayRow(todayRows[0]))
	out = append(out, renderTodayRow(todayRows[1]))
	out = append(out, renderTodayRow(todayRows[2]))
	out = append(out, tSep)
	out = append(out, renderTodayRow(todayRows[3]))

	oaTot := AggregateEntries(oaEntries)
	orTot := AggregateEntries(orEntries)
	locTot := AggregateEntries(locEntries)
	oaKeyOK := !localOnly && GetAPIKey("OPENAI_API_KEY") != ""
	orKeyOK := !localOnly && GetAPIKey("OPENROUTER_API_KEY") != ""

	oaInfo := fmt.Sprintf(data.Tr("%s %s · Brutto ≈ $%.4f", "%s %s · Gross ≈ $%.4f"),
		providerStatusBadge(useColor, oaKeyOK, oaCD),
		c(data.Tr("· Pay-as-you-go (kein Balance-Endpunkt)", "· Pay-as-you-go (no balance endpoint)"), "90"),
		oaTot.FrontierDirect,
	)

	orStatus := providerStatusBadge(useColor, orKeyOK, orCD)
	orInfo := fmt.Sprintf(data.Tr("%s %s · Brutto ≈ $%.4f", "%s %s · Gross ≈ $%.4f"),
		orStatus, formatOpenRouterBalanceText(c, balance),
		orTot.FrontierDirect,
	)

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
	locInfo := fmt.Sprintf(data.Tr("%s · map: %d · cache-hit: %d · pass-strip: %d · pass-direct: %d%s · Lokal-Calls: %s Tok · Prestrip vor API: +%s Tok (Heute: +%s)", "%s · map: %d · cache-hit: %d · pass-strip: %d · pass-direct: %d%s · Local calls: %s tok · Prestrip before API: +%s tok (Today: +%s)"),
		c(data.Tr("● Aktiv", "● Active"), "1", "92"), locMapN, locCacheN, locPSN, locPDN, legacyStr,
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
		modesParts = append(modesParts, fmt.Sprintf("%s: %d (%d/%d/%d)", mc.name, mc.count, byModeOA[mc.name], byModeOR[mc.name], byModeLoc[mc.name]))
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
	out = append(out, c(fmt.Sprintf("  %-16s │ %s", data.Tr("Kontext / Status", "Context / Status"), "Details"), "2"))
	out = append(out, c(fmt.Sprintf("  %s─┼─%s", strings.Repeat("─", 16), strings.Repeat("─", 103)), "90"))
	frontierSummary := fmt.Sprintf(data.Tr("Brutto ≈ $%.4f · Netto ≈ $%+.4f", "Gross ≈ $%.4f · Net ≈ $%+.4f"), totalAgg.FrontierDirect, totalAgg.NetDirect)
	for _, row := range [][2]string{
		{"OpenAI API", oaInfo},
		{"OpenRouter API", orInfo},
		{data.Tr("Lokal / Prestrip", "Local / Prestrip"), locInfo},
		{data.Tr("Frontier (Ges.)", "Frontier (Tot.)"), frontierSummary},
		{data.Tr("Modi (O/OR/L)", "Modes (O/OR/L)"), strings.Join(modesParts, " · ")},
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
	sec3Title := data.Tr("3. Letzte 10 Aufrufe (neueste oben)", "3. Last 10 Calls (newest first)")
	if includePassDirect {
		sec3Title = data.Tr("3. Letzte 10 Aufrufe (neueste oben · inkl. pass-direct)", "3. Last 10 Calls (newest first · incl. pass-direct)")
	} else if hiddenPD > 0 {
		sec3Title = fmt.Sprintf(data.Tr("3. Letzte 10 Aufrufe (neueste oben · ohne pass-direct; %s ausgeblendet)", "3. Last 10 Calls (newest first · excl. pass-direct; %s hidden)"), formatCommaInt64(int64(hiddenPD)))
	}
	startIdx := 0
	if len(recentPool) > 10 {
		startIdx = len(recentPool) - 10
	}

	type recentRowData struct {
		tsShort  string
		prov     string
		provCode string
		mode     string
		ws       string
		savTxt   string
		savedNeg bool
		durTxt   string
		tier     string
		costTxt  string
	}
	recentRows := make([]recentRowData, 0, len(recentPool)-startIdx)
	w3 := []int{14, 10, 7, 22, 13, 6, 11, 7}

	for i := len(recentPool) - 1; i >= startIdx; i-- {
		e := recentPool[i]
		tsShort := cleanSingleLine(e.TS)
		if len(tsShort) >= 19 && tsShort[10] == 'T' {
			tsShort = strings.Replace(tsShort[5:19], "T", " ", 1)
		}
		prov := cleanSingleLine(e.provider)
		if prov == "" {
			prov = "?"
		}
		provCode := "90"
		if prov == "openai" {
			provCode = "96"
		} else if prov == "openrouter" {
			provCode = "33"
		}
		modeStr := cleanSingleLine(e.Mode)
		ws := truncDisplay(ShortWorkspace(e.CWD), 32)
		saved := EntrySavedTokens(e)
		cost := EntryCostUSD(e)
		tier := truncDisplay(ResolveEntryTier(e), 18)
		savTxt := fmt.Sprintf("%s Tok", formatSignedCommaInt64(saved))
		durTxt := fmt.Sprintf("%.1fs", e.ElapsedS)
		costTxt := fmt.Sprintf("$%.4f", cost)

		r := recentRowData{
			tsShort:  tsShort,
			prov:     prov,
			provCode: provCode,
			mode:     modeStr,
			ws:       ws,
			savTxt:   savTxt,
			savedNeg: saved < 0,
			durTxt:   durTxt,
			tier:     tier,
			costTxt:  costTxt,
		}
		recentRows = append(recentRows, r)

		w3[0] = maxInt(w3[0], runewidth.StringWidth(r.tsShort))
		w3[1] = maxInt(w3[1], runewidth.StringWidth(r.prov))
		w3[2] = maxInt(w3[2], runewidth.StringWidth(r.mode))
		w3[3] = maxInt(w3[3], runewidth.StringWidth(r.ws))
		w3[4] = maxInt(w3[4], runewidth.StringWidth(r.savTxt))
		w3[5] = maxInt(w3[5], runewidth.StringWidth(r.durTxt))
		w3[6] = maxInt(w3[6], runewidth.StringWidth(r.tier))
		w3[7] = maxInt(w3[7], runewidth.StringWidth(r.costTxt))
	}

	section(sec3Title, tableWidth(w3))
	hdr2 := fmt.Sprintf("  %s │ %s │ %s │ %s │ %s │ %s │ %s │ %s",
		padRightDisplay(data.Tr("Zeit", "Time"), w3[0]),
		padRightDisplay("Backend", w3[1]),
		padRightDisplay(data.Tr("Modus", "Mode"), w3[2]),
		padRightDisplay("Workspace", w3[3]),
		padLeftDisplay(data.Tr("Gespart", "Saved"), w3[4]),
		padLeftDisplay(data.Tr("Dauer", "Dur."), w3[5]),
		padRightDisplay("Tier/Effort", w3[6]),
		padLeftDisplay("Cost", w3[7]),
	)
	out = append(out, c(hdr2, "2"))
	out = append(out, makeSep(w3))

	if len(recentPool) == 0 {
		out = append(out, c(data.Tr("  (keine gefilterten Aufrufe — --all bzw. Taste p zeigt pass-direct)", "  (no filtered calls — --all or press p to show pass-direct)"), "90"))
	}
	for _, r := range recentRows {
		provCol := c(padRightDisplay(r.prov, w3[1]), r.provCode)
		tierCol := padRightDisplay(r.tier, w3[6])
		if r.prov == "local" {
			if r.tier == "cache-hit" {
				tierCol = c(tierCol, "32")
			} else {
				tierCol = c(tierCol, "90")
			}
		} else if r.prov == "deepseek" {
			if r.tier == "Peak" {
				tierCol = c(tierCol, "33")
			} else {
				tierCol = c(tierCol, "32")
			}
		} else if r.prov == "openrouter" && r.tier != "-" {
			tierCol = c(tierCol, "36")
		} else if r.prov == "openai" && strings.HasPrefix(r.tier, "flex") {
			tierCol = c(tierCol, "32")
		} else if r.tier != "-" {
			tierCol = c(tierCol, "36")
		}
		savCode := "92"
		if r.savedNeg {
			savCode = "31"
		}
		savCol := c(padLeftDisplay(r.savTxt, w3[4]), savCode)
		modeCol := c(padRightDisplay(r.mode, w3[2]), "36")
		tsCol := c(padRightDisplay(r.tsShort, w3[0]), "90")
		out = append(out, fmt.Sprintf("  %s %s %s %s %s %s %s %s %s %s %s %s %s %s %s",
			tsCol, pipe,
			provCol, pipe,
			modeCol, pipe,
			padRightDisplay(r.ws, w3[3]), pipe,
			savCol, pipe,
			padLeftDisplay(r.durTxt, w3[5]), pipe,
			tierCol, pipe,
			padLeftDisplay(r.costTxt, w3[7])))
	}

	out = append(out, fmt.Sprintf("\n%s  %s  %s",
		c("Logs: ~/.local/state/ctx-filter/stats/{openai,openrouter,local}.jsonl", "90"),
		c(data.Tr("·  --all inkl. pass-direct", "·  --all incl. pass-direct"), "90"),
		c("·  ctx stats --reset [openai|openrouter|deepseek|local|all]", "90"),
	))
	return strings.Join(out, "\n")
}

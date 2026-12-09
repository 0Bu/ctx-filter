package filter

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ai-filter/internal/data"
)

const (
	AuditLargePayloadTokens int64 = 60_000
	AuditLowSavingsPct            = 20.0
	AuditSlowCallS                = 20.0
)

// AuditDayStat holds aggregated metrics for a single calendar date.
type AuditDayStat struct {
	Date                string  `json:"date"`
	Calls               int     `json:"calls"`
	CloudCalls          int     `json:"cloud_calls"`
	LocalCalls          int     `json:"local_calls"`
	PassDirectCalls     int     `json:"pass_direct_calls"`
	CacheHits           int     `json:"cache_hits"`
	PassStrip           int     `json:"pass_strip"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedTokens         int64   `json:"saved_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens"`
	CostUSD             float64 `json:"cost_usd"`
	AvgElapsedS         float64 `json:"avg_elapsed_s"`
	P90ElapsedS         float64 `json:"p90_elapsed_s"`
}

// AuditSlugStat holds aggregated cost/token/latency stats grouped by command slug or mode.
type AuditSlugStat struct {
	Key                 string  `json:"key"`
	Mode                string  `json:"mode"`
	CmdSlug             string  `json:"cmd_slug,omitempty"`
	Calls               int     `json:"calls"`
	CloudCalls          int     `json:"cloud_calls"`
	CacheHits           int     `json:"cache_hits"`
	PassStrip           int     `json:"pass_strip"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens"`
	CostUSD             float64 `json:"cost_usd"`
	AvgElapsedS         float64 `json:"avg_elapsed_s"`
	P90ElapsedS         float64 `json:"p90_elapsed_s"`
}

// AuditOutlier describes a single anomalous cloud call in the audit window.
type AuditOutlier struct {
	TS                 string  `json:"ts"`
	Workspace          string  `json:"workspace"`
	Provider           string  `json:"provider"`
	Backend            string  `json:"backend"`
	Tier               string  `json:"tier"`
	Mode               string  `json:"mode"`
	CmdSlug            string  `json:"cmd_slug,omitempty"`
	RawTokens          int64   `json:"raw_tokens"`
	PostPrestripTokens int64   `json:"post_prestrip_tokens"`
	FilteredTokens     int64   `json:"filtered_tokens"`
	SavedPct           float64 `json:"saved_pct"`
	ElapsedS           float64 `json:"elapsed_s"`
	CostUSD            float64 `json:"cost_usd"`
}

// AuditTeeFile describes an archived raw-log file in a candidate tee directory.
type AuditTeeFile struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   string `json:"mod_time"`
}

// AuditSummary holds rolled-up KPIs across a time window.
type AuditSummary struct {
	Calls               int     `json:"calls"`
	NonPassDirectCalls  int     `json:"non_pass_direct_calls"`
	CloudCalls          int     `json:"cloud_calls"`
	OpenAICalls         int     `json:"openai_calls"`
	DeepSeekCalls       int     `json:"deepseek_calls"`
	LocalCalls          int     `json:"local_calls"`
	PassDirectCalls     int     `json:"pass_direct_calls"`
	CacheHits           int     `json:"cache_hits"`
	PassStrip           int     `json:"pass_strip"`
	CacheHitPct         float64 `json:"cache_hit_pct"`
	PassStripPct        float64 `json:"pass_strip_pct"`
	RawTokens           int64   `json:"raw_tokens"`
	FilteredTokens      int64   `json:"filtered_tokens"`
	SavedTokens         int64   `json:"saved_tokens"`
	SavedPct            float64 `json:"saved_pct"`
	PrestripSavedTokens int64   `json:"prestrip_saved_tokens"`
	CostUSD             float64 `json:"cost_usd"`
	AvgElapsedS         float64 `json:"avg_elapsed_s"`
	P90ElapsedS         float64 `json:"p90_elapsed_s"`
	CloudAvgElapsedS    float64 `json:"cloud_avg_elapsed_s"`
	CloudP90ElapsedS    float64 `json:"cloud_p90_elapsed_s"`
	OpenAIAvgElapsedS   float64 `json:"openai_avg_elapsed_s"`
	OpenAIP90ElapsedS   float64 `json:"openai_p90_elapsed_s"`
}

// AuditAnomalies lists anomalies detected in the rolling 24h window.
type AuditAnomalies struct {
	LargePayloads     []AuditOutlier `json:"large_payloads"`
	LowSavings        []AuditOutlier `json:"low_savings"`
	SlowCalls         []AuditOutlier `json:"slow_calls"`
	DuplicateSuspects int            `json:"duplicate_suspects"`
}

// AuditReport is the read-only audit payload produced by `ai-filter stats --audit`.
type AuditReport struct {
	SchemaVersion   int                       `json:"schema_version"`
	GeneratedAt     string                    `json:"generated_at"`
	GeneratedLocal  string                    `json:"generated_local"`
	WindowDays      int                       `json:"window_days"`
	FromDate        string                    `json:"from_date"`
	ToDate          string                    `json:"to_date"`
	DefaultBackend  string                    `json:"default_backend"`
	OpenAIBadge     string                    `json:"openai_badge"`
	StatsReadable   bool                      `json:"stats_readable"`
	UnreadablePaths []string                  `json:"unreadable_paths"`
	Last24h         AuditSummary              `json:"last_24h"`
	WindowTotal     AuditSummary              `json:"window_total"`
	Daily           []AuditDayStat            `json:"daily"`
	TopByCost       []AuditSlugStat           `json:"top_by_cost"`
	Anomalies24h    AuditAnomalies            `json:"anomalies_24h"`
	AgentUsage      AgentUsageAudit           `json:"agent_usage"`
	TeeFiles        []AuditTeeFile            `json:"tee_files"`
	Spool           data.SpoolInfo            `json:"spool"`
	Cooldowns       map[string]*data.Cooldown `json:"cooldowns"`
}

func checkPrimaryStatsReadable() (bool, []string) {
	unreadable := make([]string, 0)
	for _, prov := range StatsProviders {
		p := StatsPathFor(prov)
		f, err := os.Open(p)
		if err != nil {
			if isPermissionError(err) {
				unreadable = append(unreadable, p)
			}
			continue
		}
		_ = f.Close()
	}
	return len(unreadable) == 0, unreadable
}

func percentileFloat64(vals []float64, q float64) float64 {
	if len(vals) == 0 {
		return 0.0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	idx := int(math.Ceil(q*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func postPrestripTokens(e RawEntry) int64 {
	if e.PromptTokens > 0 {
		return e.PromptTokens
	}
	if e.RawIncludesPrestrip && e.PrestripSavedTokens > 0 && e.RawTokens > e.PrestripSavedTokens {
		return e.RawTokens - e.PrestripSavedTokens
	}
	return e.RawTokens
}

func entryTierString(e RawEntry) string {
	if e.Tier != nil {
		return *e.Tier
	}
	return ""
}

func isCacheHitEntry(e RawEntry) bool {
	return e.provider == "local" && entryTierString(e) == "cache-hit"
}

func isPassStripEntry(e RawEntry) bool {
	if e.provider != "local" {
		return false
	}
	t := entryTierString(e)
	return t == "pass-strip" || t == "pass (strip)"
}

func isCloudEntry(e RawEntry) bool {
	return e.provider == "openai" || e.provider == "deepseek"
}

func summarizeAuditEntries(entries []RawEntry) AuditSummary {
	var s AuditSummary
	latAll := make([]float64, 0, len(entries))
	latCloud := make([]float64, 0, len(entries))
	latOpenAI := make([]float64, 0, len(entries))
	var sumAll, sumCloud, sumOpenAI float64

	for _, e := range entries {
		s.Calls++
		rawTok := EntryRawTokens(e)
		cost := EntryCostUSD(e)
		s.RawTokens += rawTok
		s.FilteredTokens += e.FilteredTokens
		s.PrestripSavedTokens += e.PrestripSavedTokens
		s.CostUSD += cost
		latAll = append(latAll, e.ElapsedS)
		sumAll += e.ElapsedS

		if IsPassDirectEntry(e) {
			s.PassDirectCalls++
		} else {
			s.NonPassDirectCalls++
		}
		if isCacheHitEntry(e) {
			s.CacheHits++
		}
		if isPassStripEntry(e) {
			s.PassStrip++
		}
		switch e.provider {
		case "openai":
			s.CloudCalls++
			s.OpenAICalls++
			latCloud = append(latCloud, e.ElapsedS)
			sumCloud += e.ElapsedS
			latOpenAI = append(latOpenAI, e.ElapsedS)
			sumOpenAI += e.ElapsedS
		case "deepseek":
			s.CloudCalls++
			s.DeepSeekCalls++
			latCloud = append(latCloud, e.ElapsedS)
			sumCloud += e.ElapsedS
		case "local":
			s.LocalCalls++
		}
	}

	s.SavedTokens = s.RawTokens - s.FilteredTokens
	if s.RawTokens > 0 {
		s.SavedPct = roundTo(float64(s.SavedTokens)/float64(s.RawTokens)*100.0, 2)
	}
	if s.NonPassDirectCalls > 0 {
		s.CacheHitPct = roundTo(float64(s.CacheHits)/float64(s.NonPassDirectCalls)*100.0, 2)
		s.PassStripPct = roundTo(float64(s.PassStrip)/float64(s.NonPassDirectCalls)*100.0, 2)
	}
	s.CostUSD = roundTo(s.CostUSD, 6)
	if len(latAll) > 0 {
		s.AvgElapsedS = roundTo(sumAll/float64(len(latAll)), 3)
		s.P90ElapsedS = roundTo(percentileFloat64(latAll, 0.90), 3)
	}
	if len(latCloud) > 0 {
		s.CloudAvgElapsedS = roundTo(sumCloud/float64(len(latCloud)), 3)
		s.CloudP90ElapsedS = roundTo(percentileFloat64(latCloud, 0.90), 3)
	}
	if len(latOpenAI) > 0 {
		s.OpenAIAvgElapsedS = roundTo(sumOpenAI/float64(len(latOpenAI)), 3)
		s.OpenAIP90ElapsedS = roundTo(percentileFloat64(latOpenAI, 0.90), 3)
	}
	return s
}

func resolveDefaultBackendLabel() string {
	envBackend := strings.ToLower(getEnvTrim("AI_FILTER_BACKEND"))
	switch envBackend {
	case "deepseek":
		return "deepseek"
	case "openai", "flex", "openai-flex", "luna", "openai-std":
		return "openai"
	default:
		return DefaultBackend
	}
}

func slugKeyForEntry(e RawEntry) (key, mode, slug string) {
	mode = e.Mode
	if mode == "" {
		mode = "unknown"
	}
	slug = strings.TrimSpace(e.CmdSlug)
	if mode == "run" {
		if slug != "" {
			return "run:" + slug, mode, slug
		}
		return "run:(legacy)", mode, ""
	}
	return mode, mode, ""
}

func toAuditOutlier(e RawEntry) AuditOutlier {
	rawTok := EntryRawTokens(e)
	savedTok := rawTok - e.FilteredTokens
	savedPct := 0.0
	if rawTok > 0 {
		savedPct = roundTo(float64(savedTok)/float64(rawTok)*100.0, 2)
	}
	return AuditOutlier{
		TS:                 e.TS,
		Workspace:          ShortWorkspace(e.CWD),
		Provider:           e.provider,
		Backend:            e.Backend,
		Tier:               ResolveEntryTier(e),
		Mode:               e.Mode,
		CmdSlug:            e.CmdSlug,
		RawTokens:          rawTok,
		PostPrestripTokens: postPrestripTokens(e),
		FilteredTokens:     e.FilteredTokens,
		SavedPct:           savedPct,
		ElapsedS:           roundTo(e.ElapsedS, 3),
		CostUSD:            roundTo(EntryCostUSD(e), 6),
	}
}

func listRecentTeeFiles(limit int) []AuditTeeFile {
	if limit <= 0 {
		limit = 10
	}
	type teeCandidate struct {
		file    AuditTeeFile
		modTime time.Time
	}
	seen := make(map[string]bool)
	cands := make([]teeCandidate, 0)
	for _, dirCand := range CandidateTeeDirs() {
		dirEntries, err := os.ReadDir(dirCand.Dir)
		if err != nil {
			continue
		}
		for _, ent := range dirEntries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".log") {
				continue
			}
			fullPath := filepath.Join(dirCand.Dir, ent.Name())
			if seen[fullPath] {
				continue
			}
			seen[fullPath] = true
			info, err := ent.Info()
			if err != nil {
				continue
			}
			cands = append(cands, teeCandidate{
				file: AuditTeeFile{
					Path:      fullPath,
					Name:      ent.Name(),
					SizeBytes: info.Size(),
					ModTime:   info.ModTime().Format(time.RFC3339),
				},
				modTime: info.ModTime(),
			})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].modTime.Equal(cands[j].modTime) {
			return cands[i].modTime.After(cands[j].modTime)
		}
		return cands[i].file.Name > cands[j].file.Name
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}
	out := make([]AuditTeeFile, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.file)
	}
	return out
}

// BuildAuditReport builds a strictly read-only trend and anomaly audit report over the last N days.
func BuildAuditReport(days int) AuditReport {
	if days <= 0 {
		days = 7
	}
	if days > 365 {
		days = 365
	}

	nowLocal := time.Now()
	nowUTC := nowLocal.UTC()
	cutoff24h := nowUTC.Add(-24 * time.Hour)
	toDate := nowLocal.Format("2006-01-02")
	fromDate := nowLocal.AddDate(0, 0, -(days - 1)).Format("2006-01-02")

	statsReadable, unreadable := checkPrimaryStatsReadable()
	entries, spoolMeta := LoadAllStatsWithMeta(false)

	var last24hEntries []RawEntry
	var windowEntries []RawEntry
	dayBuckets := make(map[string][]RawEntry)

	for _, e := range entries {
		parsedTS, tsErr := time.Parse(time.RFC3339, e.TS)
		entryDate := e.Date
		if entryDate == "" && tsErr == nil {
			entryDate = parsedTS.In(nowLocal.Location()).Format("2006-01-02")
		}
		if entryDate >= fromDate && entryDate <= toDate {
			windowEntries = append(windowEntries, e)
			dayBuckets[entryDate] = append(dayBuckets[entryDate], e)
		}
		if tsErr == nil && !parsedTS.Before(cutoff24h) {
			last24hEntries = append(last24hEntries, e)
		}
	}

	dayKeys := make([]string, 0, len(dayBuckets))
	for k := range dayBuckets {
		dayKeys = append(dayKeys, k)
	}
	sort.Strings(dayKeys)
	daily := make([]AuditDayStat, 0, len(dayKeys))
	for _, dKey := range dayKeys {
		ds := summarizeAuditEntries(dayBuckets[dKey])
		daily = append(daily, AuditDayStat{
			Date:                dKey,
			Calls:               ds.Calls,
			CloudCalls:          ds.CloudCalls,
			LocalCalls:          ds.LocalCalls,
			PassDirectCalls:     ds.PassDirectCalls,
			CacheHits:           ds.CacheHits,
			PassStrip:           ds.PassStrip,
			RawTokens:           ds.RawTokens,
			FilteredTokens:      ds.FilteredTokens,
			SavedTokens:         ds.SavedTokens,
			SavedPct:            ds.SavedPct,
			PrestripSavedTokens: ds.PrestripSavedTokens,
			CostUSD:             ds.CostUSD,
			AvgElapsedS:         ds.AvgElapsedS,
			P90ElapsedS:         ds.P90ElapsedS,
		})
	}

	slugMap := make(map[string][]RawEntry)
	slugMeta := make(map[string][2]string)
	for _, e := range windowEntries {
		k, m, sl := slugKeyForEntry(e)
		slugMap[k] = append(slugMap[k], e)
		slugMeta[k] = [2]string{m, sl}
	}
	topByCost := make([]AuditSlugStat, 0, len(slugMap))
	for k, bucket := range slugMap {
		ss := summarizeAuditEntries(bucket)
		meta := slugMeta[k]
		topByCost = append(topByCost, AuditSlugStat{
			Key:                 k,
			Mode:                meta[0],
			CmdSlug:             meta[1],
			Calls:               ss.Calls,
			CloudCalls:          ss.CloudCalls,
			CacheHits:           ss.CacheHits,
			PassStrip:           ss.PassStrip,
			RawTokens:           ss.RawTokens,
			FilteredTokens:      ss.FilteredTokens,
			SavedPct:            ss.SavedPct,
			PrestripSavedTokens: ss.PrestripSavedTokens,
			CostUSD:             ss.CostUSD,
			AvgElapsedS:         ss.AvgElapsedS,
			P90ElapsedS:         ss.P90ElapsedS,
		})
	}
	sort.Slice(topByCost, func(i, j int) bool {
		if topByCost[i].CostUSD != topByCost[j].CostUSD {
			return topByCost[i].CostUSD > topByCost[j].CostUSD
		}
		if topByCost[i].Calls != topByCost[j].Calls {
			return topByCost[i].Calls > topByCost[j].Calls
		}
		return topByCost[i].Key < topByCost[j].Key
	})
	if len(topByCost) > 10 {
		topByCost = topByCost[:10]
	}

	largePayloads := make([]AuditOutlier, 0)
	lowSavings := make([]AuditOutlier, 0)
	slowCalls := make([]AuditOutlier, 0)
	dupSuspects := 0

	type prevCloudKey struct {
		ws   string
		mode string
		slug string
	}
	lastCloudByKey := make(map[prevCloudKey]struct {
		ts     time.Time
		rawTok int64
	})

	for _, e := range last24hEntries {
		if !isCloudEntry(e) {
			continue
		}
		outlier := toAuditOutlier(e)
		if outlier.PostPrestripTokens > AuditLargePayloadTokens {
			largePayloads = append(largePayloads, outlier)
		}
		if outlier.RawTokens > 0 && (outlier.SavedPct < AuditLowSavingsPct || outlier.RawTokens <= outlier.FilteredTokens) {
			lowSavings = append(lowSavings, outlier)
		}
		if outlier.ElapsedS > AuditSlowCallS {
			slowCalls = append(slowCalls, outlier)
		}

		if ts, err := time.Parse(time.RFC3339, e.TS); err == nil {
			pk := prevCloudKey{ws: outlier.Workspace, mode: e.Mode, slug: e.CmdSlug}
			if prev, ok := lastCloudByKey[pk]; ok && ts.Sub(prev.ts) <= 30*time.Minute && prev.rawTok > 0 {
				diff := outlier.RawTokens - prev.rawTok
				if diff < 0 {
					diff = -diff
				}
				if float64(diff)/float64(prev.rawTok) <= 0.01 {
					dupSuspects++
				}
			}
			lastCloudByKey[pk] = struct {
				ts     time.Time
				rawTok int64
			}{ts: ts, rawTok: outlier.RawTokens}
		}
	}

	sort.Slice(largePayloads, func(i, j int) bool {
		return largePayloads[i].PostPrestripTokens > largePayloads[j].PostPrestripTokens
	})
	if len(largePayloads) > 10 {
		largePayloads = largePayloads[:10]
	}
	sort.Slice(lowSavings, func(i, j int) bool {
		return lowSavings[i].SavedPct < lowSavings[j].SavedPct
	})
	if len(lowSavings) > 10 {
		lowSavings = lowSavings[:10]
	}
	sort.Slice(slowCalls, func(i, j int) bool {
		return slowCalls[i].ElapsedS > slowCalls[j].ElapsedS
	})
	if len(slowCalls) > 10 {
		slowCalls = slowCalls[:10]
	}

	return AuditReport{
		SchemaVersion:   1,
		GeneratedAt:     nowUTC.Format("2006-01-02T15:04:05Z"),
		GeneratedLocal:  nowLocal.Format("15:04:05"),
		WindowDays:      days,
		FromDate:        fromDate,
		ToDate:          toDate,
		DefaultBackend:  resolveDefaultBackendLabel(),
		OpenAIBadge:     OpenAIBadgeLabel(),
		StatsReadable:   statsReadable,
		UnreadablePaths: unreadable,
		Last24h:         summarizeAuditEntries(last24hEntries),
		WindowTotal:     summarizeAuditEntries(windowEntries),
		Daily:           daily,
		TopByCost:       topByCost,
		Anomalies24h: AuditAnomalies{
			LargePayloads:     largePayloads,
			LowSavings:        lowSavings,
			SlowCalls:         slowCalls,
			DuplicateSuspects: dupSuspects,
		},
		AgentUsage: BuildAgentUsageAudit(24),
		TeeFiles:   listRecentTeeFiles(10),
		Spool:      spoolMeta,
		Cooldowns: map[string]*data.Cooldown{
			"openai":   ToDataCooldown("openai", GetQuotaCooldown("openai")),
			"deepseek": ToDataCooldown("deepseek", GetQuotaCooldown("deepseek")),
		},
	}
}

// FormatAuditText renders a concise human-readable audit report for terminal output.
func FormatAuditText(rep AuditReport, color bool) string {
	c := func(txt string, codes ...string) string {
		if !color || len(codes) == 0 {
			return txt
		}
		return "\033[" + strings.Join(codes, ";") + "m" + txt + "\033[0m"
	}

	var out []string
	out = append(out, fmt.Sprintf("%s  %s  %s",
		c(fmt.Sprintf("ai-filter Audit (%d Tage: %s .. %s)", rep.WindowDays, rep.FromDate, rep.ToDate), "1", "96"),
		c("·  "+rep.OpenAIBadge, "36"),
		c("·  Stand "+rep.GeneratedLocal, "90"),
	))

	if !rep.StatsReadable {
		out = append(out, c("WARNUNG: Primäre Statistikdateien nicht lesbar (z. B. Sandbox-Zugriffsschutz): "+strings.Join(rep.UnreadablePaths, ", "), "33"))
	}

	l24 := rep.Last24h
	wt := rep.WindowTotal
	out = append(out, fmt.Sprintf("24h: %d Calls (%d Cloud / %d cache-hit %.1f%% / %d pass-strip %.1f%%) · Ersparnis %.1f%% (%s Tok) · Cost $%.4f · Cloud Ø %.2fs / p90 %.2fs",
		l24.Calls, l24.CloudCalls, l24.CacheHits, l24.CacheHitPct, l24.PassStrip, l24.PassStripPct,
		l24.SavedPct, formatCommaInt64(l24.SavedTokens), l24.CostUSD, l24.CloudAvgElapsedS, l24.CloudP90ElapsedS))
	out = append(out, fmt.Sprintf("%dd:  %d Calls (%d Cloud / %d cache-hit %.1f%% / %d pass-strip %.1f%%) · Ersparnis %.1f%% (%s Tok) · Cost $%.4f · Cloud Ø %.2fs / p90 %.2fs",
		rep.WindowDays, wt.Calls, wt.CloudCalls, wt.CacheHits, wt.CacheHitPct, wt.PassStrip, wt.PassStripPct,
		wt.SavedPct, formatCommaInt64(wt.SavedTokens), wt.CostUSD, wt.CloudAvgElapsedS, wt.CloudP90ElapsedS))

	if len(rep.Daily) > 0 {
		out = append(out, c("\nTagesverlauf:", "1"))
		for _, d := range rep.Daily {
			out = append(out, fmt.Sprintf("  %s  %4d Calls (%3d Cloud, %3d Cache, %3d Strip)  Ersparnis %5.1f%%  Prestrip %7s Tok  Ø %5.2fs  p90 %5.2fs  $%7.4f",
				d.Date, d.Calls, d.CloudCalls, d.CacheHits, d.PassStrip, d.SavedPct,
				formatCommaInt64(d.PrestripSavedTokens), d.AvgElapsedS, d.P90ElapsedS, d.CostUSD))
		}
	}

	if len(rep.TopByCost) > 0 {
		out = append(out, c("\nTop-Kostentreiber (nach cmd_slug / Modus):", "1"))
		for _, s := range rep.TopByCost {
			out = append(out, fmt.Sprintf("  %-24s  %4d Calls (%3d Cloud)  Ersparnis %5.1f%%  p90 %5.2fs  $%7.4f",
				s.Key, s.Calls, s.CloudCalls, s.SavedPct, s.P90ElapsedS, s.CostUSD))
		}
	}

	anom := rep.Anomalies24h
	out = append(out, fmt.Sprintf("\nAnomalien (24h): >60k Post-Prestrip=%d · <20%% Ersparnis=%d · >20s Slow=%d · Duplikat-Verdacht=%d · Spool=%d · Tee-Logs=%d",
		len(anom.LargePayloads), len(anom.LowSavings), len(anom.SlowCalls), anom.DuplicateSuspects, rep.Spool.Pending, len(rep.TeeFiles)))

	au := rep.AgentUsage
	if !au.Readable {
		out = append(out, c(fmt.Sprintf("Agenten-Nutzung (%dh): Transkripte nicht lesbar (z. B. Sandbox): %s", au.WindowHours, au.UnreadablePath), "33"))
	} else {
		out = append(out, fmt.Sprintf("Agenten-Nutzung (%dh): %d/%d Sessions mit Filter · %d Filter-Calls (%d Flex, %d Legacy) · %d schwere Calls ohne Filter · %d große read_file · Tee %d/%d geöffnet · %d Research-Sub ohne Flash",
			au.WindowHours, au.SessionsUsingFilter, au.SessionsScanned, au.FilterInvocations, au.FlexInvocations,
			au.LegacyNameCalls, au.UnwrappedHeavyCommands, au.LargeReadFileCalls, au.TeeOpenedByAgent, au.TeeEmitted, au.ResearchNonFlashSub))
		for _, sig := range au.CoachingSignals {
			out = append(out, "  - "+sig)
		}
	}

	return strings.Join(out, "\n")
}

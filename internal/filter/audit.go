package filter

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

const (
	AuditLargePayloadTokens       int64 = 60_000
	AuditLargeUnprestrippedTokens int64 = 160_000
	AuditLowSavingsPct                  = 20.0
	AuditSlowCallS                      = 20.0
)

// AuditDayStat holds aggregated metrics for a single calendar date.
type AuditDayStat = data.AuditDayStat

// AuditSlugStat holds aggregated cost/token/latency stats grouped by command slug or mode.
type AuditSlugStat = data.AuditSlugStat

// AuditOutlier describes a single anomalous cloud call in the audit window.
type AuditOutlier = data.AuditOutlier

// AuditTeeFile describes an archived raw-log file in a candidate tee directory.
type AuditTeeFile = data.AuditTeeFile

// AuditSummary holds rolled-up KPIs across a time window.
type AuditSummary = data.AuditSummary

// AuditAnomalies lists anomalies detected in the rolling 24h window.
type AuditAnomalies = data.AuditAnomalies

// AuditReport is the read-only audit payload produced by `ctx stats --audit`.
type AuditReport = data.AuditReport

func checkPrimaryStatsReadable() (bool, []string) {
	unreadable := make([]string, 0)
	for _, prov := range AllReadableStatsProviders {
		p := StatsPathFor(prov)
		f, err := openRegularFile(p, os.O_RDONLY)
		if err != nil {
			if !os.IsNotExist(err) {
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
	rawTok := EntryRawTokens(e)
	if e.RawIncludesPrestrip {
		if e.PrestripSavedTokens > 0 && rawTok > e.PrestripSavedTokens {
			return rawTok - e.PrestripSavedTokens
		}
		return rawTok
	}
	if e.PromptTokens > 0 && (rawTok <= 0 || e.PromptTokens <= rawTok) {
		return e.PromptTokens
	}
	if e.PrestripSavedTokens > 0 && rawTok > e.PrestripSavedTokens {
		return rawTok - e.PrestripSavedTokens
	}
	return rawTok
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
	return e.provider == "openai" || e.provider == "openrouter" || e.provider == "deepseek"
}

func summarizeAuditEntries(entries []RawEntry) AuditSummary {
	var s AuditSummary
	latAll := make([]float64, 0, len(entries))
	latCloud := make([]float64, 0, len(entries))
	latOpenAI := make([]float64, 0, len(entries))
	latOpenAIStd := make([]float64, 0, len(entries))
	latOpenAIFlex := make([]float64, 0, len(entries))
	var sumAll, sumCloud, sumOpenAI, sumOpenAIStd, sumOpenAIFlex float64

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
			tierLow := strings.ToLower(entryTierString(e))
			if tierLow == "flex" || strings.HasPrefix(tierLow, "flex/") {
				s.OpenAIFlexCalls++
				latOpenAIFlex = append(latOpenAIFlex, e.ElapsedS)
				sumOpenAIFlex += e.ElapsedS
			} else {
				s.OpenAIStdCalls++
				latOpenAIStd = append(latOpenAIStd, e.ElapsedS)
				sumOpenAIStd += e.ElapsedS
			}
		case "openrouter":
			s.CloudCalls++
			s.OpenRouterCalls++
			latCloud = append(latCloud, e.ElapsedS)
			sumCloud += e.ElapsedS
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
	if len(latOpenAIStd) > 0 {
		s.OpenAIStdAvgElapsedS = roundTo(sumOpenAIStd/float64(len(latOpenAIStd)), 3)
		s.OpenAIStdP90ElapsedS = roundTo(percentileFloat64(latOpenAIStd, 0.90), 3)
	}
	if len(latOpenAIFlex) > 0 {
		s.OpenAIFlexAvgElapsedS = roundTo(sumOpenAIFlex/float64(len(latOpenAIFlex)), 3)
		s.OpenAIFlexP90ElapsedS = roundTo(percentileFloat64(latOpenAIFlex, 0.90), 3)
	}
	return s
}

func resolveDefaultBackendLabel(localOnly bool) string {
	if localOnly {
		return "local"
	}
	envBackend := strings.ToLower(getEnvTrim("CTX_FILTER_BACKEND"))
	switch envBackend {
	case "openrouter", "or":
		return "openrouter"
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

func classifyLargePayloadOutlier(e RawEntry, postPrestripTok int64) (inLargePayloads, inLargeUnprestripped bool, scope string) {
	if postPrestripTok <= AuditLargePayloadTokens {
		return false, false, ""
	}
	switch e.Mode {
	case "run":
		return true, false, "prestrip_gap"
	case "log":
		if e.Queried {
			if postPrestripTok > AuditLargeUnprestrippedTokens {
				return true, false, "unprestripped_overflow"
			}
			return false, true, "unprestripped_query"
		}
		if e.PrestripApplied || e.PrestripSavedTokens > 0 {
			return true, false, "prestrip_gap"
		}
		if postPrestripTok > AuditLargeUnprestrippedTokens {
			return true, false, "unprestripped_overflow"
		}
		return false, true, "unprestripped_legacy_log"
	case "read", "hygiene", "diff", "commit", "ask":
		if postPrestripTok > AuditLargeUnprestrippedTokens {
			return true, false, "unprestripped_overflow"
		}
		return false, true, "unprestripped_mode"
	default:
		return true, false, "large_payload"
	}
}

func sortAndCapLargeOutliers(items []AuditOutlier, recentTimes map[string]time.Time) []AuditOutlier {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].PostPrestripTokens != items[j].PostPrestripTokens {
			return items[i].PostPrestripTokens > items[j].PostPrestripTokens
		}
		return recentTimes[items[i].TS].After(recentTimes[items[j].TS])
	})
	if len(items) > 10 {
		items = items[:10]
	}
	return items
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
	files := teeFileMetadata(limit)
	out := make([]AuditTeeFile, 0, len(files))
	for _, f := range files {
		out = append(out, AuditTeeFile{
			Path: f.Path, Name: f.Name, SizeBytes: f.Size, ModTime: f.ModTime.Format(time.RFC3339),
		})
	}
	return out
}

// BuildAuditReport builds a strictly read-only trend and anomaly audit report over the last N days.
func BuildAuditReport(days int) AuditReport {
	return buildAuditReport(days, envFlagTrue("CTX_FILTER_LOCAL_ONLY"))
}

func buildAuditReport(days int, localOnly bool) AuditReport {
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
	recentTimes := make(map[string]time.Time)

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
			recentTimes[e.TS] = parsedTS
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
	largeUnprestripped := make([]AuditOutlier, 0)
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
		inLarge, inUnpre, scope := classifyLargePayloadOutlier(e, outlier.PostPrestripTokens)
		if inLarge {
			lo := outlier
			lo.PayloadScope = scope
			largePayloads = append(largePayloads, lo)
		} else if inUnpre {
			uo := outlier
			uo.PayloadScope = scope
			largeUnprestripped = append(largeUnprestripped, uo)
		}
		if outlier.RawTokens > 0 && (outlier.SavedPct < AuditLowSavingsPct || outlier.RawTokens <= outlier.FilteredTokens) {
			lowSavings = append(lowSavings, outlier)
		}
		if outlier.ElapsedS > AuditSlowCallS {
			slowCalls = append(slowCalls, outlier)
		}

		if ts, ok := recentTimes[e.TS]; ok {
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

	largePayloads = sortAndCapLargeOutliers(largePayloads, recentTimes)
	largeUnprestripped = sortAndCapLargeOutliers(largeUnprestripped, recentTimes)
	sort.SliceStable(lowSavings, func(i, j int) bool {
		if lowSavings[i].SavedPct != lowSavings[j].SavedPct {
			return lowSavings[i].SavedPct < lowSavings[j].SavedPct
		}
		return recentTimes[lowSavings[i].TS].After(recentTimes[lowSavings[j].TS])
	})
	if len(lowSavings) > 10 {
		lowSavings = lowSavings[:10]
	}
	sort.SliceStable(slowCalls, func(i, j int) bool {
		if slowCalls[i].ElapsedS != slowCalls[j].ElapsedS {
			return slowCalls[i].ElapsedS > slowCalls[j].ElapsedS
		}
		return recentTimes[slowCalls[i].TS].After(recentTimes[slowCalls[j].TS])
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
		DefaultBackend:  resolveDefaultBackendLabel(localOnly),
		OpenAIBadge:     OpenAIBadgeLabel(),
		StatsReadable:   statsReadable,
		UnreadablePaths: unreadable,
		Last24h:         summarizeAuditEntries(last24hEntries),
		WindowTotal:     summarizeAuditEntries(windowEntries),
		Daily:           daily,
		TopByCost:       topByCost,
		Anomalies24h: AuditAnomalies{
			LargePayloads:      largePayloads,
			LargeUnprestripped: largeUnprestripped,
			LowSavings:         lowSavings,
			SlowCalls:          slowCalls,
			DuplicateSuspects:  dupSuspects,
		},
		AgentUsage: BuildAgentUsageAudit(24),
		TeeFiles:   listRecentTeeFiles(10),
		Spool:      spoolMeta,
		Cooldowns: map[string]*data.Cooldown{
			"openai":     ToDataCooldown("openai", GetQuotaCooldown("openai")),
			"openrouter": ToDataCooldown("openrouter", GetQuotaCooldown("openrouter")),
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
		c(data.Trf("ctx-filter Audit (%d Tage: %s .. %s)", "ctx-filter Audit (%d days: %s .. %s)", rep.WindowDays, rep.FromDate, rep.ToDate), "1", "96"),
		c("·  "+rep.OpenAIBadge, "36"),
		c(data.Tr("·  Stand ", "·  As of ")+rep.GeneratedLocal, "90"),
	))

	if !rep.StatsReadable {
		out = append(out, c(data.Tr("WARNUNG: Primäre Statistikdateien nicht lesbar (z. B. Sandbox-Zugriffsschutz): ", "WARNING: Primary stats files unreadable (e.g. sandbox access restriction): ")+strings.Join(rep.UnreadablePaths, ", "), "33"))
	}

	l24 := rep.Last24h
	wt := rep.WindowTotal
	out = append(out, data.Trf(
		"24h: %d Calls (%d Cloud / %d cache-hit %.1f%% / %d pass-strip %.1f%%) · Ersparnis %.1f%% (%s Tok) · Cost $%.4f · Cloud Ø %.2fs / p90 %.2fs",
		"24h: %d calls (%d cloud / %d cache-hit %.1f%% / %d pass-strip %.1f%%) · Saved %.1f%% (%s tok) · Cost $%.4f · Cloud avg %.2fs / p90 %.2fs",
		l24.Calls, l24.CloudCalls, l24.CacheHits, l24.CacheHitPct, l24.PassStrip, l24.PassStripPct,
		l24.SavedPct, formatCommaInt64(l24.SavedTokens), l24.CostUSD, l24.CloudAvgElapsedS, l24.CloudP90ElapsedS))
	if l24.OpenAIStdCalls > 0 && l24.OpenAIFlexCalls > 0 {
		out = append(out, data.Trf(
			"  OpenAI 24h: std Ø %.2fs / p90 %.2fs (%d) · flex Ø %.2fs / p90 %.2fs (%d)",
			"  OpenAI 24h: std avg %.2fs / p90 %.2fs (%d) · flex avg %.2fs / p90 %.2fs (%d)",
			l24.OpenAIStdAvgElapsedS, l24.OpenAIStdP90ElapsedS, l24.OpenAIStdCalls,
			l24.OpenAIFlexAvgElapsedS, l24.OpenAIFlexP90ElapsedS, l24.OpenAIFlexCalls))
	}
	out = append(out, data.Trf(
		"%dd:  %d Calls (%d Cloud / %d cache-hit %.1f%% / %d pass-strip %.1f%%) · Ersparnis %.1f%% (%s Tok) · Cost $%.4f · Cloud Ø %.2fs / p90 %.2fs",
		"%dd:  %d calls (%d cloud / %d cache-hit %.1f%% / %d pass-strip %.1f%%) · Saved %.1f%% (%s tok) · Cost $%.4f · Cloud avg %.2fs / p90 %.2fs",
		rep.WindowDays, wt.Calls, wt.CloudCalls, wt.CacheHits, wt.CacheHitPct, wt.PassStrip, wt.PassStripPct,
		wt.SavedPct, formatCommaInt64(wt.SavedTokens), wt.CostUSD, wt.CloudAvgElapsedS, wt.CloudP90ElapsedS))

	if len(rep.Daily) > 0 {
		out = append(out, c(data.Tr("\nTagesverlauf:", "\nDaily Trends:"), "1"))
		preW, costW := 7, 7
		for _, d := range rep.Daily {
			preW = maxInt(preW, len(formatCommaInt64(d.PrestripSavedTokens)))
			costW = maxInt(costW, len(fmt.Sprintf("%.4f", d.CostUSD)))
		}
		for _, d := range rep.Daily {
			out = append(out, data.Trf(
				"  %s  %4d Calls (%3d Cloud, %3d Cache, %3d Strip)  Ersparnis %5.1f%%  Prestrip %*s Tok  Ø %5.2fs  p90 %5.2fs  $%*s",
				"  %s  %4d calls (%3d cloud, %3d cache, %3d strip)  Saved %5.1f%%  Prestrip %*s tok  avg %5.2fs  p90 %5.2fs  $%*s",
				d.Date, d.Calls, d.CloudCalls, d.CacheHits, d.PassStrip, d.SavedPct,
				preW, formatCommaInt64(d.PrestripSavedTokens), d.AvgElapsedS, d.P90ElapsedS,
				costW, fmt.Sprintf("%.4f", d.CostUSD)))
		}
	}

	if len(rep.TopByCost) > 0 {
		out = append(out, c(data.Tr("\nTop-Kostentreiber (nach cmd_slug / Modus):", "\nTop Cost Drivers (by cmd_slug / mode):"), "1"))
		keyW, drvCostW := 24, 7
		for _, s := range rep.TopByCost {
			keyW = maxInt(keyW, len([]rune(s.Key)))
			drvCostW = maxInt(drvCostW, len(fmt.Sprintf("%.4f", s.CostUSD)))
		}
		for _, s := range rep.TopByCost {
			out = append(out, data.Trf(
				"  %-*s  %4d Calls (%3d Cloud)  Ersparnis %5.1f%%  p90 %5.2fs  $%*s",
				"  %-*s  %4d calls (%3d cloud)  Saved %5.1f%%  p90 %5.2fs  $%*s",
				keyW, s.Key, s.Calls, s.CloudCalls, s.SavedPct, s.P90ElapsedS,
				drvCostW, fmt.Sprintf("%.4f", s.CostUSD)))
		}
	}

	anom := rep.Anomalies24h
	extraUnpre := ""
	if len(anom.LargeUnprestripped) > 0 {
		extraUnpre = data.Trf(
			" · Unprestripped >60k=%d",
			" · unprestripped >60k=%d",
			len(anom.LargeUnprestripped),
		)
	}
	out = append(out, data.Trf(
		"\nAnomalien (24h): >60k Post-Prestrip=%d · <20%% Ersparnis=%d · >20s Slow=%d · Duplikat-Verdacht=%d · Spool=%d · Tee-Logs=%d%s",
		"\nAnomalies (24h): >60k post-prestrip=%d · <20%% saved=%d · >20s slow=%d · duplicate-suspect=%d · spool=%d · tee-logs=%d%s",
		len(anom.LargePayloads), len(anom.LowSavings), len(anom.SlowCalls), anom.DuplicateSuspects, rep.Spool.Pending, len(rep.TeeFiles), extraUnpre))

	au := rep.AgentUsage
	if !au.Readable {
		out = append(out, c(data.Trf(
			"Agenten-Nutzung (%dh): Transkripte nicht lesbar (z. B. Sandbox): %s",
			"Agent usage (%dh): transcripts unreadable (e.g. sandbox): %s",
			au.WindowHours, au.UnreadablePath), "33"))
	} else {
		out = append(out, data.Trf(
			"Agenten-Nutzung (%dh): %d/%d Sessions mit Filter · %d Filter-Calls (%d Flex, %d Legacy) · %d schwere Calls ohne Filter · %d große read_file · Tee %d/%d geöffnet · %d Research-Sub ohne Flash",
			"Agent usage (%dh): %d/%d sessions using filter · %d filter calls (%d flex, %d legacy) · %d heavy calls without filter · %d large read_file · tee %d/%d opened · %d research sub without flash",
			au.WindowHours, au.SessionsUsingFilter, au.SessionsScanned, au.FilterInvocations, au.FlexInvocations,
			au.LegacyNameCalls, au.UnwrappedHeavyCommands, au.LargeReadFileCalls, au.TeeOpenedByAgent, au.TeeEmitted, au.ResearchNonFlashSub))
		for _, sig := range au.CoachingSignals {
			out = append(out, "  - "+sig)
		}
	}

	return strings.Join(out, "\n")
}

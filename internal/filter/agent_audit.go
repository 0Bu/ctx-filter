package filter

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AgentUsagePattern counts occurrences of a sanitized pattern category.
type AgentUsagePattern struct {
	Pattern string `json:"pattern"`
	Count   int    `json:"count"`
}

// AgentUsageAudit summarizes 24h agent compliance with AGENTS.md filter rules.
type AgentUsageAudit struct {
	Readable               bool                `json:"readable"`
	UnreadablePath         string              `json:"unreadable_path,omitempty"`
	WindowHours            int                 `json:"window_hours"`
	SessionsScanned        int                 `json:"sessions_scanned"`
	SessionsUsingFilter    int                 `json:"sessions_using_filter"`
	TotalRunCommands       int                 `json:"total_run_commands"`
	FilterInvocations      int                 `json:"filter_invocations"`
	FilterByMode           map[string]int      `json:"filter_by_mode"`
	FlexInvocations        int                 `json:"flex_invocations"`
	LegacyNameCalls        int                 `json:"legacy_name_calls"`
	LegacyPatterns         []AgentUsagePattern `json:"legacy_patterns"`
	RedundantBackendFlags  int                 `json:"redundant_backend_flags"`
	UnwrappedHeavyCommands int                 `json:"unwrapped_heavy_commands"`
	UnwrappedHeavyPatterns []AgentUsagePattern `json:"unwrapped_heavy_patterns"`
	HookGuardViolations    int                 `json:"hook_guard_violations"`
	TotalReadFileCalls     int                 `json:"total_read_file_calls"`
	LargeReadFileCalls     int                 `json:"large_read_file_calls"`
	LargeReadCategories    []AgentUsagePattern `json:"large_read_categories"`
	TeeEmitted             int                 `json:"tee_emitted"`
	TeeOpenedByAgent       int                 `json:"tee_opened_by_agent"`
	TeeIgnoredReruns       int                 `json:"tee_ignored_reruns"`
	SubagentInvocations    int                 `json:"subagent_invocations"`
	ResearchNonFlashSub    int                 `json:"research_non_flash_subagents"`
	FilterFailureEvents    int                 `json:"filter_failure_events"`
	RepairLockCalls        int                 `json:"repair_lock_calls"`
	CoachingSignals        []string            `json:"coaching_signals"`
}

var (
	reShowingLines = regexp.MustCompile(`Showing lines (\d+)-(\d+) of (\d+)`)
	reRohLogHint   = regexp.MustCompile(`\[Roh-Log:\s*([^\]\r\n]+)\]`)
	reEnvAssign    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

	heavyCommandRules = []struct {
		label string
		re    *regexp.Regexp
	}{
		{"idf-docker.sh", regexp.MustCompile(`(?:\b|/)idf-docker\.sh\b`)},
		{"check-local.sh", regexp.MustCompile(`(?:\b|/)check-local\.sh\b`)},
		{"run-mock-tests.sh", regexp.MustCompile(`(?:\b|/)run-mock-tests\.sh\b`)},
		{"test-build-contracts.sh", regexp.MustCompile(`(?:\b|/)test-build-contracts\.sh\b`)},
		{"repo-lint.sh", regexp.MustCompile(`(?:\b|/)repo-lint\.sh\b`)},
		{"ci-build-all.sh", regexp.MustCompile(`(?:\b|/)ci-build-all\.sh\b`)},
		{"push_checks.py", regexp.MustCompile(`(?:\b|/)push_checks\.py\b`)},
		{"run-browser-tests", regexp.MustCompile(`(?:\b|/)run-browser(?:-render)?-tests\S*`)},
		{"gh run view", regexp.MustCompile(`\bgh\s+run\s+view\b`)},
		{"pytest", regexp.MustCompile(`(?:\b|/)pytest\b`)},
		{"go test", regexp.MustCompile(`\bgo\s+test\b`)},
		{"npm test", regexp.MustCompile(`\bnpm\s+test\b`)},
		{"cargo test", regexp.MustCompile(`\bcargo\s+test\b`)},
		{"cargo build", regexp.MustCompile(`\bcargo\s+build\b`)},
		{"git show", regexp.MustCompile(`\bgit\s+(?:-C\s+\S+\s+)?show\b`)},
		{"nm", regexp.MustCompile(`\bnm\s+`)},
		{"objdump", regexp.MustCompile(`\bobjdump\s+`)},
	}
)

type transcriptLine struct {
	Type      string `json:"type"`
	Content   string `json:"content"`
	ToolCalls []struct {
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"tool_calls"`
}

func unquoteTranscriptArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return ""
	}
	s, ok := raw.(string)
	if !ok {
		return fmt.Sprint(raw)
	}
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unq string
		if json.Unmarshal([]byte(s), &unq) == nil {
			return unq
		}
	}
	return s
}

func sortedPatternCounts(m map[string]int, limit int) []AgentUsagePattern {
	out := make([]AgentUsagePattern, 0, len(m))
	for k, v := range m {
		if v > 0 {
			out = append(out, AgentUsagePattern{Pattern: k, Count: v})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Pattern < out[j].Pattern
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func splitShellSegments(cmdLine string) []string {
	var segs []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	flush := func() {
		s := strings.TrimSpace(cur.String())
		if s != "" {
			segs = append(segs, s)
		}
		cur.Reset()
	}

	for i := 0; i < len(cmdLine); i++ {
		ch := cmdLine[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if !inSingle && !inDouble {
			if ch == '\n' || ch == ';' || ch == '|' {
				flush()
				if ch == '|' && i+1 < len(cmdLine) && cmdLine[i+1] == '|' {
					i++
				}
				continue
			}
			if ch == '&' && i+1 < len(cmdLine) && cmdLine[i+1] == '&' {
				flush()
				i++
				continue
			}
		}
		cur.WriteByte(ch)
	}
	flush()
	return segs
}

func tokenizeSegment(seg string) []string {
	fields := strings.Fields(seg)
	i := 0
	for i < len(fields) && reEnvAssign.MatchString(fields[i]) {
		i++
	}
	return fields[i:]
}

func detectFilterModeFromTokens(toks []string) (mode string, hasFlex bool, hasRedundantOpenAI bool, wrappedRunArgs []string) {
	i := 1
	for i < len(toks) {
		tok := toks[i]
		switch {
		case tok == "--backend" || tok == "-b":
			if i+1 < len(toks) {
				val := strings.ToLower(toks[i+1])
				if val == "flex" || val == "openai-flex" {
					hasFlex = true
				} else if val == "openai" || val == "luna" || val == "openai-std" {
					hasRedundantOpenAI = true
				}
				i += 2
				continue
			}
			i++
		case strings.HasPrefix(tok, "--backend="):
			val := strings.ToLower(strings.SplitN(tok, "=", 2)[1])
			if val == "flex" || val == "openai-flex" {
				hasFlex = true
			} else if val == "openai" || val == "luna" || val == "openai-std" {
				hasRedundantOpenAI = true
			}
			i++
		case tok == "--no-fallback" || tok == "--version" || tok == "-v":
			i++
		default:
			mode = strings.ToLower(tok)
			if mode == "run" && i+1 < len(toks) {
				wrappedRunArgs = toks[i+1:]
			} else if mode == "tui" || mode == "watch" || strings.HasPrefix(mode, "-") {
				mode = "tui"
			}
			return mode, hasFlex, hasRedundantOpenAI, wrappedRunArgs
		}
	}
	return "tui", hasFlex, hasRedundantOpenAI, nil
}

func isSelfCtxFilterCommand(cmd string) bool {
	if strings.Contains(cmd, "Projects/ctx-filter") || strings.Contains(cmd, "Projects/ai-filter") {
		return true
	}
	if strings.Contains(cmd, "./cmd/ctx") || strings.Contains(cmd, "./cmd/ai-filter") || strings.Contains(cmd, "./internal/filter") {
		return true
	}
	return false
}

func detectUnwrappedHeavyPattern(seg string) string {
	if seg == "" || isSelfCtxFilterCommand(seg) {
		return ""
	}
	if reHookGuarded.MatchString(seg) {
		return ""
	}
	for _, rule := range heavyCommandRules {
		if !rule.re.MatchString(seg) {
			continue
		}
		if rule.label == "git show" {
			if strings.Contains(seg, "--stat") || strings.Contains(seg, "--name-only") || strings.Contains(seg, "--oneline") {
				continue
			}
		}
		return rule.label
	}
	return ""
}

func classifyReadFileCategory(path string) (excluded bool, category string, isLogOrDiff bool) {
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "skill.md", "agents.md", "gemini.md", "sidecar.json":
		return true, "", false
	}
	low := strings.ToLower(path)
	if strings.HasSuffix(low, ".log") || base == "output.txt" || strings.Contains(base, "review_bundle") {
		return false, "log_or_output", true
	}
	if strings.HasSuffix(low, ".patch") || strings.HasSuffix(low, ".diff") || strings.HasSuffix(low, ".map") {
		return false, "patch_or_diff", true
	}
	return false, "code_or_doc", false
}

func buildCoachingSignals(a AgentUsageAudit) []string {
	var sigs []string
	if a.LegacyNameCalls > 0 {
		sigs = append(sigs, fmt.Sprintf("%d Alt-Namen-Aufruf(e) (z. B. ai-filter/agy-filter/openai-filter) in 24h — überall nur noch ~/.local/bin/ctx verwenden.", a.LegacyNameCalls))
	}
	if a.HookGuardViolations > 0 {
		sigs = append(sigs, fmt.Sprintf("%d Hook-Guard-Verstöß(e) (ctx run um espsecure/gh pr/git push) — AGENTS.md Ausnahmepflicht betonen.", a.HookGuardViolations))
	}
	if a.UnwrappedHeavyCommands > 0 {
		var top []string
		for i, p := range a.UnwrappedHeavyPatterns {
			if i >= 3 {
				break
			}
			top = append(top, fmt.Sprintf("%s (%d×)", p.Pattern, p.Count))
		}
		sigs = append(sigs, fmt.Sprintf("%d schwere Kommandos ohne ctx run (%s) — AGENTS.md Abschnitt 1 schärfer formulieren.", a.UnwrappedHeavyCommands, strings.Join(top, ", ")))
	}
	if a.TeeIgnoredReruns > 0 || (a.TeeEmitted >= 2 && a.TeeOpenedByAgent == 0) {
		sigs = append(sigs, fmt.Sprintf("[Roh-Log: <pfad>] nur %d/%d× geöffnet (%d ignorierte Re-Runs) — AGENTS.md tee-Regel noch stärker hervorheben.", a.TeeOpenedByAgent, a.TeeEmitted, a.TeeIgnoredReruns))
	}
	if a.LargeReadFileCalls >= 3 {
		sigs = append(sigs, fmt.Sprintf("%d große read_file-Aufrufe (>200/300 Zeilen) — ctx read / map aus AGENTS.md Abschnitt 2 stärker nutzen.", a.LargeReadFileCalls))
	}
	if a.RedundantBackendFlags > 0 {
		sigs = append(sigs, fmt.Sprintf("%d redundante --backend openai/luna Flags — Standard-Backend ist bereits gpt-6-luna.", a.RedundantBackendFlags))
	}
	if a.ResearchNonFlashSub > 0 {
		sigs = append(sigs, fmt.Sprintf("%d Recherche-/Survey-Subagent(en) ohne Model=\"flash\"/\"flash_lite\" — AGENTS.md Abschnitt 5 (Subagent-Tiering) prüfen.", a.ResearchNonFlashSub))
	}
	return sigs
}

type teeEvent struct {
	path        string
	baseName    string
	slug        string
	runIdx      int
	opened      bool
	rerunLogged bool
}

// BuildAgentUsageAudit scans Antigravity transcripts from the last N hours for filter usage & AGENTS.md compliance.
func BuildAgentUsageAudit(windowHours int) AgentUsageAudit {
	if windowHours <= 0 {
		windowHours = 24
	}
	out := AgentUsageAudit{
		Readable:               true,
		WindowHours:            windowHours,
		FilterByMode:           make(map[string]int),
		LegacyPatterns:         make([]AgentUsagePattern, 0),
		UnwrappedHeavyPatterns: make([]AgentUsagePattern, 0),
		LargeReadCategories:    make([]AgentUsagePattern, 0),
		CoachingSignals:        make([]string, 0),
	}

	rootDir := TranscriptsDir()
	dirEntries, err := os.ReadDir(rootDir)
	if err != nil {
		if isPermissionError(err) {
			out.Readable = false
			out.UnreadablePath = rootDir
		}
		return out
	}

	selfConvID := strings.TrimSpace(os.Getenv("ANTIGRAVITY_CONVERSATION_ID"))
	cutoff := time.Now().Add(-time.Duration(windowHours) * time.Hour)
	legacyCounts := make(map[string]int)
	heavyCounts := make(map[string]int)
	largeReadCounts := make(map[string]int)

	for _, ent := range dirEntries {
		if !ent.IsDir() {
			continue
		}
		convID := ent.Name()
		if selfConvID != "" && convID == selfConvID {
			continue
		}
		tPath := filepath.Join(rootDir, convID, ".system_generated", "logs", "transcript.jsonl")
		info, statErr := os.Stat(tPath)
		if statErr != nil {
			if isPermissionError(statErr) && out.Readable {
				out.Readable = false
				out.UnreadablePath = rootDir
			}
			continue
		}
		if info.ModTime().Before(cutoff) {
			continue
		}

		f, openErr := os.Open(tPath)
		if openErr != nil {
			if isPermissionError(openErr) && out.Readable {
				out.Readable = false
				out.UnreadablePath = tPath
			}
			continue
		}

		out.SessionsScanned++
		sessionUsedFilter := false
		var pendingReads []string
		var sessionTees []*teeEvent
		lastRunSlug := ""
		runCmdIdx := 0

		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			rawLine := strings.TrimSpace(scanner.Text())
			if rawLine == "" {
				continue
			}
			var rec transcriptLine
			if json.Unmarshal([]byte(rawLine), &rec) != nil {
				continue
			}

			if rec.Type == "PLANNER_RESPONSE" {
				pendingReads = pendingReads[:0]
			}

			for _, tc := range rec.ToolCalls {
				switch tc.Name {
				case "run_command":
					out.TotalRunCommands++
					runCmdIdx++
					cmdLine := unquoteTranscriptArg(tc.Args, "CommandLine")
					if cmdLine == "" {
						continue
					}
					for i := range sessionTees {
						if !sessionTees[i].opened && (strings.Contains(cmdLine, sessionTees[i].path) || (sessionTees[i].baseName != "" && strings.Contains(cmdLine, sessionTees[i].baseName))) {
							sessionTees[i].opened = true
							out.TeeOpenedByAgent++
						}
					}

					segs := splitShellSegments(cmdLine)
					hasFilterPipe := false
					for _, seg := range segs {
						toks := tokenizeSegment(seg)
						if len(toks) == 0 {
							continue
						}
						bin := filepath.Base(toks[0])
						if bin == "ctx" || bin == "ai-filter" || bin == "agy-filter" || bin == "agy-openai" || bin == "agy-deepseek" || bin == "openai-filter" {
							m, _, _, _ := detectFilterModeFromTokens(toks)
							if m == "log" || m == "ask" {
								hasFilterPipe = true
							}
						}
					}
					wrappedSegment := false
					for _, seg := range segs {
						toks := tokenizeSegment(seg)
						if len(toks) == 0 {
							continue
						}
						bin := filepath.Base(toks[0])
						switch bin {
						case "ctx":
							wrappedSegment = true
							sessionUsedFilter = true
							out.FilterInvocations++
							mode, hasFlex, hasRedundantOA, wrappedArgs := detectFilterModeFromTokens(toks)
							out.FilterByMode[mode]++
							if hasFlex {
								out.FlexInvocations++
							}
							if hasRedundantOA {
								out.RedundantBackendFlags++
							}
							if mode == "repair-lock" {
								out.RepairLockCalls++
							}
							if mode == "run" {
								if len(wrappedArgs) > 0 && IsHookGuardedCommand(wrappedArgs) {
									out.HookGuardViolations++
								}
								slug := BuildTeeSlug(wrappedArgs)
								lastRunSlug = slug
								for i := range sessionTees {
									te := sessionTees[i]
									if !te.opened && !te.rerunLogged && te.slug == slug && runCmdIdx-te.runIdx <= 5 {
										te.rerunLogged = true
										out.TeeIgnoredReruns++
									}
								}
							}
						case "ai-filter", "agy-filter", "agy-openai", "agy-deepseek", "openai-filter":
							wrappedSegment = true
							sessionUsedFilter = true
							out.LegacyNameCalls++
							legacyCounts[bin]++
							mode, hasFlex, hasRedundantOA, wrappedArgs := detectFilterModeFromTokens(toks)
							out.FilterByMode[mode]++
							if hasFlex {
								out.FlexInvocations++
							}
							if hasRedundantOA {
								out.RedundantBackendFlags++
							}
							if mode == "repair-lock" {
								out.RepairLockCalls++
							}
							if mode == "run" {
								if len(wrappedArgs) > 0 && IsHookGuardedCommand(wrappedArgs) {
									out.HookGuardViolations++
								}
								lastRunSlug = BuildTeeSlug(wrappedArgs)
							}
						case "agy-filter-repair-lock":
							wrappedSegment = true
							out.LegacyNameCalls++
							legacyCounts[bin]++
							out.RepairLockCalls++
						default:
							if !hasFilterPipe {
								if label := detectUnwrappedHeavyPattern(seg); label != "" {
									out.UnwrappedHeavyCommands++
									heavyCounts[label]++
									if !wrappedSegment {
										slug := BuildTeeSlug(toks)
										for i := range sessionTees {
											te := sessionTees[i]
											if !te.opened && !te.rerunLogged && te.slug == slug && runCmdIdx-te.runIdx <= 5 {
												te.rerunLogged = true
												out.TeeIgnoredReruns++
											}
										}
									}
								}
							}
						}
					}

				case "read_file":
					out.TotalReadFileCalls++
					p := unquoteTranscriptArg(tc.Args, "Path")
					pendingReads = append(pendingReads, p)
					if p != "" {
						baseP := filepath.Base(p)
						for i := range sessionTees {
							if !sessionTees[i].opened && (p == sessionTees[i].path || (sessionTees[i].baseName != "" && baseP == sessionTees[i].baseName)) {
								sessionTees[i].opened = true
								out.TeeOpenedByAgent++
							}
						}
					}

				case "invoke_subagent":
					out.SubagentInvocations++
					tName := strings.ToLower(unquoteTranscriptArg(tc.Args, "TypeName"))
					roleLow := strings.ToLower(unquoteTranscriptArg(tc.Args, "Role"))
					modelLow := strings.ToLower(unquoteTranscriptArg(tc.Args, "Model"))
					isResearchRole := tName == "research" ||
						((strings.Contains(roleLow, "research") || strings.Contains(roleLow, "survey") || strings.Contains(roleLow, "log")) &&
							!strings.Contains(roleLow, "repair") && !strings.Contains(roleLow, "edit") &&
							!strings.Contains(roleLow, "fix") && !strings.Contains(roleLow, "crypto") &&
							!strings.Contains(roleLow, "ble") && !strings.Contains(roleLow, "ota"))
					if isResearchRole && (modelLow == "" || modelLow == "inherit" || modelLow == "pro") {
						out.ResearchNonFlashSub++
					}
				}
			}

			if rec.Content != "" && rec.Type == "GENERIC" {
				if m := reShowingLines.FindStringSubmatch(rec.Content); len(m) == 4 {
					startLn, err1 := strconv.Atoi(m[1])
					endLn, err2 := strconv.Atoi(m[2])
					var targetPath string
					if len(pendingReads) > 0 {
						targetPath = pendingReads[0]
						pendingReads = pendingReads[1:]
					}
					if err1 == nil && err2 == nil && endLn >= startLn {
						lineSpan := endLn - startLn + 1
						excluded, cat, isLogOrDiff := classifyReadFileCategory(targetPath)
						if !excluded {
							thresh := 300
							if isLogOrDiff {
								thresh = 200
							}
							if lineSpan > thresh {
								out.LargeReadFileCalls++
								largeReadCounts[cat]++
							}
						}
					}
				}

				for _, m := range reRohLogHint.FindAllStringSubmatch(rec.Content, -1) {
					if len(m) == 2 {
						p := strings.TrimSpace(m[1])
						out.TeeEmitted++
						sessionTees = append(sessionTees, &teeEvent{
							path:     p,
							baseName: filepath.Base(p),
							slug:     lastRunSlug,
							runIdx:   runCmdIdx,
						})
					}
				}

				if strings.Contains(rec.Content, "[ctx: FILTER_FAILED") ||
					strings.Contains(rec.Content, "[ctx] FILTER NICHT VERFÜGBAR") ||
					strings.Contains(rec.Content, "[ai-filter: FILTER_FAILED") ||
					strings.Contains(rec.Content, "[ai-filter] FILTER NICHT VERFÜGBAR") ||
					strings.Contains(rec.Content, "[agy-filter] FILTER NICHT VERFÜGBAR") ||
					strings.Contains(rec.Content, "Terminal-stdin (PTY) ohne Datei") {
					out.FilterFailureEvents++
				}
			}
		}
		_ = f.Close()

		if sessionUsedFilter {
			out.SessionsUsingFilter++
		}
	}

	out.LegacyPatterns = sortedPatternCounts(legacyCounts, 10)
	out.UnwrappedHeavyPatterns = sortedPatternCounts(heavyCounts, 10)
	out.LargeReadCategories = sortedPatternCounts(largeReadCounts, 10)
	out.CoachingSignals = buildCoachingSignals(out)
	return out
}

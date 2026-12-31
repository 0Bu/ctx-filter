package filter

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

// AgentUsagePattern counts occurrences of a sanitized pattern category.
type AgentUsagePattern = data.AgentUsagePattern

// AgentUsageAudit summarizes 24h agent compliance with AGENTS.md filter rules.
type AgentUsageAudit = data.AgentUsageAudit

var (
	reShowingLines     = regexp.MustCompile(`Showing lines (\d+)-(\d+) of (\d+)`)
	reRohLogHint       = regexp.MustCompile(`\[(?:Roh|Raw)-Log:\s*([^\]\r\n]+)\]`)
	reBackgroundTaskID = regexp.MustCompile(`(?i)background task with task id:\s*([^\s"'` + "`" + `.,;)]+)`)
	reEnvAssign        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	reSanitizerScript  = regexp.MustCompile(`^run-sanitizer(?:-fuzz)?-tests\.sh$`)
	reBrowserScript    = regexp.MustCompile(`^run-browser(?:-render)?-tests\S*$`)
	reNiceNumFlag      = regexp.MustCompile(`^-\d+$`)
)

type transcriptToolCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

type transcriptLine struct {
	Type      string               `json:"type"`
	CreatedAt string               `json:"created_at"`
	Content   string               `json:"content"`
	ToolCalls []transcriptToolCall `json:"tool_calls"`
}

// transcriptLineInWindow returns false only when createdAt parses as an
// RFC3339/RFC3339Nano timestamp strictly before cutoff. Missing or unparseable
// timestamps stay in-window for compatibility with older fixtures.
func transcriptLineInWindow(createdAt string, cutoff time.Time) bool {
	ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(createdAt))
	if err != nil {
		return true
	}
	return !ts.Before(cutoff)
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

func splitShellBy(s string, splitLists, splitPipes bool) []string {
	var segs []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	flush := func() {
		seg := strings.TrimSpace(cur.String())
		if seg != "" {
			segs = append(segs, seg)
		}
		cur.Reset()
	}

	for i := 0; i < len(s); i++ {
		ch := s[i]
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
			if splitLists && (ch == '\n' || ch == ';') {
				flush()
				continue
			}
			if ch == '|' {
				if i+1 < len(s) && s[i+1] == '|' {
					if splitLists {
						flush()
						i++
						continue
					}
					cur.WriteByte(ch)
					cur.WriteByte(s[i+1])
					i++
					continue
				}
				if splitPipes {
					flush()
					continue
				}
			}
			if splitLists && ch == '&' && i+1 < len(s) && s[i+1] == '&' {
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

type heredocDelim struct {
	delim       string
	allowIndent bool
}

func extractUnquotedHeredocDelims(ln string) []heredocDelim {
	var delims []heredocDelim
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(ln); i++ {
		ch := ln[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		if ch == '#' && (i == 0 || ln[i-1] == ' ' || ln[i-1] == '\t') {
			break
		}
		if ch == '<' && i+1 < len(ln) && ln[i+1] == '<' {
			if i+2 < len(ln) && ln[i+2] == '<' {
				i += 2
				continue
			}
			j := i + 2
			allowIndent := false
			if j < len(ln) && ln[j] == '-' {
				allowIndent = true
				j++
			}
			for j < len(ln) && (ln[j] == ' ' || ln[j] == '\t') {
				j++
			}
			var word strings.Builder
			wSingle, wDouble, wEsc := false, false, false
			for j < len(ln) {
				c := ln[j]
				if wEsc {
					word.WriteByte(c)
					wEsc = false
					j++
					continue
				}
				if c == '\\' && !wSingle {
					wEsc = true
					j++
					continue
				}
				if c == '\'' && !wDouble {
					wSingle = !wSingle
					j++
					continue
				}
				if c == '"' && !wSingle {
					wDouble = !wDouble
					j++
					continue
				}
				if !wSingle && !wDouble && (c == ' ' || c == '\t' || c == ';' || c == '|' || c == '&' || c == '>' || c == '<' || c == '(' || c == ')') {
					break
				}
				word.WriteByte(c)
				j++
			}
			if d := word.String(); d != "" {
				delims = append(delims, heredocDelim{delim: d, allowIndent: allowIndent})
			}
			i = j - 1
		}
	}
	return delims
}

func stripHeredocBodiesFiltered(cmdLine string, keepBody func(headerLine string) bool) string {
	if !strings.Contains(cmdLine, "\n") || !strings.Contains(cmdLine, "<<") {
		return cmdLine
	}
	lines := strings.Split(strings.ReplaceAll(cmdLine, "\r\n", "\n"), "\n")
	var out []string
	var activeDelims []heredocDelim
	for _, ln := range lines {
		if len(activeDelims) > 0 {
			cur := activeDelims[0]
			check := ln
			if cur.allowIndent {
				check = strings.TrimLeft(ln, "\t")
			}
			if check == cur.delim {
				activeDelims = activeDelims[1:]
			}
			continue
		}
		out = append(out, ln)
		if keepBody != nil && keepBody(ln) {
			continue
		}
		activeDelims = append(activeDelims, extractUnquotedHeredocDelims(ln)...)
	}
	return strings.Join(out, "\n")
}

func stripHeredocBodies(cmdLine string) string {
	return stripHeredocBodiesFiltered(cmdLine, nil)
}

func splitCommandLists(cmdLine string) []string {
	return splitShellBy(stripHeredocBodies(cmdLine), true, false)
}

func splitPipelineStages(listElem string) []string {
	return splitShellBy(listElem, false, true)
}

func isLocalExtractorBin(bin string) bool {
	switch strings.ToLower(strings.TrimSpace(bin)) {
	case "head", "tail", "sed", "rg", "grep", "awk", "wc", "jq", "cut", "sort", "uniq":
		return true
	default:
		return false
	}
}

func isRealTeeHintPath(p string) bool {
	p = strings.TrimSpace(p)
	if !filepath.IsAbs(p) || !strings.HasSuffix(p, ".log") || !strings.Contains(p, "/tee/") {
		return false
	}
	return !strings.ContainsAny(p, "<>\"'\t ")
}

func markTeeOpenedBySearch(args []string, sessionTees []*teeEvent) int {
	if len(args) == 0 || len(sessionTees) == 0 {
		return 0
	}
	if args[0] != "search" && args[0] != "grep" {
		return 0
	}
	opts, ok := parseTeeSearch(args[1:])
	if !ok {
		return 0
	}
	target := strings.Trim(opts.file, `"'`)
	if target == "latest" {
		latest := sessionTees[len(sessionTees)-1]
		if latest.opened {
			return 0
		}
		latest.opened = true
		if latest.beforeCutoff {
			return 0
		}
		return 1
	}
	opened := 0
	targetBase := filepath.Base(target)
	for i := range sessionTees {
		if !sessionTees[i].opened && (target == sessionTees[i].path || (sessionTees[i].baseName != "" && targetBase == sessionTees[i].baseName)) {
			sessionTees[i].opened = true
			if !sessionTees[i].beforeCutoff {
				opened++
			}
		}
	}
	return opened
}

func tokenizeSegment(seg string) []string {
	_, fields, ok := splitShellWords(seg)
	if !ok {
		return nil
	}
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
		case tok == "--local-only" || tok == "--no-fallback" || tok == "--version" || tok == "-v":
			i++
		case strings.ContainsAny(tok, "<>"):
			i++
		default:
			mode = strings.ToLower(tok)
			if (mode == "run" || mode == "tee") && i+1 < len(toks) {
				wrappedRunArgs = toks[i+1:]
			} else if mode == "tui" || mode == "watch" || strings.HasPrefix(mode, "-") {
				mode = "tui"
			}
			// Audit reports contain category names only, never arbitrary argv.
			switch mode {
			case "run", "log", "read", "map", "diff", "hygiene", "commit", "ask", "tee",
				"rewrite", "hook", "repair-lock", "stats", "tui", "version", "help":
			default:
				mode = "unknown"
			}
			return mode, hasFlex, hasRedundantOpenAI, wrappedRunArgs
		}
	}
	return "tui", hasFlex, hasRedundantOpenAI, nil
}

func isSelfCtxFilterCommand(cmd string) bool {
	for _, field := range strings.Fields(cmd) {
		if isSelfWorkspaceCWD(strings.Trim(field, `"'`)) {
			return true
		}
	}
	if strings.Contains(cmd, "./cmd/ctx") || strings.Contains(cmd, "./cmd/ai-filter") || strings.Contains(cmd, "./internal/filter") {
		return true
	}
	return false
}

// --oneline changes the commit formatting but still prints the patch.
// An explicit patch flag can also accompany a stat summary.
func gitShowMetadataOnly(args []string) bool {
	summary, patch := false, false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") && strings.Contains(arg, ":") {
			return false
		}
		name, _, _ := strings.Cut(arg, "=")
		switch name {
		case "-s", "--no-patch":
			summary, patch = true, false
		case "--stat", "--name-only", "--name-status", "--numstat", "--shortstat":
			summary = true
		case "-p", "-u", "--patch", "--patch-with-stat", "--patch-with-raw", "--word-diff", "--color-words":
			patch = true
		}
	}
	return summary && !patch
}

func matchHeavyScriptBase(base string) string {
	switch base {
	case "idf-docker.sh",
		"matter-docker.sh",
		"matter-ninja.sh",
		"check-local.sh",
		"run-mock-tests.sh",
		"test-build-contracts.sh",
		"repo-lint.sh",
		"ci-build-all.sh",
		"local-ci.sh",
		"push_checks.py",
		"run-local-checks.py",
		"run-local-release-checks.sh",
		"run-runtime-integration-tests.sh":
		return base
	}
	if reSanitizerScript.MatchString(base) {
		return "run-sanitizer-tests"
	}
	if reBrowserScript.MatchString(base) {
		return "run-browser-tests"
	}
	return ""
}

func unwrapLaunchers(toks []string) ([]string, bool) {
	i := 0
	for i < len(toks) {
		for i < len(toks) && reEnvAssign.MatchString(toks[i]) {
			i++
		}
		if i >= len(toks) {
			return nil, true
		}
		base := filepath.Base(toks[i])
		switch base {
		case "env":
			i++
			for i < len(toks) {
				tok := toks[i]
				if tok == "--" {
					i++
					break
				}
				if tok == "-u" || tok == "-S" || tok == "-C" || tok == "--unset" || tok == "--chdir" || tok == "--split-string" {
					i += 2
					continue
				}
				if strings.HasPrefix(tok, "-") || reEnvAssign.MatchString(tok) {
					i++
					continue
				}
				break
			}
		case "command":
			i++
			for i < len(toks) {
				tok := toks[i]
				if tok == "-v" || tok == "-V" {
					return nil, false
				}
				if tok == "--" {
					i++
					break
				}
				if strings.HasPrefix(tok, "-") {
					i++
					continue
				}
				break
			}
		case "time":
			i++
			for i < len(toks) && strings.HasPrefix(toks[i], "-") {
				if toks[i] == "--" {
					i++
					break
				}
				i++
			}
		case "nohup":
			i++
		case "nice":
			i++
			for i < len(toks) {
				tok := toks[i]
				if tok == "-n" || tok == "--adjustment" {
					i += 2
					continue
				}
				if strings.HasPrefix(tok, "--adjustment=") || reNiceNumFlag.MatchString(tok) {
					i++
					continue
				}
				break
			}
		case "timeout":
			i++
			for i < len(toks) {
				tok := toks[i]
				if tok == "--" {
					i++
					break
				}
				if tok == "-k" || tok == "-s" || tok == "--kill-after" || tok == "--signal" {
					i += 2
					continue
				}
				if strings.HasPrefix(tok, "-") {
					i++
					continue
				}
				break
			}
			if i < len(toks) {
				// Skip duration positional argument.
				i++
			}
		default:
			return toks[i:], true
		}
	}
	return nil, true
}

func isASCIIUint(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isASCIINonNegNumber(s string) bool {
	if s == "" {
		return false
	}
	seenDot := false
	seenDigit := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= '0' && ch <= '9' {
			seenDigit = true
			continue
		}
		if ch == '.' && !seenDot {
			seenDot = true
			continue
		}
		return false
	}
	return seenDigit
}

func collectUnwrappedHeavyLabels(cmdLine string) []string {
	var labels []string
	for _, listElem := range splitCommandLists(cmdLine) {
		segs := splitPipelineStages(listElem)
		hasFilterPipe := false
		hasLocalExtractorPipe := false
		for stageIdx, seg := range segs {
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
			} else if stageIdx > 0 && isLocalExtractorBin(bin) {
				hasLocalExtractorPipe = true
			}
		}
		for _, seg := range segs {
			toks := tokenizeSegment(seg)
			if len(toks) == 0 {
				continue
			}
			bin := filepath.Base(toks[0])
			switch bin {
			case "ctx", "ai-filter", "agy-filter", "agy-openai", "agy-deepseek", "openai-filter", "agy-filter-repair-lock":
				continue
			default:
				if hasFilterPipe {
					continue
				}
				if label := detectUnwrappedHeavyPattern(seg); label != "" {
					if hasLocalExtractorPipe && (label == "git show" || label == "nm" || label == "objdump" ||
						(label == "idf-docker.sh" && isDockerWrappedInspectionCmd(seg))) {
						continue
					}
					labels = append(labels, label)
				}
			}
		}
	}
	return labels
}

func matchHeavyTokens(toks []string) string {
	rem, ok := unwrapLaunchers(toks)
	if !ok || len(rem) == 0 {
		return ""
	}
	cmdTok := rem[0]
	if isCtxOrLegacyBinary(cmdTok) {
		return ""
	}
	base := filepath.Base(cmdTok)
	// Keep machine-readable streams out of automatic wrapping and usage warnings.
	for i, arg := range rem[1:] {
		flag, value, _ := strings.Cut(arg, "=")
		switch flag {
		case "-json", "--json", "--jsonl", "--ndjson":
			if value != "false" {
				return ""
			}
		case "--message-format", "--format", "-f", "--output", "-o", "--reporter":
			if value == "" && i+2 < len(rem) {
				value = rem[i+2]
			}
			if strings.HasPrefix(value, "json") || value == "ndjson" {
				return ""
			}
		}
	}
	if s := matchHeavyScriptBase(base); s != "" {
		return s
	}

	switch {
	case base == "sh" || base == "bash" || base == "zsh" || base == "dash":
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if tok == "--" {
				if i+1 < len(rem) {
					return matchHeavyScriptBase(filepath.Base(rem[i+1]))
				}
				return ""
			}
			if tok == "-o" || tok == "+o" {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-o") || strings.HasPrefix(tok, "+o") {
				continue
			}
			if tok == "--noexec" {
				return ""
			}
			if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "+") {
				if !strings.HasPrefix(tok, "--") &&
					(strings.Contains(tok, "c") || (strings.HasPrefix(tok, "-") && strings.Contains(tok, "n"))) {
					return ""
				}
				continue
			}
			return matchHeavyScriptBase(filepath.Base(tok))
		}
		return ""

	case base == "python" || strings.HasPrefix(base, "python3"):
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if tok == "--" {
				if i+1 < len(rem) {
					return matchHeavyScriptBase(filepath.Base(rem[i+1]))
				}
				return ""
			}
			if tok == "-c" || strings.HasPrefix(tok, "-c") {
				return ""
			}
			if tok == "-m" {
				if i+1 < len(rem) && rem[i+1] == "pytest" {
					return "pytest"
				}
				return ""
			}
			if tok == "-W" || tok == "-X" {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-") {
				continue
			}
			return matchHeavyScriptBase(filepath.Base(tok))
		}
		return ""

	case base == "uv":
		i := 1
		for i < len(rem) && strings.HasPrefix(rem[i], "-") {
			if rem[i] == "--directory" || rem[i] == "--project" || rem[i] == "--python" {
				i += 2
				continue
			}
			i++
		}
		if i < len(rem) && rem[i] == "run" {
			i++
			for i < len(rem) {
				tok := rem[i]
				if tok == "--" {
					i++
					break
				}
				if tok == "--with" || tok == "--python" || tok == "--directory" || tok == "-p" || tok == "-w" {
					i += 2
					continue
				}
				if strings.HasPrefix(tok, "-") {
					i++
					continue
				}
				break
			}
			if i < len(rem) {
				return matchHeavyTokens(rem[i:])
			}
		}
		return ""

	case base == "make" || base == "gmake":
		hasTarget := false
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if tok == "--" {
				for _, arg := range rem[i+1:] {
					if reEnvAssign.MatchString(arg) {
						continue
					}
					if arg == "check" || arg == "test" {
						hasTarget = true
					}
				}
				break
			}
			if tok == "-C" || tok == "-f" || tok == "-I" || tok == "-o" || tok == "-W" {
				i++
				continue
			}
			if tok == "-j" || tok == "--jobs" {
				if i+1 < len(rem) && isASCIIUint(rem[i+1]) {
					i++
				}
				continue
			}
			if tok == "-l" || tok == "--load-average" {
				if i+1 < len(rem) && isASCIINonNegNumber(rem[i+1]) {
					i++
				}
				continue
			}
			if tok == "--dry-run" || tok == "--just-print" || tok == "--recon" || tok == "--question" {
				return ""
			}
			if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") {
				for k := 1; k < len(tok); k++ {
					switch tok[k] {
					case 'n', 'q':
						return ""
					case 'C', 'f', 'I', 'o', 'W', 'j', 'l':
						k = len(tok)
					}
				}
				continue
			}
			if strings.HasPrefix(tok, "-") || reEnvAssign.MatchString(tok) {
				continue
			}
			if tok == "check" || tok == "test" {
				hasTarget = true
			}
		}
		if hasTarget {
			return "make check"
		}
		return ""

	case base == "gh":
		var subs []string
		subEnd := len(rem)
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if tok == "-R" || tok == "--repo" || tok == "--hostname" {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-") {
				continue
			}
			subs = append(subs, tok)
			if len(subs) == 2 {
				subEnd = i + 1
				break
			}
		}
		if len(subs) == 2 && subs[0] == "run" && subs[1] == "view" {
			hasLog := false
			hasStructured := false
			for _, arg := range rem[subEnd:] {
				if arg == "--log" || arg == "--log-failed" {
					hasLog = true
				} else if arg == "--json" || strings.HasPrefix(arg, "--json=") || arg == "--jq" || strings.HasPrefix(arg, "--jq=") || arg == "-q" {
					hasStructured = true
				}
			}
			if hasStructured && !hasLog {
				return ""
			}
			return "gh run view"
		}
		return ""

	case base == "pytest" || base == "py.test":
		return "pytest"

	case base == "go":
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if strings.HasPrefix(tok, "-") {
				continue
			}
			if tok == "test" {
				return "go test"
			}
			return ""
		}
		return ""

	case base == "npm":
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if tok == "--prefix" || tok == "-C" || tok == "--workspace" || tok == "-w" {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-") {
				continue
			}
			if tok == "test" || tok == "t" {
				return "npm test"
			}
			return ""
		}
		return ""

	case base == "cargo":
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if strings.HasPrefix(tok, "+") {
				continue
			}
			if tok == "--manifest-path" || tok == "-C" || tok == "--package" || tok == "-p" {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-") {
				continue
			}
			if tok == "test" {
				return "cargo test"
			}
			if tok == "build" {
				return "cargo build"
			}
			return ""
		}
		return ""

	case base == "git":
		subIdx := -1
		for i := 1; i < len(rem); i++ {
			tok := rem[i]
			if tok == "-C" || tok == "-c" || tok == "--git-dir" || tok == "--work-tree" || tok == "--namespace" || tok == "--super-prefix" || tok == "--config-env" {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-") {
				continue
			}
			subIdx = i
			break
		}
		if subIdx >= 0 && rem[subIdx] == "show" {
			if gitShowMetadataOnly(rem[subIdx+1:]) {
				return ""
			}
			return "git show"
		}
		return ""

	case (base == "nm" || strings.HasSuffix(base, "-nm")) && len(rem) >= 2:
		return "nm"

	case (base == "objdump" || strings.HasSuffix(base, "-objdump")) && len(rem) >= 2:
		return "objdump"
	}
	return ""
}

func detectUnwrappedHeavyPattern(seg string) string {
	if seg == "" || isSelfCtxFilterCommand(seg) {
		return ""
	}
	if IsHookGuardedCommand([]string{seg}) || reSensitiveKeyHint.MatchString(seg) {
		return ""
	}
	_, unquoted, ok := splitShellWords(seg)
	if !ok || len(unquoted) == 0 {
		return ""
	}
	return matchHeavyTokens(unquoted)
}

func segmentEditsFiles(toks []string) bool {
	rem, ok := unwrapLaunchers(toks)
	if !ok || len(rem) == 0 {
		return false
	}
	base := strings.ToLower(filepath.Base(rem[0]))
	if base == "idf-docker.sh" || base == "matter-docker.sh" {
		i := 1
		for i < len(rem) && (rem[i] == "--" || strings.HasPrefix(rem[i], "-")) {
			i++
		}
		if i >= len(rem) {
			return false
		}
		rem = rem[i:]
		base = strings.ToLower(filepath.Base(rem[0]))
	}
	args := rem[1:]
	switch {
	case base == "clang-format" || strings.HasPrefix(base, "clang-format-"):
		return slices.Contains(args, "-i") || slices.Contains(args, "--in-place")
	case base == "gofmt" || base == "goimports":
		return slices.Contains(args, "-w")
	case base == "sed":
		for _, a := range args {
			if a == "--" {
				break
			}
			if a == "-i" || a == "--in-place" || strings.HasPrefix(a, "-i") || strings.HasPrefix(a, "--in-place=") {
				return true
			}
		}
		return false
	case base == "git":
		for i := 0; i < len(args); i++ {
			a := args[i]
			if a == "-C" || a == "-c" || a == "--git-dir" || a == "--work-tree" || a == "--namespace" || a == "--super-prefix" || a == "--config-env" {
				i++
				continue
			}
			if strings.HasPrefix(a, "-") {
				continue
			}
			switch a {
			case "apply", "am", "checkout", "restore", "reset", "revert", "cherry-pick", "rebase", "merge", "clean":
				return true
			default:
				return false
			}
		}
		return false
	case base == "patch":
		return !slices.Contains(args, "--dry-run") && !slices.Contains(args, "--version") && !slices.Contains(args, "--help")
	case base == "ruff":
		return (slices.Contains(args, "format") && !slices.Contains(args, "--check") && !slices.Contains(args, "--diff")) ||
			slices.Contains(args, "--fix")
	case base == "prettier":
		return slices.Contains(args, "--write") || slices.Contains(args, "-w")
	case base == "eslint":
		return slices.Contains(args, "--fix")
	case base == "black":
		hasPath := false
		for _, a := range args {
			if !strings.HasPrefix(a, "-") {
				hasPath = true
				break
			}
		}
		return hasPath && !slices.Contains(args, "--check") && !slices.Contains(args, "--diff")
	case base == "autopep8":
		return slices.Contains(args, "-i") || slices.Contains(args, "--in-place")
	case base == "go":
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			return a == "fmt" || a == "generate"
		}
		return false
	}
	return false
}

func hasFilterFailureMarker(content string) bool {
	for rawLine := range strings.Lines(content) {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[ctx: FILTER_FAILED") ||
			strings.HasPrefix(line, "[ctx] FILTER NICHT VERFÜGBAR") ||
			strings.HasPrefix(line, "[ctx] FILTER UNAVAILABLE") ||
			strings.HasPrefix(line, "[ai-filter: FILTER_FAILED") ||
			strings.HasPrefix(line, "[ai-filter] FILTER NICHT VERFÜGBAR") ||
			strings.HasPrefix(line, "[agy-filter] FILTER NICHT VERFÜGBAR") ||
			strings.HasPrefix(line, "Terminal-stdin (PTY) ohne Datei") {
			return true
		}
		if (strings.HasPrefix(line, "[ctx] ") ||
			strings.HasPrefix(line, "[ai-filter] ") ||
			strings.HasPrefix(line, "[agy-filter] ")) &&
			(strings.Contains(line, "Terminal-stdin (PTY) ohne Datei") ||
				strings.Contains(line, "stdin ist ein Terminal (PTY)") ||
				strings.Contains(line, "stdin is a terminal (PTY)")) {
			return true
		}
	}
	return false
}

func classifyReadFileCategory(path string) (excluded bool, category string, isLogOrDiff bool) {
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "skill.md", "agents.md", "gemini.md", "sidecar.json":
		return true, "", false
	}
	low := strings.ToLower(path)
	if strings.HasSuffix(low, ".log") || base == "output.txt" || base == "budgets.json" || strings.Contains(base, "review_bundle") {
		return false, "log_or_output", true
	}
	if strings.HasSuffix(low, ".patch") || strings.HasSuffix(low, ".diff") || strings.HasSuffix(low, ".map") {
		return false, "patch_or_diff", true
	}
	return false, "code_or_doc", false
}

var (
	researchExclusionTokens = map[string]bool{
		"repair": true, "repairs": true, "repairing": true, "repairer": true, "repairers": true,
		"edit": true, "edits": true, "editing": true, "editor": true, "editors": true,
		"fix": true, "fixes": true, "fixing": true, "fixer": true, "fixers": true, "hotfix": true, "hotfixes": true,
		"crypto": true, "cryptographic": true, "cryptography": true,
		"ble":    true,
		"ota":    true,
		"review": true, "reviews": true, "reviewing": true, "reviewer": true, "reviewers": true,
		"audit": true, "audits": true, "auditing": true, "auditor": true, "auditors": true,
		"safety":   true,
		"security": true,
		"checker":  true, "checkers": true,
		"verifier": true, "verifiers": true,
	}
	researchKeywordTokens = map[string]bool{
		"research": true, "researcher": true, "researchers": true, "researching": true,
	}
	surveyKeywordTokens = map[string]bool{
		"survey": true, "surveys": true, "surveyor": true, "surveyors": true, "surveying": true,
	}
	logKeywordTokens = map[string]bool{
		"log": true, "logs": true,
	}
)

func splitAuditRoleTokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(strings.TrimSpace(s)), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	})
}

// classifyPureResearchSubagent matches pure research/survey/log subagents without
// Flash tiering and returns a closed-enum anonymized category for audit JSON.
func classifyPureResearchSubagent(typeName, role, model string) (bool, string) {
	tName := strings.ToLower(strings.TrimSpace(typeName))
	if tName == "browser" || tName == "image-generator" {
		return false, ""
	}
	typeTokens := splitAuditRoleTokens(tName)
	roleTokens := splitAuditRoleTokens(role)
	for _, tok := range typeTokens {
		if researchExclusionTokens[tok] {
			return false, ""
		}
	}
	for _, tok := range roleTokens {
		if researchExclusionTokens[tok] {
			return false, ""
		}
	}

	typeIsResearch := tName == "research"
	var hasResearch, hasSurvey, hasLog bool
	for _, tok := range roleTokens {
		if researchKeywordTokens[tok] {
			hasResearch = true
		}
		if surveyKeywordTokens[tok] {
			hasSurvey = true
		}
		if logKeywordTokens[tok] {
			hasLog = true
		}
	}
	if !typeIsResearch && !hasResearch && !hasSurvey && !hasLog {
		return false, ""
	}

	modelLow := strings.ToLower(strings.TrimSpace(model))
	if modelLow != "" && modelLow != "inherit" && modelLow != "pro" {
		return false, ""
	}
	modelBucket := "unset"
	if modelLow == "inherit" || modelLow == "pro" {
		modelBucket = modelLow
	}
	if typeIsResearch {
		return true, "type:research/model=" + modelBucket
	}

	var roleTriggers []string
	if hasResearch {
		roleTriggers = append(roleTriggers, "research")
	}
	if hasSurvey {
		roleTriggers = append(roleTriggers, "survey")
	}
	if hasLog {
		roleTriggers = append(roleTriggers, "log")
	}
	typeBucket := "other"
	if tName == "self" {
		typeBucket = "self"
	}
	return true, fmt.Sprintf("role:%s/type=%s/model=%s", strings.Join(roleTriggers, "+"), typeBucket, modelBucket)
}

func isPureResearchSubagent(typeName, role string) bool {
	matched, _ := classifyPureResearchSubagent(typeName, role, "")
	return matched
}

func isAuditExemptReadPath(targetPath string, sessionInSelfRepo bool) bool {
	if targetPath == "" {
		return false
	}
	if isSelfWorkspaceCWD(targetPath) {
		return true
	}
	if IsSensitivePath(targetPath) {
		return true
	}
	sl := filepath.ToSlash(filepath.Clean(targetPath))
	low := strings.ToLower(sl)
	if strings.Contains(sl, "/.gemini/antigravity/brain/") && strings.HasSuffix(low, ".md") {
		return true
	}
	if sessionInSelfRepo && strings.Contains(sl, "/.gemini/antigravity/brain/") && strings.Contains(sl, "/.system_generated/") {
		return true
	}
	return false
}

func buildCoachingSignals(a AgentUsageAudit) []string {
	var sigs []string
	if a.LegacyNameCalls > 0 {
		sigs = append(sigs, data.Trf(
			"%d Alt-Namen-Aufruf(e) (z. B. ai-filter/agy-filter/openai-filter) in 24h — überall nur noch ctx verwenden.",
			"%d legacy binary call(s) (e.g. ai-filter/agy-filter/openai-filter) in 24h — use only ctx everywhere.",
			a.LegacyNameCalls))
	}
	if a.HookGuardViolations > 0 {
		sigs = append(sigs, data.Trf(
			"%d Hook-Guard-Verstöß(e) (ctx run um espsecure/gh pr/git push) — AGENTS.md Ausnahmepflicht betonen.",
			"%d hook-guard violation(s) (ctx run wrapping espsecure/gh pr/git push) — emphasize AGENTS.md exception rule.",
			a.HookGuardViolations))
	}
	if a.UnwrappedHeavyCommands > 0 {
		var top []string
		for i, p := range a.UnwrappedHeavyPatterns {
			if i >= 3 {
				break
			}
			top = append(top, fmt.Sprintf("%s (%d×)", p.Pattern, p.Count))
		}
		sigs = append(sigs, data.Trf(
			"%d schwere Kommandos ohne ctx run (%s) — AGENTS.md Abschnitt 1 schärfer formulieren.",
			"%d heavy command(s) without ctx run (%s) — tighten AGENTS.md section 1.",
			a.UnwrappedHeavyCommands, strings.Join(top, ", ")))
	}
	if a.TeeIgnoredReruns > 0 {
		sigs = append(sigs, data.Trf(
			"[Roh-Log: <pfad>] nur %d/%d× geöffnet (%d ignorierte Re-Runs) — AGENTS.md tee-Regel noch stärker hervorheben.",
			"[Raw-Log: <path>] opened only %d/%d× (%d ignored re-runs) — emphasize AGENTS.md tee rule.",
			a.TeeOpenedByAgent, a.TeeEmitted, a.TeeIgnoredReruns))
	}
	if a.LargeReadFileCalls >= 3 {
		var cats []string
		for i, c := range a.LargeReadCategories {
			if i >= 3 {
				break
			}
			cats = append(cats, fmt.Sprintf("%s %d×", c.Pattern, c.Count))
		}
		if len(cats) > 0 {
			sigs = append(sigs, data.Trf(
				"%d große read_file-Aufrufe (%s) — ctx read / map aus AGENTS.md Abschnitt 2 stärker nutzen.",
				"%d large read_file calls (%s) — prefer ctx read / map per AGENTS.md section 2.",
				a.LargeReadFileCalls, strings.Join(cats, ", ")))
		} else {
			sigs = append(sigs, data.Trf(
				"%d große read_file-Aufrufe (>200/300 Zeilen) — ctx read / map aus AGENTS.md Abschnitt 2 stärker nutzen.",
				"%d large read_file calls (>200/300 lines) — prefer ctx read / map per AGENTS.md section 2.",
				a.LargeReadFileCalls))
		}
	}
	if a.RedundantBackendFlags > 0 {
		sigs = append(sigs, data.Trf(
			"%d redundante --backend openai/luna Flags — Standard-Backend ist bereits gpt-6-luna.",
			"%d redundant --backend openai/luna flag(s) — default backend is already gpt-6-luna.",
			a.RedundantBackendFlags))
	}
	if a.ResearchNonFlashSub > 0 {
		var cats []string
		for i, c := range a.ResearchNonFlashCategories {
			if i >= 3 {
				break
			}
			cats = append(cats, fmt.Sprintf("%s %d×", c.Pattern, c.Count))
		}
		if len(cats) > 0 {
			sigs = append(sigs, data.Trf(
				"%d Recherche-/Survey-Subagent(en) ohne Model=\"flash\"/\"flash_lite\" (%s) — AGENTS.md Abschnitt 5 (Subagent-Tiering) prüfen.",
				"%d research/survey subagent(s) without Model=\"flash\"/\"flash_lite\" (%s) — check AGENTS.md subagent tiering.",
				a.ResearchNonFlashSub, strings.Join(cats, ", ")))
		} else {
			sigs = append(sigs, data.Trf(
				"%d Recherche-/Survey-Subagent(en) ohne Model=\"flash\"/\"flash_lite\" — AGENTS.md Abschnitt 5 (Subagent-Tiering) prüfen.",
				"%d research/survey subagent(s) without Model=\"flash\"/\"flash_lite\" — check AGENTS.md subagent tiering.",
				a.ResearchNonFlashSub))
		}
	}
	return sigs
}

type teeEvent struct {
	path          string
	baseName      string
	slug          string
	cmdSig        string
	bypassSandbox bool
	runIdx        int
	opened        bool
	editedAfter   bool
	rerunLogged   bool
	beforeCutoff  bool
}

type pendingRunCmd struct {
	heavyLabels   []string
	slug          string
	cmdSig        string
	bypassSandbox bool
	runIdx        int
	hookRewritten bool
	beforeCutoff  bool
}

type pendingReadCmd struct {
	path         string
	beforeCutoff bool
}

type pendingManageTaskCmd struct {
	action string
	taskID string
}

func matcherMatchesRunCommand(matcher string) bool {
	if len(matcher) == 0 || len(matcher) > 256 || strings.ContainsRune(matcher, '{') {
		return false
	}
	if _, err := regexp.Compile(matcher); err != nil {
		return false
	}
	anchored, err := regexp.Compile("^(?:" + matcher + ")$")
	return err == nil && anchored.MatchString("run_command")
}

func hookCommandTargetsAntigravity(cmd string) bool {
	_, toks, ok := splitShellWords(cmd)
	if !ok || len(toks) < 3 || slices.Contains(toks, "CTX_FILTER_NO_REWRITE=1") {
		return false
	}
	rem, ok := unwrapLaunchers(toks)
	if !ok || len(rem) < 3 || filepath.Base(rem[0]) != "ctx" {
		return false
	}
	i := 1
	for i < len(rem) {
		tok := rem[i]
		if tok == "--backend" || tok == "-b" {
			i += 2
			continue
		}
		if strings.HasPrefix(tok, "--backend=") || tok == "--local-only" || tok == "--no-fallback" {
			i++
			continue
		}
		if tok != "hook" {
			return false
		}
		i++
		for i < len(rem) {
			arg := rem[i]
			switch {
			case arg == "--bin" && i+1 < len(rem):
				i += 2
			case strings.HasPrefix(arg, "--bin=") || arg == "--local-only":
				i++
			case strings.HasPrefix(arg, "-"):
				i++
			default:
				return arg == "pre-tool" || arg == "antigravity"
			}
		}
		return false
	}
	return false
}

func hasActiveCtxRewriteHook() bool {
	p := filepath.Join(HomeDir(), ".gemini", "config", "hooks.json")
	raw, err := readRegularFile(p, 256*1024)
	if err != nil {
		return false
	}
	var doc map[string]map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	entries := doc["ctx-rewrite"]["PreToolUse"]
	for _, ent := range entries {
		if !matcherMatchesRunCommand(ent.Matcher) {
			continue
		}
		for _, hk := range ent.Hooks {
			if hookCommandTargetsAntigravity(hk.Command) {
				return true
			}
		}
	}
	return false
}

func isInspectionToolBin(tok string) bool {
	base := strings.ToLower(filepath.Base(tok))
	return base == "nm" || strings.HasSuffix(base, "-nm") ||
		base == "objdump" || strings.HasSuffix(base, "-objdump")
}

func isDockerWrappedInspectionCmd(seg string) bool {
	_, unquoted, ok := splitShellWords(seg)
	if !ok || len(unquoted) == 0 {
		return false
	}
	rem, ok := unwrapLaunchers(unquoted)
	if !ok || len(rem) == 0 {
		return false
	}
	idx := 0
	base := filepath.Base(rem[0])
	if base == "sh" || base == "bash" || base == "zsh" || base == "dash" {
		idx++
		for idx < len(rem) {
			tok := rem[idx]
			if tok == "--" {
				idx++
				break
			}
			if tok == "-o" || tok == "+o" {
				idx += 2
				continue
			}
			if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "+") {
				if !strings.HasPrefix(tok, "--") && strings.Contains(tok, "c") {
					return false
				}
				idx++
				continue
			}
			break
		}
	}
	if idx >= len(rem) || filepath.Base(rem[idx]) != "idf-docker.sh" {
		return false
	}
	for _, arg := range rem[idx+1:] {
		if arg == "--" || strings.HasPrefix(arg, "-") {
			continue
		}
		return isInspectionToolBin(arg)
	}
	return false
}

func parseTranscriptBool(args map[string]any, key string) bool {
	if args == nil {
		return false
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return false
	}
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(strings.Trim(v, `"`)), "true")
	default:
		return false
	}
}

func normalizeCommandSig(toks []string) string {
	if len(toks) == 0 {
		return ""
	}
	norm := make([]string, 0, len(toks))
	for i, tok := range toks {
		if i == 0 {
			norm = append(norm, filepath.Base(tok))
		} else {
			norm = append(norm, tok)
		}
	}
	return strings.Join(norm, " ")
}

func isOtherRepoFilePath(p string) bool {
	if p == "" {
		return false
	}
	sl := filepath.ToSlash(filepath.Clean(p))
	if isSelfWorkspaceCWD(sl) {
		return false
	}
	if strings.HasPrefix(sl, "/tmp/") || strings.HasPrefix(sl, "/var/folders/") ||
		strings.Contains(sl, "/.gemini/") || strings.Contains(sl, "/.local/state/") ||
		strings.Contains(sl, "/tee/") {
		return false
	}
	return strings.HasPrefix(sl, "/")
}

func extractBackgroundTaskDescription(content string) string {
	for line := range strings.Lines(content) {
		trimmed := strings.TrimSpace(line)
		if desc, ok := strings.CutPrefix(trimmed, "Task Description:"); ok {
			return strings.TrimSpace(desc)
		}
	}
	return ""
}

func extractBackgroundTaskID(content string) string {
	if m := reBackgroundTaskID.FindStringSubmatch(content); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func isManageTaskResponseContent(content string) bool {
	for line := range strings.Lines(content) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "Created At:") || strings.HasPrefix(trimmed, "Completed At:") {
			continue
		}
		return strings.HasPrefix(trimmed, "Task: ") ||
			strings.HasPrefix(trimmed, "Running tasks:") ||
			strings.HasPrefix(trimmed, "Active tasks:") ||
			strings.HasPrefix(trimmed, "No background tasks") ||
			strings.HasPrefix(trimmed, "No running tasks") ||
			strings.HasPrefix(trimmed, "No active tasks")
	}
	return false
}

func containsTaskIDToken(content, id string) bool {
	if id == "" {
		return false
	}
	isIDChar := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
	}
	start := 0
	for {
		idx := strings.Index(content[start:], id)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(id)
		leftOK := pos == 0 || !isIDChar(content[pos-1])
		rightOK := end == len(content) || !isIDChar(content[end])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
}

func popPendingManageTask(pending []pendingManageTaskCmd, content string) (pendingManageTaskCmd, []pendingManageTaskCmd, bool) {
	if len(pending) == 0 {
		return pendingManageTaskCmd{}, pending, false
	}
	for i, pm := range pending {
		if containsTaskIDToken(content, pm.taskID) {
			out := make([]pendingManageTaskCmd, 0, len(pending)-1)
			out = append(out, pending[:i]...)
			out = append(out, pending[i+1:]...)
			return pm, out, true
		}
	}
	return pending[0], pending[1:], true
}

func commandInvokesCtx(cmdLine string) bool {
	if strings.TrimSpace(cmdLine) == "" {
		return false
	}
	for _, listElem := range splitCommandLists(cmdLine) {
		for _, seg := range splitPipelineStages(listElem) {
			toks := tokenizeSegment(seg)
			if len(toks) == 0 {
				continue
			}
			rem, ok := unwrapLaunchers(toks)
			if !ok || len(rem) == 0 {
				continue
			}
			if filepath.Base(rem[0]) == "ctx" {
				return true
			}
		}
	}
	return false
}

func respHasCtxExecutionMarker(content string) bool {
	if strings.Contains(content, "Task Description: Timer:") {
		return false
	}
	if strings.Contains(content, "[ctx:") ||
		strings.Contains(content, "[ctx]") ||
		strings.Contains(content, "Gespart:") ||
		strings.Contains(content, "Saved:") ||
		strings.Contains(content, "Tokens gespart") ||
		strings.Contains(content, "Tokens saved") ||
		strings.Contains(content, "Task Description: ctx ") ||
		strings.Contains(content, "/ctx run ") {
		return true
	}
	if strings.Contains(content, "Tool is running as a background task") {
		if desc := extractBackgroundTaskDescription(content); desc != "" && !strings.HasPrefix(desc, "Timer:") {
			if commandInvokesCtx(desc) {
				return true
			}
		}
	}
	for _, m := range reRohLogHint.FindAllStringSubmatch(content, -1) {
		if len(m) == 2 && isRealTeeHintPath(m[1]) {
			return true
		}
	}
	return false
}

// readJSONLLineBounded reads one newline-delimited record up to maxBytes.
// Individual lines exceeding maxBytes are drained and skipped instead of
// aborting the session scan or misreporting a permission error.
func readJSONLLineBounded(r *bufio.Reader, maxBytes int) (line []byte, skipped bool, err error) {
	var buf []byte
	for {
		frag, readErr := r.ReadSlice('\n')
		if readErr == nil {
			if skipped {
				return nil, true, nil
			}
			if len(buf)+len(frag) > maxBytes {
				return nil, true, nil
			}
			if len(buf) == 0 {
				return frag, false, nil
			}
			return append(buf, frag...), false, nil
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			if !skipped {
				if len(buf)+len(frag) > maxBytes {
					skipped = true
					buf = nil
				} else {
					buf = append(buf, frag...)
				}
			}
			continue
		}
		if errors.Is(readErr, io.EOF) {
			if skipped {
				return nil, true, io.EOF
			}
			if len(buf)+len(frag) > maxBytes {
				return nil, true, io.EOF
			}
			if len(buf) > 0 || len(frag) > 0 {
				return append(buf, frag...), false, io.EOF
			}
			return nil, false, io.EOF
		}
		return nil, false, readErr
	}
}

// BuildAgentUsageAudit scans recent Antigravity transcripts. An explicit
// transcript directory also enables Codex and Claude Code shell events.
func BuildAgentUsageAudit(windowHours int) AgentUsageAudit {
	if windowHours <= 0 {
		windowHours = 24
	}
	out := AgentUsageAudit{
		Readable:                   true,
		WindowHours:                windowHours,
		FilterByMode:               make(map[string]int),
		LegacyPatterns:             make([]AgentUsagePattern, 0),
		UnwrappedHeavyPatterns:     make([]AgentUsagePattern, 0),
		LargeReadCategories:        make([]AgentUsagePattern, 0),
		ResearchNonFlashCategories: make([]AgentUsagePattern, 0),
		CoachingSignals:            make([]string, 0),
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
	hookRewriteActive := hasActiveCtxRewriteHook()
	cutoff := time.Now().Add(-time.Duration(windowHours) * time.Hour)
	legacyCounts := make(map[string]int)
	heavyCounts := make(map[string]int)
	largeReadCounts := make(map[string]int)
	researchNonFlashCounts := make(map[string]int)

	var sources []auditTranscript
	for _, ent := range dirEntries {
		if !ent.IsDir() {
			continue
		}
		convID := ent.Name()
		if selfConvID != "" && convID == selfConvID {
			continue
		}
		sources = append(sources, auditTranscript{path: filepath.Join(rootDir, convID, ".system_generated", "logs", "transcript.jsonl")})
	}
	if getEnvTrim("CTX_FILTER_TRANSCRIPTS_DIR") != "" {
		sources = append(sources, shellTranscripts(rootDir, &out)...)
	}
	for _, source := range sources {
		tPath := source.path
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

		f, openErr := openRegularFile(tPath, os.O_RDONLY)
		if openErr != nil {
			if !os.IsNotExist(openErr) && out.Readable {
				out.Readable = false
				out.UnreadablePath = tPath
			}
			continue
		}

		sessionUsedFilter := false
		hasInWindowRec := false
		var recs []transcriptLine
		selfFilePaths := 0
		otherFilePaths := 0

		reader := bufio.NewReaderSize(f, 64*1024)
		for {
			lineBytes, skipped, readErr := readJSONLLineBounded(reader, 4*1024*1024)
			if len(lineBytes) > 0 && !skipped {
				var rec transcriptLine
				if source.shellOnly {
					rec = decodeShellEvent(lineBytes, cutoff)
					if len(rec.ToolCalls) > 0 {
						recs = append(recs, rec)
						hasInWindowRec = true
					}
				} else if json.Unmarshal(lineBytes, &rec) == nil {
					recs = append(recs, rec)
					if transcriptLineInWindow(rec.CreatedAt, cutoff) {
						hasInWindowRec = true
					}
					for _, tc := range rec.ToolCalls {
						switch tc.Name {
						case "read_file", "view_file", "edit_file", "write_file", "replace_file_content", "multi_replace_file_content":
							p := unquoteTranscriptArg(tc.Args, "Path")
							if p == "" {
								p = unquoteTranscriptArg(tc.Args, "TargetFile")
							}
							if p == "" {
								p = unquoteTranscriptArg(tc.Args, "AbsolutePath")
							}
							if isSelfWorkspaceCWD(p) {
								selfFilePaths++
							} else if isOtherRepoFilePath(p) {
								otherFilePaths++
							}
						}
					}
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) && out.Readable {
					out.Readable = false
					out.UnreadablePath = tPath
				}
				break
			}
		}
		_ = f.Close()
		if (source.shellOnly && len(recs) == 0) || (!source.shellOnly && !hasInWindowRec) {
			continue
		}
		out.SessionsScanned++
		sessionInSelfRepo := selfFilePaths > 0 && otherFilePaths == 0

		var pendingReads []pendingReadCmd
		var pendingRuns []pendingRunCmd
		var pendingManageTasks []pendingManageTaskCmd
		bgTasks := make(map[string]pendingRunCmd)
		seenTeePaths := make(map[string]bool)
		var sessionTees []*teeEvent
		runCmdIdx := 0

		flushPendingRuns := func() {
			for _, pr := range pendingRuns {
				if pr.beforeCutoff || (!pr.hookRewritten && len(pr.heavyLabels) == 0) {
					continue
				}
				if pr.hookRewritten {
					sessionUsedFilter = true
					out.FilterInvocations++
					out.FilterByMode["run"]++
				}
				for _, label := range pr.heavyLabels {
					out.UnwrappedHeavyCommands++
					heavyCounts[label]++
				}
			}
			pendingRuns = pendingRuns[:0]
		}

		for _, rec := range recs {
			recBeforeCutoff := !transcriptLineInWindow(rec.CreatedAt, cutoff)
			if rec.Type == "PLANNER_RESPONSE" {
				pendingReads = pendingReads[:0]
				pendingManageTasks = pendingManageTasks[:0]
				flushPendingRuns()
			}

			for _, tc := range rec.ToolCalls {
				switch tc.Name {
				case "run_command":
					if !recBeforeCutoff {
						out.TotalRunCommands++
					}
					runCmdIdx++
					cmdLine := unquoteTranscriptArg(tc.Args, "CommandLine")
					if cmdLine == "" {
						continue
					}
					cmdCwd := unquoteTranscriptArg(tc.Args, "Cwd")
					if cmdCwd == "" {
						cmdCwd = unquoteTranscriptArg(tc.Args, "cwd")
					}
					isSelfCWD := isSelfWorkspaceCWD(cmdCwd) || (cmdCwd == "" && sessionInSelfRepo)
					currBypass := parseTranscriptBool(tc.Args, "BypassSandbox")
					for i := range sessionTees {
						if !sessionTees[i].opened && (strings.Contains(cmdLine, sessionTees[i].path) || (sessionTees[i].baseName != "" && strings.Contains(cmdLine, sessionTees[i].baseName))) {
							sessionTees[i].opened = true
							if !recBeforeCutoff && !sessionTees[i].beforeCutoff {
								out.TeeOpenedByAgent++
							}
						}
					}

					var cmdHeavyLabels []string
					cmdSig := ""
					cmdSlug := ""
					for _, listElem := range splitCommandLists(cmdLine) {
						segs := splitPipelineStages(listElem)
						hasFilterPipe := false
						hasLocalExtractorPipe := false
						for stageIdx, seg := range segs {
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
							} else if stageIdx > 0 && isLocalExtractorBin(bin) {
								hasLocalExtractorPipe = true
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
								mode, hasFlex, hasRedundantOA, wrappedArgs := detectFilterModeFromTokens(toks)
								if !recBeforeCutoff {
									sessionUsedFilter = true
									out.FilterInvocations++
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
								}
								if mode == "tee" {
									opened := markTeeOpenedBySearch(wrappedArgs, sessionTees)
									if !recBeforeCutoff {
										out.TeeOpenedByAgent += opened
									}
								}
								if mode == "run" {
									if !recBeforeCutoff && len(wrappedArgs) > 0 && IsHookGuardedCommand(wrappedArgs) {
										out.HookGuardViolations++
									}
									slug := BuildTeeSlug(wrappedArgs)
									sig := normalizeCommandSig(wrappedArgs)
									cmdSlug = slug
									cmdSig = sig
									for i := range sessionTees {
										te := sessionTees[i]
										if !te.opened && !te.editedAfter && !te.rerunLogged && te.slug == slug && te.cmdSig != "" && te.cmdSig == sig && runCmdIdx-te.runIdx <= 5 {
											te.rerunLogged = true
											if !recBeforeCutoff && !te.beforeCutoff && !(!te.bypassSandbox && currBypass) {
												out.TeeIgnoredReruns++
											}
										}
									}
									if segmentEditsFiles(wrappedArgs) {
										for i := range sessionTees {
											sessionTees[i].editedAfter = true
										}
									}
								}
							case "ai-filter", "agy-filter", "agy-openai", "agy-deepseek", "openai-filter":
								wrappedSegment = true
								mode, hasFlex, hasRedundantOA, wrappedArgs := detectFilterModeFromTokens(toks)
								if !recBeforeCutoff {
									sessionUsedFilter = true
									out.LegacyNameCalls++
									legacyCounts[bin]++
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
								}
								if mode == "run" {
									if !recBeforeCutoff && len(wrappedArgs) > 0 && IsHookGuardedCommand(wrappedArgs) {
										out.HookGuardViolations++
									}
									cmdSlug = BuildTeeSlug(wrappedArgs)
									cmdSig = normalizeCommandSig(wrappedArgs)
								}
							case "agy-filter-repair-lock":
								wrappedSegment = true
								if !recBeforeCutoff {
									out.LegacyNameCalls++
									legacyCounts[bin]++
									out.RepairLockCalls++
								}
							default:
								if !wrappedSegment && cmdSig == "" {
									sig := normalizeCommandSig(toks)
									cmdSig = sig
									cmdSlug = BuildTeeSlug(toks)
								}
								if !hasFilterPipe && !isSelfCWD {
									if label := detectUnwrappedHeavyPattern(seg); label != "" {
										if hasLocalExtractorPipe && (label == "git show" || label == "nm" || label == "objdump" ||
											(label == "idf-docker.sh" && isDockerWrappedInspectionCmd(seg))) {
											continue
										}
										cmdHeavyLabels = append(cmdHeavyLabels, label)
										if !wrappedSegment {
											slug := BuildTeeSlug(toks)
											sig := normalizeCommandSig(toks)
											for i := range sessionTees {
												te := sessionTees[i]
												if !te.opened && !te.editedAfter && !te.rerunLogged && te.slug == slug && te.cmdSig != "" && te.cmdSig == sig && runCmdIdx-te.runIdx <= 5 {
													te.rerunLogged = true
													if !recBeforeCutoff && !te.beforeCutoff && !(!te.bypassSandbox && currBypass) {
														out.TeeIgnoredReruns++
													}
												}
											}
										}
									}
								}
								if segmentEditsFiles(toks) {
									for i := range sessionTees {
										sessionTees[i].editedAfter = true
									}
								}
							}
						}
					}
					hookRewritten := false
					if !source.shellOnly && hookRewriteActive && !isSelfCWD && len(cmdHeavyLabels) > 0 {
						if rewritten, changed := rewriteCommand(cmdLine, cmdCwd, "ctx", false); changed {
							remaining := collectUnwrappedHeavyLabels(rewritten)
							if len(remaining) < len(cmdHeavyLabels) {
								hookRewritten = true
								cmdHeavyLabels = remaining
							}
						}
					}
					pendingRuns = append(pendingRuns, pendingRunCmd{
						heavyLabels:   cmdHeavyLabels,
						slug:          cmdSlug,
						cmdSig:        cmdSig,
						bypassSandbox: currBypass,
						runIdx:        runCmdIdx,
						hookRewritten: hookRewritten,
						beforeCutoff:  recBeforeCutoff,
					})

				case "manage_task":
					pendingManageTasks = append(pendingManageTasks, pendingManageTaskCmd{
						action: strings.ToLower(unquoteTranscriptArg(tc.Args, "Action")),
						taskID: unquoteTranscriptArg(tc.Args, "TaskId"),
					})

				case "edit_file", "write_file", "replace_file_content", "multi_replace_file_content", "apply_patch":
					for i := range sessionTees {
						sessionTees[i].editedAfter = true
					}

				case "read_file":
					if !recBeforeCutoff {
						out.TotalReadFileCalls++
					}
					p := unquoteTranscriptArg(tc.Args, "Path")
					pendingReads = append(pendingReads, pendingReadCmd{path: p, beforeCutoff: recBeforeCutoff})
					if p != "" {
						baseP := filepath.Base(p)
						for i := range sessionTees {
							if !sessionTees[i].opened && (p == sessionTees[i].path || (sessionTees[i].baseName != "" && baseP == sessionTees[i].baseName)) {
								sessionTees[i].opened = true
								if !recBeforeCutoff && !sessionTees[i].beforeCutoff {
									out.TeeOpenedByAgent++
								}
							}
						}
					}

				case "invoke_subagent":
					if !recBeforeCutoff {
						out.SubagentInvocations++
						tName := unquoteTranscriptArg(tc.Args, "TypeName")
						role := unquoteTranscriptArg(tc.Args, "Role")
						modelLow := strings.ToLower(unquoteTranscriptArg(tc.Args, "Model"))
						if matched, category := classifyPureResearchSubagent(tName, role, modelLow); matched {
							out.ResearchNonFlashSub++
							researchNonFlashCounts[category]++
						}
					}
				}
			}

			if rec.Content != "" && rec.Type == "GENERIC" {
				isReadFileResp := reShowingLines.MatchString(rec.Content)
				isAuditResp := strings.Contains(rec.Content, "\"agent_usage\":") || strings.Contains(rec.Content, "\"coaching_signals\":")
				isGoTestOutput := strings.Contains(rec.Content, "=== RUN ") || strings.Contains(rec.Content, "--- PASS:")
				isTimerBG := strings.Contains(rec.Content, "Task Description: Timer:")
				isManageTaskContent := !isReadFileResp && !isAuditResp && isManageTaskResponseContent(rec.Content)
				isExplicitRunResp := !isManageTaskContent && (strings.Contains(rec.Content, "Command exited with code ") ||
					(strings.Contains(rec.Content, "Tool is running as a background task") && !isTimerBG))
				isManageTaskResp := isManageTaskContent ||
					(!isReadFileResp && !isAuditResp && !isExplicitRunResp && !isGoTestOutput && len(pendingRuns) == 0 && len(pendingManageTasks) > 0)
				isCtxMarker := !isReadFileResp && !isAuditResp && !isManageTaskResp && !isGoTestOutput && respHasCtxExecutionMarker(rec.Content)
				isRunResp := isExplicitRunResp || isCtxMarker

				var matchedRun *pendingRunCmd
				var matchedManageTask pendingManageTaskCmd
				hasMatchedManageTask := false
				if isManageTaskResp && len(pendingManageTasks) > 0 {
					matchedManageTask, pendingManageTasks, hasMatchedManageTask = popPendingManageTask(pendingManageTasks, rec.Content)
				}

				if isRunResp && len(pendingRuns) > 0 {
					pr := pendingRuns[0]
					pendingRuns = pendingRuns[1:]
					matchedRun = &pr
					if !pr.beforeCutoff && (pr.hookRewritten || len(pr.heavyLabels) > 0) {
						if pr.hookRewritten {
							sessionUsedFilter = true
							out.FilterInvocations++
							out.FilterByMode["run"]++
							for _, label := range pr.heavyLabels {
								out.UnwrappedHeavyCommands++
								heavyCounts[label]++
							}
						} else if isCtxMarker {
							sessionUsedFilter = true
							out.FilterInvocations++
							out.FilterByMode["run"]++
						} else {
							for _, label := range pr.heavyLabels {
								out.UnwrappedHeavyCommands++
								heavyCounts[label]++
							}
						}
					}
					if strings.Contains(rec.Content, "Tool is running as a background task") && !isTimerBG {
						if taskID := extractBackgroundTaskID(rec.Content); taskID != "" {
							bgTasks[taskID] = pr
						}
					}
				}

				if m := reShowingLines.FindStringSubmatch(rec.Content); len(m) == 4 {
					startLn, err1 := strconv.Atoi(m[1])
					endLn, err2 := strconv.Atoi(m[2])
					var targetPath string
					readBeforeCutoff := recBeforeCutoff
					if len(pendingReads) > 0 {
						pr := pendingReads[0]
						pendingReads = pendingReads[1:]
						targetPath = pr.path
						readBeforeCutoff = pr.beforeCutoff
					}
					if !readBeforeCutoff && err1 == nil && err2 == nil && endLn >= startLn {
						lineSpan := endLn - startLn + 1
						excluded, cat, isLogOrDiff := classifyReadFileCategory(targetPath)
						if !excluded && !isAuditExemptReadPath(targetPath, sessionInSelfRepo) {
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

				if !isReadFileResp && !isAuditResp {
					teeRun := pendingRunCmd{runIdx: -1}
					if matchedRun != nil {
						teeRun = *matchedRun
					} else if hasMatchedManageTask && (matchedManageTask.action == "status" || matchedManageTask.action == "") && matchedManageTask.taskID != "" {
						if bg, ok := bgTasks[matchedManageTask.taskID]; ok {
							teeRun = bg
						}
					}
					for _, m := range reRohLogHint.FindAllStringSubmatch(rec.Content, -1) {
						if len(m) == 2 {
							p := strings.TrimSpace(m[1])
							if !isRealTeeHintPath(p) || seenTeePaths[p] {
								continue
							}
							seenTeePaths[p] = true
							if !recBeforeCutoff {
								out.TeeEmitted++
							}
							sessionTees = append(sessionTees, &teeEvent{
								path:          p,
								baseName:      filepath.Base(p),
								slug:          teeRun.slug,
								cmdSig:        teeRun.cmdSig,
								bypassSandbox: teeRun.bypassSandbox,
								runIdx:        teeRun.runIdx,
								beforeCutoff:  recBeforeCutoff,
							})
						}
					}
				}

				if !recBeforeCutoff && !isReadFileResp && !isAuditResp && !isManageTaskResp && !isGoTestOutput && hasFilterFailureMarker(rec.Content) {
					out.FilterFailureEvents++
				}
			}
		}
		flushPendingRuns()

		if sessionUsedFilter {
			out.SessionsUsingFilter++
		}
	}

	out.LegacyPatterns = sortedPatternCounts(legacyCounts, 10)
	out.UnwrappedHeavyPatterns = sortedPatternCounts(heavyCounts, 10)
	out.LargeReadCategories = sortedPatternCounts(largeReadCounts, 10)
	out.ResearchNonFlashCategories = sortedPatternCounts(researchNonFlashCounts, 10)
	out.CoachingSignals = buildCoachingSignals(out)
	return out
}

package filter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

var (
	reEnvToken         = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	reSensitiveKeyHint = regexp.MustCompile(`(?i)\b(?:OTA_SIGNING_KEY_FILE|SUPRAMATIC_OTA_KEY|DEV_SIGNING_KEY_FILE)\b|(?:^|[\s/])sign-ota\.sh\b|\.pem\b`)

	nonTextReadExts = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
		".ico": true, ".bmp": true, ".tif": true, ".tiff": true, ".pdf": true,
		".mp3": true, ".mp4": true, ".mov": true, ".avi": true, ".wav": true,
		".flac": true, ".ogg": true, ".zip": true, ".tar": true, ".gz": true,
		".tgz": true, ".bz2": true, ".xz": true, ".7z": true, ".bin": true,
		".elf": true, ".o": true, ".obj": true, ".a": true, ".so": true,
		".dylib": true, ".dll": true, ".exe": true, ".wasm": true, ".pyc": true,
		".class": true, ".jar": true, ".sqlite": true, ".db": true,
	}
)

// hasShellControlSyntax reports whether cmdLine contains unquoted chaining, pipes, redirections,
// or command substitutions (including subshells inside double quotes).
func hasShellControlSyntax(cmdLine string) bool {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(cmdLine); i++ {
		ch := cmdLine[i]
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
		if inSingle {
			continue
		}
		if ch == '`' || (ch == '$' && i+1 < len(cmdLine) && cmdLine[i+1] == '(') {
			return true
		}
		if !inDouble {
			switch ch {
			case '\n', '\r', ';', '|', '&', '>', '<', '(', ')':
				return true
			}
		}
	}
	return false
}

// splitLeadingEnvAssignments separates leading KEY=VAL shell assignments (respecting quotes)
// from the executable command portion.
func splitLeadingEnvAssignments(cmdLine string) (envPrefix, rest string) {
	s := strings.TrimSpace(cmdLine)
	pos := 0
	for pos < len(s) {
		for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
			pos++
		}
		if pos >= len(s) {
			break
		}
		tokStart := pos
		inSingle := false
		inDouble := false
		escaped := false
		for pos < len(s) {
			ch := s[pos]
			if escaped {
				escaped = false
				pos++
				continue
			}
			if ch == '\\' && !inSingle {
				escaped = true
				pos++
				continue
			}
			if ch == '\'' && !inDouble {
				inSingle = !inSingle
				pos++
				continue
			}
			if ch == '"' && !inSingle {
				inDouble = !inDouble
				pos++
				continue
			}
			if !inSingle && !inDouble && (ch == ' ' || ch == '\t') {
				break
			}
			pos++
		}
		tok := s[tokStart:pos]
		if !reEnvToken.MatchString(tok) {
			return s[:tokStart], strings.TrimSpace(s[tokStart:])
		}
	}
	return s, ""
}

func isCtxOrLegacyBinary(tok string) bool {
	base := strings.ToLower(filepath.Base(strings.Trim(tok, `"'`)))
	switch base {
	case "ctx", "ai-filter", "agy-filter", "openai-filter", "deepseek-filter":
		return true
	default:
		return false
	}
}

func isSelfWorkspaceCWD(cwd string) bool {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return false
	}
	for _, part := range strings.Split(filepath.Clean(trimmed), string(filepath.Separator)) {
		if strings.EqualFold(part, "ctx-filter") || strings.EqualFold(part, "ai-filter") {
			return true
		}
	}
	return false
}

// splitShellWords splits a single shell segment (without control operators) into tokens,
// returning both raw tokens and unquoted values. Returns ok=false on unterminated quotes.
func splitShellWords(seg string) (rawTokens, unquoted []string, ok bool) {
	s := strings.TrimSpace(seg)
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		var uq strings.Builder
		inSingle := false
		inDouble := false
		escaped := false
		for i < len(s) {
			ch := s[i]
			if escaped {
				uq.WriteByte(ch)
				escaped = false
				i++
				continue
			}
			if ch == '\\' && !inSingle {
				escaped = true
				i++
				continue
			}
			if ch == '\'' && !inDouble {
				inSingle = !inSingle
				i++
				continue
			}
			if ch == '"' && !inSingle {
				inDouble = !inDouble
				i++
				continue
			}
			if !inSingle && !inDouble && (ch == ' ' || ch == '\t') {
				break
			}
			uq.WriteByte(ch)
			i++
		}
		if inSingle || inDouble || escaped {
			return nil, nil, false
		}
		rawTokens = append(rawTokens, s[start:i])
		unquoted = append(unquoted, uq.String())
	}
	return rawTokens, unquoted, true
}

// splitSimpleLeadingCD matches strictly `cd <dir> && <single-unchained-cmd>` with no other
// shell control syntax, pipes, redirections, flags on cd, or variable expansions in <dir>.
func splitSimpleLeadingCD(cmdLine string) (cdPrefix, cdTarget, rest string, ok bool) {
	inSingle := false
	inDouble := false
	escaped := false
	andIdx := -1
	for i := 0; i < len(cmdLine); i++ {
		ch := cmdLine[i]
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
		if inSingle {
			continue
		}
		if ch == '`' || (ch == '$' && i+1 < len(cmdLine) && cmdLine[i+1] == '(') {
			return "", "", "", false
		}
		if !inDouble {
			switch ch {
			case '\n', '\r', ';', '|', '>', '<':
				return "", "", "", false
			case '&':
				if i+1 < len(cmdLine) && cmdLine[i+1] == '&' {
					if andIdx >= 0 {
						return "", "", "", false
					}
					andIdx = i
					i++
					continue
				}
				return "", "", "", false
			}
		}
	}
	if inSingle || inDouble || escaped || andIdx < 0 {
		return "", "", "", false
	}

	left := strings.TrimSpace(cmdLine[:andIdx])
	right := strings.TrimSpace(cmdLine[andIdx+2:])
	if left == "" || right == "" || hasShellControlSyntax(right) {
		return "", "", "", false
	}
	rawToks, unquotedToks, wordsOK := splitShellWords(left)
	if !wordsOK || len(unquotedToks) != 2 || unquotedToks[0] != "cd" {
		return "", "", "", false
	}
	target := unquotedToks[1]
	rawTarget := rawToks[1]
	if target == "" || strings.HasPrefix(target, "-") || strings.Contains(rawTarget, "$") {
		return "", "", "", false
	}
	return left, target, right, true
}

// stripTrailingMergeStderr removes an unquoted trailing `2>&1` (preceded by whitespace)
// since `ctx run` captures both stdout and stderr natively.
func stripTrailingMergeStderr(cmdLine string) (string, bool) {
	s := strings.TrimSpace(cmdLine)
	const suffix = "2>&1"
	if len(s) <= len(suffix) || !strings.HasSuffix(s, suffix) {
		return cmdLine, false
	}
	cut := len(s) - len(suffix)
	if s[cut-1] != ' ' && s[cut-1] != '\t' {
		return cmdLine, false
	}
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < cut; i++ {
		ch := s[i]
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
	}
	if inSingle || inDouble || escaped {
		return cmdLine, false
	}
	return strings.TrimSpace(s[:cut]), true
}

// RewriteCommand decides whether a single unchained shell command (or simple `cd <dir> && <cmd>`)
// should be transparently wrapped in `<ctxBin> run ...`. It fails closed (unchanged) on other
// chained/piped/redirected commands, already-wrapped invocations, hook-guarded commands,
// key/signing references, and inside ctx-filter.
func RewriteCommand(cmdLine, cwd, ctxBin string) (string, bool) {
	return rewriteCommand(cmdLine, cwd, ctxBin, envFlagTrue("CTX_FILTER_LOCAL_ONLY"))
}

func rewriteCommand(cmdLine, cwd, ctxBin string, localOnly bool) (string, bool) {
	trimmed := strings.TrimSpace(cmdLine)
	if trimmed == "" {
		return cmdLine, false
	}
	if strings.TrimSpace(os.Getenv("CTX_FILTER_NO_REWRITE")) == "1" {
		return cmdLine, false
	}
	if isSelfWorkspaceCWD(cwd) || isSelfCtxFilterCommand(trimmed) {
		return cmdLine, false
	}
	if IsHookGuardedCommand([]string{trimmed}) || reSensitiveKeyHint.MatchString(trimmed) {
		return cmdLine, false
	}

	candidate, _ := stripTrailingMergeStderr(trimmed)

	if hasShellControlSyntax(candidate) {
		cdPrefix, cdTarget, restCmd, ok := splitSimpleLeadingCD(candidate)
		if !ok {
			return cmdLine, false
		}
		resolvedDir := cdTarget
		if strings.HasPrefix(resolvedDir, "~/") || resolvedDir == "~" {
			resolvedDir = ExpandHome(resolvedDir)
		} else if !filepath.IsAbs(resolvedDir) && strings.TrimSpace(cwd) != "" {
			resolvedDir = filepath.Join(cwd, resolvedDir)
		}
		if isSelfWorkspaceCWD(resolvedDir) {
			return cmdLine, false
		}
		rewrittenRight, changed := rewriteCommand(restCmd, resolvedDir, ctxBin, localOnly)
		if !changed {
			return cmdLine, false
		}
		return cdPrefix + " && " + rewrittenRight, true
	}

	envPrefix, rest := splitLeadingEnvAssignments(candidate)
	_, assignments, ok := splitShellWords(envPrefix)
	if !ok || rest == "" || slices.Contains(assignments, "CTX_FILTER_NO_REWRITE=1") {
		return cmdLine, false
	}
	_, restWords, restOK := splitShellWords(rest)
	if !restOK || len(restWords) == 0 || isCtxOrLegacyBinary(restWords[0]) {
		return cmdLine, false
	}
	// Do not wrap shell builtins/keywords that `ctx run` cannot execute directly via exec.Command.
	switch strings.ToLower(restWords[0]) {
	case "command", "time", "builtin", "exec", "eval", "source", ".", "!":
		return cmdLine, false
	}

	if detectUnwrappedHeavyPattern(rest) == "" {
		return cmdLine, false
	}

	bin := strings.TrimSpace(ctxBin)
	if bin == "" {
		bin = "ctx"
	}
	prefix := shellQuoteWord(bin)
	if localOnly {
		prefix += " --local-only"
	}
	return envPrefix + prefix + " run " + rest, true
}

// Quote a literal argv value for insertion into a POSIX shell command.
func shellQuoteWord(word string) string {
	if word != "" && strings.IndexFunc(word, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r))
	}) < 0 {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func resolveSelfCtxBin() string {
	if exe, err := os.Executable(); err == nil && strings.EqualFold(filepath.Base(exe), "ctx") {
		return exe
	}
	return "ctx"
}

// RunRewriteCLI handles `ctx rewrite [--check] [--cwd DIR] [--bin PATH] <cmd...>`.
func runRewriteCLI(rest []string, stdout, stderr io.Writer, localOnly bool) int {
	usage := data.Tr(
		"Usage: ctx rewrite [--check] [--cwd DIR] [--bin PATH] <befehl...>",
		"Usage: ctx rewrite [--check] [--cwd DIR] [--bin PATH] <command...>",
	)
	checkOnly := false
	cwd := SafeGetcwd()
	ctxBin := "ctx"
	var cmdParts []string

	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprintln(stdout, usage)
			return 0
		case a == "--check":
			checkOnly = true
		case a == "--local-only":
			localOnly = true
		case a == "--cwd" && i+1 < len(rest):
			cwd = rest[i+1]
			i++
		case strings.HasPrefix(a, "--cwd="):
			cwd = strings.SplitN(a, "=", 2)[1]
		case a == "--bin" && i+1 < len(rest):
			ctxBin = rest[i+1]
			i++
		case strings.HasPrefix(a, "--bin="):
			ctxBin = strings.SplitN(a, "=", 2)[1]
		case a == "--":
			cmdParts = append(cmdParts, rest[i+1:]...)
			i = len(rest)
		default:
			cmdParts = append(cmdParts, rest[i:]...)
			i = len(rest)
		}
	}

	if len(cmdParts) > 1 {
		for i, word := range cmdParts {
			cmdParts[i] = shellQuoteWord(word)
		}
	}
	rawCmd := strings.TrimSpace(strings.Join(cmdParts, " "))
	if rawCmd == "" {
		fmt.Fprintln(stderr, usage)
		return 1
	}

	rewritten, changed := rewriteCommand(rawCmd, cwd, ctxBin, localOnly)
	fmt.Fprintln(stdout, rewritten)
	if checkOnly && !changed {
		return 1
	}
	return 0
}

func isShellToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "run_command", "bash", "exec_command", "functions.exec_command", "shell", "shell_command":
		return true
	default:
		return false
	}
}

func extractCommandFromArgs(args map[string]any) (key, cmd string) {
	if args == nil {
		return "", ""
	}
	for _, k := range []string{"CommandLine", "command", "cmd"} {
		if raw, ok := args[k]; ok {
			if s, ok := raw.(string); ok {
				return k, s
			}
		}
	}
	return "", ""
}

func extractCwdFromArgs(args map[string]any) string {
	if args == nil {
		return ""
	}
	for _, k := range []string{"Cwd", "cwd", "workdir"} {
		if raw, ok := args[k]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func isReadFileToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "read_file", "view_file", "read":
		return true
	default:
		return false
	}
}

func extractReadPathFromArgs(args map[string]any) string {
	if args == nil {
		return ""
	}
	for _, k := range []string{"Path", "AbsolutePath", "file_path", "path", "TargetFile"} {
		if raw, ok := args[k]; ok {
			if s, ok := raw.(string); ok {
				trimmed := strings.TrimSpace(strings.Trim(s, `"`))
				if trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func parseOptionalIntArg(args map[string]any, keys ...string) (int, bool) {
	if args == nil {
		return 0, false
	}
	for _, k := range keys {
		raw, ok := args[k]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case float64:
			return int(v), true
		case int:
			return v, true
		case int64:
			return int(v), true
		case string:
			s := strings.TrimSpace(strings.Trim(v, `"`))
			if s == "" {
				continue
			}
			if n, err := strconv.Atoi(s); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func isNonTextReadExt(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return nonTextReadExts[ext]
}

func countFileLinesBounded(path string, startLine, endLine, capLines int, capBytes int64) (lines int, rangeBytes int64, exceeded bool, isBinary bool, ok bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, 0, false, false, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return 0, 0, false, false, false
	}

	buf := make([]byte, 32*1024)
	firstChunk := true
	lastByte := byte('\n')
	var bytesRead int64
	curLine := 1
	for {
		n, readErr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if firstChunk {
				firstChunk = false
				probe := minInt(512, n)
				if bytes.IndexByte(chunk[:probe], 0) >= 0 {
					return 0, rangeBytes, false, true, true
				}
			}
			bytesRead += int64(n)
			lastByte = chunk[n-1]
			for len(chunk) > 0 {
				nl := bytes.IndexByte(chunk, '\n')
				if nl < 0 {
					if curLine >= startLine && (endLine <= 0 || curLine <= endLine) {
						rangeBytes += int64(len(chunk))
					}
					break
				}
				segLen := nl + 1
				if curLine >= startLine && (endLine <= 0 || curLine <= endLine) {
					rangeBytes += int64(segLen)
				}
				lines++
				curLine++
				chunk = chunk[segLen:]
			}
			if lines > capLines || bytesRead >= capBytes {
				return lines, rangeBytes, true, false, true
			}
		}
		if readErr == io.EOF {
			if bytesRead > 0 && lastByte != '\n' {
				lines++
			}
			return lines, rangeBytes, false, false, true
		}
		if readErr != nil {
			return 0, rangeBytes, false, false, false
		}
	}
}

// EvaluateReadFileGuard checks whether a PreToolUse read_file/view_file/Read call exceeds
// size/line limits and should be steered toward `ctx map`, `ctx read`, `ctx log`, or `ctx tee search`.
// Always fails open ("") on errors, missing/binary/sensitive/excluded files, or bounded slices.
func EvaluateReadFileGuard(args map[string]any, cwd, ctxBin string) string {
	return evaluateReadFileGuard(args, cwd, ctxBin, envFlagTrue("CTX_FILTER_LOCAL_ONLY"))
}

func evaluateReadFileGuard(args map[string]any, cwd, ctxBin string, localOnly bool) string {
	if strings.TrimSpace(os.Getenv("CTX_FILTER_NO_READ_GUARD")) == "1" {
		return ""
	}
	if isSelfWorkspaceCWD(cwd) {
		return ""
	}
	rawPath := extractReadPathFromArgs(args)
	if rawPath == "" {
		return ""
	}
	targetPath := rawPath
	if strings.HasPrefix(targetPath, "~/") || targetPath == "~" {
		targetPath = ExpandHome(targetPath)
	} else if !filepath.IsAbs(targetPath) && strings.TrimSpace(cwd) != "" {
		targetPath = filepath.Join(cwd, targetPath)
	}
	resolvedPath := filepath.Clean(targetPath)

	if IsSensitivePath(resolvedPath) || isNonTextReadExt(resolvedPath) {
		return ""
	}
	if target, err := filepath.EvalSymlinks(resolvedPath); err == nil && (IsSensitivePath(target) || isNonTextReadExt(target)) {
		return ""
	}
	excluded, _, isLogOrDiff := classifyReadFileCategory(resolvedPath)
	if excluded {
		return ""
	}
	slashPath := filepath.ToSlash(resolvedPath)
	if strings.Contains(slashPath, "/.gemini/antigravity/brain/") && strings.HasSuffix(strings.ToLower(resolvedPath), ".md") {
		return ""
	}

	info, err := os.Stat(resolvedPath)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}

	limit := 300
	if isLogOrDiff {
		limit = 200
	}

	start := 1
	end := 0
	if s, ok := parseOptionalIntArg(args, "StartLine", "start_line"); ok && s > 0 {
		start = s
	}
	if e, ok := parseOptionalIntArg(args, "EndLine", "end_line"); ok && e > 0 {
		end = e
	} else if off, ok := parseOptionalIntArg(args, "offset"); ok {
		if off > 0 {
			start = off
		}
		if lim, okLim := parseOptionalIntArg(args, "limit"); okLim && lim > 0 {
			end = start + lim - 1
		}
	} else if lim, okLim := parseOptionalIntArg(args, "limit"); okLim && lim > 0 {
		end = start + lim - 1
	}

	if end > 0 && end >= start && (end-start+1) <= limit {
		return ""
	}

	const maxCapLines = 1_000_000
	capLines := 2000
	if start > 0 && start <= maxCapLines-limit-1 {
		if want := start + limit + 1; want > capLines {
			capLines = want
		}
	} else if start > maxCapLines-limit-1 {
		capLines = maxCapLines
	}
	lines, rangeBytes, exceeded, isBinary, ok := countFileLinesBounded(resolvedPath, start, end, capLines, 4*1024*1024)
	if !ok || isBinary {
		return ""
	}
	maxBytes := int64(128 * 1024)
	if isLogOrDiff {
		maxBytes = 64 * 1024
	}
	byteLimited := exceeded || rangeBytes > maxBytes
	if !exceeded && start > lines {
		return ""
	}

	var effectiveSpan int
	if end > 0 {
		effEnd := end
		if !exceeded && effEnd > lines {
			effEnd = lines
		}
		if effEnd < start {
			return ""
		}
		effectiveSpan = effEnd - start + 1
	} else {
		effectiveSpan = lines - start + 1
	}
	if effectiveSpan <= limit && !byteLimited {
		return ""
	}
	sizeDesc := fmt.Sprintf(data.Tr("%d Zeilen angefordert, Limit %d", "%d lines requested, limit %d"), effectiveSpan, limit)
	if effectiveSpan <= limit && byteLimited {
		displayBytes := rangeBytes
		if exceeded || displayBytes <= 0 {
			displayBytes = info.Size()
		}
		sizeDesc = fmt.Sprintf(data.Tr("%s, Limit %d Zeilen", "%s, limit %d lines"), formatShortBytes(displayBytes), limit)
	}

	bin := strings.TrimSpace(ctxBin)
	if bin == "" {
		bin = "ctx"
	}
	if localOnly {
		action := "map"
		if isLogOrDiff {
			action = "log"
		}
		return fmt.Sprintf(data.Tr(
			"[ctx] Nutze `%s --local-only %s %s` oder begrenze den Lesezugriff auf höchstens %d Zeilen.",
			"[ctx] Use `%s --local-only %s %s` or limit the read to at most %d lines.",
		), shellQuoteWord(bin), action, shellQuoteWord(resolvedPath), limit)
	}
	base := filepath.Base(resolvedPath)
	if strings.Contains(slashPath, "/tee/") && strings.HasSuffix(strings.ToLower(resolvedPath), ".log") {
		return fmt.Sprintf(
			data.Tr(
				"[ctx] Tee-Log %s nicht großflächig per read_file laden (%s). "+
					"Nutze `%s tee search latest \"<muster>\"` oder begrenze StartLine/EndLine (<= 150 Zeilen). Opt-out: CTX_FILTER_NO_READ_GUARD=1",
				"[ctx] Do not load tee log %s broadly via read_file (%s). "+
					"Use `%s tee search latest \"<pattern>\"` or bound StartLine/EndLine (<= 150 lines). Opt-out: CTX_FILTER_NO_READ_GUARD=1",
			),
			base, sizeDesc, bin,
		)
	}
	if isLogOrDiff {
		return fmt.Sprintf(
			data.Tr(
				"[ctx] Große Log-/Diff-/Output-Datei %s nicht direkt per read_file laden (%s). "+
					"Nutze `%s read -q \"<frage>\" %s` oder `%s log %s` (oder StartLine/EndLine <= 150). Opt-out: CTX_FILTER_NO_READ_GUARD=1",
				"[ctx] Do not load large log/diff/output file %s directly via read_file (%s). "+
					"Use `%s read -q \"<question>\" %s` or `%s log %s` (or StartLine/EndLine <= 150). Opt-out: CTX_FILTER_NO_READ_GUARD=1",
			),
			base, sizeDesc, bin, base, bin, base,
		)
	}
	return fmt.Sprintf(
		data.Tr(
			"[ctx] Große Datei %s nicht unbegrenzt per read_file laden (%s). "+
				"Nutze zuerst `%s map %s` oder `%s read -q \"<frage>\" %s`, oder begrenze StartLine/EndLine auf <= 150 Zeilen. Opt-out: CTX_FILTER_NO_READ_GUARD=1",
			"[ctx] Do not load large file %s unbounded via read_file (%s). "+
				"Use `%s map %s` or `%s read -q \"<question>\" %s` first, or bound StartLine/EndLine to <= 150 lines. Opt-out: CTX_FILTER_NO_READ_GUARD=1",
		),
		base, sizeDesc, bin, base, bin, base,
	)
}

// RunHookCLI implements `ctx hook <pre-tool|antigravity|claude>` reading PreToolUse JSON on stdin.
// Always fails open (`{"decision":"allow"}` / `{}`) so invalid or non-shell payloads never block a tool call.
func RunHookCLI(rest []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runHookCLI(rest, stdin, stdout, stderr, envFlagTrue("CTX_FILTER_LOCAL_ONLY"))
}

func runHookCLI(rest []string, stdin io.Reader, stdout, stderr io.Writer, localOnly bool) int {
	usage := "Usage: ctx hook <pre-tool|antigravity|claude> [--bin PATH]"
	format := "antigravity"
	ctxBin := resolveSelfCtxBin()

	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprintln(stdout, usage)
			return 0
		case a == "pre-tool" || a == "antigravity":
			format = "antigravity"
		case a == "claude":
			format = "claude"
		case a == "--local-only":
			localOnly = true
		case a == "--bin" && i+1 < len(rest):
			ctxBin = rest[i+1]
			i++
		case strings.HasPrefix(a, "--bin="):
			ctxBin = strings.SplitN(a, "=", 2)[1]
		default:
			if i == 0 && !strings.HasPrefix(a, "-") {
				fmt.Fprintf(stderr, data.Tr("[ctx] Unbekanntes Hook-Format: %s\n%s\n", "[ctx] Unknown hook format: %s\n%s\n"), a, usage)
				return 1
			}
		}
	}

	writeAllow := func() int {
		if format == "claude" {
			fmt.Fprintln(stdout, "{}")
		} else {
			fmt.Fprintln(stdout, `{"decision":"allow"}`)
		}
		return 0
	}

	writeDeny := func(reason string) int {
		if format == "claude" {
			resp := map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName":            "PreToolUse",
					"permissionDecision":       "deny",
					"permissionDecisionReason": reason,
				},
			}
			b, _ := json.Marshal(resp)
			fmt.Fprintln(stdout, string(b))
		} else {
			resp := map[string]any{
				"decision": "deny",
				"reason":   reason,
			}
			b, _ := json.Marshal(resp)
			fmt.Fprintln(stdout, string(b))
		}
		return 0
	}

	raw, err := io.ReadAll(io.LimitReader(stdin, 256*1024))
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return writeAllow()
	}

	var payload struct {
		CWD            string         `json:"cwd"`
		WorkspacePaths []string       `json:"workspacePaths"`
		ToolName       string         `json:"tool_name"`
		ToolInput      map[string]any `json:"tool_input"`
		ToolCall       struct {
			Name string         `json:"name"`
			Args map[string]any `json:"args"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return writeAllow()
	}

	toolName := payload.ToolCall.Name
	args := payload.ToolCall.Args
	if toolName == "" && payload.ToolName != "" {
		toolName = payload.ToolName
		args = payload.ToolInput
	}

	resolveHookCWD := func() (string, bool) {
		argCwd := extractCwdFromArgs(args)
		cwd := argCwd
		if cwd == "" {
			cwd = strings.TrimSpace(payload.CWD)
			if cwd == "" && len(payload.WorkspacePaths) > 0 {
				cwd = strings.TrimSpace(payload.WorkspacePaths[0])
			}
			if cwd == "" {
				cwd = SafeGetcwd()
			}
			for _, ws := range payload.WorkspacePaths {
				if isSelfWorkspaceCWD(ws) {
					return cwd, true
				}
			}
		}
		return cwd, false
	}

	if isReadFileToolName(toolName) {
		cwd, skipSelf := resolveHookCWD()
		if skipSelf {
			return writeAllow()
		}
		if reason := evaluateReadFileGuard(args, cwd, ctxBin, localOnly); reason != "" {
			return writeDeny(reason)
		}
		return writeAllow()
	}

	if !isShellToolName(toolName) {
		return writeAllow()
	}

	argKey, cmdLine := extractCommandFromArgs(args)
	if argKey == "" || strings.TrimSpace(cmdLine) == "" {
		return writeAllow()
	}

	cwd, skipSelf := resolveHookCWD()
	if skipSelf {
		return writeAllow()
	}

	rewritten, changed := rewriteCommand(cmdLine, cwd, ctxBin, localOnly)
	if !changed {
		return writeAllow()
	}

	if format == "claude" {
		args[argKey] = rewritten
		resp := map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":      "PreToolUse",
				"permissionDecision": "allow",
				"updatedInput":       args,
			},
		}
		b, _ := json.Marshal(resp)
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	resp := map[string]any{
		"decision": "allow",
		"overwrite": map[string]string{
			argKey: rewritten,
		},
	}
	b, _ := json.Marshal(resp)
	fmt.Fprintln(stdout, string(b))
	return 0
}

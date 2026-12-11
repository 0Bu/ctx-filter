package filter

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reEnvToken         = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	reGHViewStructured = regexp.MustCompile(`(?:^|\s)(?:--json(?:=|\s|$)|--jq(?:=|\s|$)|-q(?:\s|$))`)
	reGHViewLogs       = regexp.MustCompile(`(?:^|\s)(?:--log|--log-failed)(?:\s|$)`)
	reSensitiveKeyHint = regexp.MustCompile(`(?i)\b(?:OTA_SIGNING_KEY_FILE|SUPRAMATIC_OTA_KEY|DEV_SIGNING_KEY_FILE)\b|(?:^|[\s/])sign-ota\.sh\b|\.pem\b`)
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
			case '\n', '\r', ';', '|', '&', '>', '<':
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
	clean := filepath.Clean(trimmed)
	base := strings.ToLower(filepath.Base(clean))
	if base == "ctx-filter" || base == "ai-filter" {
		return true
	}
	return strings.Contains(clean, "/Projects/ctx-filter") || strings.Contains(clean, "/Projects/ai-filter")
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

// RewriteCommand decides whether a single unchained shell command (or simple `cd <dir> && <cmd>`)
// should be transparently wrapped in `<ctxBin> run ...`. It fails closed (unchanged) on other
// chained/piped/redirected commands, already-wrapped invocations, hook-guarded commands,
// key/signing references, and inside ctx-filter.
func RewriteCommand(cmdLine, cwd, ctxBin string) (string, bool) {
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
	if IsHookGuardedCommand([]string{trimmed}) || reHookGuarded.MatchString(trimmed) || reSensitiveKeyHint.MatchString(trimmed) {
		return cmdLine, false
	}

	if hasShellControlSyntax(trimmed) {
		cdPrefix, cdTarget, restCmd, ok := splitSimpleLeadingCD(trimmed)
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
		rewrittenRight, changed := RewriteCommand(restCmd, resolvedDir, ctxBin)
		if !changed {
			return cmdLine, false
		}
		return cdPrefix + " && " + rewrittenRight, true
	}

	envPrefix, rest := splitLeadingEnvAssignments(trimmed)
	if rest == "" || strings.Contains(envPrefix, "CTX_FILTER_NO_REWRITE=1") {
		return cmdLine, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 || isCtxOrLegacyBinary(fields[0]) {
		return cmdLine, false
	}

	if detectUnwrappedHeavyPattern(rest) == "" {
		return cmdLine, false
	}

	bin := strings.TrimSpace(ctxBin)
	if bin == "" {
		bin = "ctx"
	}
	return envPrefix + bin + " run " + rest, true
}

func resolveSelfCtxBin() string {
	if exe, err := os.Executable(); err == nil && strings.EqualFold(filepath.Base(exe), "ctx") {
		return exe
	}
	return "ctx"
}

// RunRewriteCLI handles `ctx rewrite [--check] [--cwd DIR] [--bin PATH] <cmd...>`.
func RunRewriteCLI(rest []string, stdout, stderr io.Writer) int {
	usage := "Usage: ctx rewrite [--check] [--cwd DIR] [--bin PATH] <befehl...>"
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

	rawCmd := strings.TrimSpace(strings.Join(cmdParts, " "))
	if rawCmd == "" {
		fmt.Fprintln(stderr, usage)
		return 1
	}

	rewritten, changed := RewriteCommand(rawCmd, cwd, ctxBin)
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
	for _, k := range []string{"Cwd", "cwd"} {
		if raw, ok := args[k]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

// RunHookCLI implements `ctx hook <pre-tool|antigravity|claude>` reading PreToolUse JSON on stdin.
// Always fails open (`{"decision":"allow"}` / `{}`) so invalid or non-shell payloads never block a tool call.
func RunHookCLI(rest []string, stdin io.Reader, stdout, stderr io.Writer) int {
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
		case a == "--bin" && i+1 < len(rest):
			ctxBin = rest[i+1]
			i++
		case strings.HasPrefix(a, "--bin="):
			ctxBin = strings.SplitN(a, "=", 2)[1]
		default:
			if i == 0 && !strings.HasPrefix(a, "-") {
				fmt.Fprintf(stderr, "[ctx] Unbekanntes Hook-Format: %s\n%s\n", a, usage)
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
	if !isShellToolName(toolName) {
		return writeAllow()
	}

	argKey, cmdLine := extractCommandFromArgs(args)
	if argKey == "" || strings.TrimSpace(cmdLine) == "" {
		return writeAllow()
	}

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
				return writeAllow()
			}
		}
	}

	rewritten, changed := RewriteCommand(cmdLine, cwd, ctxBin)
	if !changed {
		return writeAllow()
	}

	if format == "claude" {
		resp := map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":      "PreToolUse",
				"permissionDecision": "allow",
				"updatedInput": map[string]string{
					"command": rewritten,
				},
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

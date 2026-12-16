package filter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

type lockedCountBuffer struct {
	mu           sync.Mutex
	buf          []byte
	limit        int
	start        int
	bytesWritten int64
	linesWritten int64
	binary       bool
}

func (b *lockedCountBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.bytesWritten += int64(len(p))
	b.linesWritten += int64(bytes.Count(p, []byte{'\n'}))
	b.binary = b.binary || bytes.IndexByte(p, 0) >= 0
	if b.limit == 0 {
		b.limit = ResolveCaptureBytes()
	}
	n := min(len(p), b.limit-len(b.buf))
	b.buf = append(b.buf, p[:n]...)
	if n == len(p) {
		return n, nil
	}
	// Pin the start of the command. Only the remaining bytes form a ring.
	ring := b.buf[b.limit/4:]
	tail := p[max(n, len(p)-len(ring)):]
	n = copy(ring[b.start:], tail)
	copy(ring, tail[n:])
	b.start = (b.start + len(tail)) % len(ring)
	return len(p), nil
}

func (b *lockedCountBuffer) Stats() (bytesWritten, linesWritten int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bytesWritten, b.linesWritten
}

func (b *lockedCountBuffer) IsBinary() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.binary
}

func (b *lockedCountBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bytesWritten <= int64(len(b.buf)) {
		return bytes.Clone(b.buf)
	}
	head, ring := b.buf[:b.limit/4], b.buf[b.limit/4:]
	tail := slices.Concat(ring[b.start:], ring[:b.start])
	return joinTextSample(head, tail, b.bytesWritten)
}

func formatShortBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
	}
}

func terminateProcessGroup(pid int, leaderExited <-chan struct{}) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-leaderExited:
		// Leader is still unreaped here, so PGID pid remains pinned while killing descendants.
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return
	case <-time.After(2 * time.Second):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	select {
	case <-leaderExited:
	case <-time.After(2 * time.Second):
	}
}

func drainPipeAfterKill(closeReader func(), pipeEOF <-chan struct{}) {
	select {
	case <-pipeEOF:
		return
	case <-time.After(250 * time.Millisecond):
		closeReader()
		<-pipeEOF
	}
}

// TUIConfig holds parsed options for launching the interactive Bubble Tea TUI.
type TUIConfig struct {
	Interval       time.Duration
	Limit          int
	ShowPassDirect bool
	NoBalance      bool
	LocalOnly      bool
}

func isValidBackend(b string) bool {
	switch b {
	case "openai", "flex", "openai-flex", "luna", "openai-std", "openrouter", "or":
		return true
	default:
		return false
	}
}

func normalizeBackendName(b string) string {
	if b == "or" {
		return "openrouter"
	}
	return b
}

// ParseGlobalOptions extracts global backend/fallback flags before and (for non-run modes) after the subcommand.
func ParseGlobalOptions(argv []string) (string, bool, []string, error) {
	defaultBackend := DefaultBackend
	envBackend := strings.ToLower(getEnvTrim("CTX_FILTER_BACKEND"))
	if isValidBackend(envBackend) {
		defaultBackend = normalizeBackendName(envBackend)
	}

	allowFallback := getEnvTrim("CTX_FILTER_FALLBACK") == "1"
	localOnly := envFlagTrue("CTX_FILTER_LOCAL_ONLY")

	var args []string
	if len(argv) > 1 {
		args = argv[1:]
	}
	var rest []string
	for i := 0; i < len(args); {
		arg := args[i]
		if arg == "-b" || arg == "--backend" {
			if i+1 >= len(args) {
				return "", false, nil, errors.New(data.Tr("Option --backend erwartet 'openai', 'flex', 'luna' oder 'openrouter'", "Option --backend expects 'openai', 'flex', 'luna', or 'openrouter'"))
			}
			defaultBackend = strings.TrimSpace(strings.ToLower(args[i+1]))
			i += 2
			continue
		}
		if strings.HasPrefix(arg, "--backend=") {
			defaultBackend = strings.TrimSpace(strings.ToLower(strings.SplitN(arg, "=", 2)[1]))
			i++
			continue
		}
		if arg == "--local-only" {
			localOnly = true
			i++
			continue
		}
		if arg == "--no-fallback" {
			allowFallback = false
			i++
			continue
		}
		rest = append([]string(nil), args[i:]...)
		break
	}

	if len(rest) > 0 {
		switch rest[0] {
		case "stats", "watch", "tui", "map", "log", "read", "commit", "ask":
			modeHead := rest[0]
			var cleanedTail []string
			for j := 1; j < len(rest); {
				tok := rest[j]
				if tok == "--" {
					cleanedTail = append(cleanedTail, rest[j:]...)
					break
				}
				if (modeHead == "log" || modeHead == "read") && (tok == "-q" || tok == "--query") {
					cleanedTail = append(cleanedTail, tok)
					if j+1 < len(rest) {
						cleanedTail = append(cleanedTail, rest[j+1])
						j += 2
					} else {
						j++
					}
					continue
				}
				if tok == "-b" || tok == "--backend" {
					if j+1 >= len(rest) {
						return "", false, nil, errors.New(data.Tr("Option --backend erwartet 'openai', 'flex', 'luna' oder 'openrouter'", "Option --backend expects 'openai', 'flex', 'luna', or 'openrouter'"))
					}
					defaultBackend = strings.TrimSpace(strings.ToLower(rest[j+1]))
					j += 2
					continue
				}
				if strings.HasPrefix(tok, "--backend=") {
					defaultBackend = strings.TrimSpace(strings.ToLower(strings.SplitN(tok, "=", 2)[1]))
					j++
					continue
				}
				if tok == "--local-only" {
					localOnly = true
					j++
					continue
				}
				if tok == "--no-fallback" {
					allowFallback = false
					j++
					continue
				}
				if modeHead == "ask" {
					cleanedTail = append(cleanedTail, rest[j:]...)
					break
				}
				cleanedTail = append(cleanedTail, tok)
				j++
			}
			rest = append([]string{modeHead}, cleanedTail...)
		}
	}

	if defaultBackend == "deepseek" {
		return "", false, nil, errors.New(data.Tr("Ungültiges Backend 'deepseek' — die direkte DeepSeek-API wurde durch 'openrouter' ersetzt (nutze --backend openrouter)", "Invalid backend 'deepseek' — the direct DeepSeek API was replaced by 'openrouter' (use --backend openrouter)"))
	}
	if !isValidBackend(defaultBackend) {
		return "", false, nil, fmt.Errorf(data.Tr("Ungültiges Backend '%s' (erlaubt: openai, flex, luna, openrouter)", "Invalid backend '%s' (allowed: openai, flex, luna, openrouter)"), defaultBackend)
	}
	if localOnly {
		return "local", false, rest, nil
	}
	return normalizeBackendName(defaultBackend), allowFallback, rest, nil
}

func marshalJSONNoEscapeHTML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

func runGitDiff(ctx context.Context, args []string, stderr io.Writer) ([]byte, error) {
	gitArgs := append([]string{"-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false", "diff"}, args...)
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	output := lockedCountBuffer{limit: MaxCaptureBytes}
	cmd.Stdout = &output
	cmd.Stderr = stderr
	err := cmd.Run()
	n, _ := output.Stats()
	if err != nil {
		var exitErr *exec.ExitError
		diffFound := n > 0 && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 &&
			(hasFlag(args, "--exit-code") || hasFlag(args, "--no-index"))
		if !diffFound {
			return nil, fmt.Errorf("git diff: %w", err)
		}
	}
	if n > MaxCaptureBytes {
		return nil, fmt.Errorf(data.Tr("Git-Diff überschreitet das Eingabelimit (%d Bytes)", "Git diff exceeds input limit (%d bytes)"), MaxCaptureBytes)
	}
	return output.Bytes(), nil
}

func gitDiffOptionTakesValue(arg string) bool {
	switch arg {
	case "-S", "-G", "-O", "--diff-filter", "--src-prefix", "--dst-prefix",
		"--line-prefix", "--inter-hunk-context", "--diff-algorithm",
		"--ws-error-highlight", "--word-diff-regex", "--anchored",
		"--rotate-to", "--skip-to", "--output-indicator-new",
		"--output-indicator-old", "--output-indicator-context":
		return true
	}
	return false
}

func runHygieneGitDiff(ctx context.Context, args []string, stderr io.Writer) ([]byte, error) {
	beforePaths := slices.Index(args, "--")
	if beforePaths < 0 {
		beforePaths = len(args)
	}
	patchArgs := make([]string, 0, len(args)+3)
	patchArgs = append(patchArgs, "--patch", "--no-color", "--no-ext-diff")
	skipNextValue := false
	for _, arg := range args[:beforePaths] {
		if skipNextValue {
			patchArgs = append(patchArgs, arg)
			skipNextValue = false
			continue
		}
		if gitDiffOptionTakesValue(arg) {
			patchArgs = append(patchArgs, arg)
			skipNextValue = true
			continue
		}
		switch {
		case arg == "--quiet" || arg == "--check" || arg == "--name-only" || arg == "--name-status" ||
			arg == "--ext-diff" || arg == "--output" || strings.HasPrefix(arg, "--output=") ||
			arg == "--color-words" || strings.HasPrefix(arg, "--color-words=") || arg == "--word-diff=color":
			return nil, fmt.Errorf(data.Tr("Hygiene benötigt einen ungefärbten Patch auf stdout: Option %s ist nicht zulässig", "Hygiene requires an uncolored patch on stdout: option %s is not allowed"), arg)
		case arg == "--no-patch" || arg == "-s" || arg == "--color" || strings.HasPrefix(arg, "--color="):
			// Dropped so prepended --patch --no-color stays effective regardless of argument order.
			continue
		default:
			patchArgs = append(patchArgs, arg)
		}
	}
	patchArgs = append(patchArgs, args[beforePaths:]...)
	return runGitDiff(ctx, patchArgs, stderr)
}

// A patch can contain a mix of text hunks and metadata-only changes. Do
// not let one valid file mask a later empty header, unframed patch, or binary.
func containsGitPatch(raw []byte) bool {
	lines := splitLinesPreservingEndings(string(raw))
	inFile, hasChange := false, false
	seenHunk, inHunk := false, false
	var parentRem []int
	newRem := 0
	for i, text := range lines {
		if strings.ContainsAny(text, "\x00\x1b") || hasBareCR(text) {
			return false
		}
		if isGitDiffHeader(text) {
			if inFile && !hasChange {
				return false
			}
			inFile, hasChange = true, false
			seenHunk, inHunk = false, false
			parentRem, newRem = nil, 0
			continue
		}
		if !inFile {
			switch {
			case strings.HasPrefix(text, "--- "), strings.HasPrefix(text, "+++ "),
				strings.HasPrefix(text, "@@ "), strings.HasPrefix(text, "@@@"),
				isBinaryDifferLine(text), strings.HasPrefix(text, "GIT binary patch"),
				isPlainDiffCmdHeader(text), isContextDiffHeaderStart(lines, i):
				return false
			}
			continue
		}
		if isBinaryDifferLine(text) || strings.HasPrefix(text, "GIT binary patch") ||
			isPlainDiffCmdHeader(text) || isContextDiffHeaderStart(lines, i) {
			return false
		}
		if seenHunk && isEmbeddedUnframedStart(lines, i, inHunk) {
			return false
		}
		switch {
		case strings.HasPrefix(text, "@@ "), strings.HasPrefix(text, "@@@"):
			hasChange = true
			seenHunk = true
			if pRem, nRem, ok := parseHunkHeaderCounts(text); ok {
				parentRem, newRem = pRem, nRem
				inHunk = hunkStillActive(parentRem, newRem)
			} else {
				inHunk = true
			}
		case strings.HasPrefix(text, "new file mode "), strings.HasPrefix(text, "deleted file mode "),
			strings.HasPrefix(text, "new mode "), strings.HasPrefix(text, "rename to "), strings.HasPrefix(text, "copy to "):
			hasChange = true
		default:
			if inHunk {
				parentRem, newRem, inHunk = advanceHunkLine(text, parentRem, newRem)
			}
		}
	}
	return inFile && hasChange
}

// useGitDiff selects the working-tree input when no upstream data source exists.
func useGitDiff(args []string, stdin io.Reader, stdinIsTTY bool) bool {
	if stdinIsTTY || len(args) > 0 {
		return true
	}
	file, ok := stdin.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	devNull, err := os.Stat(os.DevNull)
	return err == nil && os.SameFile(info, devNull)
}

func readDiffInput(stdin io.Reader) ([]byte, error) {
	if stdin == nil {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, MaxCaptureBytes+1))
	if err == nil && len(raw) > MaxCaptureBytes {
		return nil, fmt.Errorf(data.Tr("Diff überschreitet das Eingabelimit (%d Bytes)", "Diff exceeds input limit (%d bytes)"), MaxCaptureBytes)
	}
	return raw, err
}

type statsOptions struct {
	limit, days  int
	reset, clear string
}

// Parse all arguments before dispatching maintenance commands. A typo after
// --reset must never be treated as an implicit request to delete all providers.
func parseStatsOptions(args []string) (statsOptions, error) {
	opts := statsOptions{limit: 500, days: 7}
	hasReportOptions := false
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		switch name {
		case "--limit", "--days":
			hasReportOptions = true
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			n, err := strconv.Atoi(value)
			if name == "--days" {
				if err != nil || n < 1 || n > 365 {
					return opts, errors.New("--days must be between 1 and 365")
				}
				opts.days = n
			} else {
				if err != nil || n < 0 {
					return opts, errors.New("--limit must be a non-negative integer")
				}
				opts.limit = n
			}
		case "--reset", "--clear-cooldown":
			if opts.reset != "" || opts.clear != "" || hasFlag(args, "--drain-spool") {
				return opts, errors.New("choose only one stats maintenance command")
			}
			if !inline {
				value = "all"
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					value = args[i]
				}
			}
			value = strings.ToLower(strings.TrimSpace(value))
			if value == "" {
				return opts, fmt.Errorf("%s requires a non-empty provider", name)
			}
			if name == "--reset" {
				opts.reset = value
			} else {
				opts.clear = value
			}
		case "--audit", "--balance-only", "--json", "--all", "--include-pass-direct", "--no-balance", "--color", "--no-color", "--drain-spool":
			hasReportOptions = true
			if inline {
				return opts, fmt.Errorf("%s does not take a value", name)
			}
		default:
			return opts, fmt.Errorf("unknown stats argument: %s", args[i])
		}
	}
	if hasFlag(args, "--audit") && (opts.reset != "" || opts.clear != "" || hasFlag(args, "--drain-spool")) {
		return opts, errors.New("--audit cannot be combined with --reset, --clear-cooldown or --drain-spool")
	}
	if opts.reset != "" && hasReportOptions {
		return opts, errors.New("--reset cannot be combined with report options")
	}
	return opts, nil
}

func hasFlag(rest []string, flag string) bool {
	for _, r := range rest {
		if r == flag {
			return true
		}
	}
	return false
}

func parseTUIConfig(rest []string) (TUIConfig, *bool, error) {
	cfg := TUIConfig{
		Interval: 2 * time.Second,
		Limit:    500,
	}
	var forceColor *bool

	for i := 0; i < len(rest); i++ {
		tok := rest[i]
		switch {
		case tok == "--all" || tok == "--include-pass-direct":
			cfg.ShowPassDirect = true
		case tok == "--no-balance":
			cfg.NoBalance = true
		case tok == "--color":
			t := true
			forceColor = &t
		case tok == "--no-color":
			f := false
			forceColor = &f
		case tok == "--interval":
			if i+1 >= len(rest) {
				return cfg, forceColor, errors.New(data.Tr("--interval erwartet eine Dauer (z.B. 2s)", "--interval expects a duration (e.g. 2s)"))
			}
			d, err := time.ParseDuration(rest[i+1])
			if err != nil {
				return cfg, forceColor, fmt.Errorf(data.Tr("ungültiges --interval %q: %w", "invalid --interval %q: %w"), rest[i+1], err)
			}
			cfg.Interval = d
			i++
		case strings.HasPrefix(tok, "--interval="):
			raw := strings.SplitN(tok, "=", 2)[1]
			d, err := time.ParseDuration(raw)
			if err != nil {
				return cfg, forceColor, fmt.Errorf(data.Tr("ungültiges --interval %q: %w", "invalid --interval %q: %w"), raw, err)
			}
			cfg.Interval = d
		case tok == "--limit":
			if i+1 >= len(rest) {
				return cfg, forceColor, errors.New(data.Tr("--limit erwartet eine Ganzzahl >= 0", "--limit expects an integer >= 0"))
			}
			v, err := strconv.Atoi(rest[i+1])
			if err != nil {
				return cfg, forceColor, fmt.Errorf(data.Tr("ungültiges --limit %q: %w", "invalid --limit %q: %w"), rest[i+1], err)
			}
			cfg.Limit = v
			i++
		case strings.HasPrefix(tok, "--limit="):
			raw := strings.SplitN(tok, "=", 2)[1]
			v, err := strconv.Atoi(raw)
			if err != nil {
				return cfg, forceColor, fmt.Errorf(data.Tr("ungültiges --limit %q: %w", "invalid --limit %q: %w"), raw, err)
			}
			cfg.Limit = v
		default:
			return cfg, forceColor, fmt.Errorf(data.Tr("unbekannte TUI-Option: %s", "unknown TUI option: %s"), tok)
		}
	}

	if cfg.Interval < 200*time.Millisecond {
		return cfg, forceColor, errors.New(data.Tr("--interval muss mindestens 200ms betragen", "--interval must be at least 200ms"))
	}
	if cfg.Limit < 0 {
		return cfg, forceColor, errors.New(data.Tr("--limit muss >= 0 sein", "--limit must be >= 0"))
	}
	return cfg, forceColor, nil
}

func runStatsCLI(ctx context.Context, rest []string, stdout, stderr io.Writer, stdoutIsTTY, localOnly bool) int {
	if hasFlag(rest, "-h") || hasFlag(rest, "--help") {
		fmt.Fprintln(stdout, UsageTextForLang())
		return 0
	}
	opts, err := parseStatsOptions(rest)
	if err != nil {
		fmt.Fprintf(stderr, "[ctx] %v\n", err)
		return 2
	}
	hasJSON := hasFlag(rest, "--json")
	withBalance := !localOnly && !hasFlag(rest, "--no-balance")
	includePassDirect := hasFlag(rest, "--all") || hasFlag(rest, "--include-pass-direct")
	var forceColor *bool
	if hasFlag(rest, "--color") {
		t := true
		forceColor = &t
	} else if hasFlag(rest, "--no-color") {
		f := false
		forceColor = &f
	}

	if hasFlag(rest, "--drain-spool") {
		res := DrainSpoolReport()
		if hasJSON {
			b, _ := json.Marshal(res)
			fmt.Fprintln(stdout, string(b))
		} else if res.OK {
			fmt.Fprintf(stdout, data.Tr("Spool gedrainet (%d Einträge übernommen).\n", "Spool drained (%d entries merged).\n"), res.Drained)
		} else {
			errMsg := ""
			if res.Error != nil {
				errMsg = *res.Error
			}
			fmt.Fprintf(stderr, data.Tr("[ctx] Spool-Drain unvollständig (%d offen): %s\n", "[ctx] Spool drain incomplete (%d pending): %s\n"), res.SpoolPending, errMsg)
		}
		if res.OK {
			return 0
		}
		return 1
	}

	if cdTarget := opts.clear; cdTarget != "" {
		res, code := ClearCooldownReport(cdTarget)
		if hasJSON {
			b, _ := json.Marshal(res)
			fmt.Fprintln(stdout, string(b))
		} else if code == 0 {
			fmt.Fprintf(stdout, data.Tr("Quota-Cooldown für %s gelöscht.\n", "Quota cooldown cleared for %s.\n"), cdTarget)
		} else if res.Error != nil {
			fmt.Fprintf(stderr, "[ctx] %s\n", *res.Error)
		}
		return code
	}

	if opts.reset != "" {
		return ResetStats(opts.reset, stdout, stderr)
	}

	if hasFlag(rest, "--audit") {
		rep := buildAuditReport(opts.days, localOnly)
		if hasJSON {
			b, _ := json.Marshal(rep)
			fmt.Fprintln(stdout, string(b))
		} else {
			fmt.Fprintln(stdout, FormatAuditText(rep, ResolveColor(forceColor, stdoutIsTTY)))
		}
		return 0
	}

	if hasFlag(rest, "--balance-only") {
		if localOnly {
			fmt.Fprintln(stderr, data.Tr("[ctx] --balance-only benötigt Netzwerkzugriff.", "[ctx] --balance-only requires network access."))
			return 2
		}
		if !withBalance {
			fmt.Fprintln(stderr, data.Tr("[ctx] --balance-only und --no-balance sind nicht kombinierbar.", "[ctx] --balance-only and --no-balance cannot be combined."))
			return 2
		}
		now := time.Now()
		resp := data.BalanceOnlyResponse{
			GeneratedAt:    now.UTC().Format("2006-01-02T15:04:05Z"),
			GeneratedLocal: now.Format("15:04:05"),
			Balance:        FetchOpenRouterBalanceDetailed(ctx, 4*time.Second),
		}
		b, _ := json.Marshal(resp)
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	if hasJSON {
		snap := buildStatsSnapshot(ctx, withBalance, includePassDirect, opts.limit, localOnly)
		b, _ := json.Marshal(snap)
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	var bal *data.Balance
	if withBalance {
		bal = FetchOpenRouterBalance(ctx, 4*time.Second)
	}
	fmt.Fprintln(stdout, renderStats(ResolveColor(forceColor, stdoutIsTTY), bal, includePassDirect, localOnly))
	return 0
}

// RunCLI executes the full ctx CLI (including TUI/watch, stats, repair-lock, map, run, read, hygiene, log, diff, commit, ask).
func RunCLI(
	argv []string,
	stdin io.Reader,
	stdinIsTTY bool,
	stdout io.Writer,
	stdoutIsTTY bool,
	stderr io.Writer,
	launchTUI func(TUIConfig) int,
) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	backend, allowFallback, args, err := ParseGlobalOptions(argv)
	if err != nil {
		fmt.Fprintf(stderr, "[ctx] %v\n", err)
		return 1
	}

	var mode string
	var rest []string
	if len(args) == 0 {
		if stdinIsTTY {
			mode = "tui"
		} else {
			mode = "log"
		}
	} else {
		switch args[0] {
		case "-v", "--version", "version":
			fmt.Fprintf(stdout, "ctx %s\n", Version)
			return 0
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, UsageTextForLang())
			return 0
		default:
			if strings.HasPrefix(args[0], "-") && stdinIsTTY {
				mode = "tui"
				rest = args
			} else {
				mode = args[0]
				rest = args[1:]
			}
		}
	}

	localOnly := backend == "local"
	if mode == "tui" || mode == "watch" {
		if hasFlag(rest, "-h") || hasFlag(rest, "--help") {
			fmt.Fprintln(stdout, UsageTextForLang())
			return 0
		}
		if hasFlag(rest, "--version") {
			fmt.Fprintf(stdout, "ctx %s\n", Version)
			return 0
		}
		cfg, forceColor, err := parseTUIConfig(rest)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		cfg.LocalOnly = localOnly
		cfg.NoBalance = cfg.NoBalance || localOnly
		if stdoutIsTTY && launchTUI != nil {
			stop()
			return launchTUI(cfg)
		}
		var bal *data.Balance
		if !cfg.NoBalance {
			bal = FetchOpenRouterBalance(ctx, 4*time.Second)
		}
		fmt.Fprintln(stdout, renderStats(ResolveColor(forceColor, stdoutIsTTY), bal, cfg.ShowPassDirect, localOnly))
		return 0
	}

	if mode == "stats" {
		return runStatsCLI(ctx, rest, stdout, stderr, stdoutIsTTY, localOnly)
	}

	if mode == "repair-lock" {
		return RunRepairLockCLI(rest, stdout, stderr)
	}

	if mode == "map" {
		return RunMapMode(rest, stdout, stderr)
	}

	if mode == "tee" {
		return RunTeeCLI(rest, stdout, stderr)
	}

	if mode == "rewrite" {
		return runRewriteCLI(rest, stdout, stderr, localOnly)
	}

	if mode == "hook" {
		return runHookCLI(rest, stdin, stdout, stderr, localOnly)
	}

	switch mode {
	case "log", "diff", "commit", "ask", "run", "read", "hygiene":
	default:
		fmt.Fprintln(stderr, UsageTextForLang())
		return 1
	}

	isLog := mode == "log" || mode == "run"
	reportJSON := isLog && len(rest) > 0 && rest[0] == "--report-json"
	if reportJSON {
		rest = rest[1:]
	}
	modelRequired := func() int {
		fmt.Fprintln(stderr, data.Tr("[ctx] Diese Aufgabe benötigt ein Modell. --local-only erlaubt nur lokale Auszüge.", "[ctx] This task requires a model. --local-only supports local excerpts only."))
		return 2
	}
	if localOnly && (mode == "commit" || mode == "hygiene" || mode == "ask") {
		return modelRequired()
	}
	var report *logReport
	if reportJSON {
		report = &logReport{Mode: mode}
	}

	taskPrompt := ""
	var rawBytes []byte
	var teeRawBytes []byte
	var teeSlug string
	started := time.Now()
	var logFromStdin, explicitQuery, isQueried, prestripApplied bool
	var runCmdSlug string
	teeEligible := false
	prestripSavedTokens := 0
	hasRawInput := true
	exitCode := 0
	inferredCWD := SafeGetcwd()

	writeTeeHint := func(w io.Writer, slug string, origRaw []byte, ensureLeadingNewline bool, prevOutput []byte) {
		teePath, anchors := SaveTeeRawLogWithAnchors(slug, origRaw)
		if report != nil {
			report.RawLogPath = teePath
			return
		}
		if teePath == "" || w == nil {
			return
		}
		if ensureLeadingNewline && len(prevOutput) > 0 && prevOutput[len(prevOutput)-1] != '\n' {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, data.Tr("[Roh-Log: %s]\n", "[Raw-Log: %s]\n"), teePath)
		if len(anchors) > 0 {
			fmt.Fprintf(w, data.Tr("[Roh-Log-Anker: %s | Suche: ctx tee search latest \"<muster>\"]\n", "[Raw-Log-Anchor: %s | Search: ctx tee search latest \"<pattern>\"]\n"), strings.Join(anchors, ", "))
		}
	}

	emitTeeHint := func() {
		if !teeEligible || len(teeRawBytes) == 0 {
			return
		}
		writeTeeHint(stdout, teeSlug, teeRawBytes, false, nil)
	}

	switch mode {
	case "run":
		if len(rest) == 0 {
			fmt.Fprintln(stderr, data.Tr("Usage: ctx run <befehl...>", "Usage: ctx run <command...>"))
			return 1
		}
		if IsHookGuardedCommand(rest) {
			fmt.Fprintln(
				stderr,
				data.Tr(
					"[ctx] Sicherheits-/Hook-Regel: espsecure / gh pr merge|create / git push "+
						"nicht über ctx wrappen, sondern direkt ausführen.",
					"[ctx] Security/hook rule: do not wrap espsecure / gh pr merge|create / git push "+
						"with ctx; run directly.",
				),
			)
			return 2
		}
		if IsRecursiveCtxCommand(rest) {
			fmt.Fprintln(
				stderr,
				data.Tr(
					"[ctx] Sicherheits-/Hook-Regel: ctx nicht rekursiv über ctx run wrappen.",
					"[ctx] Security/hook rule: do not wrap ctx recursively inside ctx run.",
				),
			)
			return 2
		}
		tRun := time.Now()
		var cmd *exec.Cmd
		if len(rest) == 1 {
			cmd = exec.Command("sh", "-c", rest[0])
		} else {
			cmd = exec.Command(rest[0], rest[1:]...)
		}
		pr, pw, pipeErr := os.Pipe()
		if pipeErr != nil {
			fmt.Fprintf(stderr, data.Tr("[ctx] Ausführungsfehler: %v\n", "[ctx] Execution error: %v\n"), pipeErr)
			return 1
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		var outBuf lockedCountBuffer
		// A separate process group cannot read directly from the controlling terminal.
		if !stdinIsTTY {
			cmd.Stdin = stdin
		}
		cmd.Stdout = pw
		cmd.Stderr = pw
		if startErr := cmd.Start(); startErr != nil {
			_ = pw.Close()
			_ = pr.Close()
			if errors.Is(startErr, exec.ErrNotFound) || errors.Is(startErr, os.ErrNotExist) {
				fmt.Fprintf(stderr, data.Tr("[ctx] Befehl nicht gefunden: %v\n", "[ctx] Command not found: %v\n"), startErr)
				return 127
			}
			fmt.Fprintf(stderr, data.Tr("[ctx] Ausführungsfehler: %v\n", "[ctx] Execution error: %v\n"), startErr)
			return 1
		}
		_ = pw.Close()

		closeReader := sync.OnceFunc(func() {
			_ = pr.Close()
		})
		pipeEOF := make(chan struct{})
		go func() {
			_, _ = io.Copy(&outBuf, pr)
			closeReader()
			close(pipeEOF)
		}()

		pid := cmd.Process.Pid
		leaderExited := make(chan struct{})
		go func() {
			_ = waitProcessNoReap(pid)
			close(leaderExited)
		}()

		runTimeout := ResolveRunTimeout()
		var timeoutChan <-chan time.Time
		if runTimeout > 0 {
			timer := time.NewTimer(runTimeout)
			defer timer.Stop()
			timeoutChan = timer.C
		}

		hbInterval := ResolveHeartbeatInterval()
		var hbChan <-chan time.Time
		if hbInterval > 0 && stderr != nil {
			ticker := time.NewTicker(hbInterval)
			defer ticker.Stop()
			hbChan = ticker.C
		}

		reapAndDrain := func() {
			terminateProcessGroup(pid, leaderExited)
			waitDone := make(chan error, 1)
			go func() {
				waitDone <- cmd.Wait()
			}()
			select {
			case <-waitDone:
			case <-time.After(1 * time.Second):
			}
			drainPipeAfterKill(closeReader, pipeEOF)
		}

		leaderCh := (<-chan struct{})(leaderExited)
		eofCh := (<-chan struct{})(pipeEOF)
		for leaderCh != nil || eofCh != nil {
			select {
			case <-leaderCh:
				leaderCh = nil
			case <-eofCh:
				eofCh = nil
			case <-hbChan:
				bw, lw := outBuf.Stats()
				elapsedS := int(time.Since(tRun).Seconds())
				fmt.Fprintf(stderr, data.Tr("[ctx] aktiv: Befehl läuft seit %ds (%d Zeilen, %s erfasst)…\n", "[ctx] active: command running for %ds (%d lines, %s captured)…\n"), elapsedS, lw, formatShortBytes(bw))
			case <-timeoutChan:
				reapAndDrain()
				timeoutS := int(runTimeout.Seconds())
				if timeoutS < 1 {
					timeoutS = int(time.Since(tRun).Seconds())
				}
				if stderr != nil {
					fmt.Fprintf(stderr, data.Tr("[ctx] TIMEOUT nach %ds (CTX_FILTER_CMD_TIMEOUT_S) — Prozessgruppe %d beendet.\n", "[ctx] TIMEOUT after %ds (CTX_FILTER_CMD_TIMEOUT_S) — process group %d terminated.\n"), timeoutS, pid)
				}
				if outBuf.IsBinary() {
					if report != nil {
						fmt.Fprintln(stderr, data.Tr("[ctx] JSON-Berichte benötigen Text.", "[ctx] JSON reports require text input."))
						return 124
					}
					fmt.Fprintf(stdout, data.Tr("\n[ctx: COMMAND_TIMEOUT nach %ds — Prozessgruppe beendet | Exit-Code: 124]\n", "\n[ctx: COMMAND_TIMEOUT after %ds — process group terminated | Exit code: 124]\n"), timeoutS)
					return 124
				}
				tailBytes := outBuf.Bytes()
				tailLines := splitLinesLikePython(safeText(tailBytes))
				if len(tailLines) > 80 {
					if report != nil {
						report.Truncated = true
					}
					tailLines = tailLines[len(tailLines)-80:]
				}
				if report != nil {
					report.capture(tailBytes)
					writeTeeHint(stderr, BuildTeeSlug(rest), tailBytes, false, nil)
					return report.write(stdout, "timeout", strings.Join(tailLines, "\n"), 124)
				}
				if len(tailLines) > 0 && strings.TrimSpace(strings.Join(tailLines, "")) != "" {
					fmt.Fprintln(stdout, strings.Join(tailLines, "\n"))
				}
				fmt.Fprintf(stdout, data.Tr("\n[ctx: COMMAND_TIMEOUT nach %ds — Prozessgruppe beendet | Exit-Code: 124]\n", "\n[ctx: COMMAND_TIMEOUT after %ds — process group terminated | Exit code: 124]\n"), timeoutS)
				writeTeeHint(stderr, BuildTeeSlug(rest), tailBytes, false, nil)
				return 124
			case <-ctx.Done():
				reapAndDrain()
				if stderr != nil {
					fmt.Fprintf(stderr, data.Tr("[ctx] ABGEBROCHEN (%v) — Prozessgruppe %d beendet.\n", "[ctx] CANCELLED (%v) — process group %d terminated.\n"), ctx.Err(), pid)
				}
				if outBuf.IsBinary() {
					if report != nil {
						fmt.Fprintln(stderr, data.Tr("[ctx] JSON-Berichte benötigen Text.", "[ctx] JSON reports require text input."))
					}
					return 130
				}
				captured := outBuf.Bytes()
				if report != nil {
					tailLines := splitLinesLikePython(safeText(captured))
					if len(tailLines) > 80 {
						report.Truncated = true
						tailLines = tailLines[len(tailLines)-80:]
					}
					report.capture(captured)
					writeTeeHint(stderr, BuildTeeSlug(rest), captured, false, nil)
					return report.write(stdout, "cancelled", strings.Join(tailLines, "\n"), 130)
				}
				writeTeeHint(stderr, BuildTeeSlug(rest), captured, false, nil)
				return 130
			}
		}

		runErr := cmd.Wait()

		if runErr != nil {
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) {
				exitCode = exitErr.ExitCode()
				if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
					exitCode = 128 + int(status.Signal())
				}
			} else if errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, os.ErrNotExist) {
				fmt.Fprintf(stderr, data.Tr("[ctx] Befehl nicht gefunden: %v\n", "[ctx] Command not found: %v\n"), runErr)
				return 127
			} else {
				fmt.Fprintf(stderr, data.Tr("[ctx] Ausführungsfehler: %v\n", "[ctx] Execution error: %v\n"), runErr)
				return 1
			}
		}
		if outBuf.IsBinary() {
			if size, _ := outBuf.Stats(); size > MaxCaptureBytes {
				fmt.Fprintf(stderr, data.Tr("[ctx] Binäre Befehlsausgabe überschreitet das Ausgabelimit (%d Bytes).\n", "[ctx] Binary command output exceeds output limit (%d bytes).\n"), MaxCaptureBytes)
				if exitCode == 0 {
					return 1
				}
				return exitCode
			}
			if report != nil {
				fmt.Fprintln(stderr, data.Tr("[ctx] JSON-Berichte benötigen Text.", "[ctx] JSON reports require text input."))
				return 1
			}
			_, _ = stdout.Write(outBuf.Bytes())
			return exitCode
		}
		rawBytes = outBuf.Bytes()
		runCmdSlug = BuildTeeSlug(rest)
		if exitCode == 0 {
			taskPrompt = data.Tr(
				"Fasse das Build-/Test-Ergebnis und etwaige Warnungen kompakt zusammen.",
				"Summarize the build/test result and any warnings compactly.",
			)
		} else {
			taskPrompt = data.Trf(
				"Befehl scheiterte mit Exit-Code %d. Extrahiere alle Fehler mit Datei:Zeile, Ursache und relevantem Log-Ausschnitt.",
				"Command failed with exit code %d. Extract all errors with file:line, root cause, and relevant log excerpt.",
				exitCode,
			)
		}

	case "read":
		tRead := time.Now()
		inferredCWD = InferCWD(rest)
		if _, readQuery, parseErr := parseReadArgs(rest); parseErr == nil {
			isQueried = readQuery != ""
			if localOnly && readQuery != "" {
				return modelRequired()
			}
		}
		var passthroughOK bool
		rawBytes, taskPrompt, passthroughOK, err = BuildReadPayload(rest, MaxInputBytes)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		if len(bytes.TrimSpace(rawBytes)) == 0 {
			fmt.Fprintln(stdout, data.Tr("Datei(en) leer.", "File(s) empty."))
			return 0
		}
		if passthroughOK {
			RecordLocalStats("read", len(rawBytes), len(rawBytes), time.Since(tRead).Seconds(), "pass-direct", inferredCWD, stderr)
			io.WriteString(stdout, safeText(rawBytes))
			return 0
		}

	case "hygiene":
		taskPrompt = data.Tr(
			"Prüfe diesen Git-Diff kompakt auf: "+
				"1) Nicht-englische Kommentare/Strings/UI-Texte (wo Englisch erwartet), "+
				"2) Privacy/Secrets (private IPs wie 192.168.x/10.x, echte MACs, VINs, Keys/Tokens), "+
				"3) offensichtliche Bugs (Buffer-Overflows, Resource-/FD-Leaks, uninitialisierte Felder, Null-Derefs). "+
				"Nenne exakt Datei:Zeile pro Befund oder 'CLEAN', falls unauffällig.",
			"Review this Git diff compactly for: "+
				"1) Non-English comments/strings/UI text (where English is expected), "+
				"2) Privacy/secrets (private IPs like 192.168.x/10.x, real MACs, VINs, keys/tokens), "+
				"3) obvious bugs (buffer overflows, resource/FD leaks, uninitialized fields, null derefs). "+
				"Report exact file:line per finding or 'CLEAN' if none.",
		)
		if useGitDiff(rest, stdin, stdinIsTTY) {
			rawBytes, err = runHygieneGitDiff(ctx, rest, stderr)
			if err == nil && len(bytes.TrimSpace(rawBytes)) == 0 && len(rest) == 0 {
				rawBytes, err = runHygieneGitDiff(ctx, []string{"--staged"}, stderr)
			}
		} else {
			rawBytes, err = readDiffInput(stdin)
		}
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		if len(bytes.TrimSpace(rawBytes)) == 0 {
			fmt.Fprintln(stdout, data.Tr("Kein Diff für Hygiene-Prüfung gefunden.", "No diff found for hygiene check."))
			if !useGitDiff(rest, stdin, stdinIsTTY) {
				return 1
			}
			return 0
		}
		if !containsGitPatch(rawBytes) {
			fmt.Fprintln(stderr, data.Tr(
				"[ctx] Hygiene-Prüfung unvollständig: Bitte für jede Datei einen Text-Patch mit git diff --patch --no-color liefern. Binärdateien lokal prüfen.",
				"[ctx] Hygiene check incomplete: supply a plain-text patch for every file using git diff --patch --no-color. Review binary files locally.",
			))
			return 1
		}
		origLen := len(rawBytes)
		var withheld bool
		rawBytes, withheld = PrestripDiff(rawBytes)
		if withheld {
			fmt.Fprintln(stderr, data.Tr(
				"[ctx] Hygiene-Prüfung unvollständig: sensible oder nicht eindeutig zuordenbare Dateien im Diff. Bitte getrennt lokal prüfen.",
				"[ctx] Hygiene check incomplete: sensitive or unattributable files in diff. Review them separately locally.",
			))
			return 1
		}
		if origLen > len(rawBytes) {
			prestripSavedTokens = (origLen - len(rawBytes)) / 4
		}
		rawBytes = []byte(DecodeUTF8Replace(rawBytes))
		if len(rawBytes) > MaxInputBytes {
			fmt.Fprintf(stderr, data.Tr(
				"[ctx] Hygiene-Diff überschreitet das Prüflimit (%d Bytes). Bitte den Diff nach Dateien aufteilen.\n",
				"[ctx] Hygiene diff exceeds review limit (%d bytes). Split the diff by file.\n",
			), MaxInputBytes)
			return 1
		}

	case "log":
		var customQuery, logCWD string
		var logCode int
		rawBytes, customQuery, logCWD, logCode, err = BuildLogPayload(rest, stdinIsTTY, stdin)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			if logCode != 0 {
				return logCode
			}
			return 1
		}
		if logCWD != "" {
			inferredCWD = logCWD
		}
		if customQuery != "" {
			if localOnly {
				return modelRequired()
			}
			taskPrompt = customQuery
		} else {
			taskPrompt = data.Tr(
				"Extrahiere alle Compiler-, Test- oder Laufzeitfehler mit Datei:Zeile, Ursache und dem relevanten Log-Ausschnitt.",
				"Extract all compiler, test, or runtime errors with file:line, root cause, and relevant log excerpt.",
			)
		}
		logFromStdin = logCWD == ""
		explicitQuery = customQuery != ""
		isQueried = explicitQuery

	case "diff":
		tDiff := time.Now()
		taskPrompt = data.Tr(
			"Fasse die Änderungen dieses Git-Diffs kompakt pro Datei zusammen und nenne potenzielle Risiken oder Fehler.",
			"Summarize the changes in this Git diff compactly per file and note potential risks or bugs.",
		)
		if useGitDiff(rest, stdin, stdinIsTTY) {
			rawBytes, err = runGitDiff(ctx, rest, stderr)
		} else {
			rawBytes, err = readDiffInput(stdin)
		}
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		if len(bytes.TrimSpace(rawBytes)) == 0 {
			fmt.Fprintln(stdout, data.Tr("Kein Diff vorhanden.", "No diff found."))
			return 0
		}
		origLen := len(rawBytes)
		rawBytes, _ = PrestripDiff(rawBytes)
		rawBytes = []byte(safeText(rawBytes))
		if origLen > len(rawBytes) {
			prestripSavedTokens = (origLen - len(rawBytes)) / 4
		}
		if FitsPassthrough(rawBytes) {
			tierName := "pass-direct"
			inLen := len(rawBytes)
			if prestripSavedTokens > 0 {
				tierName = "pass-strip"
				inLen = origLen
			}
			RecordLocalStats("diff", inLen, len(rawBytes), time.Since(tDiff).Seconds(), tierName, inferredCWD, stderr)
			_, _ = stdout.Write(rawBytes)
			return 0
		}

	case "commit":
		taskPrompt = data.Tr(
			"Erstelle eine präzise Conventional-Commit-Message (1 Titelzeile + max. 5 Bullet-Points) für diesen Diff.",
			"Draft a concise Conventional Commit message (1 subject line + max 5 bullet points) for this diff.",
		)
		rawBytes, err = runGitDiff(ctx, []string{"--staged", "--no-ext-diff", "--no-color"}, stderr)
		if err == nil && len(bytes.TrimSpace(rawBytes)) == 0 {
			rawBytes, err = runGitDiff(ctx, []string{"--no-ext-diff", "--no-color"}, stderr)
		}
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		if len(bytes.TrimSpace(rawBytes)) == 0 {
			fmt.Fprintln(stdout, data.Tr("Keine Änderungen für Commit-Entwurf gefunden.", "No changes found for commit draft."))
			return 0
		}
		origLen := len(rawBytes)
		var withheld bool
		rawBytes, withheld = PrestripDiff(rawBytes)
		if withheld && !containsAnyGitDiffHeader(rawBytes) && !HasRemainingDiffHunks(rawBytes) {
			fmt.Fprintln(stderr, data.Tr(
				"[ctx] Commit-Entwurf abgebrochen: alle Änderungen im Diff stammen aus sensiblen oder nicht zuordenbaren Dateien.",
				"[ctx] Commit draft aborted: all diff changes were withheld as sensitive or unattributable.",
			))
			return 1
		}
		if origLen > len(rawBytes) {
			prestripSavedTokens = (origLen - len(rawBytes)) / 4
		}

	case "ask":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		taskPrompt = strings.TrimSpace(strings.Join(rest, " "))
		if taskPrompt == "" {
			taskPrompt = data.Tr("Fasse den Inhalt kompakt zusammen.", "Summarize the content compactly.")
		}
		if stdinIsTTY {
			hasRawInput = false
		} else {
			rawBytes, err = readLogStream(stdin)
			if err != nil {
				fmt.Fprintf(stderr, "[ctx] %v\n", err)
				return 1
			}
			if len(bytes.TrimSpace(rawBytes)) == 0 {
				hasRawInput = false
			}
		}
	}

	if isLog {
		if mode == "log" && bytes.IndexByte(rawBytes, 0) >= 0 {
			fmt.Fprintln(stderr, data.Tr("[ctx] Binärdaten im log-Modus nicht unterstützt.", "[ctx] Binary data not supported in log mode."))
			return 1
		}
		orig := rawBytes
		captureTruncated := logCaptureTruncated(orig)
		cleaned := safeText(orig)
		report.captureCleaned(cleaned, captureTruncated)
		if report == nil && captureTruncated {
			fmt.Fprintln(stderr, data.Tr("[ctx] Log-Erfassung unvollständig. Teile der Mitte fehlen.", "[ctx] Log capture truncated. Part of the middle is missing."))
		}
		if len(bytes.TrimSpace(orig)) == 0 {
			if mode == "log" && report == nil {
				fmt.Fprintln(stdout, data.Tr("Keine Log-Eingabe vorhanden.", "No log input provided."))
				return 0
			}
			return report.write(stdout, "pass-direct", string(orig), exitCode)
		}
		if !explicitQuery && !captureTruncated && (FitsPassthrough(orig) || isJSONStream(orig)) {
			RecordLocalStatsWithSlug(mode, len(orig), len(cleaned), time.Since(started).Seconds(), "pass-direct", inferredCWD, runCmdSlug, stderr)
			return report.write(stdout, "pass-direct", cleaned, exitCode)
		}
		rawBytes = []byte(cleaned)
		// A question may be about a line that generic prestrip would remove.
		if !explicitQuery {
			rawBytes = PrestripBuildLog(rawBytes)
			prestripApplied = true
		}
		prestripSavedTokens = max(0, len(orig)-len(rawBytes)) / 4
		if mode == "run" || logFromStdin {
			teeRawBytes, teeSlug = orig, runCmdSlug
			if logFromStdin {
				teeSlug = "log_stdin"
			}
			teeEligible = exitCode != 0 || len(orig) >= TeeMinArchiveBytes
		}
		if !explicitQuery && FitsPassthrough(rawBytes) {
			RecordLocalStatsWithSlug(mode, len(orig), len(rawBytes), time.Since(started).Seconds(), "pass-strip", inferredCWD, runCmdSlug, stderr)
			if report == nil {
				_, _ = stdout.Write(rawBytes)
			}
			if teeEligible {
				writeTeeHint(stdout, teeSlug, orig, true, rawBytes)
			}
			if report != nil {
				return report.write(stdout, "pass-strip", string(rawBytes), exitCode)
			}
			return exitCode
		}
	}

	sysPrompt := ActiveSystemPrompt()
	var userContent, snippet string
	var overhead int
	if !hasRawInput {
		userContent = RedactSecrets(taskPrompt)
		overhead = len(sysPrompt) / 4
	} else {
		// Mask complete credentials before a final size cut can split them.
		sanitized := string(rawBytes)
		if mode == "hygiene" {
			// Compare credential masking alone. CRLF is valid patch content.
			sanitized = RedactSecrets(sanitized)
		} else if !isLog {
			sanitized = safeText(rawBytes)
		}
		if mode == "hygiene" && sanitized != string(rawBytes) {
			fmt.Fprintln(stderr, data.Tr("[ctx] Mögliche Zugangsdaten im Patch erkannt. Bitte lokal prüfen. Kein Upload.", "[ctx] Possible credentials detected in the patch. Review locally. No upload."))
			return 3
		}
		if (mode == "hygiene" || mode == "diff" || mode == "commit") && len(sanitized) > MaxInputBytes {
			fmt.Fprintln(stderr, data.Tr("[ctx] Patch überschreitet das Prüflimit. Bitte nach Dateien aufteilen.", "[ctx] Patch exceeds the review limit. Split it by file."))
			return 1
		}
		snippet = TrimBytes([]byte(sanitized), MaxInputBytes, isLog)
		if len(sanitized) > MaxInputBytes {
			if report != nil {
				report.Truncated = true
			} else {
				fmt.Fprintln(stderr, data.Tr("[ctx] Eingabe gekürzt. Die Ausgabe bezieht sich auf einen Ausschnitt.", "[ctx] Input truncated. The result covers a sample."))
			}
		}
		if localOnly {
			RecordLocalStatsWithSlug(mode, len(rawBytes)+4*prestripSavedTokens, len(snippet), time.Since(started).Seconds(), "pass-strip", inferredCWD, runCmdSlug, stderr)
			if report == nil {
				io.WriteString(stdout, snippet)
			}
			if teeEligible {
				writeTeeHint(stdout, teeSlug, teeRawBytes, true, []byte(snippet))
			}
			if report != nil {
				return report.write(stdout, "local", snippet, exitCode)
			}
			return exitCode
		}
		// A quoted source cannot terminate its own field or replace the task.
		safeTask := RedactSecrets(taskPrompt)
		request, _ := marshalJSONNoEscapeHTML(map[string]string{"source": snippet, "task": safeTask})
		userContent = string(request)
		wrapper, _ := marshalJSONNoEscapeHTML(map[string]string{"source": "", "task": safeTask})
		overhead = (len(sysPrompt) + len(wrapper)) / 4
	}

	emitAnswer := func(res CallResult) int {
		if mode == "hygiene" && strings.TrimSpace(res.Content) != "CLEAN" {
			exitCode = 3
		}
		if report != nil {
			emitTeeHint()
			return report.write(stdout, res.Tier, res.Content, exitCode)
		}
		fmt.Fprintln(stdout, res.Content)
		fmt.Fprintln(stdout)
		if mode == "run" {
			fmt.Fprintf(stdout, data.Tr("[Exit-Code: %d]\n", "[Exit code: %d]\n"), exitCode)
		}
		emitTeeHint()
		fmt.Fprintln(stdout, FormatFooter(res, prestripSavedTokens))
		return exitCode
	}
	var cacheKey string
	if ResolveCacheEnabled() && IsCacheableMode(mode) {
		if cacheTTL := ResolveCacheTTL(); cacheTTL > 0 {
			// Key the exact sanitized model input, including timing, paths and query.
			cacheKey = responseCacheKeyForRoute(mode, backend, allowFallback, userContent)
			tCache := time.Now()
			if hit, ok := LookupResponseCache(cacheKey, cacheTTL); ok {
				filtTok := hit.FilteredTokens
				if filtTok <= 0 {
					filtTok = maxInt(1, len(hit.Content)/4)
				}
				rawTok := hit.RawTokens
				if rawTok <= 0 {
					rawTok = maxInt(1, (len(sysPrompt)+len(userContent))/4-overhead)
				}
				cachedRes := CallResult{
					Provider:       "local",
					Backend:        "ctx (local-cache)",
					Tier:           "cache-hit",
					CmdSlug:        runCmdSlug,
					ElapsedS:       time.Since(tCache).Seconds(),
					RawTokens:      rawTok,
					FilteredTokens: filtTok,

					CostUSD:         0.0,
					Content:         hit.Content,
					Queried:         isQueried,
					PrestripApplied: prestripApplied,
				}
				RecordStats(mode, cachedRes, prestripSavedTokens, inferredCWD, stderr)
				return emitAnswer(cachedRes)
			}
		}
	}

	invoked := time.Now()
	result, failureReason := InvokeWithFallback(ctx, backend, allowFallback, userContent, overhead, mode, stderr)
	if result == nil {
		if isLog && !explicitQuery {
			if mode == "log" {
				exitCode = 1
			}
			// Keep the child status, explicitly distinguish the filter failure.
			excerpt := TrimBytes([]byte(snippet), RunPassthroughMaxBytes, true)
			RecordLocalStatsWithSlug(mode, len(rawBytes), len(excerpt), time.Since(invoked).Seconds(), "filter-failed", inferredCWD, runCmdSlug, stderr)
			if report != nil {
				report.Truncated = report.Truncated || len(snippet) > RunPassthroughMaxBytes
				emitTeeHint()
				return report.write(stdout, "FILTER_FAILED", excerpt, exitCode)
			}
			fmt.Fprintln(stdout, excerpt)
			emitTeeHint()
			fmt.Fprintf(stdout, "\n[ctx: FILTER_FAILED — %s]\n", RedactSecrets(failureReason))
			return exitCode
		}
		emitTeeHint()
		if report != nil {
			return report.write(stdout, "FILTER_FAILED", "", 1)
		}
		return 1
	}

	if cacheKey != "" {
		StoreResponseCache(cacheKey, CacheEntry{
			CreatedAtUnix:  time.Now().Unix(),
			Mode:           mode,
			Provider:       result.Provider,
			Backend:        result.Backend,
			Content:        result.Content,
			RawTokens:      result.RawTokens,
			FilteredTokens: result.FilteredTokens,
		})
	}

	result.ElapsedS = time.Since(invoked).Seconds()
	result.CmdSlug = runCmdSlug
	result.Queried = isQueried
	result.PrestripApplied = prestripApplied
	RecordStats(mode, *result, prestripSavedTokens, inferredCWD, stderr)
	return emitAnswer(*result)
}

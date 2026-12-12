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
	"unicode/utf8"

	"github.com/0Bu/ctx-filter/internal/data"
)

type lockedCountBuffer struct {
	mu           sync.Mutex
	buf          []byte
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
	tail := p
	if len(tail) > MaxCaptureBytes {
		tail = tail[len(tail)-MaxCaptureBytes:]
	}
	if len(b.buf) < MaxCaptureBytes {
		n := minInt(len(tail), MaxCaptureBytes-len(b.buf))
		b.buf = append(b.buf, tail[:n]...)
		tail = tail[n:]
	}
	n := copy(b.buf[b.start:], tail)
	copy(b.buf, tail[n:])
	b.start = (b.start + len(tail)) % MaxCaptureBytes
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
	var out []byte
	if omitted := b.bytesWritten - int64(len(b.buf)); omitted > 0 {
		out = fmt.Appendf(out, "[... %d Bytes am Anfang gekürzt ...]\n", omitted)
	}
	prefixLen := len(out)
	out = append(out, b.buf[b.start:]...)
	out = append(out, b.buf[:b.start]...)
	if prefixLen > 0 {
		start := prefixLen
		for start < len(out) && !utf8.RuneStart(out[start]) {
			start++
		}
		out = append(out[:prefixLen], out[start:]...)
	}
	return out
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

	allowFallback := getEnvTrim("CTX_FILTER_FALLBACK") != "0"

	var args []string
	if len(argv) > 1 {
		args = argv[1:]
	}
	var rest []string
	for i := 0; i < len(args); {
		arg := args[i]
		if arg == "-b" || arg == "--backend" {
			if i+1 >= len(args) {
				return "", false, nil, errors.New("Option --backend erwartet 'openai', 'flex', 'luna' oder 'openrouter'")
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
				if tok == "-b" || tok == "--backend" {
					if j+1 >= len(rest) {
						return "", false, nil, errors.New("Option --backend erwartet 'openai', 'flex', 'luna' oder 'openrouter'")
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
				if tok == "--no-fallback" {
					allowFallback = false
					j++
					continue
				}
				cleanedTail = append(cleanedTail, tok)
				j++
			}
			rest = append([]string{modeHead}, cleanedTail...)
		}
	}

	if defaultBackend == "deepseek" {
		return "", false, nil, errors.New("Ungültiges Backend 'deepseek' — die direkte DeepSeek-API wurde durch 'openrouter' ersetzt (nutze --backend openrouter)")
	}
	if !isValidBackend(defaultBackend) {
		return "", false, nil, fmt.Errorf("Ungültiges Backend '%s' (erlaubt: openai, flex, luna, openrouter)", defaultBackend)
	}
	return normalizeBackendName(defaultBackend), allowFallback, rest, nil
}

func runGitDiff(ctx context.Context, args []string, stderr io.Writer) ([]byte, error) {
	gitArgs := append([]string{"-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false", "diff"}, args...)
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	var output lockedCountBuffer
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
		return nil, fmt.Errorf("Git-Diff überschreitet das Eingabelimit (%d Bytes)", MaxCaptureBytes)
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
			return nil, fmt.Errorf("Hygiene benötigt einen ungefärbten Patch auf stdout: Option %s ist nicht zulässig", arg)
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
// not let one valid file mask a later empty header or unreviewable binary.
func containsGitPatch(raw []byte) bool {
	inFile, hasChange := false, false
	for line := range bytes.Lines(raw) {
		text := string(line)
		if strings.ContainsAny(text, "\x00\x1b") {
			return false
		}
		if isGitDiffHeader(text) {
			if inFile && !hasChange {
				return false
			}
			inFile, hasChange = true, false
			continue
		}
		if !inFile {
			continue
		}
		switch {
		case strings.HasPrefix(text, "Binary files "), strings.HasPrefix(text, "GIT binary patch"):
			return false
		case strings.HasPrefix(text, "@@ "), strings.HasPrefix(text, "@@@"),
			strings.HasPrefix(text, "new file mode "), strings.HasPrefix(text, "deleted file mode "),
			strings.HasPrefix(text, "new mode "), strings.HasPrefix(text, "rename to "), strings.HasPrefix(text, "copy to "):
			hasChange = true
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
		return nil, fmt.Errorf("Diff überschreitet das Eingabelimit (%d Bytes)", MaxCaptureBytes)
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
				return cfg, forceColor, errors.New("--interval erwartet eine Dauer (z.B. 2s)")
			}
			d, err := time.ParseDuration(rest[i+1])
			if err != nil {
				return cfg, forceColor, fmt.Errorf("ungültiges --interval %q: %w", rest[i+1], err)
			}
			cfg.Interval = d
			i++
		case strings.HasPrefix(tok, "--interval="):
			raw := strings.SplitN(tok, "=", 2)[1]
			d, err := time.ParseDuration(raw)
			if err != nil {
				return cfg, forceColor, fmt.Errorf("ungültiges --interval %q: %w", raw, err)
			}
			cfg.Interval = d
		case tok == "--limit":
			if i+1 >= len(rest) {
				return cfg, forceColor, errors.New("--limit erwartet eine Ganzzahl >= 0")
			}
			v, err := strconv.Atoi(rest[i+1])
			if err != nil {
				return cfg, forceColor, fmt.Errorf("ungültiges --limit %q: %w", rest[i+1], err)
			}
			cfg.Limit = v
			i++
		case strings.HasPrefix(tok, "--limit="):
			raw := strings.SplitN(tok, "=", 2)[1]
			v, err := strconv.Atoi(raw)
			if err != nil {
				return cfg, forceColor, fmt.Errorf("ungültiges --limit %q: %w", raw, err)
			}
			cfg.Limit = v
		default:
			return cfg, forceColor, fmt.Errorf("unbekannte TUI-Option: %s", tok)
		}
	}

	if cfg.Interval < 200*time.Millisecond {
		return cfg, forceColor, errors.New("--interval muss mindestens 200ms betragen")
	}
	if cfg.Limit < 0 {
		return cfg, forceColor, errors.New("--limit muss >= 0 sein")
	}
	return cfg, forceColor, nil
}

func runStatsCLI(ctx context.Context, rest []string, stdout, stderr io.Writer, stdoutIsTTY bool) int {
	if hasFlag(rest, "-h") || hasFlag(rest, "--help") {
		fmt.Fprintln(stdout, UsageText)
		return 0
	}
	opts, err := parseStatsOptions(rest)
	if err != nil {
		fmt.Fprintf(stderr, "[ctx] %v\n", err)
		return 2
	}
	hasJSON := hasFlag(rest, "--json")
	withBalance := !hasFlag(rest, "--no-balance")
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
			fmt.Fprintf(stdout, "Spool gedrainet (%d Einträge übernommen).\n", res.Drained)
		} else {
			errMsg := ""
			if res.Error != nil {
				errMsg = *res.Error
			}
			fmt.Fprintf(stderr, "[ctx] Spool-Drain unvollständig (%d offen): %s\n", res.SpoolPending, errMsg)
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
			fmt.Fprintf(stdout, "Quota-Cooldown für %s gelöscht.\n", cdTarget)
		} else if res.Error != nil {
			fmt.Fprintf(stderr, "[ctx] %s\n", *res.Error)
		}
		return code
	}

	if opts.reset != "" {
		return ResetStats(opts.reset, stdout, stderr)
	}

	if hasFlag(rest, "--audit") {
		rep := BuildAuditReport(opts.days)
		if hasJSON {
			b, _ := json.Marshal(rep)
			fmt.Fprintln(stdout, string(b))
		} else {
			fmt.Fprintln(stdout, FormatAuditText(rep, ResolveColor(forceColor, stdoutIsTTY)))
		}
		return 0
	}

	if hasFlag(rest, "--balance-only") {
		if !withBalance {
			fmt.Fprintln(stderr, "[ctx] --balance-only und --no-balance sind nicht kombinierbar.")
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
		snap := BuildStatsSnapshot(ctx, withBalance, includePassDirect, opts.limit)
		b, _ := json.Marshal(snap)
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	var bal *data.Balance
	if withBalance {
		bal = FetchOpenRouterBalance(ctx, 4*time.Second)
	}
	fmt.Fprintln(stdout, RenderStats(ResolveColor(forceColor, stdoutIsTTY), bal, includePassDirect))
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
			fmt.Fprintln(stdout, UsageText)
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

	if mode == "tui" || mode == "watch" {
		if hasFlag(rest, "-h") || hasFlag(rest, "--help") {
			fmt.Fprintln(stdout, UsageText)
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
		if stdoutIsTTY && launchTUI != nil {
			stop()
			return launchTUI(cfg)
		}
		var bal *data.Balance
		if !cfg.NoBalance {
			bal = FetchOpenRouterBalance(ctx, 4*time.Second)
		}
		fmt.Fprintln(stdout, RenderStats(ResolveColor(forceColor, stdoutIsTTY), bal, cfg.ShowPassDirect))
		return 0
	}

	if mode == "stats" {
		return runStatsCLI(ctx, rest, stdout, stderr, stdoutIsTTY)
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
		return RunRewriteCLI(rest, stdout, stderr)
	}

	if mode == "hook" {
		return RunHookCLI(rest, stdin, stdout, stderr)
	}

	switch mode {
	case "log", "diff", "commit", "ask", "run", "read", "hygiene":
	default:
		fmt.Fprintln(stderr, UsageText)
		return 1
	}

	fromTail := mode == "log" || mode == "run"
	taskPrompt := ""
	var rawBytes []byte
	var teeRawBytes []byte
	var teeSlug string
	var runCmdSlug string
	teeEligible := false
	prestripSavedTokens := 0
	hasRawInput := true
	exitCode := 0
	inferredCWD := SafeGetcwd()

	writeTeeHint := func(w io.Writer, slug string, origRaw []byte, ensureLeadingNewline bool, prevOutput []byte) {
		teePath, anchors := SaveTeeRawLogWithAnchors(slug, origRaw)
		if teePath == "" || w == nil {
			return
		}
		if ensureLeadingNewline && len(prevOutput) > 0 && prevOutput[len(prevOutput)-1] != '\n' {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "[Roh-Log: %s]\n", teePath)
		if len(anchors) > 0 {
			fmt.Fprintf(w, "[Roh-Log-Anker: %s | Suche: ctx tee search latest \"<muster>\"]\n", strings.Join(anchors, ", "))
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
			fmt.Fprintln(stderr, "Usage: ctx run <befehl...>")
			return 1
		}
		if IsHookGuardedCommand(rest) {
			fmt.Fprintln(
				stderr,
				"[ctx] Sicherheits-/Hook-Regel: espsecure / gh pr merge|create / git push "+
					"nicht über ctx wrappen, sondern direkt ausführen.",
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
			fmt.Fprintf(stderr, "[ctx] Ausführungsfehler: %v\n", pipeErr)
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
				fmt.Fprintf(stderr, "[ctx] Befehl nicht gefunden: %v\n", startErr)
				return 127
			}
			fmt.Fprintf(stderr, "[ctx] Ausführungsfehler: %v\n", startErr)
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
				fmt.Fprintf(stderr, "[ctx] aktiv: Befehl läuft seit %ds (%d Zeilen, %s erfasst)…\n", elapsedS, lw, formatShortBytes(bw))
			case <-timeoutChan:
				reapAndDrain()
				timeoutS := int(runTimeout.Seconds())
				if timeoutS < 1 {
					timeoutS = int(time.Since(tRun).Seconds())
				}
				if stderr != nil {
					fmt.Fprintf(stderr, "[ctx] TIMEOUT nach %ds (CTX_FILTER_CMD_TIMEOUT_S) — Prozessgruppe %d beendet.\n", timeoutS, pid)
				}
				tailBytes := outBuf.Bytes()
				tailLines := splitLinesLikePython(DecodeUTF8Replace(tailBytes))
				if len(tailLines) > 80 {
					tailLines = tailLines[len(tailLines)-80:]
				}
				if len(tailLines) > 0 && strings.TrimSpace(strings.Join(tailLines, "")) != "" {
					fmt.Fprintln(stdout, strings.Join(tailLines, "\n"))
				}
				fmt.Fprintf(stdout, "\n[ctx: COMMAND_TIMEOUT nach %ds — Prozessgruppe beendet | Exit-Code: 124]\n", timeoutS)
				if !outBuf.IsBinary() {
					writeTeeHint(stderr, BuildTeeSlug(rest), tailBytes, false, nil)
				}
				return 124
			case <-ctx.Done():
				reapAndDrain()
				if stderr != nil {
					fmt.Fprintf(stderr, "[ctx] ABGEBROCHEN (%v) — Prozessgruppe %d beendet.\n", ctx.Err(), pid)
				}
				if !outBuf.IsBinary() {
					writeTeeHint(stderr, BuildTeeSlug(rest), outBuf.Bytes(), false, nil)
				}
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
				fmt.Fprintf(stderr, "[ctx] Befehl nicht gefunden: %v\n", runErr)
				return 127
			} else {
				fmt.Fprintf(stderr, "[ctx] Ausführungsfehler: %v\n", runErr)
				return 1
			}
		}
		if outBuf.IsBinary() {
			if size, _ := outBuf.Stats(); size > MaxCaptureBytes {
				fmt.Fprintf(stderr, "[ctx] Binäre Befehlsausgabe überschreitet das Ausgabelimit (%d Bytes).\n", MaxCaptureBytes)
				if exitCode == 0 {
					return 1
				}
				return exitCode
			}
			_, _ = stdout.Write(outBuf.Bytes())
			return exitCode
		}
		rawBytes = outBuf.Bytes()

		if len(bytes.TrimSpace(rawBytes)) == 0 {
			if len(rawBytes) > 0 {
				_, _ = stdout.Write(rawBytes)
			}
			return exitCode
		}
		runSlug := BuildTeeSlug(rest)
		runCmdSlug = runSlug
		if FitsPassthrough(rawBytes) {
			RecordLocalStatsWithSlug("run", len(rawBytes), len(rawBytes), time.Since(tRun).Seconds(), "pass-direct", inferredCWD, runSlug, stderr)
			_, _ = stdout.Write(rawBytes)
			return exitCode
		}

		origRawBytes := rawBytes
		origLen := len(rawBytes)
		rawBytes = PrestripBuildLog(rawBytes)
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
			RecordLocalStatsWithSlug("run", inLen, len(rawBytes), time.Since(tRun).Seconds(), tierName, inferredCWD, runSlug, stderr)
			_, _ = stdout.Write(rawBytes)
			if exitCode != 0 || (tierName == "pass-strip" && origLen >= TeeMinArchiveBytes) {
				writeTeeHint(stdout, runSlug, origRawBytes, true, rawBytes)
			}
			return exitCode
		}
		if exitCode != 0 || origLen >= TeeMinArchiveBytes {
			teeRawBytes = origRawBytes
			teeSlug = runSlug
			teeEligible = true
		}
		if exitCode == 0 {
			taskPrompt = "Fasse das Build-/Test-Ergebnis und etwaige Warnungen kompakt zusammen."
		} else {
			taskPrompt = fmt.Sprintf("Befehl scheiterte mit Exit-Code %d. Extrahiere alle Fehler mit Datei:Zeile, Ursache und relevantem Log-Ausschnitt.", exitCode)
		}

	case "read":
		tRead := time.Now()
		inferredCWD = InferCWD(rest)
		var passthroughOK bool
		rawBytes, taskPrompt, passthroughOK, err = BuildReadPayload(rest, MaxInputBytes)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		if len(bytes.TrimSpace(rawBytes)) == 0 {
			fmt.Fprintln(stdout, "Datei(en) leer.")
			return 0
		}
		if passthroughOK {
			RecordLocalStats("read", len(rawBytes), len(rawBytes), time.Since(tRead).Seconds(), "pass-direct", inferredCWD, stderr)
			_, _ = stdout.Write(rawBytes)
			return 0
		}

	case "hygiene":
		taskPrompt = "Prüfe diesen Git-Diff kompakt auf: " +
			"1) Nicht-englische Kommentare/Strings/UI-Texte (wo Englisch erwartet), " +
			"2) Privacy/Secrets (private IPs wie 192.168.x/10.x, echte MACs, VINs, Keys/Tokens), " +
			"3) offensichtliche Bugs (Buffer-Overflows, Resource-/FD-Leaks, uninitialisierte Felder, Null-Derefs). " +
			"Nenne exakt Datei:Zeile pro Befund oder 'CLEAN', falls unauffällig."
		tHyg := time.Now()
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
			fmt.Fprintln(stdout, "Kein Diff für Hygiene-Prüfung gefunden.")
			return 0
		}
		if !containsGitPatch(rawBytes) {
			fmt.Fprintln(stderr, "[ctx] Hygiene-Prüfung unvollständig: Bitte für jede Datei einen Text-Patch mit git diff --patch --no-color liefern. Binärdateien lokal prüfen.")
			return 1
		}
		origLen := len(rawBytes)
		var withheld, onlyGenerated bool
		rawBytes, withheld, onlyGenerated = prestripDiff(rawBytes, true, false)
		if withheld {
			fmt.Fprintln(stderr, "[ctx] Hygiene-Prüfung unvollständig: sensible oder nicht eindeutig zuordenbare Dateien im Diff. Bitte getrennt lokal prüfen.")
			return 1
		}
		if origLen > len(rawBytes) {
			prestripSavedTokens = (origLen - len(rawBytes)) / 4
		}
		if onlyGenerated {
			msg := "CLEAN (nur generierte/Lockfile-Dateien im Diff; lokal übersprungen)"
			fmt.Fprintln(stdout, msg)
			if prestripSavedTokens > 0 {
				RecordLocalStats("hygiene", origLen, len(msg), time.Since(tHyg).Seconds(), "pass-strip", inferredCWD, stderr)
			}
			return 0
		}
		rawBytes = []byte(DecodeUTF8Replace(rawBytes))
		if len(rawBytes) > MaxInputBytes {
			fmt.Fprintf(stderr, "[ctx] Hygiene-Diff überschreitet das Prüflimit (%d Bytes). Bitte den Diff nach Dateien aufteilen.\n", MaxInputBytes)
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
			taskPrompt = customQuery
		} else {
			taskPrompt = "Extrahiere alle Compiler-, Test- oder Laufzeitfehler mit Datei:Zeile, Ursache und dem relevanten Log-Ausschnitt."
		}
		tLog := time.Now()
		if len(bytes.TrimSpace(rawBytes)) == 0 {
			fmt.Fprintln(stdout, "Keine Log-Eingabe vorhanden.")
			return 0
		}
		probeLen := minInt(4096, len(rawBytes))
		if bytes.IndexByte(rawBytes[:probeLen], 0) >= 0 {
			fmt.Fprintln(stderr, "[ctx] Binärdaten im log-Modus nicht unterstützt.")
			return 1
		}
		if customQuery == "" && FitsPassthrough(rawBytes) {
			RecordLocalStats("log", len(rawBytes), len(rawBytes), time.Since(tLog).Seconds(), "pass-direct", inferredCWD, stderr)
			_, _ = stdout.Write(rawBytes)
			return 0
		}
		origRawBytes := rawBytes
		origLen := len(rawBytes)
		logFromStdin := logCWD == ""
		rawBytes = PrestripBuildLog(rawBytes)
		if origLen > len(rawBytes) {
			prestripSavedTokens = (origLen - len(rawBytes)) / 4
		}
		if customQuery == "" && FitsPassthrough(rawBytes) {
			tierName := "pass-direct"
			inLen := len(rawBytes)
			if prestripSavedTokens > 0 {
				tierName = "pass-strip"
				inLen = origLen
			}
			RecordLocalStats("log", inLen, len(rawBytes), time.Since(tLog).Seconds(), tierName, inferredCWD, stderr)
			_, _ = stdout.Write(rawBytes)
			if tierName == "pass-strip" && logFromStdin && origLen >= TeeMinArchiveBytes {
				writeTeeHint(stdout, "log_stdin", origRawBytes, true, rawBytes)
			}
			return 0
		}
		if logFromStdin && origLen >= TeeMinArchiveBytes {
			teeRawBytes = origRawBytes
			teeSlug = "log_stdin"
			teeEligible = true
		}

	case "diff":
		tDiff := time.Now()
		taskPrompt = "Fasse die Änderungen dieses Git-Diffs kompakt pro Datei zusammen und nenne potenzielle Risiken oder Fehler."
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
			fmt.Fprintln(stdout, "Kein Diff vorhanden.")
			return 0
		}
		if FitsPassthrough(rawBytes) {
			RecordLocalStats("diff", len(rawBytes), len(rawBytes), time.Since(tDiff).Seconds(), "pass-direct", inferredCWD, stderr)
			_, _ = stdout.Write(rawBytes)
			return 0
		}
		origLen := len(rawBytes)
		rawBytes, _ = PrestripDiff(rawBytes, false)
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
		taskPrompt = "Erstelle eine präzise Conventional-Commit-Message (1 Titelzeile + max. 5 Bullet-Points) für diesen Diff."
		rawBytes, err = runGitDiff(ctx, []string{"--staged"}, stderr)
		if err == nil && len(bytes.TrimSpace(rawBytes)) == 0 {
			rawBytes, err = runGitDiff(ctx, nil, stderr)
		}
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		if len(bytes.TrimSpace(rawBytes)) == 0 {
			fmt.Fprintln(stdout, "Keine Änderungen für Commit-Entwurf gefunden.")
			return 0
		}
		origLen := len(rawBytes)
		rawBytes, _ = PrestripDiff(rawBytes, false)
		if origLen > len(rawBytes) {
			prestripSavedTokens = (origLen - len(rawBytes)) / 4
		}

	case "ask":
		taskPrompt = strings.TrimSpace(strings.Join(rest, " "))
		if taskPrompt == "" {
			taskPrompt = "Fasse den Inhalt kompakt zusammen."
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

	var userContent, snippet, suffix string
	var overhead int
	if !hasRawInput {
		userContent = taskPrompt
		overhead = len(SystemPrompt) / 4
	} else {
		// Mask complete credentials before a final size cut can split them.
		sanitized := RedactSecrets(DecodeUTF8Replace(rawBytes))
		if mode == "hygiene" && len(sanitized) > MaxInputBytes {
			fmt.Fprintln(stderr, "[ctx] Redacted patch exceeds the review limit. Split it by file.")
			return 1
		}
		snippet = TrimBytes([]byte(sanitized), MaxInputBytes, fromTail)
		suffix = fmt.Sprintf("\n\n---\nAufgabe: %s\n", RedactSecrets(taskPrompt))
		userContent = snippet + suffix
		overhead = (len(SystemPrompt) + len(suffix)) / 4
	}

	var cacheKey string
	if ResolveCacheEnabled() && IsCacheableMode(mode) {
		if cacheTTL := ResolveCacheTTL(); cacheTTL > 0 {
			// Normalize volatile log data, never the user's question.
			cacheInput := snippet
			if mode == "run" || mode == "log" {
				cacheInput = NormalizeCacheKeyVolatile(cacheInput, mode == "log" || exitCode == 0)
			}
			cacheKey = responseCacheKeyForRoute(mode, backend, allowFallback, cacheInput+suffix)
			tCache := time.Now()
			if hit, ok := LookupResponseCache(cacheKey, cacheTTL); ok {
				filtTok := hit.FilteredTokens
				if filtTok <= 0 {
					filtTok = maxInt(1, len(hit.Content)/4)
				}
				rawTok := maxInt(1, (len(SystemPrompt)+len(userContent))/4-overhead)
				if len(rawBytes) > 0 {
					rawTok = maxInt(1, len(rawBytes)/4)
				}
				cachedRes := CallResult{
					Provider:       "local",
					Backend:        "ctx (local-cache)",
					Tier:           "cache-hit",
					CmdSlug:        runCmdSlug,
					ElapsedS:       time.Since(tCache).Seconds(),
					RawTokens:      rawTok,
					FilteredTokens: filtTok,
					PromptTokens:   rawTok + overhead,
					CostUSD:        0.0,
					Content:        hit.Content,
				}
				RecordStats(mode, cachedRes, prestripSavedTokens, inferredCWD, stderr)
				fmt.Fprintln(stdout, cachedRes.Content)
				fmt.Fprintln(stdout)
				if mode == "run" {
					fmt.Fprintf(stdout, "[Exit-Code: %d]\n", exitCode)
				}
				emitTeeHint()
				fmt.Fprintln(stdout, FormatFooter(cachedRes, prestripSavedTokens))
				return exitCode
			}
		}
	}

	result, failureReason := InvokeWithFallback(ctx, backend, allowFallback, userContent, overhead, mode, stderr)
	if result == nil {
		if mode == "run" {
			lines := splitLinesLikePython(DecodeUTF8Replace(rawBytes))
			if len(lines) > 80 {
				lines = lines[len(lines)-80:]
			}
			if len(lines) > 0 {
				fmt.Fprintln(stdout, strings.Join(lines, "\n"))
			}
			emitTeeHint()
			fmt.Fprintf(
				stdout,
				"\n[ctx: FILTER_FAILED — %s | "+
					"Repair-Lock prüfen (ctx repair-lock), per Repair-Subagent untersuchen/beheben; "+
					"falls nicht behebbar, Arbeit anhalten und Nutzer berichten.]\n",
				failureReason,
			)
			return exitCode
		}
		emitTeeHint()
		return 1
	}

	if cacheKey != "" {
		StoreResponseCache(cacheKey, CacheEntry{
			CreatedAtUnix:  time.Now().Unix(),
			Mode:           mode,
			Provider:       result.Provider,
			Backend:        result.Backend,
			Content:        result.Content,
			FilteredTokens: result.FilteredTokens,
		})
	}

	result.CmdSlug = runCmdSlug
	RecordStats(mode, *result, prestripSavedTokens, inferredCWD, stderr)
	fmt.Fprintln(stdout, result.Content)
	fmt.Fprintln(stdout)
	if mode == "run" {
		fmt.Fprintf(stdout, "[Exit-Code: %d]\n", exitCode)
	}
	emitTeeHint()
	fmt.Fprintln(stdout, FormatFooter(*result, prestripSavedTokens))
	return exitCode
}

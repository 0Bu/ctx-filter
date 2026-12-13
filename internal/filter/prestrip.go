package filter

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

const (
	DiffSingleFileCapLines  = 350
	DiffSingleFileHeadLines = 80
	DiffSingleFileTailLines = 40
)

var (
	reANSICSI  = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	reLogNoise = regexp.MustCompile(
		`^(?:\[\d+/\d+(?:\s+\(\d+\s+running\))?\]\s+(?:(?:Building|Linking|Generating|Performing|Running|Creating|Consolidating|Re-running|cd|cc|ar|ld|as|asm|stamp|copy|CXX|CC|AR|ASM|LINK|SOLINK|ACTION|STAMP|COPY)\b|c\+\+(?:\s|$))` +
			`|\[\s*\d+%\]\s+(?:Built target|Building|Linking|Generating|Consolidating)\b` +
			`|--\s+(?:Found|Check(?:ing)?|Detecting|Configuring|Build files|Compiler|Using|Looking for|Performing Test|Component(?:s|\s+paths)?|Adding linker script|App\s+")\b` +
			`|#\d+\s+(?:CACHED|DONE|transferring|load metadata|resolve)\b` +
			`|#\d+\s+\d+\.\d+\s+(?:Get:|Hit:|Ign:|Reading |Building dependency|Selecting previously|Preparing to unpack|Unpacking |Setting up |Processing triggers|Downloading |Installing |Collecting |Using cached |Requirement already satisfied)` +
			`|Step \d+/\d+\s*:|---> (?:Using cache|Running in [0-9a-f]+)` +
			`|(?:Get|Hit|Ign):\d+\s+http` +
			`|(?:Preparing to unpack|Unpacking |Setting up |Selecting previously unselected|Reading package lists|Building dependency tree|Reading state information|Processing triggers for)\b` +
			`|(?:Writing at 0x[0-9a-fA-F]+|Hash of data verified|Executing action:|Running (?:cmake|ninja) in directory|Generating binary image|esptool(?:\.py)? v|Serial port |Connecting\.+|Chip is |Features:|Crystal is |MAC:|Uploading stub|Running stub|Stub running|Changing baud rate|Changed\.|Configuring flash size|Compressed \d+ bytes)` +
			`|(?:ccache|ninja: Entering directory)\b` +
			`|NOTICE:\s+(?:Skipping optional dependency:|Following dependencies\b|Processing \d+ dependencies:|\[\d+/\d+\]\s+)` +
			`|Loading defaults file\s+` +
			`|(?i:Creating esp32\S* image\.\.\.)` +
			`|Merged \d+ ELF sections\.?` +
			`|(?i:Successfully created esp32\S* image\.)` +
			`|--\s+(?:Installing|Up-to-date|Set non-toolchain|Subproject|Project|Building ESP-IDF|Target|Git revision|Configuring done|Generating done)\b` +
			`|--\s+->\s+Preprocessing \.in script:\s+` +
			`|NOTE:\s+\S*Kconfig\S*:\d+:\s+(?:Deprecation notice:|Choice symbol\s+\S+.*is defined with a warning, which has no effect\b)` +
			`|warning:\s+(?:default on the choice symbol|the choice symbol)\s+\S+.*(?:will have no effect|is defined with a prompt outside the choice)` +
			`|info:\s+INFO:\s+Symbol\s+\S+\s+defined in multiple locations\b` +
			`|--\s+Component directory\s+\S+\s+does not contain a CMakeLists\.txt file\.` +
			`|--\s+git rev-parse returned 'fatal: detected dubious ownership in repository at '/opt/` +
			`|fatal: detected dubious ownership in repository at '/opt/` +
			`|To add an exception for this directory, call:$` +
			`|git config --global --add safe\.directory\s+/opt/` +
			`|--\s+git rev-parse returned 'fatal: not a git repository\b` +
			`|Stopping at filesystem boundary \(GIT_DISCOVERY_ACROSS_FILESYSTEM not set\)\.$` +
			`|\*\s+\[new tag\]\s+)` +
			`|^Start\s+\d+:\s+\S+$` +
			`|^\d+/\d+\s+Test\s+#\d+:.*\s+Passed\s+\d+(?:\.\d+)?\s+sec$` +
			`|^===\s+(?:RUN|PAUSE|CONT)\s+` +
			`|^\s*---\s+PASS:\s+` +
			`|\s+PASSED(?:\s+\[\s*\d+%\])?$` +
			`|\s+\.\.\.\s+ok$` +
			`|^\s*[✓✔]\s+` +
			`|^\S+:\d+:test_\S+:PASS$`,
	)
	rePassingTest = regexp.MustCompile(
		`^(?:\s*[✓✔]\s+` +
			`|.*\s+\.\.\.\s+ok$` +
			`|.*\s+PASSED(?:\s+\[\s*\d+%\])?$` +
			`|\s*---\s+PASS:\s+` +
			`|\s*PASS(?::\s+|\s{2,}\S)` +
			`|CASE\s+\S.*\sPASS$` +
			`|\S+:\d+:test_\S+:PASS$` +
			`|\d+/\d+\s+Test\s+#\d+:.*\s+Passed\s+\d+(?:\.\d+)?\s+sec$` +
			`|\s*ok\s+\d+\s+-\s+` +
			`|\s*ok:\s+\S` +
			`|\s*(?i:negative control\s+\S[^:]*:\s+(?:rejected|blocked|caught)\b)` +
			`|.*\bselftest(?::\s+detected\s+—\s+| passed:\s+)\S` +
			`|\s*ℹ\s+(?:tests|suites|pass|fail 0|cancelled 0|skipped 0|todo 0|duration_ms)\b)`,
	)
	rePassSummaryWithFail = regexp.MustCompile(`(?i)\b(?:fail(?:ed|s|ures?)?|errors?)\s*[:=]\s*[1-9]`)
	reNotPassingOk        = regexp.MustCompile(`(?i)^\s*ok:\s*(?:false|0|no|fail(?:ed|ure)?|error)\b`)
	reTAPSubtest          = regexp.MustCompile(`^#\s+Subtest:\s+`)
	reTAPOk               = regexp.MustCompile(`^ok\s+\d+\s+-\s+`)
	reTAPMetaField        = regexp.MustCompile(`^\s*(?:duration_ms|type):\s+`)
	reTAPPlan             = regexp.MustCompile(`^1\.\.\d+$`)
	reGHRunLine           = regexp.MustCompile("^([^\t]+)\t([^\t]+)\t\ufeff?\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}(?:\\.\\d+)?Z ?(.*)$")
	reGHRunnerNoise       = regexp.MustCompile(
		`^(?:Current runner version:|Runner name:|Runner group name:|Machine name:|Secret source:|Cache mode:|` +
			`Prepare workflow directory|Prepare all required actions|Getting action download info|Download action repository|` +
			`Complete job name:|Post job cleanup\.|Cleaning up orphan processes|Temporarily overriding HOME=|` +
			`Adding repository directory to the temporary git global config|\[command\]/usr/bin/git\s|` +
			`Removing SSH command configuration|Removing HTTP extra header|Removing includeIf entries|##\[endgroup\]$)`,
	)
	reGHBoilerplateGroup = regexp.MustCompile(
		`^(?:Runner Image Provisioner|Operating System|Runner Image|GITHUB_TOKEN Permissions|` +
			`Run actions/checkout\b|Post Run actions/checkout\b|Getting Git version info|Determining repository object format|` +
			`Initializing the repository|Disabling automatic garbage collection|Setting up auth|Fetching the repository|` +
			`Determining the checkout info|Checking out the ref|Removing auth|Complete job|Cleaning up orphan processes|` +
			`Syncing repository|Setting up Git)\b`,
	)
	reGHBoilerplateStep = regexp.MustCompile(`^(?:Set up job|Complete job|Post Run actions/checkout)\b`)
	reLogSignal         = regexp.MustCompile(
		`(?i)(?::\d+:\d*:\s*(?:error|warning|note):|\b(?:error|warning|failed|failure|fatal|panic|` +
			`assert(?:ion)?|exception|traceback|undefined reference|multiple definition|` +
			`cannot find|no such file|segmentation fault|coredump|ninja: build stopped|fail)\b` +
			`|---\s+FAIL:|\bErrors?:\s*[1-9]|\bWarnings?:\s*[1-9]|EXIT[ _-]?CODE\s*[:=]\s*[1-9])`,
	)
	reBenignZeroSignalKV = regexp.MustCompile(`(?i)\b(?:errors?|warnings?|fails?|failed|failures?|fatals?|panics?|exceptions?)\s*[:=]\s*(?:0x0+|0|none|false|ok|null|nil|clean|n/a)(?:$|[\s,;)\]}])`)
	reCompilerCmd        = regexp.MustCompile(`^(?:ccache\s+|(?:\S*/)?(?:xtensa-\S+|riscv32-\S+|arm-none-eabi-\S+|gcc|g\+\+|clang(?:\+\+)?)(?:\s|$))`)
	reNormISO            = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?`)
	reNormTime           = regexp.MustCompile(`\b\d{2}:\d{2}:\d{2}(?:[.,]\d+)?\b`)
	reNormHex0x          = regexp.MustCompile(`0x[0-9a-fA-F]+`)
	reNormHexLong        = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	reNormKV             = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)=[^\s,;)\]]+`)
	reNormNum            = regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ms|s|us|ns|KB|MB|GB|B|%)?\b`)
	reDiffHeader         = regexp.MustCompile(`^diff --git "?a/(.+?)"? "?b/(.+?)"?$`)
	reDiffHunk           = regexp.MustCompile(`(?m)^@@\s`)
	rePySym              = regexp.MustCompile(`^(?:\s{0,4})(?:async\s+)?(?:def|class)\s+[A-Za-z_]\w*[^\n:]*:`)
	reCTypeSym           = regexp.MustCompile(`^\s*(?:template\s*<[^>]+>\s*)?(?:class|struct|enum(?:\s+class)?|namespace)\s+[A-Za-z_]\w*`)
	reCFnSym             = regexp.MustCompile(`^(?:[A-Za-z_][\w:*&<>\s]*?)\s+([A-Za-z_][\w:~]*)\s*\([^;]*\)\s*(?:const|noexcept|override|final)?\s*(?:\{|;)?\s*$`)
	reJSSym              = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:(?:function|class|interface|type|enum)\s+[A-Za-z_]\w*|const\s+[A-Za-z_]\w*\s*=\s*(?:async\s*)?\()`)
	reRustSym            = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:fn|struct|enum|trait|impl|mod)\s+`)
	reGoSym              = regexp.MustCompile(`^(?:func\s+|type\s+[A-Za-z_]\w*\s+(?:struct|interface)\b)`)
	reLeadingTrimBanner  = regexp.MustCompile(`(?s)^\[\.\.\. ([0-9,]+) (?:Bytes am Anfang gekürzt|bytes trimmed from start) \.\.\.\]\n`)
	reKconfigInfoHeader  = regexp.MustCompile(`^info:\s+INFO:\s+Symbol\s+\S+\s+defined in multiple locations\b`)
	reKconfigPathLine    = regexp.MustCompile(`^\s+\S*Kconfig\S*:\d+\b`)

	generatedDiffNames = map[string]bool{
		"sdkconfig":         true,
		"sdkconfig.old":     true,
		"dependencies.lock": true,
		"package-lock.json": true,
		"yarn.lock":         true,
		"pnpm-lock.yaml":    true,
		"cargo.lock":        true,
		"poetry.lock":       true,
		"composer.lock":     true,
		"go.sum":            true,
		"uv.lock":           true,
		"bun.lock":          true,
		"bun.lockb":         true,
		"flake.lock":        true,
		"podfile.lock":      true,
		"gemfile.lock":      true,
		"pubspec.lock":      true,
		"gradle.lockfile":   true,
		"mix.lock":          true,
		"paket.lock":        true,
	}

	mapIgnoreDirs = map[string]bool{
		".git":               true,
		"build":              true,
		"build_mock":         true,
		"build_harness":      true,
		"managed_components": true,
		".ccache":            true,
		".cache":             true,
		"node_modules":       true,
		"__pycache__":        true,
		".venv":              true,
		"dist":               true,
		"target":             true,
		"_site":              true,
		"_unsigned":          true,
		"_signed":            true,
		"_fw":                true,
		"reports":            true,
		"backups":            true,
		"nvs-backups":        true,
	}

	mapSourceExts = map[string]bool{
		".c": true, ".h": true, ".cpp": true, ".hpp": true, ".cc": true, ".hh": true,
		".py": true, ".rs": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".go": true,
	}
)

// splitLinesLikePython splits text on \n (dropping a single trailing \n) and normalizes \r\n -> \n.
func splitLinesLikePython(text string) []string {
	if text == "" {
		return nil
	}
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	if strings.HasSuffix(norm, "\n") {
		norm = norm[:len(norm)-1]
	}
	if norm == "" {
		return []string{""}
	}
	return strings.Split(norm, "\n")
}

// DecodeUTF8Replace converts raw bytes to UTF-8, replacing invalid sequences with U+FFFD.
func DecodeUTF8Replace(raw []byte) string {
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

// StripANSI removes ANSI CSI/OSC sequences and applies carriage-return line overwrites.
func StripANSI(text string) string {
	text = reANSICSI.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.ContainsRune(text, '\r') {
		parts := strings.Split(text, "\n")
		for i, ln := range parts {
			ln = strings.TrimRight(ln, "\r")
			if idx := strings.LastIndexByte(ln, '\r'); idx >= 0 {
				ln = ln[idx+1:]
			}
			parts[i] = ln
		}
		return strings.Join(parts, "\n")
	}
	return text
}

// FitsPassthrough returns true when rawBytes is compact enough to pass through without an API call.
func FitsPassthrough(rawBytes []byte) bool {
	if len(rawBytes) > RunPassthroughMaxBytes {
		return false
	}
	lines := splitLinesLikePython(DecodeUTF8Replace(rawBytes))
	return len(lines) <= RunPassthroughMaxLines
}

func parseLeadingTrimBanner(raw []byte) (int64, []byte, bool) {
	m := reLeadingTrimBanner.FindSubmatchIndex(raw)
	if len(m) != 4 {
		return 0, raw, false
	}
	numStr := strings.ReplaceAll(string(raw[m[2]:m[3]]), ",", "")
	n, err := strconv.ParseInt(numStr, 10, 64)
	if err != nil || n <= 0 {
		return 0, raw, false
	}
	return n, raw[m[1]:], true
}

// TrimBytes slices rawBytes cleanly on UTF-8 rune boundaries to at most maxBytes.
func TrimBytes(rawBytes []byte, maxBytes int, fromTail bool) string {
	if fromTail {
		if priorDropped, body, ok := parseLeadingTrimBanner(rawBytes); ok {
			if len(body) <= maxBytes {
				return fmt.Sprintf(data.Tr("[... %s Bytes am Anfang gekürzt ...]\n%s", "[... %s bytes trimmed from start ...]\n%s"), formatCommaInt64(priorDropped), DecodeUTF8Replace(body))
			}
			dropped := priorDropped + int64(len(body)-maxBytes)
			slice := body[len(body)-maxBytes:]
			for len(slice) > 0 && !utf8.RuneStart(slice[0]) {
				slice = slice[1:]
			}
			return fmt.Sprintf(data.Tr("[... %s Bytes am Anfang gekürzt ...]\n%s", "[... %s bytes trimmed from start ...]\n%s"), formatCommaInt64(dropped), strings.ToValidUTF8(string(slice), ""))
		}
	}
	if len(rawBytes) <= maxBytes {
		return DecodeUTF8Replace(rawBytes)
	}
	dropped := len(rawBytes) - maxBytes
	if fromTail {
		slice := rawBytes[len(rawBytes)-maxBytes:]
		for len(slice) > 0 && !utf8.RuneStart(slice[0]) {
			slice = slice[1:]
		}
		body := strings.ToValidUTF8(string(slice), "")
		return fmt.Sprintf(data.Tr("[... %s Bytes am Anfang gekürzt ...]\n%s", "[... %s bytes trimmed from start ...]\n%s"), formatCommaInt64(int64(dropped)), body)
	}
	body := strings.ToValidUTF8(string(rawBytes[:maxBytes]), "")
	return fmt.Sprintf(data.Tr("%s\n[... %s Bytes am Ende gekürzt ...]", "%s\n[... %s bytes trimmed from end ...]"), body, formatCommaInt64(int64(dropped)))
}

func isPassingTestLine(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	if rePassSummaryWithFail.MatchString(trimmed) || reNotPassingOk.MatchString(trimmed) {
		return false
	}
	return rePassingTest.MatchString(trimmed)
}

func isRealLogSignal(trimmed string) bool {
	if trimmed == "" || isPassingTestLine(trimmed) {
		return false
	}
	if strings.Contains(trimmed, "##[error]") {
		return true
	}
	if reLogNoise.MatchString(trimmed) {
		return false
	}
	cleaned := reBenignZeroSignalKV.ReplaceAllString(trimmed, "")
	return reLogSignal.MatchString(cleaned)
}

func isFoldableSignalLine(trimmed string) bool {
	if !isRealLogSignal(trimmed) {
		return false
	}
	if strings.Contains(trimmed, "##[error]") ||
		strings.Contains(trimmed, "--- FAIL:") ||
		strings.HasPrefix(trimmed, "FAIL:") ||
		strings.HasPrefix(trimmed, "FAIL\t") {
		return false
	}
	return true
}

func isLogSectionHeader(trimmed string) bool {
	return strings.HasPrefix(trimmed, "==> ") || (strings.HasPrefix(trimmed, "=== ") && strings.HasSuffix(trimmed, " ==="))
}

func isVerboseCompilerCmd(trimmed string) bool {
	if len(trimmed) <= 160 || isRealLogSignal(trimmed) {
		return false
	}
	if !reCompilerCmd.MatchString(trimmed) {
		return false
	}
	return strings.Contains(trimmed, " -I") || strings.Contains(trimmed, " -D") || strings.Contains(trimmed, " -o ")
}

func isLogNoiseLine(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	return isPassingTestLine(trimmed) || reLogNoise.MatchString(trimmed) || isVerboseCompilerCmd(trimmed)
}

func normalizeLogTemplate(line string) string {
	s := reNormISO.ReplaceAllString(line, "<TS>")
	s = reNormTime.ReplaceAllString(s, "<TS>")
	s = reNormHex0x.ReplaceAllString(s, "<HEX>")
	s = reNormHexLong.ReplaceAllString(s, "<HEX>")
	s = reNormKV.ReplaceAllString(s, "$1=<V>")
	s = reNormNum.ReplaceAllString(s, "<N>")
	return strings.TrimSpace(s)
}

// PrestripGHRunLog strips GitHub Actions job/step/timestamp prefixes and drops boilerplate groups/runner noise
// unless they contain a real error/signal line.
func PrestripGHRunLog(lines []string) ([]string, int) {
	if len(lines) < 5 {
		return lines, 0
	}
	nonEmpty := 0
	matched := 0
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		nonEmpty++
		if reGHRunLine.MatchString(ln) {
			matched++
		}
	}
	if nonEmpty < 5 || matched*2 < nonEmpty {
		return lines, 0
	}

	out := make([]string, 0, len(lines)/2)
	dropped := 0
	curJob, curStep := "", ""
	pendingHeader := ""
	flushHeader := func() {
		if pendingHeader != "" {
			out = append(out, pendingHeader)
			pendingHeader = ""
		}
	}

	inBoilerplateGroup := false
	inBoilerplateStep := false
	var groupBuf []string
	groupHasSignal := false
	flushBoilerplate := func() {
		if len(groupBuf) == 0 {
			return
		}
		if groupHasSignal {
			flushHeader()
			out = append(out, groupBuf...)
		} else {
			dropped += len(groupBuf)
		}
		groupBuf = groupBuf[:0]
		groupHasSignal = false
	}

	for _, ln := range lines {
		sub := reGHRunLine.FindStringSubmatch(ln)
		if len(sub) != 4 {
			if strings.TrimSpace(ln) == "" {
				continue
			}
			if inBoilerplateGroup || inBoilerplateStep {
				if isRealLogSignal(strings.TrimSpace(ln)) {
					groupHasSignal = true
				}
				groupBuf = append(groupBuf, ln)
				continue
			}
			flushHeader()
			out = append(out, ln)
			continue
		}

		job := strings.TrimSpace(sub[1])
		step := strings.TrimSpace(sub[2])
		msg := sub[3]
		trimmedMsg := strings.TrimSpace(msg)

		if job != curJob || step != curStep {
			flushBoilerplate()
			inBoilerplateGroup = false
			curJob = job
			curStep = step
			inBoilerplateStep = reGHBoilerplateStep.MatchString(step)
			if job != "" && step != "" {
				pendingHeader = fmt.Sprintf("=== %s / %s ===", job, step)
			} else if job != "" {
				pendingHeader = fmt.Sprintf("=== %s ===", job)
			} else {
				pendingHeader = ""
			}
		}

		if inBoilerplateStep {
			if isRealLogSignal(trimmedMsg) {
				groupHasSignal = true
			}
			groupBuf = append(groupBuf, msg)
			continue
		}

		if strings.HasPrefix(trimmedMsg, "##[group]") {
			flushBoilerplate()
			inBoilerplateGroup = false
			title := strings.TrimSpace(strings.TrimPrefix(trimmedMsg, "##[group]"))
			if reGHBoilerplateGroup.MatchString(title) {
				inBoilerplateGroup = true
				groupHasSignal = isRealLogSignal(title)
				groupBuf = append(groupBuf, fmt.Sprintf("--- %s ---", title))
				continue
			}
			if title != "" {
				flushHeader()
				out = append(out, fmt.Sprintf("--- %s ---", title))
			} else {
				dropped++
			}
			continue
		}

		if trimmedMsg == "##[endgroup]" {
			if inBoilerplateGroup {
				flushBoilerplate()
				inBoilerplateGroup = false
			} else {
				dropped++
			}
			continue
		}

		if inBoilerplateGroup {
			if isRealLogSignal(trimmedMsg) {
				groupHasSignal = true
			}
			groupBuf = append(groupBuf, msg)
			continue
		}

		if trimmedMsg != "" && !isRealLogSignal(trimmedMsg) && reGHRunnerNoise.MatchString(trimmedMsg) {
			dropped++
			continue
		}

		if trimmedMsg == "" {
			dropped++
			continue
		}

		flushHeader()
		out = append(out, msg)
	}
	flushBoilerplate()
	return out, dropped
}

func foldRepetitiveLogLines(lines []string) ([]string, int) {
	n := len(lines)
	if n <= 24 {
		return lines, 0
	}
	tailKeepStart := maxInt(0, n-20)
	isProtected := make([]bool, n)
	isSignalRow := make([]bool, n)
	templates := make([]string, n)
	for i, ln := range lines {
		if i >= tailKeepStart {
			isProtected[i] = true
			continue
		}
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || isLogSectionHeader(trimmed) {
			isProtected[i] = true
			continue
		}
		if isRealLogSignal(trimmed) {
			isProtected[i] = true
			if isFoldableSignalLine(trimmed) {
				isSignalRow[i] = true
				templates[i] = normalizeLogTemplate(trimmed)
			}
			continue
		}
		templates[i] = normalizeLogTemplate(trimmed)
	}

	// Pass 1: collapse consecutive identical-template runs of length >= 4 (non-signal lines only)
	pass1 := make([]string, 0, n)
	pass1FoldProtected := make([]bool, 0, n)
	pass1IsSignal := make([]bool, 0, n)
	pass1Templates := make([]string, 0, n)
	pass1IsPlaceholder := make([]bool, 0, n)
	folded := 0
	for i := 0; i < n; {
		if isProtected[i] || templates[i] == "" {
			pass1 = append(pass1, lines[i])
			if isSignalRow[i] && templates[i] != "" {
				pass1FoldProtected = append(pass1FoldProtected, false)
				pass1IsSignal = append(pass1IsSignal, true)
				pass1Templates = append(pass1Templates, templates[i])
			} else {
				pass1FoldProtected = append(pass1FoldProtected, true)
				pass1IsSignal = append(pass1IsSignal, false)
				pass1Templates = append(pass1Templates, "")
			}
			pass1IsPlaceholder = append(pass1IsPlaceholder, false)
			i++
			continue
		}
		j := i + 1
		for j < n && !isProtected[j] && templates[j] == templates[i] {
			j++
		}
		runLen := j - i
		if runLen >= 4 {
			pass1 = append(pass1, lines[i])
			pass1FoldProtected = append(pass1FoldProtected, false)
			pass1IsSignal = append(pass1IsSignal, false)
			pass1Templates = append(pass1Templates, templates[i])
			pass1IsPlaceholder = append(pass1IsPlaceholder, false)

			pass1 = append(pass1, data.Trf("[... %d ähnliche Zeilen ausgelassen ...]", "[... %d similar lines omitted ...]", runLen-2))
			pass1FoldProtected = append(pass1FoldProtected, true)
			pass1IsSignal = append(pass1IsSignal, false)
			pass1Templates = append(pass1Templates, "")
			pass1IsPlaceholder = append(pass1IsPlaceholder, true)

			pass1 = append(pass1, lines[j-1])
			pass1FoldProtected = append(pass1FoldProtected, false)
			pass1IsSignal = append(pass1IsSignal, false)
			pass1Templates = append(pass1Templates, templates[i])
			pass1IsPlaceholder = append(pass1IsPlaceholder, false)
			folded += runLen - 2
		} else {
			for k := i; k < j; k++ {
				pass1 = append(pass1, lines[k])
				pass1FoldProtected = append(pass1FoldProtected, false)
				pass1IsSignal = append(pass1IsSignal, false)
				pass1Templates = append(pass1Templates, templates[k])
				pass1IsPlaceholder = append(pass1IsPlaceholder, false)
			}
		}
		i = j
	}

	if len(pass1) <= RunPassthroughMaxLines {
		return pass1, folded
	}

	// Pass 2: collapse non-consecutive templates (non-signal >= 6, foldable signal >= 10)
	type foldKey struct {
		isSignal bool
		tpl      string
	}
	counts := make(map[foldKey]int)
	positions := make(map[foldKey][]int)
	for idx, tpl := range pass1Templates {
		if pass1FoldProtected[idx] || tpl == "" {
			continue
		}
		k := foldKey{isSignal: pass1IsSignal[idx], tpl: tpl}
		counts[k]++
		positions[k] = append(positions[k], idx)
	}
	drop := make([]bool, len(pass1))
	droppedPass2 := 0
	distinctTemplates := 0
	for k, cnt := range counts {
		minCount := 6
		if k.isSignal {
			minCount = 10
		}
		if cnt < minCount {
			continue
		}
		distinctTemplates++
		pos := positions[k]
		// Keep first 2 and last 1 occurrence
		for _, idx := range pos[2 : len(pos)-1] {
			drop[idx] = true
			droppedPass2++
		}
	}
	if droppedPass2 == 0 {
		return pass1, folded
	}
	for idx, isPH := range pass1IsPlaceholder {
		if !isPH {
			continue
		}
		if (idx > 0 && drop[idx-1]) || (idx+1 < len(pass1) && drop[idx+1]) {
			drop[idx] = true
		}
	}

	out := make([]string, 0, len(pass1)-droppedPass2+1)
	insertedNote := false
	insertAt := maxInt(0, len(pass1)-20)
	for idx, ln := range pass1 {
		if idx == insertAt && !insertedNote {
			out = append(out, data.Trf("[... %d wiederkehrende Log-Zeilen (%d Muster) lokal dedupliziert ...]", "[... %d recurring log lines (%d patterns) deduplicated locally ...]", droppedPass2, distinctTemplates))
			insertedNote = true
		}
		if drop[idx] {
			continue
		}
		out = append(out, ln)
	}
	if !insertedNote {
		out = append(out, data.Trf("[... %d wiederkehrende Log-Zeilen (%d Muster) lokal dedupliziert ...]", "[... %d recurring log lines (%d patterns) deduplicated locally ...]", droppedPass2, distinctTemplates))
	}
	return out, folded + droppedPass2
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func markPassingTestBlocks(lines []string) []bool {
	n := len(lines)
	skip := make([]bool, n)
	for i := 0; i < n; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if reTAPOk.MatchString(trimmed) && isPassingTestLine(trimmed) {
			skip[i] = true
			if i+1 < n && strings.TrimSpace(lines[i+1]) == "---" {
				j := i + 2
				allMeta := true
				for j < n && strings.TrimSpace(lines[j]) != "..." {
					if !reTAPMetaField.MatchString(lines[j]) {
						allMeta = false
						break
					}
					j++
				}
				if allMeta && j < n && strings.TrimSpace(lines[j]) == "..." {
					for k := i + 1; k <= j; k++ {
						skip[k] = true
					}
					i = j
				}
			}
		}
	}

	for i := n - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if !reTAPSubtest.MatchString(trimmed) {
			continue
		}
		baseIndent := leadingSpaces(lines[i])
		j := i + 1
		for j < n && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		if j >= n {
			continue
		}
		jTrimmed := strings.TrimSpace(lines[j])
		if reTAPOk.MatchString(jTrimmed) && skip[j] {
			skip[i] = true
			continue
		}
		if leadingSpaces(lines[j]) > baseIndent {
			allSkipped := true
			for j < n {
				lt := strings.TrimSpace(lines[j])
				if lt == "" {
					j++
					continue
				}
				if leadingSpaces(lines[j]) <= baseIndent {
					break
				}
				if !skip[j] && !reTAPPlan.MatchString(lt) {
					allSkipped = false
					break
				}
				j++
			}
			if allSkipped && j < n && leadingSpaces(lines[j]) == baseIndent &&
				reTAPOk.MatchString(strings.TrimSpace(lines[j])) && skip[j] {
				skip[i] = true
			}
		}
	}

	for i := 0; i < n; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "▶ ") {
			continue
		}
		baseIndent := leadingSpaces(lines[i])
		j := i + 1
		allPassingChildren := true
		for j < n {
			lt := strings.TrimSpace(lines[j])
			if lt == "" {
				j++
				continue
			}
			ind := leadingSpaces(lines[j])
			if ind <= baseIndent {
				break
			}
			if !strings.HasPrefix(lt, "✔ ") && !strings.HasPrefix(lt, "✓ ") && !strings.HasPrefix(lt, "▶ ") {
				allPassingChildren = false
				break
			}
			j++
		}
		if allPassingChildren && j < n && leadingSpaces(lines[j]) == baseIndent {
			lt := strings.TrimSpace(lines[j])
			if strings.HasPrefix(lt, "✔ ") || strings.HasPrefix(lt, "✓ ") {
				skip[i] = true
			}
		}
	}
	return skip
}

// PrestripBuildLog drops pure build-progress noise lines while keeping errors, context, and non-noise tail.
func PrestripBuildLog(rawBytes []byte) []byte {
	text := StripANSI(DecodeUTF8Replace(rawBytes))
	lines := splitLinesLikePython(text)
	lines, ghDropped := PrestripGHRunLog(lines)
	if ghDropped == 0 && len(lines) <= 25 {
		if len(text) < len(rawBytes) {
			return []byte(text)
		}
		return rawBytes
	}

	n := len(lines)
	skipBlock := markPassingTestBlocks(lines)
	for idx := 0; idx < n; idx++ {
		if reKconfigInfoHeader.MatchString(strings.TrimSpace(lines[idx])) {
			skipBlock[idx] = true
			for idx+1 < n && reKconfigPathLine.MatchString(lines[idx+1]) {
				idx++
				skipBlock[idx] = true
			}
		}
	}
	keep := make([]bool, n)
	tailStart := maxInt(0, n-20)
	for idx := tailStart; idx < n; idx++ {
		if skipBlock[idx] {
			continue
		}
		trimmed := strings.TrimSpace(lines[idx])
		if trimmed != "" && (isLogSectionHeader(trimmed) || !isLogNoiseLine(trimmed)) {
			keep[idx] = true
		}
	}

	for idx := 0; idx < n; idx++ {
		if skipBlock[idx] {
			continue
		}
		trimmed := strings.TrimSpace(lines[idx])
		if trimmed == "" {
			continue
		}
		// 2-line Python unittest passing entry: test_foo (...)\nok
		if strings.HasPrefix(trimmed, "test_") && idx+1 < n {
			nextTrimmed := strings.TrimSpace(lines[idx+1])
			if nextTrimmed == "ok" || nextTrimmed == "... ok" {
				keep[idx] = false
				keep[idx+1] = false
				idx++
				continue
			}
		}
		if isPassingTestLine(trimmed) {
			continue
		}
		if isRealLogSignal(trimmed) {
			start := maxInt(0, idx-2)
			end := minInt(n, idx+3)
			for k := start; k < end; k++ {
				if !skipBlock[k] {
					keep[k] = true
				}
			}
		} else if isLogSectionHeader(trimmed) || !isLogNoiseLine(trimmed) {
			keep[idx] = true
		}
	}

	kept := make([]string, 0, n)
	for i := 0; i < n; i++ {
		if keep[i] {
			kept = append(kept, lines[i])
		}
	}
	removed := ghDropped + (n - len(kept))
	folded, foldedCount := foldRepetitiveLogLines(kept)
	totalSaved := removed + foldedCount
	if totalSaved < 5 && ghDropped == 0 {
		if len(text) < len(rawBytes) {
			return []byte(text)
		}
		return rawBytes
	}
	var header string
	switch {
	case foldedCount > 0 && removed > 0:
		header = data.Trf("[ctx: %d Fortschritts-/Noise-Zeilen lokal entfernt, %d repetitive Zeilen gefaltet]", "[ctx: %d progress/noise lines stripped locally, %d repetitive lines folded]", removed, foldedCount)
	case foldedCount > 0:
		header = data.Trf("[ctx: %d Fortschritts-/Noise-Zeilen lokal entfernt (%d repetitive Zeilen gefaltet)]", "[ctx: %d progress/noise lines stripped locally (%d repetitive lines folded)]", totalSaved, foldedCount)
	default:
		header = data.Trf("[ctx: %d Fortschritts-/Noise-Zeilen lokal entfernt]", "[ctx: %d progress/noise lines stripped locally]", removed)
	}
	out := make([]string, 0, len(folded)+1)
	out = append(out, header)
	out = append(out, folded...)
	candidate := []byte(strings.Join(out, "\n"))
	if len(candidate) < len(rawBytes) {
		return candidate
	}
	return rawBytes
}

func isGeneratedDiffPath(path string) bool {
	name := strings.ToLower(filepath.Base(strings.TrimSpace(path)))
	if generatedDiffNames[name] || strings.HasPrefix(name, "dependencies.lock.") {
		return true
	}
	for _, suf := range []string{".min.js", ".min.css", ".map", ".pb.go", ".pb.cc", ".pb.h", "_pb2.py", ".snap", ".snapshot", ".svg"} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return false
}

func isGitDiffHeader(line string) bool {
	return strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "diff --cc ") ||
		strings.HasPrefix(line, "diff --combined ")
}

func gitDiffPaths(header string) (string, string, bool) {
	if m := reDiffHeader.FindStringSubmatch(header); len(m) == 3 {
		return decodeGitDiffPath(m[1]), decodeGitDiffPath(m[2]), true
	}
	for _, prefix := range []string{"diff --cc ", "diff --combined "} {
		if path, ok := strings.CutPrefix(header, prefix); ok {
			path = strings.TrimSpace(path)
			if path == "" {
				return "", "", false
			}
			if strings.HasPrefix(path, `"`) {
				if len(path) < 2 || !strings.HasSuffix(path, `"`) {
					return "", "", false
				}
				decoded, err := strconv.Unquote(path)
				if err != nil || decoded == "" {
					return "", "", false
				}
				path = decoded
			}
			return path, path, true
		}
	}
	return "", "", false
}

func decodeGitDiffPath(path string) string {
	if decoded, err := strconv.Unquote(`"` + path + `"`); err == nil {
		return decoded
	}
	return path
}

// splitDiffParts splits Git diffs at per-file headers while preserving line endings.
func splitDiffParts(text string) []string {
	if text == "" {
		return nil
	}
	var parts []string
	start := 0
	pos := 0
	for pos < len(text) {
		nl := strings.IndexByte(text[pos:], '\n')
		var lineEnd int
		if nl == -1 {
			lineEnd = len(text)
		} else {
			lineEnd = pos + nl + 1
		}
		line := text[pos:lineEnd]
		if pos > start && isGitDiffHeader(line) {
			parts = append(parts, text[start:pos])
			start = pos
		}
		pos = lineEnd
	}
	if start < len(text) {
		parts = append(parts, text[start:])
	}
	return parts
}

func splitLinesKeepEnds(s string) []string {
	if s == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// PrestripDiff removes sensitive files and oversized generated/lockfile hunks locally.
func PrestripDiff(rawBytes []byte, allowSingleFileSkip bool) ([]byte, bool) {
	cleaned, sensitive, _ := prestripDiff(rawBytes, allowSingleFileSkip, true)
	return cleaned, sensitive
}

func prestripDiff(rawBytes []byte, allowSingleFileSkip, truncateHunks bool) ([]byte, bool, bool) {
	text := DecodeUTF8Replace(rawBytes)
	if strings.ContainsRune(text, '\x1b') {
		// Color codes can hide the file headers used to withhold sensitive paths.
		text = reANSICSI.ReplaceAllString(text, "")
	}
	parts := splitDiffParts(text)
	if len(parts) <= 1 && !isGitDiffHeader(text) {
		return rawBytes, false, false
	}

	fileChunkCount := 0
	for _, p := range parts {
		if isGitDiffHeader(p) {
			fileChunkCount++
		}
	}

	outParts := make([]string, 0, len(parts))
	hadSensitive := false
	skippedGenerated := 0
	for _, part := range parts {
		lines := splitLinesKeepEnds(part)
		first := ""
		isHeader := false
		if len(lines) > 0 {
			isHeader = isGitDiffHeader(lines[0])
			first = strings.TrimSpace(lines[0])
			isHeader = isHeader || isGitDiffHeader(first)
		}
		aPath, bPath, knownPaths := gitDiffPaths(first)
		if !knownPaths && isHeader {
			hadSensitive = true
			outParts = append(outParts, data.Tr("[WARNUNG: Diff-Datei mit unbekanntem Format lokal entfernt]\n", "[WARNING: diff file with unknown format removed locally]\n"))
			continue
		}
		if knownPaths {
			if IsSensitivePath(bPath) || IsSensitivePath(aPath) {
				hadSensitive = true
				outParts = append(outParts, fmt.Sprintf(data.Tr("%s[WARNUNG: sensible Datei lokal vor Cloud-Upload entfernt (%d Zeilen): %s]\n", "%s[WARNING: sensitive file removed locally before cloud upload (%d lines): %s]\n"), lines[0], len(lines), bPath))
				continue
			}
			if len(lines) > 20 && isGeneratedDiffPath(aPath) && isGeneratedDiffPath(bPath) && (allowSingleFileSkip || fileChunkCount > 1) {
				skippedGenerated++
				outParts = append(outParts, fmt.Sprintf(data.Tr("%s[ctx: generierte/Lockfile-Datei lokal übersprungen (%d Zeilen): %s]\n", "%s[ctx: generated/lockfile skipped locally (%d lines): %s]\n"), lines[0], len(lines), bPath))
				continue
			}
			if truncateHunks && len(lines) > DiffSingleFileCapLines && (fileChunkCount > 1 || len(lines) > 600) {
				omitted := len(lines) - DiffSingleFileHeadLines - DiffSingleFileTailLines
				if omitted > 20 {
					var b strings.Builder
					for _, ln := range lines[:DiffSingleFileHeadLines] {
						b.WriteString(ln)
					}
					fmt.Fprintf(&b, data.Tr("[ctx: %d Diff-Zeilen in %s lokal gekürzt (%d Zeilen gesamt)]\n", "[ctx: %d diff lines in %s trimmed locally (%d lines total)]\n"), omitted, bPath, len(lines))
					for _, ln := range lines[len(lines)-DiffSingleFileTailLines:] {
						b.WriteString(ln)
					}
					outParts = append(outParts, b.String())
					continue
				}
			}
		}
		outParts = append(outParts, part)
	}

	candidate := []byte(strings.Join(outParts, ""))
	onlyGenerated := skippedGenerated > 0 && skippedGenerated == len(parts)
	if !hadSensitive && !onlyGenerated && len(candidate) >= len(rawBytes) {
		return rawBytes, false, false
	}
	return candidate, hadSensitive, onlyGenerated
}

// HasRemainingDiffHunks returns true if the diff still contains @@ hunk headers.
func HasRemainingDiffHunks(rawBytes []byte) bool {
	return reDiffHunk.Match(rawBytes)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// readFilterFile reads a bounded sample of a regular file and reports its full size.
func readFilterFile(path string, limit int, tailOnly bool) ([]byte, int64, error) {
	sensitiveError := func() error {
		return fmt.Errorf(data.Tr("Sensible Datei aus Sicherheitsgründen blockiert: %s", "Sensitive file blocked for security reasons: %s"), path)
	}
	if IsSensitivePath(path) {
		return nil, 0, sensitiveError()
	}
	target, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		return nil, 0, fmt.Errorf(data.Tr("Datei nicht gefunden: %s", "File not found: %s"), path)
	}
	if err != nil {
		return nil, 0, err
	}
	if IsSensitivePath(target) {
		return nil, 0, sensitiveError()
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf(data.Tr("Keine reguläre Datei: %s", "Not a regular file: %s"), path)
	}
	f, err := openRegularFile(target, os.O_RDONLY)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if !os.SameFile(info, opened) {
		return nil, 0, fmt.Errorf(data.Tr("Datei wurde beim Öffnen ersetzt: %s", "File changed while opening: %s"), path)
	}
	size := opened.Size()
	headSize := min(int64(limit), size)
	if size > int64(limit) {
		headSize = min(int64(limit/2), size)
		if tailOnly {
			headSize = min(4096, headSize)
		}
	}
	var head []byte
	if size == 0 {
		// Some virtual files are readable even though stat reports zero bytes.
		head, err = io.ReadAll(io.LimitReader(f, int64(limit)+1))
		size = int64(len(head))
		if err == nil && size > int64(limit) {
			return nil, 0, fmt.Errorf(data.Tr("Datei ohne bekannte Größe überschreitet das Eingabelimit (%d Bytes): %s", "File without known size exceeds input limit (%d bytes): %s"), limit, path)
		}
	} else {
		head, err = io.ReadAll(io.NewSectionReader(f, 0, headSize))
	}
	if err != nil {
		return nil, 0, err
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return nil, 0, fmt.Errorf(data.Tr("Binärdatei nicht unterstützt: %s", "Binary file not supported: %s"), path)
	}
	if size <= int64(limit) {
		return head, size, nil
	}

	tailSize := int64(limit) - headSize
	if tailOnly {
		tailSize = int64(limit)
	}
	tail, err := io.ReadAll(io.NewSectionReader(f, size-tailSize, tailSize))
	if err != nil {
		return nil, 0, err
	}
	if bytes.IndexByte(tail, 0) >= 0 {
		return nil, 0, fmt.Errorf(data.Tr("Binärdatei nicht unterstützt: %s", "Binary file not supported: %s"), path)
	}
	if tailOnly {
		sample := fmt.Sprintf(data.Tr("[... %s Bytes am Anfang gekürzt ...]\n%s", "[... %s bytes trimmed from start ...]\n%s"),
			formatCommaInt64(size-tailSize), strings.ToValidUTF8(string(tail), ""))
		return []byte(sample), size, nil
	}
	sample := fmt.Sprintf(data.Tr("%s\n[... %s Bytes gekürzt ...]\n%s", "%s\n[... %s bytes trimmed ...]\n%s"),
		strings.ToValidUTF8(string(head), ""), formatCommaInt64(size-headSize-tailSize),
		strings.ToValidUTF8(string(tail), ""))
	return []byte(sample), size, nil
}

// BuildReadPayload parses `read [-q <question>] <files...> [trailing question]`.
func BuildReadPayload(rest []string, maxBytes int) ([]byte, string, bool, error) {
	question := ""
	var candidates []string
	for i := 0; i < len(rest); {
		arg := rest[i]
		if arg == "-q" || arg == "--query" {
			if i+1 >= len(rest) {
				return nil, "", false, fmt.Errorf(data.Tr("Option %s erwartet eine Frage", "Option %s expects a question"), arg)
			}
			question = strings.TrimSpace(rest[i+1])
			i += 2
			continue
		}
		if strings.HasPrefix(arg, "--query=") {
			question = strings.TrimSpace(strings.SplitN(arg, "=", 2)[1])
			i++
			continue
		}
		candidates = append(candidates, arg)
		i++
	}

	if question == "" && len(candidates) >= 2 && !fileExists(candidates[len(candidates)-1]) {
		anyPrevExists := false
		for _, p := range candidates[:len(candidates)-1] {
			if fileExists(p) {
				anyPrevExists = true
				break
			}
		}
		if anyPrevExists {
			last := candidates[len(candidates)-1]
			if looksLikeFilePath(last) || (!strings.ContainsAny(last, " \t?") && filepath.Ext(last) != "") {
				return nil, "", false, fmt.Errorf(data.Tr("Datei nicht gefunden: %s", "File not found: %s"), last)
			}
			question = strings.TrimSpace(last)
			candidates = candidates[:len(candidates)-1]
		}
	}

	if len(candidates) == 0 {
		return nil, "", false, errors.New(data.Tr(`Usage: ctx read [-q "Frage"] <datei1> [datei2...]`, `Usage: ctx read [-q "question"] <file1> [file2...]`))
	}

	perFileLimit := maxBytes / len(candidates)
	if perFileLimit < 256 {
		return nil, "", false, errors.New(data.Tr("Zu viele Dateien für das Eingabelimit", "Too many files for input limit"))
	}
	chunks := make([]string, 0, len(candidates))
	var singleRaw []byte
	var singleComplete bool

	for _, path := range candidates {
		dataBytes, size, err := readFilterFile(path, perFileLimit, false)
		if err != nil {
			return nil, "", false, err
		}
		if len(candidates) == 1 {
			singleRaw = dataBytes
			singleComplete = size <= int64(perFileLimit)
		}

		text := DecodeUTF8Replace(dataBytes)
		lines := splitLinesLikePython(text)
		numbered := text
		if size <= int64(perFileLimit) && len(lines) <= 8000 {
			buf := make([]string, len(lines))
			for idx, ln := range lines {
				buf[idx] = fmt.Sprintf("%d: %s", idx+1, ln)
			}
			numbered = strings.Join(buf, "\n")
		}

		enc := []byte(numbered)
		if size <= int64(perFileLimit) && len(enc) > perFileLimit {
			half := perFileLimit / 2
			headS := strings.ToValidUTF8(string(enc[:half]), "")
			tailS := strings.ToValidUTF8(string(enc[len(enc)-half:]), "")
			numbered = fmt.Sprintf(data.Tr("%s\n\n[... %s Bytes gekürzt ...]\n\n%s", "%s\n\n[... %s bytes trimmed ...]\n\n%s"), headS, formatCommaInt64(int64(len(enc)-perFileLimit)), tailS)
		}
		description := data.Trf("%d Zeilen, %s Bytes", "%d lines, %s bytes", len(lines), formatCommaInt64(size))
		if size > int64(perFileLimit) {
			description = data.Trf("%s Bytes, Auszug", "%s bytes, excerpt", formatCommaInt64(size))
		}
		chunks = append(chunks, fmt.Sprintf("=== FILE: %s (%s) ===\n%s", path, description, numbered))
	}

	passthroughOK := len(candidates) == 1 && singleComplete &&
		question == "" &&
		len(singleRaw) <= RunPassthroughMaxBytes &&
		len(splitLinesLikePython(DecodeUTF8Replace(singleRaw))) <= RunPassthroughMaxLines

	combined := []byte(strings.Join(chunks, "\n\n"))
	finalQ := question
	if finalQ == "" {
		finalQ = data.Tr(
			"Fasse Inhalt, Struktur, wichtige Symbole/Befunde und etwaige Probleme mit exakten Datei:Zeile-Angaben kompakt zusammen (max. 25-40 Zeilen).",
			"Summarize contents, structure, key symbols/findings, and any issues with exact file:line references compactly (max 25-40 lines).",
		)
	}
	if passthroughOK {
		return singleRaw, finalQ, true, nil
	}
	return combined, finalQ, false, nil
}

func looksLikeFilePath(tok string) bool {
	if tok == "" || strings.ContainsAny(tok, " \t\r\n") {
		return false
	}
	if strings.Contains(tok, "/") {
		return true
	}
	low := strings.ToLower(tok)
	for _, ext := range []string{".log", ".txt", ".out", ".jsonl"} {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}

// BuildLogPayload parses `log [-q "Frage"] [<datei...>]` or reads piped stdin cleanly without blocking on a TTY.
func BuildLogPayload(rest []string, stdinIsTTY bool, stdin io.Reader) (rawBytes []byte, customQuery string, inferredCWD string, exitCode int, err error) {
	var pos []string
	for i := 0; i < len(rest); {
		arg := rest[i]
		if arg == "-q" || arg == "--query" {
			if i+1 >= len(rest) {
				return nil, "", "", 2, fmt.Errorf(data.Tr("Option %s erwartet eine Frage", "Option %s expects a question"), arg)
			}
			customQuery = strings.TrimSpace(rest[i+1])
			i += 2
			continue
		}
		if strings.HasPrefix(arg, "--query=") {
			customQuery = strings.TrimSpace(strings.SplitN(arg, "=", 2)[1])
			i++
			continue
		}
		pos = append(pos, arg)
		i++
	}

	var files []string
	if len(pos) > 0 {
		if customQuery != "" {
			files = pos
		} else {
			var queryTokens []string
			foundFile := false
			for _, tok := range pos {
				if fileExists(tok) {
					files = append(files, tok)
					foundFile = true
					continue
				}
				if looksLikeFilePath(tok) {
					return nil, "", "", 1, fmt.Errorf(data.Tr("Datei nicht gefunden: %s", "File not found: %s"), tok)
				}
				queryTokens = append(queryTokens, tok)
			}
			if foundFile {
				customQuery = strings.TrimSpace(strings.Join(queryTokens, " "))
			} else if stdinIsTTY {
				return nil, "", "", 2, errors.New(data.Tr(`Keine Log-Datei angegeben und stdin ist ein Terminal (PTY). Nutzung: ctx log [-q "Frage"] <datei...> oder per Pipe: cmd | ctx log [-q "Frage"]`, `No log file given and stdin is a terminal (PTY). Usage: ctx log [-q "question"] <file...> or via pipe: cmd | ctx log [-q "question"]`))
			} else {
				customQuery = strings.TrimSpace(strings.Join(pos, " "))
			}
		}
	} else {
		if stdinIsTTY {
			return nil, "", "", 2, errors.New(data.Tr(`Keine Log-Datei angegeben und stdin ist ein Terminal (PTY). Nutzung: ctx log [-q "Frage"] <datei...> oder per Pipe: cmd | ctx log [-q "Frage"]`, `No log file given and stdin is a terminal (PTY). Usage: ctx log [-q "question"] <file...> or via pipe: cmd | ctx log [-q "question"]`))
		}
		if stdin != nil {
			rawBytes, err = readLogStream(stdin)
			if err != nil {
				return nil, "", "", 1, err
			}
		}
		return rawBytes, customQuery, "", 0, nil
	}

	if len(files) > 0 {
		chunks := make([]string, 0, len(files))
		perFileLimit := MaxCaptureBytes / len(files)
		if perFileLimit < 256 {
			return nil, "", "", 1, errors.New(data.Tr("Zu viele Log-Dateien für das Eingabelimit", "Too many log files for input limit"))
		}
		for _, p := range files {
			dataBytes, _, err := readFilterFile(p, perFileLimit, true)
			if err != nil {
				return nil, "", "", 1, err
			}
			if len(files) == 1 {
				rawBytes = dataBytes
			} else {
				chunks = append(chunks, fmt.Sprintf("=== LOG: %s ===\n%s", p, DecodeUTF8Replace(dataBytes)))
			}
		}
		if len(files) > 1 {
			rawBytes = []byte(strings.Join(chunks, "\n\n"))
		}
		inferredCWD = InferCWD(files)
		return rawBytes, customQuery, inferredCWD, 0, nil
	}

	if stdinIsTTY {
		return nil, "", "", 2, errors.New(data.Tr(`Keine Log-Datei angegeben und stdin ist ein Terminal (PTY). Nutzung: ctx log [-q "Frage"] <datei...> oder per Pipe: cmd | ctx log [-q "Frage"]`, `No log file given and stdin is a terminal (PTY). Usage: ctx log [-q "question"] <file...> or via pipe: cmd | ctx log [-q "question"]`))
	}
	if stdin != nil {
		rawBytes, err = readLogStream(stdin)
		if err != nil {
			return nil, "", "", 1, err
		}
	}
	return rawBytes, customQuery, "", 0, nil
}

func readLogStream(stdin io.Reader) ([]byte, error) {
	if stdin == nil {
		return nil, nil
	}
	var raw lockedCountBuffer
	if _, err := io.Copy(&raw, stdin); err != nil {
		return nil, err
	}
	if raw.IsBinary() {
		return nil, errors.New(data.Tr("Binärdaten im Eingabestrom nicht unterstützt", "Binary data in input stream not supported"))
	}
	return raw.Bytes(), nil
}

// LoadIgnoreNames returns ignored directory names merged from .geminiignore and .aiignore.
func LoadIgnoreNames(root string) map[string]bool {
	names := make(map[string]bool, len(mapIgnoreDirs))
	for k, v := range mapIgnoreDirs {
		names[k] = v
	}
	for _, fname := range []string{".geminiignore", ".aiignore"} {
		raw, err := readRegularFile(filepath.Join(root, fname), MaxCaptureBytes)
		if err != nil {
			continue
		}
		for _, ln := range splitLinesLikePython(DecodeUTF8Replace(raw)) {
			item := strings.Trim(strings.TrimSpace(ln), "/")
			if item != "" && !strings.HasPrefix(item, "#") && !strings.Contains(item, "*") {
				names[item] = true
			}
		}
	}
	return names
}

type symbolItem struct {
	Line int
	Sig  string
}

// ExtractSymbols extracts top-level function/type declarations from supported source files.
func ExtractSymbols(path string) []symbolItem {
	ext := strings.ToLower(filepath.Ext(path))
	if !mapSourceExts[ext] || IsSensitivePath(path) {
		return nil
	}
	raw, err := readRegularFile(path, MaxCaptureBytes)
	if err != nil {
		return nil
	}
	lines := splitLinesLikePython(DecodeUTF8Replace(raw))
	var syms []symbolItem

	switch ext {
	case ".py":
		for idx, ln := range lines {
			if rePySym.MatchString(ln) {
				syms = append(syms, symbolItem{Line: idx + 1, Sig: strings.TrimRight(ln, " \t\r\n")})
			}
		}
	case ".c", ".h", ".cpp", ".hpp", ".cc", ".hh":
		skipKW := map[string]bool{
			"if": true, "for": true, "while": true, "switch": true,
			"return": true, "else": true, "catch": true, "sizeof": true,
		}
		skipPrefixes := []string{"return ", "throw ", "delete ", "co_return ", "co_await ", "else "}
		for idx, ln := range lines {
			s := strings.TrimSpace(ln)
			if s == "" || strings.HasPrefix(s, "//") || strings.HasPrefix(s, "/*") || strings.HasPrefix(s, "*") || strings.HasPrefix(s, "#") {
				continue
			}
			hasSkipPref := false
			for _, p := range skipPrefixes {
				if strings.HasPrefix(s, p) {
					hasSkipPref = true
					break
				}
			}
			if hasSkipPref {
				continue
			}
			if reCTypeSym.MatchString(ln) {
				syms = append(syms, symbolItem{Line: idx + 1, Sig: strings.TrimSpace(strings.TrimRight(s, "{"))})
				continue
			}
			if (!strings.HasPrefix(ln, " ") && !strings.HasPrefix(ln, "\t")) || strings.HasPrefix(ln, "    ") {
				beforeParen := strings.SplitN(s, "(", 2)[0]
				if !strings.Contains(beforeParen, "=") {
					if m := reCFnSym.FindStringSubmatch(s); len(m) >= 2 {
						firstPart := strings.SplitN(m[1], "::", 2)[0]
						if !skipKW[firstPart] && (strings.Contains(s, "{") || strings.HasSuffix(s, ";")) {
							syms = append(syms, symbolItem{Line: idx + 1, Sig: strings.TrimSpace(strings.TrimRight(s, "{"))})
						}
					}
				}
			}
		}
	case ".ts", ".tsx", ".js", ".jsx", ".mjs":
		for idx, ln := range lines {
			s := strings.TrimSpace(ln)
			if reJSSym.MatchString(s) {
				syms = append(syms, symbolItem{Line: idx + 1, Sig: strings.TrimSpace(strings.TrimRight(s, "{"))})
			}
		}
	case ".rs":
		for idx, ln := range lines {
			s := strings.TrimSpace(ln)
			if reRustSym.MatchString(s) {
				syms = append(syms, symbolItem{Line: idx + 1, Sig: strings.TrimSpace(strings.TrimRight(s, "{"))})
			}
		}
	case ".go":
		for idx, ln := range lines {
			s := strings.TrimSpace(ln)
			if reGoSym.MatchString(s) {
				syms = append(syms, symbolItem{Line: idx + 1, Sig: strings.TrimSpace(strings.TrimRight(s, "{"))})
			}
		}
	}
	return syms
}

// RunMapMode walks source directories locally (0 API tokens) and prints symbol outlines.
func RunMapMode(rest []string, stdout, stderr io.Writer) int {
	t0 := time.Now()
	maxLines := 300
	var targets []string
	for i := 0; i < len(rest); {
		arg := rest[i]
		if arg == "-h" || arg == "--help" {
			fmt.Fprintln(stdout, UsageTextForLang())
			return 0
		}
		if arg == "--max-lines" {
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, data.Tr("[ctx] Option --max-lines erwartet eine Zahl", "[ctx] Option --max-lines expects a number"))
				return 1
			}
			v, err := strconv.Atoi(rest[i+1])
			if err != nil {
				fmt.Fprintln(stderr, data.Tr("[ctx] Ungültiger Wert für --max-lines", "[ctx] Invalid value for --max-lines"))
				return 1
			}
			if v < 1 {
				fmt.Fprintln(stderr, data.Tr("[ctx] --max-lines muss positiv sein", "[ctx] --max-lines must be positive"))
				return 1
			}
			maxLines = v
			i += 2
			continue
		}
		if strings.HasPrefix(arg, "--max-lines=") {
			v, err := strconv.Atoi(strings.SplitN(arg, "=", 2)[1])
			if err != nil {
				fmt.Fprintln(stderr, data.Tr("[ctx] Ungültiger Wert für --max-lines", "[ctx] Invalid value for --max-lines"))
				return 1
			}
			if v < 1 {
				fmt.Fprintln(stderr, data.Tr("[ctx] --max-lines muss positiv sein", "[ctx] --max-lines must be positive"))
				return 1
			}
			maxLines = v
			i++
			continue
		}
		targets = append(targets, arg)
		i++
	}
	if len(targets) == 0 {
		targets = []string{"."}
	}

	var files []string
	for _, t := range targets {
		info, err := os.Stat(t)
		if err != nil {
			fmt.Fprintf(stderr, data.Tr("[ctx] Pfad nicht gefunden: %s\n", "[ctx] Path not found: %s\n"), t)
			return 1
		}
		if !info.IsDir() {
			files = append(files, t)
			continue
		}
		ignored := LoadIgnoreNames(t)
		var walked []string
		_ = filepath.WalkDir(t, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if p != t {
					name := d.Name()
					if ignored[name] || strings.HasPrefix(name, ".") {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if mapSourceExts[strings.ToLower(filepath.Ext(d.Name()))] {
				walked = append(walked, p)
			}
			return nil
		})
		sort.Strings(walked)
		files = append(files, walked...)
	}

	var outLines []string
	lastBlockStart := 0
	omittedFiles := 0
	var scannedBytes int64
	for _, fpath := range files {
		syms := ExtractSymbols(fpath)
		if len(syms) == 0 {
			continue
		}
		block := make([]string, 0, len(syms)+1)
		block = append(block, fpath+":")
		for _, sym := range syms {
			sigRunes := []rune(sym.Sig)
			if len(sigRunes) > 120 {
				sigRunes = sigRunes[:120]
			}
			block = append(block, fmt.Sprintf("  L%d: %s", sym.Line, string(sigRunes)))
		}
		if len(outLines)+len(block) > maxLines {
			omittedFiles++
			continue
		}
		lastBlockStart = len(outLines)
		outLines = append(outLines, block...)
		if st, err := os.Stat(fpath); err == nil {
			scannedBytes += st.Size()
		}
	}

	if len(outLines) == 0 && omittedFiles == 0 {
		fmt.Fprintln(stdout, data.Tr("Keine passenden Quelldateien/Symbole gefunden.", "No matching source files/symbols found."))
		return 0
	}
	if omittedFiles > 0 {
		if len(outLines) == maxLines {
			outLines = outLines[:maxLines-1]
			if len(outLines) == lastBlockStart+1 {
				outLines = outLines[:lastBlockStart]
			}
			omittedFiles++
		}
		outLines = append(outLines, data.Trf("[... %d Dateien gekürzt; Pfad eingrenzen oder --max-lines erhöhen]", "[... %d files omitted; narrow path or increase --max-lines]", omittedFiles))
	}
	outputText := strings.Join(outLines, "\n")
	fmt.Fprintln(stdout, outputText)
	if scannedBytes > 0 {
		RecordLocalStats(
			"map",
			int(scannedBytes),
			len([]byte(outputText)),
			time.Since(t0).Seconds(),
			"map (0-API)",
			InferCWD(targets),
			stderr,
		)
	}
	return 0
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

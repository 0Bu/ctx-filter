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

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

var (
	reANSICSI  = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	reLogNoise = regexp.MustCompile(
		`^(?:\[\d+/\d+(?:\s+\(\d+\s+running\))?\]\s+(?:(?:Building|Linking|Generating|Preprocessing|Scanning|Performing|Running|Creating|Consolidating|Re-running|cd|cc|ar|ld|as|asm|stamp|copy|CXX|CC|AR|ASM|LINK|SOLINK|ACTION|STAMP|COPY)\b|c\+\+(?:\s|$))` +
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
			`|info:\s+INFO:\s+Symbol\s+\S+\s+defined in multiple locations\b` +
			`|--\s+Component directory\s+\S+\s+does not contain a CMakeLists\.txt file\.` +
			`|idf-docker:\s+using\s+\S+` +
			`|Checking "python\d*"\s+\.\.\.$` +
			`|Python \d+\.\d+\.\d+$` +
			`|"python\d*" has been detected$` +
			`|Activating ESP-IDF \S+$` +
			`|Setting IDF_PATH to '[^']*'\.?$` +
			`|\*\s+(?:Checking python version|Checking python dependencies|Deactivating the current ESP-IDF environment|Establishing a new ESP-IDF environment|Detecting outdated tools in system|Shell completion)\b.*\.\.\.\s*(?:\d+\.\d+(?:\.\d+)?|OK(?:\s+-\s+no outdated tools found)?|Autocompletion code generated)$` +
			`|\*\s+Identifying shell\s+\.\.\.\s+(?:bash|zsh|sh|dash|fish|ash)$` +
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
	rePassSummaryWithFail = regexp.MustCompile(
		`(?i)\b(?:fail(?:ed|s|ures?)?|errors?)\s*[:=]\s*[1-9]\d*\b` +
			`|\b(?:fail(?:ed|s|ures?)?|errors)\s+[1-9]\d*\b` +
			`|\b[1-9]\d*\s+(?:tests?\s+)?(?:fail(?:ed|s|ures?)?|errors?)\b` +
			`|\bexit(?:ed)?(?:\s+with)?\s+(?:code|status)\s*[:=]?\s*-?[1-9]\d*\b` +
			`|\bEXIT[ _-]?CODE\s*[:=]\s*-?[1-9]\d*\b` +
			`|\b(?:assertion\s+failed|failed\s+with|fatal|panic)\b`,
	)
	reZeroCountFail  = regexp.MustCompile(`(?i)\b0\s+(?:tests?\s+)?(?:fail(?:ed|s|ures?)?|errors?)\b`)
	reTrailingFailed = regexp.MustCompile(`(?i)\bfailed\s*[.!]?$`)
	reNotPassingOk   = regexp.MustCompile(`(?i)^\s*ok:\s*(?:false|0|no|fail(?:ed|ure)?|error)\b`)
	reTAPSubtest     = regexp.MustCompile(`^#\s+Subtest:\s+`)
	reTAPOk          = regexp.MustCompile(`^ok\s+\d+\s+-\s+`)
	reTAPMetaField   = regexp.MustCompile(`^\s*(?:duration_ms|type):\s+`)
	reTAPPlan        = regexp.MustCompile(`^1\.\.\d+$`)
	reGHRunLine      = regexp.MustCompile("^([^\t]+)\t([^\t]+)\t\ufeff?\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}(?:\\.\\d+)?Z ?(.*)$")
	reGHRunnerNoise  = regexp.MustCompile(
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
	// Explicit diagnostics take priority even when a line starts with a
	// progress prefix. A source file named error.c is not itself a diagnostic.
	reDiagnostic = regexp.MustCompile(
		`(?i)##\[(?:error|warning)\]` +
			`|\b(?:fatal|error|warning|failed|panic|exception)(?:\s+\w+\d+|\[[A-Za-z0-9_]+\])?:` +
			`|:\d+:\d+:(?:\s|$)` +
			`|:\d+:\s*(?:note|remark):` +
			`|(?-i:\b[A-Z][A-Za-z0-9_]*(?:Error|Exception):)` +
			`|(?-i:^(?:E\s+)?(?:[A-Za-z_][A-Za-z0-9_.]*\.)?[A-Z][A-Za-z0-9_]*(?:Error|Exception)$)`,
	)
	reLogSignal = regexp.MustCompile(
		`(?i)(?::\d+:\d*:\s*(?:error|warning|note):|\b(?:error|warning|failed|failure|fatal|panic(?:ked|s)?|` +
			`assert(?:ion)?|exception|traceback|undefined reference|multiple definition|` +
			`cannot find|no such file|segmentation fault|coredump|ninja: build stopped|fail)(?:$|[^\w./]|\.(?:\s|$))` +
			`|---\s+FAIL:|\bErrors?:\s*[1-9]|\bWarnings?:\s*[1-9]|EXIT[ _-]?CODE\s*[:=]\s*-?[1-9]\d*` +
			`|\bexit(?:ed)?(?:\s+with)?\s+(?:code|status)\s*[:=]?\s*-?[1-9]\d*\b` +
			`|\b(?:fail(?:ed|s|ures?)?|errors)\s+[1-9]\d*\b` +
			`|\b[1-9]\d*\s+(?:tests?\s+)?(?:fail(?:ed|s|ures?)|errors?)\b)`,
	)
	reBenignZeroEq        = regexp.MustCompile(`(?i)\b(?:errors?|warnings?|fails?|failed|failures?|fatals?|panics?|exceptions?)\s*=\s*(?:0x0+|0|none|false|ok|null|nil|clean|n/a)(?:$|[\s,;)\]}])`)
	reBenignZeroColon     = regexp.MustCompile(`(?i)\b(?:errors?|warnings?|fails?|failed|failures?|fatals?|panics?|exceptions?)\s*:\s*(?:0x0+|0|none|false|ok|null|nil|clean|n/a)(?:$|\s*[,;)\]}])`)
	reCompilerCmd         = regexp.MustCompile(`^(?:ccache\s+|(?:\S*/)?(?:xtensa-\S+|riscv32-\S+|arm-none-eabi-\S+|gcc|g\+\+|clang(?:\+\+)?)(?:\s|$))`)
	reDiffHunk            = regexp.MustCompile(`(?m)^@@\s`)
	rePySym               = regexp.MustCompile(`^(?:\s{0,4})(?:async\s+)?(?:def|class)\s+[A-Za-z_]\w*[^\n:]*:`)
	reCTypeSym            = regexp.MustCompile(`^\s*(?:template\s*<[^>]+>\s*)?(?:class|struct|enum(?:\s+class)?|namespace)\s+[A-Za-z_]\w*`)
	reCFnSym              = regexp.MustCompile(`^(?:[A-Za-z_][\w:*&<>\s]*?)\s+([A-Za-z_][\w:~]*)\s*\([^;]*\)\s*(?:const|noexcept|override|final)?\s*(?:\{|;)?\s*$`)
	reJSSym               = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:(?:function|class|interface|type|enum)\s+[A-Za-z_]\w*|const\s+[A-Za-z_]\w*\s*=\s*(?:async\s*)?\()`)
	reRustSym             = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:fn|struct|enum|trait|impl|mod)\s+`)
	reGoSym               = regexp.MustCompile(`^(?:func\s+|type\s+[A-Za-z_]\w*\s+(?:struct|interface)\b)`)
	reKconfigInfoHeader   = regexp.MustCompile(`^info:\s+INFO:\s+Symbol\s+\S+\s+defined in multiple locations\b`)
	reKconfigNotice       = regexp.MustCompile(`^NOTE:\s+\S*Kconfig\S*:\d+:\s+(?:Deprecation notice:|Choice symbol\s+\S+.*is defined with a warning, which has no effect\b)`)
	reKconfigPathLine     = regexp.MustCompile(`^\s+\S*Kconfig\S*:\d+\b`)
	reEmptyObjdumpAddr    = regexp.MustCompile("^(?:\\s*[0-9a-fA-F]{6,}:|\\s*[0-9a-fA-F]{4,}:\\t)\\s*$")
	reDiffHeaderTimestamp = regexp.MustCompile(`\s+(?:\d{4}[-/]\d{2}[-/]\d{2}\b|(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun)\s+(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\b|\([^)]*\)\s*$).*$`)
	reCRDBlockRuntimeErr  = regexp.MustCompile(`^(?:(?i)(?:error|warning|panic|fatal):\s|(?i)##\[(?:error|warning)\]|template:\s+\S+:\d+|YAML parse error\b|nil pointer evaluating\b|Error from server\b|error (?:converting|validating|calling)\b|yaml: line \d+:)`)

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

// StripANSI removes ANSI CSI/OSC sequences and applies carriage-return
// progress updates without erasing a diagnostic printed on the same line.
func StripANSI(text string) string {
	text = reANSICSI.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.ContainsRune(text, '\r') {
		parts := strings.Split(text, "\n")
		for i, ln := range parts {
			ln = strings.TrimRight(ln, "\r")
			if strings.ContainsRune(ln, '\r') {
				frames := strings.Split(ln, "\r")
				kept := frames[:0]
				for _, frame := range frames[:len(frames)-1] {
					if isRealLogSignal(strings.TrimSpace(frame)) {
						kept = append(kept, frame)
					}
				}
				ln = strings.Join(append(kept, frames[len(frames)-1]), "\n")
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

// TrimBytes limits sanitized text, preserving both ends and middle diagnostics for logs.
func TrimBytes(rawBytes []byte, maxBytes int, logMode bool) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(rawBytes) <= maxBytes {
		return DecodeUTF8Replace(rawBytes)
	}
	if logMode {
		return trimLogForModel(rawBytes, maxBytes)
	}
	dropped := len(rawBytes) - maxBytes
	body := strings.ToValidUTF8(string(rawBytes[:maxBytes]), "")
	return fmt.Sprintf(data.Tr("%s\n[... %s Bytes am Ende gekürzt ...]", "%s\n[... %s bytes trimmed from end ...]"), body, formatCommaInt64(int64(dropped)))
}

func isPassingTestLine(trimmed string) bool {
	if trimmed == "" || len(trimmed) > 4096 || !rePassingTest.MatchString(trimmed) {
		return false
	}
	if rePassSummaryWithFail.MatchString(trimmed) || reNotPassingOk.MatchString(trimmed) || reDiagnostic.MatchString(trimmed) {
		return false
	}
	if reTrailingFailed.MatchString(reZeroCountFail.ReplaceAllString(trimmed, "")) {
		return false
	}
	return true
}

func stripBenignZeroSignals(s string) string {
	cleaned := s
	if strings.ContainsRune(cleaned, '=') {
		cleaned = reBenignZeroEq.ReplaceAllString(cleaned, "")
	}
	if !strings.ContainsRune(cleaned, ':') {
		return cleaned
	}
	for {
		next := strings.TrimSpace(reBenignZeroColon.ReplaceAllString(cleaned, ""))
		if next == cleaned {
			return cleaned
		}
		cleaned = next
	}
}

func isRealLogSignal(trimmed string) bool {
	if trimmed == "" || isPassingTestLine(trimmed) {
		return false
	}
	cleaned := stripBenignZeroSignals(trimmed)
	return reLogSignal.MatchString(cleaned) || reDiagnostic.MatchString(cleaned)
}

func isLogSectionHeader(trimmed string) bool {
	return strings.HasPrefix(trimmed, "==> ") || (strings.HasPrefix(trimmed, "=== ") && strings.HasSuffix(trimmed, " ==="))
}

func isVerboseCompilerCmd(trimmed string) bool {
	if len(trimmed) <= 160 {
		return false
	}
	if !reCompilerCmd.MatchString(trimmed) {
		return false
	}
	return strings.Contains(trimmed, " -I") || strings.Contains(trimmed, " -D") || strings.Contains(trimmed, " -o ")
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

func isPrestripSectionSep(trimmed string, yamlSectionMode bool) bool {
	if isLogSectionHeader(trimmed) {
		return true
	}
	return yamlSectionMode && (trimmed == "---" || strings.HasPrefix(trimmed, "# Source: "))
}

// Fold only byte-identical lines within a section. A varying number, path,
// timestamp or key=value may be the only clue distinguishing two failures.
// The final 20 lines, diagnostics and their context are never folded.
func foldRepetitiveLogLines(lines []string, protected []bool, yamlSectionMode bool) ([]string, int) {
	n := len(lines)
	if n <= 24 {
		return lines, 0
	}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if i >= n-20 || trimmed == "" || isPrestripSectionSep(trimmed, yamlSectionMode) {
			protected[i] = true
		}
	}

	// Collapse consecutive runs first, preserving both endpoints.
	type row struct {
		text        string
		protected   bool
		placeholder bool
	}
	rows := make([]row, 0, n)
	folded := 0
	for i := 0; i < n; {
		if protected[i] {
			rows = append(rows, row{text: lines[i], protected: true})
			i++
			continue
		}
		end := i + 1
		for end < n && !protected[end] && lines[end] == lines[i] {
			end++
		}
		if count := end - i; count >= 4 {
			rows = append(rows, row{text: lines[i]}, row{
				text:      data.Trf("[... %d identische Zeilen ausgelassen ...]", "[... %d identical lines omitted ...]", count-2),
				protected: true, placeholder: true,
			}, row{text: lines[end-1]})
			folded += count - 2
		} else {
			for _, line := range lines[i:end] {
				rows = append(rows, row{text: line})
			}
		}
		i = end
	}

	// If still long, keep the first two and last occurrences of frequent
	// non-consecutive duplicates. Never deduplicate across jobs or steps.
	drop := make([]bool, len(rows))
	dropped, distinct := 0, 0
	if len(rows) > RunPassthroughMaxLines {
		type key struct {
			section int
			text    string
		}
		positions := make(map[key][]int)
		section := 0
		for i, r := range rows {
			if r.protected {
				if isPrestripSectionSep(strings.TrimSpace(r.text), yamlSectionMode) {
					section++
				}
				continue
			}
			k := key{section: section, text: r.text}
			positions[k] = append(positions[k], i)
		}
		for _, pos := range positions {
			if len(pos) < 6 {
				continue
			}
			distinct++
			for _, i := range pos[2 : len(pos)-1] {
				drop[i] = true
				dropped++
			}
		}
	}

	if folded+dropped == 0 {
		return lines, 0
	}
	out := make([]string, 0, len(rows)-dropped+1)
	for i, r := range rows {
		if dropped > 0 && i == len(rows)-20 {
			out = append(out, data.Trf("[... %d wiederkehrende Log-Zeilen (%d Muster) lokal dedupliziert ...]", "[... %d recurring log lines (%d patterns) deduplicated locally ...]", dropped, distinct))
		}
		// A count must never be shown without its two matching endpoints.
		if drop[i] || (r.placeholder && (drop[i-1] || drop[i+1])) {
			continue
		}
		out = append(out, r.text)
	}
	return out, folded + dropped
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

const crdSchemaMinLines = 20

func parseYAMLDocKey(line string) (indent int, isListStart bool, key, val string, ok bool) {
	ind := leadingSpaces(line)
	if ind > 4 {
		return 0, false, "", "", false
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return 0, false, "", "", false
	}
	if strings.HasPrefix(trimmed, "- ") {
		isListStart = true
		ind += 2
		trimmed = strings.TrimSpace(trimmed[2:])
	}
	k, rest, hasColon := strings.Cut(trimmed, ":")
	if !hasColon || (k != "apiVersion" && k != "kind") {
		return 0, false, "", "", false
	}
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return 0, false, "", "", false
	}
	val = strings.TrimSpace(rest)
	if idx := strings.Index(val, " #"); idx >= 0 {
		val = strings.TrimSpace(val[:idx])
	}
	val = strings.Trim(val, `"'`)
	if val == "" {
		return 0, false, "", "", false
	}
	return ind, isListStart, k, val, true
}

func scanCRDSchemaSegment(lines []string, start, schemaIndent int, requireBoth bool) (endIdx, nonEmpty, gapIdx int, foldable bool) {
	gapIdx = -1
	lastNonEmpty := start
	hasProps, hasType, hasExtraSchema := false, false, false
	hasError := false
	j := start
	for j < len(lines) {
		ln := lines[j]
		tr := strings.TrimSpace(ln)
		if tr == "" {
			j++
			continue
		}
		if captureGap.MatchString(tr) {
			gapIdx = j
			break
		}
		if leadingSpaces(ln) <= schemaIndent {
			break
		}
		if reCRDBlockRuntimeErr.MatchString(tr) {
			hasError = true
		}
		switch {
		case strings.HasPrefix(tr, "properties:"):
			hasProps = true
		case strings.HasPrefix(tr, "type:"):
			hasType = true
		case strings.HasPrefix(tr, "$schema:"), strings.HasPrefix(tr, "x-kubernetes-"):
			hasExtraSchema = true
		}
		nonEmpty++
		lastNonEmpty = j
		j++
	}
	if nonEmpty == 0 {
		return start, 0, gapIdx, false
	}
	endIdx = lastNonEmpty + 1
	if hasError || nonEmpty < crdSchemaMinLines {
		return endIdx, nonEmpty, gapIdx, false
	}
	if requireBoth {
		return endIdx, nonEmpty, gapIdx, hasProps && hasType
	}
	return endIdx, nonEmpty, gapIdx, hasProps || hasType || hasExtraSchema
}

// prestripKubernetesCRDSchemas folds verbose OpenAPI v3 schema trees inside Kubernetes
// CustomResourceDefinition YAML documents while preserving resource headers, non-CRD
// manifests, and any explicit Helm/YAML runtime error lines.
func prestripKubernetesCRDSchemas(lines []string) ([]string, int, bool) {
	out := make([]string, 0, len(lines))
	omitted := 0
	k8sDocCount := 0

	docIndent := -1
	seenAPIVersion := false
	seenKind := false
	docCounted := false
	isAPIExt := false
	isCRD := false

	resetDoc := func() {
		docIndent = -1
		seenAPIVersion = false
		seenKind = false
		docCounted = false
		isAPIExt = false
		isCRD = false
	}

	for i := 0; i < len(lines); {
		ln := lines[i]
		tr := strings.TrimSpace(ln)
		if tr == "---" {
			resetDoc()
			out = append(out, ln)
			i++
			continue
		}
		if docIndent >= 0 && tr != "" && !strings.HasPrefix(tr, "#") && !captureGap.MatchString(tr) && leadingSpaces(ln) < docIndent {
			resetDoc()
		}

		if ind, isListStart, key, val, ok := parseYAMLDocKey(ln); ok {
			startNew := isListStart || docIndent < 0 || ind < docIndent ||
				(ind == docIndent && ((key == "apiVersion" && seenAPIVersion) || (key == "kind" && seenKind)))
			if startNew {
				resetDoc()
				docIndent = ind
			}
			if ind == docIndent {
				switch key {
				case "apiVersion":
					seenAPIVersion = true
					isAPIExt = strings.HasPrefix(val, "apiextensions.k8s.io/")
				case "kind":
					seenKind = true
					isCRD = val == "CustomResourceDefinition"
				}
				if seenAPIVersion && seenKind && !docCounted {
					docCounted = true
					k8sDocCount++
				}
			}
		}

		if isAPIExt && isCRD && tr == "openAPIV3Schema:" {
			schemaIndent := leadingSpaces(ln)
			out = append(out, ln)
			segStart := i + 1
			requireBoth := false
			nextIdx := segStart
			for segStart < len(lines) {
				endIdx, nonEmpty, gapIdx, foldable := scanCRDSchemaSegment(lines, segStart, schemaIndent, requireBoth)
				if foldable {
					out = append(out, strings.Repeat(" ", schemaIndent+2)+data.Trf("# [ctx: %d CRD-openAPIV3Schema-Zeilen lokal gekürzt]", "# [ctx: %d CRD openAPIV3Schema lines omitted locally]", nonEmpty))
					omitted += nonEmpty
					nextIdx = endIdx
				} else {
					copyEnd := endIdx
					if gapIdx >= 0 && gapIdx > copyEnd {
						copyEnd = gapIdx
					}
					if copyEnd > segStart {
						out = append(out, lines[segStart:copyEnd]...)
						nextIdx = copyEnd
					}
				}
				if gapIdx < 0 {
					break
				}
				out = append(out, lines[gapIdx])
				segStart = gapIdx + 1
				nextIdx = segStart
				requireBoth = true
			}
			i = nextIdx
			continue
		}

		out = append(out, ln)
		i++
	}

	return out, omitted, k8sDocCount >= 2 || omitted > 0
}

// PrestripBuildLog drops pure build-progress noise lines while keeping errors, context, and non-noise tail.
func PrestripBuildLog(rawBytes []byte) []byte {
	text := StripANSI(DecodeUTF8Replace(rawBytes))
	lines := splitLinesLikePython(text)
	lines, ghDropped := PrestripGHRunLog(lines)
	lines, crdOmitted, isK8sYAML := prestripKubernetesCRDSchemas(lines)
	if ghDropped == 0 && crdOmitted == 0 && len(lines) <= 25 {
		if len(text) < len(rawBytes) {
			return []byte(text)
		}
		return rawBytes
	}

	n := len(lines)
	skipBlock := markPassingTestBlocks(lines)
	for idx := 0; idx < n; idx++ {
		trimmed := strings.TrimSpace(lines[idx])
		if reKconfigInfoHeader.MatchString(trimmed) {
			skipBlock[idx] = true
			for idx+1 < n && reKconfigPathLine.MatchString(lines[idx+1]) {
				idx++
				skipBlock[idx] = true
			}
			continue
		}
		if trimmed == "Done! You can now compile ESP-IDF projects." {
			skipBlock[idx] = true
			j := idx + 1
			for j < n && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < n && strings.TrimSpace(lines[j]) == "Go to the project directory and run:" {
				skipBlock[j] = true
				j++
				for j < n && strings.TrimSpace(lines[j]) == "" {
					j++
				}
				if j < n && strings.TrimSpace(lines[j]) == "idf.py build" {
					skipBlock[j] = true
				}
			}
		}
	}
	keep := make([]bool, n)
	protected := make([]bool, n)
	inYAMLDoc := false
	for idx := 0; idx < n; idx++ {
		trimmed := strings.TrimSpace(lines[idx])
		if isK8sYAML {
			if isLogSectionHeader(trimmed) {
				inYAMLDoc = false
			} else if trimmed == "---" || strings.HasPrefix(trimmed, "# Source: ") {
				inYAMLDoc = true
			} else if _, _, _, _, ok := parseYAMLDocKey(lines[idx]); ok {
				inYAMLDoc = true
			}
		}
		if isK8sYAML && inYAMLDoc {
			if trimmed == "" {
				continue
			}
			keep[idx] = true
			if isPrestripSectionSep(trimmed, true) || reCRDBlockRuntimeErr.MatchString(trimmed) || (leadingSpaces(lines[idx]) == 0 && isRealLogSignal(trimmed)) {
				protected[idx] = true
			}
			continue
		}
		if (skipBlock[idx] || reKconfigNotice.MatchString(trimmed)) && !reDiagnostic.MatchString(trimmed) {
			continue
		}
		if isRealLogSignal(trimmed) {
			// A diagnostic takes priority over test and progress heuristics.
			for k := max(0, idx-2); k < min(n, idx+3); k++ {
				if k == idx || !skipBlock[k] {
					keep[k], protected[k] = true, true
				}
			}
			continue
		}
		if trimmed == "" || isPassingTestLine(trimmed) {
			continue
		}
		// 2-line Python unittest passing entry: test_foo (...)\nok
		if strings.HasPrefix(trimmed, "test_") && idx+1 < n {
			nextTrimmed := strings.TrimSpace(lines[idx+1])
			if nextTrimmed == "ok" || nextTrimmed == "... ok" {
				idx++
				continue
			}
		}
		if isLogSectionHeader(trimmed) || (!reLogNoise.MatchString(trimmed) && !reEmptyObjdumpAddr.MatchString(lines[idx]) && !isVerboseCompilerCmd(trimmed)) {
			keep[idx] = true
		}
	}

	kept := make([]string, 0, n)
	for i := 0; i < n; i++ {
		if keep[i] {
			protected[len(kept)] = protected[i]
			kept = append(kept, lines[i])
		}
	}
	removed := ghDropped + crdOmitted + (n - len(kept))
	folded, foldedCount := foldRepetitiveLogLines(kept, protected[:len(kept)], isK8sYAML)
	totalSaved := removed + foldedCount
	if totalSaved < 5 && ghDropped == 0 && crdOmitted == 0 {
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

func isGitDiffHeader(line string) bool {
	return strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "diff --cc ") ||
		strings.HasPrefix(line, "diff --combined ")
}

func consumeQuotedGitString(s string) (decoded, rest string, ok bool) {
	if len(s) < 2 || s[0] != '"' {
		return "", "", false
	}
	escaped := false
	for i := 1; i < len(s); i++ {
		if escaped {
			escaped = false
			continue
		}
		if s[i] == '\\' {
			escaped = true
			continue
		}
		if s[i] == '"' {
			unq, err := strconv.Unquote(s[:i+1])
			if err != nil {
				return "", "", false
			}
			return unq, s[i+1:], true
		}
	}
	return "", "", false
}

func parseGitDiffBPath(raw string) (string, bool) {
	if strings.HasPrefix(raw, `"`) {
		decoded, rest, ok := consumeQuotedGitString(raw)
		if !ok || rest != "" {
			return "", false
		}
		p, hasPrefix := strings.CutPrefix(decoded, "b/")
		return p, hasPrefix && p != ""
	}
	p, hasPrefix := strings.CutPrefix(raw, "b/")
	if !hasPrefix || p == "" {
		return "", false
	}
	return decodeGitDiffPath(p), true
}

func parseGitDiffHeaderPaths(header string) ([]string, bool) {
	if rest, ok := strings.CutPrefix(header, "diff --git "); ok {
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return nil, false
		}
		if strings.HasPrefix(rest, `"`) {
			decodedA, tail, ok := consumeQuotedGitString(rest)
			if !ok || !strings.HasPrefix(tail, " ") {
				return nil, false
			}
			aPath, hasA := strings.CutPrefix(decodedA, "a/")
			bPath, okB := parseGitDiffBPath(strings.TrimLeft(tail, " "))
			if !hasA || aPath == "" || !okB {
				return nil, false
			}
			return []string{aPath, bPath}, true
		}
		if !strings.HasPrefix(rest, "a/") {
			return nil, false
		}
		afterA := rest[2:]
		type pair struct{ a, b string }
		var pairs []pair
		for i := 0; i < len(afterA); i++ {
			if afterA[i] != ' ' {
				continue
			}
			candA := afterA[:i]
			if candA == "" {
				continue
			}
			candBRaw := afterA[i+1:]
			if !strings.HasPrefix(candBRaw, "b/") && !strings.HasPrefix(candBRaw, `"b/`) {
				continue
			}
			if candB, ok := parseGitDiffBPath(candBRaw); ok {
				pairs = append(pairs, pair{a: decodeGitDiffPath(candA), b: candB})
			}
		}
		if len(pairs) == 0 {
			return nil, false
		}
		for _, p := range pairs {
			if p.a == p.b {
				return []string{p.a}, true
			}
		}
		out := make([]string, 0, len(pairs)*2)
		for _, p := range pairs {
			out = append(out, p.a, p.b)
		}
		return out, true
	}
	for _, prefix := range []string{"diff --cc ", "diff --combined "} {
		if path, ok := strings.CutPrefix(header, prefix); ok {
			path = strings.TrimSpace(path)
			if path == "" {
				return nil, false
			}
			if strings.HasPrefix(path, `"`) {
				decoded, tail, ok := consumeQuotedGitString(path)
				if !ok || tail != "" || decoded == "" {
					return nil, false
				}
				path = decoded
			} else {
				path = decodeGitDiffPath(path)
			}
			return []string{path}, true
		}
	}
	return nil, false
}

func gitDiffPaths(header string) (string, string, bool) {
	paths, ok := parseGitDiffHeaderPaths(header)
	if !ok || len(paths) == 0 {
		return "", "", false
	}
	if len(paths) == 1 {
		return paths[0], paths[0], true
	}
	return paths[0], paths[1], true
}

func decodeDiffMetadataPath(raw, stripPrefix string) string {
	p := strings.TrimRight(raw, "\r\n")
	if p == "" || p == "/dev/null" {
		return ""
	}
	if strings.HasPrefix(p, `"`) {
		if decoded, tail, ok := consumeQuotedGitString(p); ok && (tail == "" || strings.HasPrefix(tail, "\t") || strings.HasPrefix(tail, " ")) {
			p = decoded
		}
	} else if idx := strings.IndexByte(p, '\t'); idx >= 0 {
		p = p[:idx]
	}
	if stripPrefix != "" {
		p = strings.TrimPrefix(p, stripPrefix)
	}
	return p
}

func diffSectionMetadataPaths(part string) []string {
	var paths []string
	firstLine := true
	for line := range strings.Lines(part) {
		if firstLine {
			firstLine = false
			continue
		}
		if strings.HasPrefix(line, "@@ ") || strings.HasPrefix(line, "@@@") {
			break
		}
		switch {
		case strings.HasPrefix(line, "--- "):
			if p := decodeDiffMetadataPath(line[4:], "a/"); p != "" {
				paths = append(paths, p)
			}
		case strings.HasPrefix(line, "+++ "):
			if p := decodeDiffMetadataPath(line[4:], "b/"); p != "" {
				paths = append(paths, p)
			}
		case strings.HasPrefix(line, "rename from "):
			if p := decodeDiffMetadataPath(line[12:], ""); p != "" {
				paths = append(paths, p)
			}
		case strings.HasPrefix(line, "rename to "):
			if p := decodeDiffMetadataPath(line[10:], ""); p != "" {
				paths = append(paths, p)
			}
		case strings.HasPrefix(line, "copy from "):
			if p := decodeDiffMetadataPath(line[10:], ""); p != "" {
				paths = append(paths, p)
			}
		case strings.HasPrefix(line, "copy to "):
			if p := decodeDiffMetadataPath(line[8:], ""); p != "" {
				paths = append(paths, p)
			}
		case isBinaryDifferLine(line):
			paths = append(paths, extractBinaryDifferPaths(line)...)
		}
	}
	return paths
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

func hasBareCR(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' && (i+1 >= len(s) || s[i+1] != '\n') {
			return true
		}
	}
	return false
}

// expandBareCR converts bare carriage returns (not part of CRLF) into newlines
// on a working copy so diff headers hidden before or after '\r' cannot evade inspection.
func expandBareCR(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '\r' && (i+1 >= len(text) || text[i+1] != '\n') {
			out.WriteByte('\n')
			continue
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

func splitLinesPreservingEndings(text string) []string {
	var lines []string
	for line := range strings.Lines(text) {
		lines = append(lines, line)
	}
	return lines
}

func isPlainDiffCmdHeader(line string) bool {
	return strings.HasPrefix(line, "diff ") && !isGitDiffHeader(line)
}

func isBinaryDifferLine(line string) bool {
	trimmed := strings.TrimRight(line, "\r\n")
	return (strings.HasPrefix(trimmed, "Binary files ") || strings.HasPrefix(trimmed, "Files ")) &&
		strings.HasSuffix(trimmed, " differ")
}

func extractPathCandidates(raw, stripPrefix string) []string {
	var paths []string
	if p := decodeDiffMetadataPath(raw, stripPrefix); p != "" {
		paths = append(paths, p)
	}
	trimmed := strings.TrimRight(raw, "\r\n")
	if trimmed != "" && !strings.HasPrefix(trimmed, `"`) {
		if stripped := strings.TrimSpace(reDiffHeaderTimestamp.ReplaceAllString(trimmed, "")); stripped != "" && stripped != trimmed && stripped != "/dev/null" {
			if stripPrefix != "" {
				stripped = strings.TrimPrefix(stripped, stripPrefix)
			}
			if stripped != "" {
				paths = append(paths, stripped)
			}
		}
		if tok, rest, ok := strings.Cut(trimmed, " "); ok && tok != "" && tok != "/dev/null" && !strings.Contains(rest, "/") {
			if stripPrefix != "" {
				tok = strings.TrimPrefix(tok, stripPrefix)
			}
			if tok != "" {
				paths = append(paths, tok)
			}
		}
	}
	return paths
}

func extractBinaryDifferPaths(line string) []string {
	body := strings.TrimRight(line, "\r\n")
	body = strings.TrimPrefix(body, "Binary files ")
	body = strings.TrimPrefix(body, "Files ")
	body = strings.TrimSuffix(body, " differ")
	var paths []string
	const sep = " and "
	for pos := 0; ; {
		idx := strings.Index(body[pos:], sep)
		if idx < 0 {
			break
		}
		splitAt := pos + idx
		left := body[:splitAt]
		right := body[splitAt+len(sep):]
		if p := decodeDiffMetadataPath(left, "a/"); p != "" {
			paths = append(paths, p)
		}
		if p := decodeDiffMetadataPath(right, "b/"); p != "" {
			paths = append(paths, p)
		}
		pos = splitAt + len(sep)
	}
	return paths
}

func isContextDiffHeaderStart(lines []string, i int) bool {
	if i+2 >= len(lines) {
		return false
	}
	return strings.HasPrefix(lines[i], "*** ") &&
		!strings.HasPrefix(lines[i], "****") &&
		strings.HasPrefix(lines[i+1], "--- ") &&
		strings.HasPrefix(lines[i+2], "***************")
}

func parseHunkCount(spec string) (int, bool) {
	if spec == "" {
		return 0, false
	}
	if _, countStr, hasComma := strings.Cut(spec, ","); hasComma {
		n, err := strconv.Atoi(countStr)
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	}
	if _, err := strconv.Atoi(spec); err != nil {
		return 0, false
	}
	return 1, true
}

func parseHunkHeaderCounts(line string) (parentRem []int, newRem int, ok bool) {
	trimmed := strings.TrimRight(line, "\r\n")
	var body string
	switch {
	case strings.HasPrefix(trimmed, "@@@ "):
		rest := trimmed[4:]
		end := strings.Index(rest, " @@@")
		if end < 0 {
			return nil, 0, false
		}
		body = rest[:end]
	case strings.HasPrefix(trimmed, "@@ "):
		rest := trimmed[3:]
		end := strings.Index(rest, " @@")
		if end < 0 {
			return nil, 0, false
		}
		body = rest[:end]
	default:
		return nil, 0, false
	}
	fields := strings.Fields(body)
	if len(fields) < 2 {
		return nil, 0, false
	}
	hasNew := false
	for _, f := range fields {
		switch f[0] {
		case '-':
			n, valid := parseHunkCount(f[1:])
			if !valid {
				return nil, 0, false
			}
			parentRem = append(parentRem, n)
		case '+':
			n, valid := parseHunkCount(f[1:])
			if !valid {
				return nil, 0, false
			}
			newRem = n
			hasNew = true
		default:
			return nil, 0, false
		}
	}
	if len(parentRem) == 0 || !hasNew {
		return nil, 0, false
	}
	return parentRem, newRem, true
}

func hunkStillActive(parentRem []int, newRem int) bool {
	if newRem > 0 {
		return true
	}
	for _, r := range parentRem {
		if r > 0 {
			return true
		}
	}
	return false
}

func advanceHunkLine(line string, parentRem []int, newRem int) ([]int, int, bool) {
	if len(parentRem) == 0 {
		return parentRem, newRem, false
	}
	trimmed := strings.TrimRight(line, "\r\n")
	if strings.HasPrefix(trimmed, `\`) {
		return parentRem, newRem, hunkStillActive(parentRem, newRem)
	}
	numParents := len(parentRem)
	if len(trimmed) < numParents {
		// An empty line in a stripped diff acts as a blank context line.
		if trimmed == "" {
			for k := range parentRem {
				if parentRem[k] > 0 {
					parentRem[k]--
				}
			}
			if newRem > 0 {
				newRem--
			}
			return parentRem, newRem, hunkStillActive(parentRem, newRem)
		}
		return parentRem, newRem, false
	}
	hasMinus := false
	for k := 0; k < numParents; k++ {
		switch trimmed[k] {
		case ' ', '+':
		case '-':
			hasMinus = true
		default:
			return parentRem, newRem, false
		}
	}
	for k := 0; k < numParents; k++ {
		if (trimmed[k] == ' ' || trimmed[k] == '-') && parentRem[k] > 0 {
			parentRem[k]--
		}
	}
	if !hasMinus && newRem > 0 {
		newRem--
	}
	return parentRem, newRem, hunkStillActive(parentRem, newRem)
}

func isEmbeddedUnframedStart(lines []string, i int, inHunk bool) bool {
	line := lines[i]
	if isPlainDiffCmdHeader(line) || isBinaryDifferLine(line) || strings.HasPrefix(line, "GIT binary patch") || isContextDiffHeaderStart(lines, i) {
		return true
	}
	if strings.HasPrefix(line, "--- ") && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "+++ ") {
		if !inHunk {
			return true
		}
		if i+2 < len(lines) && (strings.HasPrefix(lines[i+2], "@@ ") || strings.HasPrefix(lines[i+2], "@@@")) {
			return true
		}
		for _, p := range extractUnframedDiffPaths(lines[i : i+2]) {
			if IsSensitivePath(p) {
				return true
			}
		}
	}
	return false
}

func splitGitPartEmbeddedUnframed(part string) (gitPart, trailing string, hasEmbedded bool) {
	lines := splitLinesPreservingEndings(part)
	if len(lines) <= 1 {
		return part, "", false
	}
	seenHunk := false
	inHunk := false
	var parentRem []int
	newRem := 0
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		if !seenHunk {
			if strings.HasPrefix(line, "@@ ") || strings.HasPrefix(line, "@@@") {
				seenHunk = true
				if pRem, nRem, ok := parseHunkHeaderCounts(line); ok {
					parentRem, newRem = pRem, nRem
					inHunk = hunkStillActive(parentRem, newRem)
				} else {
					inHunk = true
				}
				continue
			}
			if isPlainDiffCmdHeader(line) || isContextDiffHeaderStart(lines, i) {
				return strings.Join(lines[:i], ""), strings.Join(lines[i:], ""), true
			}
			continue
		}
		if isEmbeddedUnframedStart(lines, i, inHunk) {
			return strings.Join(lines[:i], ""), strings.Join(lines[i:], ""), true
		}
		if strings.HasPrefix(line, "@@ ") || strings.HasPrefix(line, "@@@") {
			if pRem, nRem, ok := parseHunkHeaderCounts(line); ok {
				parentRem, newRem = pRem, nRem
				inHunk = hunkStillActive(parentRem, newRem)
			} else {
				inHunk = true
			}
			continue
		}
		if inHunk {
			parentRem, newRem, inHunk = advanceHunkLine(line, parentRem, newRem)
		}
	}
	return part, "", false
}

func extractUnframedDiffPaths(lines []string) []string {
	var paths []string
	for _, line := range lines {
		switch {
		case isPlainDiffCmdHeader(line):
			trimmed := strings.TrimRight(line, "\r\n")
			_, words, ok := splitShellWords(trimmed)
			if !ok {
				words = strings.Fields(trimmed)
			}
			if len(words) > 1 {
				for _, w := range words[1:] {
					if !strings.HasPrefix(w, "-") && w != "" {
						paths = append(paths, w)
					}
				}
			}
		case strings.HasPrefix(line, "*** ") && !strings.HasPrefix(line, "****"):
			paths = append(paths, extractPathCandidates(line[4:], "a/")...)
		case strings.HasPrefix(line, "--- "):
			paths = append(paths, extractPathCandidates(line[4:], "a/")...)
			paths = append(paths, extractPathCandidates(line[4:], "b/")...)
		case strings.HasPrefix(line, "+++ "):
			paths = append(paths, extractPathCandidates(line[4:], "b/")...)
		case strings.HasPrefix(line, "rename from "):
			paths = append(paths, extractPathCandidates(line[12:], "")...)
		case strings.HasPrefix(line, "rename to "):
			paths = append(paths, extractPathCandidates(line[10:], "")...)
		case strings.HasPrefix(line, "copy from "):
			paths = append(paths, extractPathCandidates(line[10:], "")...)
		case strings.HasPrefix(line, "copy to "):
			paths = append(paths, extractPathCandidates(line[8:], "")...)
		case isBinaryDifferLine(line):
			paths = append(paths, extractBinaryDifferPaths(line)...)
		}
	}
	return paths
}

func sanitizeUnframedDiffPart(part string) (string, bool) {
	lines := splitLinesPreservingEndings(part)
	if len(lines) == 0 {
		return part, false
	}
	var blocks [][]string
	var cur []string
	curHasFileHeader := false
	curHasBody := false
	flush := func() {
		if len(cur) > 0 {
			blocks = append(blocks, cur)
			cur = nil
			curHasFileHeader = false
			curHasBody = false
		}
	}
	for i, line := range lines {
		startsPlainDiff := isPlainDiffCmdHeader(line)
		startsUnifiedPair := strings.HasPrefix(line, "--- ") && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "+++ ")
		startsContextPair := isContextDiffHeaderStart(lines, i)
		startsBinary := isBinaryDifferLine(line)
		if len(cur) > 0 && (startsPlainDiff || startsBinary || ((startsUnifiedPair || startsContextPair) && (curHasFileHeader || curHasBody))) {
			flush()
		}
		cur = append(cur, line)
		if startsUnifiedPair || startsContextPair {
			curHasFileHeader = true
		}
		if strings.HasPrefix(line, "@@ ") || strings.HasPrefix(line, "@@@") || startsBinary || strings.HasPrefix(line, "GIT binary patch") || strings.HasPrefix(line, "***************") {
			curHasBody = true
		}
	}
	flush()

	withheld := false
	var out strings.Builder
	for _, block := range blocks {
		hasMinus, hasPlus, hasContext, hasPatch := false, false, false, false
		for i, ln := range block {
			switch {
			case isPlainDiffCmdHeader(ln), isBinaryDifferLine(ln),
				strings.HasPrefix(ln, "@@ "), strings.HasPrefix(ln, "@@@"),
				strings.HasPrefix(ln, "GIT binary patch"):
				hasPatch = true
			case isContextDiffHeaderStart(block, i):
				hasContext = true
			case strings.HasPrefix(ln, "--- "):
				hasMinus = true
			case strings.HasPrefix(ln, "+++ "):
				hasPlus = true
			}
		}
		if (hasMinus && hasPlus) || hasContext {
			hasPatch = true
		}
		if !hasPatch {
			for _, ln := range block {
				out.WriteString(ln)
			}
			continue
		}
		paths := extractUnframedDiffPaths(block)
		sensitive := false
		for _, p := range paths {
			if IsSensitivePath(p) {
				sensitive = true
				break
			}
		}
		if sensitive {
			withheld = true
			out.WriteString(data.Tr("[WARNUNG: sensible Datei lokal vor Cloud-Upload entfernt]\n", "[WARNING: sensitive file removed locally before cloud upload]\n"))
			continue
		}
		if len(paths) == 0 {
			withheld = true
			out.WriteString(data.Tr("[WARNUNG: Diff-Datei mit unbekanntem Format lokal entfernt]\n", "[WARNING: diff file with unknown format removed locally]\n"))
			continue
		}
		for _, ln := range block {
			out.WriteString(ln)
		}
	}
	if !withheld {
		return part, false
	}
	return out.String(), true
}

// PrestripDiff withholds sensitive or unidentifiable Git file changes.
// Preserve all other hunks, including lockfiles and generated content. The
// caller handles over-budget diffs explicitly instead of sampling a patch.
func PrestripDiff(rawBytes []byte) ([]byte, bool) {
	text := DecodeUTF8Replace(rawBytes)
	if strings.ContainsRune(text, '\x1b') {
		// Color codes can hide the file headers used to withhold sensitive paths.
		text = reANSICSI.ReplaceAllString(text, "")
	}
	if hasBareCR(text) {
		// Carriage-return overwrites can hide diff headers before or after '\r'.
		text = expandBareCR(text)
	}
	parts := splitDiffParts(text)
	withheld := false
	for i, part := range parts {
		first, _, _ := strings.Cut(part, "\n")
		if !isGitDiffHeader(first) {
			cleanedPart, partWithheld := sanitizeUnframedDiffPart(part)
			if partWithheld {
				withheld = true
				parts[i] = cleanedPart
			}
			continue
		}
		paths, known := parseGitDiffHeaderPaths(strings.TrimSpace(first))
		if !known {
			withheld = true
			parts[i] = data.Tr("[WARNUNG: Diff-Datei mit unbekanntem Format lokal entfernt]\n", "[WARNING: diff file with unknown format removed locally]\n")
			continue
		}
		sensitive := false
		for _, p := range paths {
			if IsSensitivePath(p) {
				sensitive = true
				break
			}
		}
		if !sensitive {
			for _, p := range diffSectionMetadataPaths(part) {
				if IsSensitivePath(p) {
					sensitive = true
					break
				}
			}
		}
		if sensitive {
			withheld = true
			parts[i] = data.Tr("[WARNUNG: sensible Datei lokal vor Cloud-Upload entfernt]\n", "[WARNING: sensitive file removed locally before cloud upload]\n")
			continue
		}
		if gitPart, trailing, hasEmbedded := splitGitPartEmbeddedUnframed(part); hasEmbedded {
			cleanedTrailing, trailingWithheld := sanitizeUnframedDiffPart(trailing)
			if trailingWithheld {
				withheld = true
				parts[i] = gitPart + cleanedTrailing
			}
		}
	}
	if !withheld {
		return rawBytes, false
	}
	return []byte(strings.Join(parts, "")), true
}

func containsAnyGitDiffHeader(raw []byte) bool {
	for line := range bytes.Lines(raw) {
		if isGitDiffHeader(string(line)) {
			return true
		}
	}
	return false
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
func readFilterFile(path string, limit int, logMode bool) ([]byte, int64, error) {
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
		if logMode {
			headSize = int64(limit / 4)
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
	tail, err := io.ReadAll(io.NewSectionReader(f, size-tailSize, tailSize))
	if err != nil {
		return nil, 0, err
	}
	if bytes.IndexByte(tail, 0) >= 0 {
		return nil, 0, fmt.Errorf(data.Tr("Binärdatei nicht unterstützt: %s", "Binary file not supported: %s"), path)
	}
	return joinTextSample(head, tail, size), size, nil
}

func parseReadArgs(rest []string) (candidates []string, question string, err error) {
	afterDoubleDash := false
	for i := 0; i < len(rest); {
		arg := rest[i]
		if !afterDoubleDash {
			if arg == "--" {
				afterDoubleDash = true
				i++
				continue
			}
			if arg == "-q" || arg == "--query" {
				if i+1 >= len(rest) {
					return nil, "", fmt.Errorf(data.Tr("Option %s erwartet eine Frage", "Option %s expects a question"), arg)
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
		}
		candidates = append(candidates, arg)
		i++
	}

	if !afterDoubleDash && question == "" && len(candidates) >= 2 && !fileExists(candidates[len(candidates)-1]) {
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
				return nil, "", fmt.Errorf(data.Tr("Datei nicht gefunden: %s", "File not found: %s"), last)
			}
			question = strings.TrimSpace(last)
			candidates = candidates[:len(candidates)-1]
		}
	}

	if len(candidates) == 0 {
		return nil, "", errors.New(data.Tr(`Usage: ctx read [-q "Frage"] <datei1> [datei2...]`, `Usage: ctx read [-q "question"] <file1> [file2...]`))
	}
	return candidates, question, nil
}

// BuildReadPayload parses `read [-q <question>] <files...> [trailing question]`.
func BuildReadPayload(rest []string, maxBytes int) ([]byte, string, bool, error) {
	candidates, question, err := parseReadArgs(rest)
	if err != nil {
		return nil, "", false, err
	}

	perFileSlot := maxBytes / len(candidates)
	if perFileSlot < 256 {
		return nil, "", false, errors.New(data.Tr("Zu viele Dateien für das Eingabelimit", "Too many files for input limit"))
	}
	const bannerReserve = 64
	chunks := make([]string, 0, len(candidates))
	var singleRaw []byte
	var singleComplete bool

	for _, path := range candidates {
		headerReserve := len(path) + 64
		perFileLimit := perFileSlot - headerReserve - bannerReserve
		if perFileLimit < 64 {
			perFileLimit = max(64, perFileSlot-headerReserve)
		}
		dataBytes, size, err := readFilterFile(path, perFileLimit, false)
		if err != nil {
			return nil, "", false, err
		}
		if len(candidates) == 1 {
			singleRaw = dataBytes
			singleComplete = size <= int64(perFileLimit)
		}

		text := safeText(dataBytes)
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
			avail := max(2, perFileLimit-bannerReserve)
			half := avail / 2
			headS := strings.ToValidUTF8(string(enc[:half]), "")
			tailS := strings.ToValidUTF8(string(enc[len(enc)-half:]), "")
			numbered = fmt.Sprintf(data.Tr("%s\n\n[... %s Bytes gekürzt ...]\n\n%s", "%s\n\n[... %s bytes trimmed ...]\n\n%s"), headS, formatCommaInt64(int64(len(enc)-avail)), tailS)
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
	afterDoubleDash := false
	for i := 0; i < len(rest); {
		arg := rest[i]
		if !afterDoubleDash {
			if arg == "--" {
				afterDoubleDash = true
				i++
				continue
			}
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
		}
		pos = append(pos, arg)
		i++
	}

	var files []string
	if len(pos) > 0 {
		if customQuery != "" || afterDoubleDash {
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
		perFileLimit := ResolveCaptureBytes() / len(files)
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
	afterDoubleDash := false
	for i := 0; i < len(rest); {
		arg := rest[i]
		if !afterDoubleDash {
			if arg == "--" {
				afterDoubleDash = true
				i++
				continue
			}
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
			sigRunes := []rune(safeText([]byte(sym.Sig)))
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

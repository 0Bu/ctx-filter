package filter

import (
	"bytes"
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
	"sync/atomic"
	"time"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

var teeSeq atomic.Uint64

// Include space for the capture gap notice. Reading never depends on the
// current capture setting, so a larger archive remains searchable later.
const maxTeeArchiveBytes = maxLogCaptureBytes + 128

var reSensitiveAssignKey = regexp.MustCompile(`(?i)(?:token|secret|pass(?:word)?|pwd|key|auth|cred(?:ential)?|cookie|bearer|session)`)

func sanitizeTeeSlugToken(tok string) string {
	if key, _, hasEq := strings.Cut(tok, "="); hasEq {
		cleanKey := strings.TrimLeft(key, "-")
		if reSensitiveAssignKey.MatchString(cleanKey) {
			return key
		}
	}
	return tok
}

// BuildTeeSlug builds a short, filesystem-safe slug from command arguments (up to first 2 tokens).
func BuildTeeSlug(cmdArgs []string) string {
	if len(cmdArgs) == 1 {
		redacted := RedactSecrets(cmdArgs[0])
		if _, words, ok := splitShellWords(redacted); ok {
			cmdArgs = words
		} else {
			cmdArgs = strings.Fields(redacted)
		}
	}
	var parts []string
	for i, arg := range cmdArgs {
		if i >= 2 {
			break
		}
		tok := sanitizeTeeSlugToken(strings.TrimSpace(RedactSecrets(arg)))
		if tok == "" {
			continue
		}
		if i == 0 {
			tok = filepath.Base(tok)
		}
		parts = append(parts, tok)
	}
	raw := strings.ToLower(RedactSecrets(strings.Join(parts, " ")))
	var b strings.Builder
	prevUnderscore := false
	for _, r := range raw {
		isSafe := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if isSafe {
			if r == '_' {
				if prevUnderscore {
					continue
				}
				prevUnderscore = true
			} else {
				prevUnderscore = false
			}
			b.WriteRune(r)
		} else if !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	slug := strings.Trim(b.String(), "_-")
	if len(slug) > 24 {
		slug = strings.Trim(slug[:24], "_-")
	}
	if slug == "" {
		return "run"
	}
	return slug
}

// ExtractTeeSignalAnchors scans 1-indexed lines for real error/signal lines, merges nearby hits
// within 15 lines into compact L<start>-L<end> ranges, and returns up to maxAnchors formatted anchors.
func ExtractTeeSignalAnchors(cleaned string, maxAnchors int) []string {
	if strings.TrimSpace(cleaned) == "" {
		return nil
	}
	if maxAnchors <= 0 {
		maxAnchors = 5
	}
	type span struct {
		start int
		end   int
	}
	var spans []span
	lineNo := 0
	for ln := range strings.Lines(cleaned) {
		lineNo++
		if !isRealLogSignal(strings.TrimSpace(ln)) {
			continue
		}
		if len(spans) > 0 && lineNo-spans[len(spans)-1].end <= 15 {
			spans[len(spans)-1].end = lineNo
		} else {
			spans = append(spans, span{start: lineNo, end: lineNo})
		}
	}
	if len(spans) == 0 {
		return nil
	}
	if len(spans) > maxAnchors {
		head := 2
		if maxAnchors <= 2 {
			head = maxAnchors
		}
		kept := make([]span, 0, maxAnchors)
		kept = append(kept, spans[:head]...)
		if rem := maxAnchors - head; rem > 0 {
			kept = append(kept, spans[len(spans)-rem:]...)
		}
		spans = kept
	}
	out := make([]string, 0, len(spans))
	for _, sp := range spans {
		if sp.start == sp.end {
			out = append(out, fmt.Sprintf("L%d", sp.start))
		} else {
			out = append(out, fmt.Sprintf("L%d-L%d", sp.start, sp.end))
		}
	}
	return out
}

// SaveTeeRawLogWithAnchors archives a bounded, ANSI-stripped, secret-redacted copy of origRawBytes
// into the bounded tee ringbuffer directory and returns (path, signalAnchors).
func SaveTeeRawLogWithAnchors(slug string, origRawBytes []byte) (string, []string) {
	if !ResolveTeeEnabled() || len(origRawBytes) == 0 {
		return "", nil
	}
	maxFiles := ResolveTeeMaxFiles()
	if maxFiles <= 0 {
		return "", nil
	}
	slug = BuildTeeSlug([]string{slug})
	if slug == "" || IsSensitivePath(slug+".log") {
		slug = "run"
	}

	cleaned := safeText(origRawBytes)
	if limit := ResolveCaptureBytes(); len(cleaned) > limit && (len(cleaned) > limit+128 || !captureGap.MatchString(cleaned)) {
		cleaned = TrimBytes([]byte(cleaned), limit, true)
	}
	if strings.TrimSpace(cleaned) == "" {
		return "", nil
	}

	now := time.Now()
	seq := teeSeq.Add(1)
	ts := strings.ReplaceAll(now.Format("20060102-150405.000"), ".", "-")
	filename := fmt.Sprintf("%s-%d-%03d-%s.log", ts, os.Getpid(), seq%1000, slug)
	payload := []byte(cleaned)
	anchors := ExtractTeeSignalAnchors(cleaned, 5)

	for _, cand := range CandidateTeeDirs() {
		if !EnsurePrivateDir(cand.Dir, cand.IsTmp) {
			continue
		}
		target := filepath.Join(cand.Dir, filename)
		if err := writePrivateFileAtomic(target, payload); err != nil {
			continue
		}
		pruneTeeDir(cand.Dir, maxFiles)
		return target, anchors
	}
	return "", nil
}

// SaveTeeRawLog archives a bounded, ANSI-stripped, secret-redacted copy of origRawBytes
// into the bounded tee ringbuffer directory and returns its path (or "" if disabled/unwritable).
func SaveTeeRawLog(slug string, origRawBytes []byte) string {
	path, _ := SaveTeeRawLogWithAnchors(slug, origRawBytes)
	return path
}

// TeeFileInfo describes an archived tee log file.
type TeeFileInfo struct {
	Path    string
	Name    string
	Size    int64
	Lines   int
	ModTime time.Time
}

// ListTeeFiles returns archived tee log files sorted newest-first across candidate tee directories.
func ListTeeFiles(limit int) []TeeFileInfo {
	files := teeFileMetadata(limit)
	for i, file := range files {
		// Older archives can include the trim banner in addition to the payload.
		if raw, err := readRegularFile(file.Path, maxTeeArchiveBytes); err == nil {
			files[i].Lines = bytes.Count(raw, []byte{'\n'})
			if len(raw) > 0 && raw[len(raw)-1] != '\n' {
				files[i].Lines++
			}
		}
	}
	return files
}

func teeFileMetadata(limit int) []TeeFileInfo {
	seen := make(map[string]bool)
	var files []TeeFileInfo
	for _, cand := range CandidateTeeDirs() {
		if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
			continue
		}
		entries, err := os.ReadDir(cand.Dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".log") {
				continue
			}
			p := filepath.Join(cand.Dir, ent.Name())
			if seen[p] {
				continue
			}
			seen[p] = true
			info, err := ent.Info()
			if err != nil || !info.Mode().IsRegular() || IsSensitivePath(p) || info.Size() > maxTeeArchiveBytes {
				continue
			}
			files = append(files, TeeFileInfo{
				Path:    p,
				Name:    ent.Name(),
				Size:    info.Size(),
				ModTime: info.ModTime(),
			})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].ModTime.Equal(files[j].ModTime) {
			return files[i].ModTime.After(files[j].ModTime)
		}
		return files[i].Name > files[j].Name
	})
	if limit > 0 && len(files) > limit {
		files = files[:limit]
	}
	return files
}

func resolveTeeTargetFile(spec string) (string, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "latest" {
		files := teeFileMetadata(1)
		if len(files) == 0 {
			return "", errors.New(data.Tr("Keine archivierten Tee-Logs gefunden.", "No archived tee logs found."))
		}
		return files[0].Path, nil
	}
	expanded := ExpandHome(spec)
	if IsSensitivePath(expanded) {
		return "", fmt.Errorf(data.Tr("Zugriff verweigert (sensible Datei): %s", "Access denied (sensitive file): %s"), spec)
	}
	candPath := expanded
	if !strings.ContainsRune(expanded, filepath.Separator) {
		for _, cand := range CandidateTeeDirs() {
			if !isOwnedSafeDir(cand.Dir, cand.IsTmp) {
				continue
			}
			p := filepath.Join(cand.Dir, expanded)
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
				candPath = p
				break
			}
		}
	}
	target, err := filepath.EvalSymlinks(candPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf(data.Tr("Tee-Log nicht gefunden: %s", "Tee log not found: %s"), spec)
	}
	if err != nil {
		return "", err
	}
	if IsSensitivePath(target) {
		return "", fmt.Errorf(data.Tr("Zugriff verweigert (sensible Datei): %s", "Access denied (sensitive file): %s"), spec)
	}
	st, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf(data.Tr("Tee-Log nicht gefunden: %s", "Tee log not found: %s"), spec)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf(data.Tr("Keine reguläre Datei: %s", "Not a regular file: %s"), spec)
	}
	return target, nil
}

type teeSearchOptions struct {
	file, pattern  string
	context, limit int
	ignoreCase     bool
}

func parseTeeSearch(args []string) (teeSearchOptions, bool) {
	ctxLines := 3
	maxMatches := 30
	ignoreCase := false
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-i" || a == "--ignore-case":
			ignoreCase = true
		case (a == "-C" || a == "--context") && i+1 < len(args):
			if v, err := strconv.Atoi(args[i+1]); err == nil {
				if v < 0 {
					v = 0
				} else if v > 20 {
					v = 20
				}
				ctxLines = v
			}
			i++
		case strings.HasPrefix(a, "--context="):
			if v, err := strconv.Atoi(strings.SplitN(a, "=", 2)[1]); err == nil {
				if v < 0 {
					v = 0
				} else if v > 20 {
					v = 20
				}
				ctxLines = v
			}
		case (a == "-m" || a == "--max-matches") && i+1 < len(args):
			if v, err := strconv.Atoi(args[i+1]); err == nil {
				if v < 1 {
					v = 1
				} else if v > 200 {
					v = 200
				}
				maxMatches = v
			}
			i++
		case a == "--":
			pos = append(pos, args[i+1:]...)
			i = len(args)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 || len(pos) > 2 || pos[len(pos)-1] == "" {
		return teeSearchOptions{}, false
	}
	file := "latest"
	if len(pos) == 2 {
		file = pos[0]
	}
	return teeSearchOptions{file, pos[len(pos)-1], ctxLines, maxMatches, ignoreCase}, true
}

// RunTeeCLI handles `ctx tee <list|search>` subcommands locally without any LLM API call.
func RunTeeCLI(rest []string, stdout, stderr io.Writer) int {
	usage := data.Tr(
		"Usage: ctx tee <list [--limit N] | search [-C N] [-i] [-m MAX] [<datei>|latest] <muster>>",
		"Usage: ctx tee <list [--limit N] | search [-C N] [-i] [-m MAX] [<file>|latest] <pattern>>",
	)
	beforeSeparator := rest
	if i := slices.Index(rest, "--"); i >= 0 {
		beforeSeparator = rest[:i]
	}
	if len(rest) == 0 || hasFlag(beforeSeparator, "-h") || hasFlag(beforeSeparator, "--help") {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	sub := rest[0]
	args := rest[1:]
	switch sub {
	case "list", "ls":
		limit := 20
		for i := 0; i < len(args); i++ {
			if (args[i] == "--limit" || args[i] == "-n") && i+1 < len(args) {
				if v, err := strconv.Atoi(args[i+1]); err == nil && v > 0 {
					limit = v
				}
				i++
			}
		}
		files := ListTeeFiles(limit)
		if len(files) == 0 {
			fmt.Fprintln(stdout, data.Tr("Keine archivierten Tee-Logs vorhanden.", "No archived tee logs found."))
			return 0
		}
		fmt.Fprintf(stdout, data.Tr("Archivierte Tee-Logs (%d):\n", "Archived tee logs (%d):\n"), len(files))
		for _, f := range files {
			fmt.Fprintf(stdout, data.Tr("  %s  (%s, %d Zeilen)  %s\n", "  %s  (%s, %d lines)  %s\n"),
				f.ModTime.Format("2006-01-02 15:04:05"),
				formatShortBytes(f.Size),
				f.Lines,
				f.Path,
			)
		}
		return 0

	case "search", "grep":
		opts, ok := parseTeeSearch(args)
		if !ok {
			fmt.Fprintln(stderr, usage)
			return 1
		}
		targetPath, err := resolveTeeTargetFile(opts.file)
		if err != nil {
			fmt.Fprintf(stderr, "[ctx] %v\n", err)
			return 1
		}
		raw, _, err := readFilterFile(targetPath, maxTeeArchiveBytes, true)
		if err != nil {
			fmt.Fprintf(stderr, data.Tr("[ctx] Fehler beim Lesen von %s: %v\n", "[ctx] Error reading %s: %v\n"), targetPath, err)
			return 1
		}
		rePat := opts.pattern
		if opts.ignoreCase {
			rePat = "(?i)" + opts.pattern
		}
		re, reErr := regexp.Compile(rePat)
		if reErr != nil {
			lit := regexp.QuoteMeta(opts.pattern)
			if opts.ignoreCase {
				lit = "(?i)" + lit
			}
			re = regexp.MustCompile(lit)
		}

		lines := splitLinesLikePython(safeText(raw))
		var matched []int
		for idx, ln := range lines {
			if re.MatchString(ln) {
				matched = append(matched, idx)
				if len(matched) >= opts.limit {
					break
				}
			}
		}
		if len(matched) == 0 {
			fmt.Fprintf(stdout, data.Tr("[ctx tee: %s (%d Zeilen) | 0 Treffer für %q]\n", "[ctx tee: %s (%d lines) | 0 matches for %q]\n"), targetPath, len(lines), opts.pattern)
			return 1
		}

		isMatchLine := make([]bool, len(lines))
		type hunk struct {
			start int
			end   int
		}
		var hunks []hunk
		for _, idx := range matched {
			isMatchLine[idx] = true
			s := maxInt(0, idx-opts.context)
			e := minInt(len(lines)-1, idx+opts.context)
			if len(hunks) > 0 && s <= hunks[len(hunks)-1].end+1 {
				if e > hunks[len(hunks)-1].end {
					hunks[len(hunks)-1].end = e
				}
			} else {
				hunks = append(hunks, hunk{start: s, end: e})
			}
		}

		fmt.Fprintf(stdout, data.Tr("[ctx tee: %s (%d Zeilen) | %d Treffer]\n", "[ctx tee: %s (%d lines) | %d matches]\n"), targetPath, len(lines), len(matched))
		for hi, h := range hunks {
			if hi > 0 {
				fmt.Fprintln(stdout, "--")
			}
			for lnIdx := h.start; lnIdx <= h.end; lnIdx++ {
				sep := ":"
				if isMatchLine[lnIdx] {
					sep = ">"
				}
				fmt.Fprintf(stdout, "%d%s %s\n", lnIdx+1, sep, lines[lnIdx])
			}
		}
		return 0

	default:
		fmt.Fprintf(stderr, data.Tr("[ctx] Unbekanntes tee-Unterkommando: %s\n%s\n", "[ctx] Unknown tee subcommand: %s\n%s\n"), sub, usage)
		return 1
	}
}

func pruneTeeDir(dir string, maxFiles int) {
	if maxFiles <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type teeFile struct {
		path    string
		name    string
		modTime time.Time
	}
	var files []teeFile
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !strings.HasSuffix(name, ".log") {
			continue
		}
		info, err := ent.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, teeFile{
			path:    filepath.Join(dir, name),
			name:    name,
			modTime: info.ModTime(),
		})
	}
	if len(files) <= maxFiles {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].modTime.Equal(files[j].modTime) {
			return files[i].modTime.After(files[j].modTime)
		}
		return files[i].name > files[j].name
	})
	for _, f := range files[maxFiles:] {
		_ = os.Remove(f.path)
	}
}

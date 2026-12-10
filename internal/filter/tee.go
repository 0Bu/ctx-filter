package filter

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

var teeSeq atomic.Uint64

// BuildTeeSlug builds a short, filesystem-safe slug from command arguments (up to first 2 tokens).
func BuildTeeSlug(cmdArgs []string) string {
	if len(cmdArgs) == 1 && strings.ContainsAny(cmdArgs[0], " \t") {
		cmdArgs = strings.Fields(cmdArgs[0])
	}
	var parts []string
	for i, arg := range cmdArgs {
		if i >= 2 {
			break
		}
		tok := strings.TrimSpace(arg)
		if tok == "" {
			continue
		}
		if i == 0 {
			tok = filepath.Base(tok)
		}
		parts = append(parts, tok)
	}
	raw := strings.ToLower(strings.Join(parts, "_"))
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

// SaveTeeRawLog archives a tail-trimmed, ANSI-stripped, secret-redacted copy of origRawBytes
// into the bounded tee ringbuffer directory and returns its path (or "" if disabled/unwritable).
func SaveTeeRawLog(slug string, origRawBytes []byte) string {
	if !ResolveTeeEnabled() || len(origRawBytes) == 0 {
		return ""
	}
	maxFiles := ResolveTeeMaxFiles()
	if maxFiles <= 0 {
		return ""
	}
	if strings.TrimSpace(slug) == "" {
		slug = "run"
	}

	cleaned := RedactSecrets(StripANSI(TrimBytes(origRawBytes, DefaultTeeMaxFileBytes, true)))
	if strings.TrimSpace(cleaned) == "" {
		return ""
	}

	now := time.Now()
	seq := teeSeq.Add(1)
	ts := strings.ReplaceAll(now.Format("20060102-150405.000"), ".", "-")
	filename := fmt.Sprintf("%s-%d-%03d-%s.log", ts, os.Getpid(), seq%1000, slug)
	payload := []byte(cleaned)

	for _, cand := range CandidateTeeDirs() {
		if !EnsurePrivateDir(cand.Dir, cand.IsTmp) {
			continue
		}
		target := filepath.Join(cand.Dir, filename)
		tmp := filepath.Join(cand.Dir, fmt.Sprintf("%s.tmp.%d", filename, os.Getpid()))
		if err := os.WriteFile(tmp, payload, 0o600); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		pruneTeeDir(cand.Dir, maxFiles)
		return target
	}
	return ""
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
		if err != nil {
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

package filter

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

func safeText(b []byte) string {
	return RedactSecrets(StripANSI(DecodeUTF8Replace(b)))
}

// Only bypass summarization for complete JSON documents or streams of
// JSON objects. Mixed output (e.g. diagnostic text on stderr) stays a log.
func isJSONStream(b []byte) bool {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '{' && b[0] != '[' {
		return false
	}
	if json.Valid(b) {
		return true
	}
	for l := range bytes.Lines(b) {
		l = bytes.TrimSpace(l)
		if len(l) > 0 && (l[0] != '{' || !json.Valid(l)) {
			return false
		}
	}
	return true
}

type logEvidence struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Count diagnostic lines in the redacted capture locally, independently of
// model answers. Excerpts are bounded. Line numbers refer to the capture.
type logReport struct {
	Mode        string        `json:"mode"`
	ExitCode    int           `json:"exit_code"`
	Filter      string        `json:"filter"`
	Truncated   bool          `json:"truncated"`
	SignalCount int           `json:"signal_count"`
	Evidence    []logEvidence `json:"evidence"`
	RawLogPath  string        `json:"raw_log_path,omitempty"`
	Text        string        `json:"text"`
}

func (r *logReport) capture(b []byte) {
	if r == nil {
		return
	}
	r.captureCleaned(safeText(b), logCaptureTruncated(b))
}

func (r *logReport) captureCleaned(cleaned string, truncated bool) {
	if r == nil {
		return
	}
	const maxEvidence = 40
	r.Truncated = r.Truncated || truncated
	r.SignalCount = 0
	r.Evidence = []logEvidence{}
	var first40 []logEvidence
	var distinct []logEvidence
	seen := make(map[string]bool)
	n := 0
	for line := range strings.Lines(cleaned) {
		n++
		line = strings.TrimSpace(line)
		if !isRealLogSignal(line) {
			continue
		}
		r.SignalCount++
		clipped := TrimBytes([]byte(line), 512, false)
		ev := logEvidence{Line: n, Text: clipped}
		if len(first40) < maxEvidence {
			first40 = append(first40, ev)
		}
		if !seen[clipped] {
			seen[clipped] = true
			distinct = append(distinct, ev)
		}
	}
	if r.SignalCount <= maxEvidence {
		if len(first40) > 0 {
			r.Evidence = first40
		}
		return
	}
	if len(distinct) <= maxEvidence {
		r.Evidence = distinct
		return
	}
	const headKeep = maxEvidence / 2
	const tailKeep = maxEvidence - headKeep
	r.Evidence = append(append(make([]logEvidence, 0, maxEvidence), distinct[:headKeep]...), distinct[len(distinct)-tailKeep:]...)
}

func (r *logReport) write(w io.Writer, filter, content string, exitCode int) int {
	if r == nil {
		io.WriteString(w, content)
		return exitCode
	}
	r.Filter = filter
	r.Text = content
	r.ExitCode = exitCode
	if err := json.NewEncoder(w).Encode(r); err != nil && exitCode == 0 {
		return 1
	}
	return exitCode
}

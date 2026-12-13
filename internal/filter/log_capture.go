package filter

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/0Bu/ctx-filter/v3/internal/data"
)

const maxLogCaptureBytes = 8 << 20

// ResolveCaptureBytes permits larger local text captures without changing the
// binary, diff, source-file or model input limits.
func ResolveCaptureBytes() int {
	n, err := strconv.Atoi(getEnvTrim("CTX_FILTER_CAPTURE_BYTES"))
	if err != nil {
		return MaxCaptureBytes
	}
	return min(max(n, MaxCaptureBytes), maxLogCaptureBytes)
}

var captureGap = regexp.MustCompile(`(?m)^\[\.\.\. [0-9,]+ (?:Bytes in der Mitte gekürzt|bytes trimmed from middle) \.\.\.\]$`)

func logCaptureTruncated(raw []byte) bool {
	return captureGap.Match(raw)
}

// A Bearer prefix can be separated from its value by a newline in the gap.
var orphanBearerValue = regexp.MustCompile(`^\s*[A-Za-z0-9._+/=-]{20,}`)

// joinTextSample joins two disjoint, untrusted byte ranges. Discard partial lines
// before masking so a split token cannot leave a prefix or suffix behind.
// Mask each side separately so an incomplete PEM block cannot swallow the gap.
func joinTextSample(head, tail []byte, size int64) []byte {
	head = head[:bytes.LastIndexByte(head, '\n')+1]
	partial, tail, _ := bytes.Cut(tail, []byte{'\n'})
	omitted := size - int64(len(head)+len(tail))
	start := safeText(head)
	if start != "" && !strings.HasSuffix(start, "\n") {
		start += "\n"
	}
	end := safeText(tail)
	// Only hide an otherwise ordinary leading token if the cut line could
	// have ended in a Bearer prefix, including a partial prefix or whitespace.
	if orphanBearerValue.MatchString(end) {
		prefix := strings.ToLower(strings.TrimSpace(StripANSI(DecodeUTF8Replace(partial))))
		if strings.HasSuffix(prefix, "bearer") || strings.HasSuffix("bearer", prefix) {
			end = orphanBearerValue.ReplaceAllString(end, "[REDACTED]")
		}
	}
	return []byte(start + sampleGap(omitted) + end)
}

func sampleGap(omitted int64) string {
	return data.Trf("[... %s Bytes in der Mitte gekürzt ...]\n", "[... %s bytes trimmed from middle ...]\n", formatCommaInt64(omitted))
}

// trimLogForModel receives already masked text. Keep the beginning, the end,
// and a bounded selection of complete diagnostic lines from the middle.
func trimLogForModel(raw []byte, limit int) string {
	const markerBudget = 64
	if limit < markerBudget {
		return strings.ToValidUTF8(string(raw[:max(0, limit)]), "")
	}
	payload := limit - markerBudget
	signalBudget := 0
	if limit > 256 {
		signalBudget = min(16<<10, limit/8)
		payload -= signalBudget + markerBudget // diagnostic section labels
	}
	left := payload / 4
	right := len(raw) - (payload - left)
	if i := bytes.LastIndexByte(raw[:left], '\n'); i >= 0 {
		left = i + 1
	}
	if i := bytes.IndexByte(raw[right-1:], '\n'); i >= 0 && right+i < len(raw) {
		right += i
	}
	middle := raw[left:right]
	var signals strings.Builder
	for line := range bytes.Lines(middle) {
		if len(line) > signalBudget-signals.Len() || len(line) == 0 || line[len(line)-1] != '\n' {
			continue
		}
		if isRealLogSignal(strings.TrimSpace(string(line))) {
			signals.Write(line)
		}
	}
	gap := "\n" + sampleGap(int64(len(middle)-signals.Len()))
	if signals.Len() > 0 {
		gap += data.Tr("[Ausgewählte Meldungen]\n", "[Selected diagnostics]\n") + signals.String() + data.Tr("[Log-Ende]\n", "[Log tail]\n")
	}
	return strings.ToValidUTF8(string(raw[:left]), "") + gap + strings.ToValidUTF8(string(raw[right:]), "")
}

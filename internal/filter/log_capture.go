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

// A Bearer or Basic auth prefix can be separated from its value by a newline or cut in the gap.
var (
	orphanBearerValue = regexp.MustCompile(`^\s*[A-Za-z0-9._+/=-]{20,}`)
	orphanBasicValue  = regexp.MustCompile(`^\s*[A-Za-z0-9+/=]{8,}`)
)

func isSafeSampleBoundary(b byte) bool {
	switch b {
	case ' ', '\t', ',', ';', '{', '}', '[', ']', '"', '\'', '<', '>':
		return true
	default:
		return false
	}
}

// joinTextSample joins two disjoint, untrusted byte ranges. Discard partial lines
// (or partial boundary tokens when no newline exists) before masking so a split
// token cannot leave a prefix or suffix behind.
// Mask each side separately so an incomplete PEM block cannot swallow the gap.
func joinTextSample(head, tail []byte, size int64) []byte {
	if idx := bytes.LastIndexByte(head, '\n'); idx >= 0 {
		head = head[:idx+1]
	} else if idx := bytes.LastIndexFunc(head, func(r rune) bool { return r < 128 && isSafeSampleBoundary(byte(r)) }); idx >= 0 {
		head = head[:idx+1]
	} else {
		head = nil
	}
	var partial []byte
	if p, rest, ok := bytes.Cut(tail, []byte{'\n'}); ok {
		partial, tail = p, rest
	} else if idx := bytes.IndexFunc(tail, func(r rune) bool { return r < 128 && isSafeSampleBoundary(byte(r)) }); idx >= 0 {
		partial, tail = tail[:idx], tail[idx+1:]
	} else {
		partial, tail = tail, nil
	}
	omitted := max(int64(0), size-int64(len(head)+len(tail)))
	start := safeText(head)
	if start != "" && !strings.HasSuffix(start, "\n") {
		start += "\n"
	}
	end := safeText(tail)
	// Only hide an otherwise ordinary leading token if the cut line could
	// have ended in a Bearer or Basic auth prefix, including a partial prefix or whitespace.
	prefix := strings.ToLower(strings.TrimSpace(StripANSI(DecodeUTF8Replace(partial))))
	if orphanBearerValue.MatchString(end) {
		if strings.HasSuffix(prefix, "bearer") || strings.HasSuffix("bearer", prefix) {
			end = orphanBearerValue.ReplaceAllString(end, "[REDACTED]")
		}
	}
	if orphanBasicValue.MatchString(end) {
		headTail := strings.ToLower(strings.TrimRight(start, " \t\r\n\"'"))
		if strings.HasSuffix(prefix, "basic") ||
			(len(prefix) >= 2 && strings.HasSuffix("basic", prefix)) ||
			(prefix == "" && strings.HasSuffix(headTail, "basic")) {
			end = orphanBasicValue.ReplaceAllString(end, "[REDACTED]")
		}
	}
	return []byte(start + sampleGap(omitted) + end)
}

func sampleGap(omitted int64) string {
	return data.Trf("[... %s Bytes in der Mitte gekürzt ...]\n", "[... %s bytes trimmed from middle ...]\n", formatCommaInt64(omitted))
}

// trimLogForModel receives already masked text. Keep the beginning, the end,
// and a bounded selection of distinct diagnostic lines from the middle.
func trimLogForModel(raw []byte, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(raw) <= limit {
		return DecodeUTF8Replace(raw)
	}
	const markerBudget = 64
	if limit < markerBudget {
		return strings.ToValidUTF8(string(raw[:limit]), "")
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
	seenSignals := make(map[string]bool)
	var keptOrigBytes int64
	for line := range bytes.Lines(middle) {
		if len(line) == 0 || line[len(line)-1] != '\n' {
			continue
		}
		trimmed := strings.TrimSpace(string(line))
		if !isRealLogSignal(trimmed) || seenSignals[trimmed] {
			continue
		}
		remaining := signalBudget - signals.Len()
		if remaining <= 0 {
			break
		}
		entry := line
		if len(entry) > 1024 || len(entry) > remaining {
			capLen := min(1024, remaining)
			if capLen < 16 {
				continue
			}
			clipped := strings.ToValidUTF8(string(entry[:capLen-4]), "")
			entry = []byte(clipped + "...\n")
		}
		seenSignals[trimmed] = true
		signals.Write(entry)
		keptOrigBytes += int64(len(entry))
	}
	gap := "\n" + sampleGap(max(int64(0), int64(len(middle))-keptOrigBytes))
	if signals.Len() > 0 {
		gap += data.Tr("[Ausgewählte Meldungen]\n", "[Selected diagnostics]\n") + signals.String() + data.Tr("[Log-Ende]\n", "[Log tail]\n")
	}
	return strings.ToValidUTF8(string(raw[:left]), "") + gap + strings.ToValidUTF8(string(raw[right:]), "")
}

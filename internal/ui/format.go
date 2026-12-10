package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

func FormatInt(n int64) string {
	neg := n < 0
	var abs uint64
	if neg {
		abs = uint64(-n)
	} else {
		abs = uint64(n)
	}
	s := fmt.Sprintf("%d", abs)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func FormatSignedInt(n int64) string {
	if n >= 0 {
		return "+" + FormatInt(n)
	}
	return FormatInt(n)
}

func FormatCompactTokens(n int64) string {
	abs := n
	if abs < 0 {
		abs = -abs
	}
	sign := ""
	if n < 0 {
		sign = "-"
	}
	switch {
	case abs >= 1_000_000:
		return fmt.Sprintf("%s%.2fM", sign, float64(abs)/1_000_000.0)
	case abs >= 10_000:
		return fmt.Sprintf("%s%.1fk", sign, float64(abs)/1_000.0)
	case abs >= 1_000:
		return fmt.Sprintf("%s%.2fk", sign, float64(abs)/1_000.0)
	default:
		return FormatInt(n)
	}
}

func FormatSignedCompactTokens(n int64) string {
	if n >= 0 {
		return "+" + FormatCompactTokens(n)
	}
	return FormatCompactTokens(n)
}

func FormatUSD(v float64) string {
	if v < 0 {
		return fmt.Sprintf("-$%.4f", math.Abs(v))
	}
	return fmt.Sprintf("$%.4f", v)
}

func FormatSignedUSD(v float64) string {
	if v >= 0 {
		return fmt.Sprintf("+$%.4f", v)
	}
	return fmt.Sprintf("-$%.4f", math.Abs(v))
}

func formatCommaDollars(abs float64) string {
	cents := int64(math.Round(abs * 100.0))
	whole := cents / 100
	frac := cents % 100
	return fmt.Sprintf("$%s.%02d", FormatInt(whole), frac)
}

// FormatUSDAdaptive keeps micro-costs detailed ($0.0273), mid-costs compact ($16.78),
// and large values comma-formatted ($1,465.95) so table columns never truncate.
func FormatUSDAdaptive(v float64) string {
	sign := ""
	abs := v
	if abs < 0 {
		sign = "-"
		abs = -abs
	}
	switch {
	case abs < 1.0:
		return fmt.Sprintf("%s$%.4f", sign, abs)
	case abs < 100.0:
		return fmt.Sprintf("%s$%.2f", sign, abs)
	default:
		return sign + formatCommaDollars(abs)
	}
}

func FormatSignedUSDAdaptive(v float64) string {
	abs := math.Abs(v)
	sign := "+"
	if v < 0 {
		sign = "-"
	}
	switch {
	case abs < 1.0:
		return fmt.Sprintf("%s$%.4f", sign, abs)
	case abs < 100.0:
		return fmt.Sprintf("%s$%.2f", sign, abs)
	default:
		return sign + formatCommaDollars(abs)
	}
}

func FormatDuration(s float64) string {
	return fmt.Sprintf("%.1fs", s)
}

func FormatDurationSmart(s float64) string {
	if s >= 100.0 {
		return fmt.Sprintf("%.0fs", s)
	}
	return fmt.Sprintf("%.1fs", s)
}

func FormatBytesCompact(b int64) string {
	if b < 1024 {
		return fmt.Sprintf("%dB", b)
	}
	kb := float64(b) / 1024.0
	if kb < 1024.0 {
		return fmt.Sprintf("%.1fKB", kb)
	}
	mb := kb / 1024.0
	if mb < 1024.0 {
		return fmt.Sprintf("%.1fMB", mb)
	}
	return fmt.Sprintf("%.1fGB", mb/1024.0)
}

func FormatCallSlug(mode, slug string) string {
	mode = strings.TrimSpace(mode)
	slug = strings.TrimSpace(slug)
	if slug == "" {
		if mode == "" {
			return "—"
		}
		return mode
	}
	if mode == "" || strings.HasPrefix(slug, mode+":") {
		return slug
	}
	return mode + ":" + slug
}

func FormatPct(p float64) string {
	return fmt.Sprintf("%.1f%%", p)
}

func sanitizeSingleLine(s string) string {
	if !strings.ContainsAny(s, "\r\n\t") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return s
}

func Truncate(s string, maxCols int) string {
	s = sanitizeSingleLine(s)
	if maxCols <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	return runewidth.Truncate(s, maxCols, "…")
}

func PadRight(s string, width int) string {
	t := Truncate(s, width)
	w := runewidth.StringWidth(t)
	if w >= width {
		return t
	}
	return t + strings.Repeat(" ", width-w)
}

func PadLeft(s string, width int) string {
	t := Truncate(s, width)
	w := runewidth.StringWidth(t)
	if w >= width {
		return t
	}
	return strings.Repeat(" ", width-w) + t
}

func PadOrTruncateANSI(s string, width int) string {
	s = sanitizeSingleLine(s)
	if width <= 0 {
		return ""
	}
	w := lipgloss.Width(s)
	if w > width {
		s = ansi.Truncate(s, width, "…")
		w = lipgloss.Width(s)
	}
	if w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

func RenderSavingsBar(pct float64, width int, st Styles) string {
	if width <= 0 {
		return ""
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int(math.Round((pct / 100.0) * float64(width)))
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	empty := width - filled
	return st.BarFilled.Render(strings.Repeat("█", filled)) +
		st.BarEmpty.Render(strings.Repeat("░", empty))
}

// RenderPipelineBar renders an htop-style multi-segment bar: Prestrip (cyan) + Cloud/Local saved (green) + Output (muted).
func RenderPipelineBar(raw, prestrip, filtered int64, width int, st Styles) string {
	if width <= 0 {
		return ""
	}
	if raw <= 0 {
		return st.BarOutput.Render(strings.Repeat("░", width))
	}
	if filtered > raw {
		return st.BarErr.Render(strings.Repeat("▓", width))
	}
	pre := prestrip
	if pre < 0 {
		pre = 0
	}
	if pre > raw {
		pre = raw
	}
	filt := filtered
	if filt < 0 {
		filt = 0
	}
	savedTotal := raw - filt
	cloudSaved := savedTotal - pre
	if cloudSaved < 0 {
		cloudSaved = 0
		pre = savedTotal
	}

	preW := int(math.Round((float64(pre) / float64(raw)) * float64(width)))
	cloudW := int(math.Round((float64(cloudSaved) / float64(raw)) * float64(width)))
	if pre > 0 && preW == 0 && width >= 4 {
		preW = 1
	}
	if cloudSaved > 0 && cloudW == 0 && width >= 4 {
		cloudW = 1
	}
	if preW+cloudW > width {
		if preW > width {
			preW = width
			cloudW = 0
		} else {
			cloudW = width - preW
		}
	}
	outW := width - preW - cloudW
	return st.BarPrestrip.Render(strings.Repeat("█", preW)) +
		st.BarCloud.Render(strings.Repeat("█", cloudW)) +
		st.BarOutput.Render(strings.Repeat("░", outW))
}

func RenderRatioBar(val, maxVal float64, width int, filled, empty lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	if maxVal <= 0 || val <= 0 {
		return empty.Render(strings.Repeat("░", width))
	}
	ratio := val / maxVal
	if ratio > 1.0 {
		ratio = 1.0
	}
	n := int(math.Round(ratio * float64(width)))
	if n == 0 && val > 0 {
		n = 1
	}
	if n > width {
		n = width
	}
	return filled.Render(strings.Repeat("█", n)) + empty.Render(strings.Repeat("░", width-n))
}

var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

func RenderSparkline(vals []float64, width int, st lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	if len(vals) == 0 {
		return st.Render(strings.Repeat("─", width))
	}
	series := vals
	if len(series) > width {
		series = series[len(series)-width:]
	}
	minV, maxV := series[0], series[0]
	for _, v := range series {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	var b strings.Builder
	for _, v := range series {
		if maxV <= minV {
			if maxV <= 0 {
				b.WriteRune(sparkBlocks[0])
			} else {
				b.WriteRune(sparkBlocks[3])
			}
			continue
		}
		norm := (v - minV) / (maxV - minV)
		idx := int(math.Round(norm * float64(len(sparkBlocks)-1)))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sparkBlocks) {
			idx = len(sparkBlocks) - 1
		}
		b.WriteRune(sparkBlocks[idx])
	}
	if len(series) < width {
		b.WriteString(strings.Repeat(" ", width-len(series)))
	}
	return st.Render(b.String())
}

func RenderScrollbar(total, page, scroll int, st Styles) []string {
	if page <= 0 {
		return nil
	}
	cols := make([]string, page)
	if total <= page {
		for i := range cols {
			cols[i] = " "
		}
		return cols
	}
	thumbH := maxInt(1, (page*page)/total)
	if thumbH > page {
		thumbH = page
	}
	maxScroll := maxInt(1, total-page)
	thumbTop := (scroll * (page - thumbH)) / maxScroll
	if thumbTop < 0 {
		thumbTop = 0
	}
	if thumbTop+thumbH > page {
		thumbTop = page - thumbH
	}
	thumb := st.ScrollThumb.Render("┃")
	track := st.ScrollTrack.Render("│")
	for i := 0; i < page; i++ {
		if i >= thumbTop && i < thumbTop+thumbH {
			cols[i] = thumb
		} else {
			cols[i] = track
		}
	}
	return cols
}

// RenderTitledBox renders a rounded-border panel with embedded titleLeft/titleRight
// on the top border line and exact dimensions outerW x outerH.
func RenderTitledBox(titleLeft, titleRight string, lines []string, outerW, outerH int, active bool, st Styles) string {
	if outerW < 6 {
		outerW = 6
	}
	if outerH < 2 {
		outerH = 2
	}
	borderStyle := st.PanelBorder
	if active {
		borderStyle = st.PanelBorderActive
	}
	innerBoxW := outerW - 2 // between ╭ and ╮
	contentW := maxInt(1, outerW-4)
	contentH := outerH - 2

	// Top border: ╭─ <left> ─── <right> ─╮
	var topLine string
	leftRaw := sanitizeSingleLine(titleLeft)
	rightRaw := sanitizeSingleLine(titleRight)
	maxTextW := maxInt(2, innerBoxW-2)

	leftPad := 0
	if leftRaw != "" {
		leftPad = 2
	}
	rightPad := 0
	if rightRaw != "" {
		rightPad = 2
	}
	lw := lipgloss.Width(leftRaw) + leftPad
	rw := lipgloss.Width(rightRaw) + rightPad
	if lw+rw+1 > maxTextW {
		// Shrink rightRaw first, then leftRaw before wrapping in spaces so padding survives truncation
		availRight := maxInt(0, maxTextW-lw-1)
		if availRight < 4 || rightRaw == "" {
			rightRaw = ""
			rightPad = 0
			rw = 0
		} else {
			rightRaw = ansi.Truncate(rightRaw, availRight-2, "…")
			rw = lipgloss.Width(rightRaw) + 2
		}
		if lw+rw > maxTextW && leftRaw != "" {
			availLeft := maxInt(1, maxTextW-rw-2)
			leftRaw = ansi.Truncate(leftRaw, availLeft, "…")
			lw = lipgloss.Width(leftRaw) + 2
		}
	}
	leftPart := ""
	if leftRaw != "" {
		leftPart = " " + leftRaw + " "
	}
	rightPart := ""
	if rightRaw != "" {
		rightPart = " " + rightRaw + " "
	}

	fillDash := innerBoxW - 1 - lw - rw
	if rightPart != "" {
		fillDash--
	}
	if fillDash < 0 {
		fillDash = 0
	}
	var topB strings.Builder
	topB.WriteString(borderStyle.Render("╭─"))
	if leftPart != "" {
		topB.WriteString(leftPart)
	}
	if fillDash > 0 {
		topB.WriteString(borderStyle.Render(strings.Repeat("─", fillDash)))
	}
	if rightPart != "" {
		topB.WriteString(rightPart)
		topB.WriteString(borderStyle.Render("─"))
	}
	// Ensure exact innerBoxW width before closing corner so ╮ is never truncated off
	curInnerW := lipgloss.Width(topB.String()) - 1 // minus leading ╭
	if curInnerW > innerBoxW {
		topLine = ansi.Truncate(topB.String(), outerW-1, "") + borderStyle.Render("╮")
	} else {
		if curInnerW < innerBoxW {
			topB.WriteString(borderStyle.Render(strings.Repeat("─", innerBoxW-curInnerW)))
		}
		topB.WriteString(borderStyle.Render("╮"))
		topLine = topB.String()
	}

	rows := make([]string, 0, outerH)
	rows = append(rows, topLine)
	leftV := borderStyle.Render("│")
	rightV := borderStyle.Render("│")
	for i := 0; i < contentH; i++ {
		var line string
		if i < len(lines) {
			line = lines[i]
		}
		rows = append(rows, leftV+" "+PadOrTruncateANSI(line, contentW)+" "+rightV)
	}
	botLine := borderStyle.Render("╰" + strings.Repeat("─", innerBoxW) + "╯")
	rows = append(rows, botLine)
	return strings.Join(rows, "\n")
}

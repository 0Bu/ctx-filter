package ui

import (
	"fmt"
	"math"
	"strings"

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

func FormatDuration(s float64) string {
	return fmt.Sprintf("%.1fs", s)
}

func FormatPct(p float64) string {
	return fmt.Sprintf("%.1f%%", p)
}

func Truncate(s string, maxCols int) string {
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

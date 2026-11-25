package ui

import "github.com/charmbracelet/lipgloss"

// Styles holds adaptive Light/Dark terminal styles without hardcoding a full-screen background.
type Styles struct {
	Title          lipgloss.Style
	Subtitle       lipgloss.Style
	Muted          lipgloss.Style
	Bold           lipgloss.Style
	Accent         lipgloss.Style
	Success        lipgloss.Style
	Warning        lipgloss.Style
	Error          lipgloss.Style
	Cyan           lipgloss.Style
	HeaderBox      lipgloss.Style
	PanelBox       lipgloss.Style
	ModalBox       lipgloss.Style
	BadgeOK        lipgloss.Style
	BadgeWarn      lipgloss.Style
	BadgeErr       lipgloss.Style
	BadgeAccent    lipgloss.Style
	BadgeMuted     lipgloss.Style
	TabActive      lipgloss.Style
	TabInactive    lipgloss.Style
	TableHeader    lipgloss.Style
	RowSelected    lipgloss.Style
	BarFilled      lipgloss.Style
	BarEmpty       lipgloss.Style
	KeyHintKey     lipgloss.Style
	KeyHintDesc    lipgloss.Style
	ToastOK        lipgloss.Style
	ToastErr       lipgloss.Style
	ToastInfo      lipgloss.Style
	Divider        lipgloss.Style
}

func NewStyles() Styles {
	fg := lipgloss.AdaptiveColor{Light: "#1F2328", Dark: "#E2E8F0"}
	muted := lipgloss.AdaptiveColor{Light: "#57606A", Dark: "#94A3B8"}
	border := lipgloss.AdaptiveColor{Light: "#D0D7DE", Dark: "#334155"}
	accent := lipgloss.AdaptiveColor{Light: "#0969DA", Dark: "#38BDF8"}
	cyan := lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#22D3EE"}
	green := lipgloss.AdaptiveColor{Light: "#1A7F37", Dark: "#4ADE80"}
	yellow := lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#FBBF24"}
	red := lipgloss.AdaptiveColor{Light: "#CF222E", Dark: "#F87171"}

	badgeBg := lipgloss.AdaptiveColor{Light: "#EFF3F6", Dark: "#1E293B"}
	selBg := lipgloss.AdaptiveColor{Light: "#DDF4FF", Dark: "#1E3A5F"}
	selFg := lipgloss.AdaptiveColor{Light: "#0A3069", Dark: "#F8FAFC"}
	tabActBg := lipgloss.AdaptiveColor{Light: "#0969DA", Dark: "#0284C7"}
	tabActFg := lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#FFFFFF"}

	return Styles{
		Title:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		Subtitle: lipgloss.NewStyle().Bold(true).Foreground(fg),
		Muted:    lipgloss.NewStyle().Foreground(muted),
		Bold:     lipgloss.NewStyle().Bold(true).Foreground(fg),
		Accent:   lipgloss.NewStyle().Bold(true).Foreground(accent),
		Success:  lipgloss.NewStyle().Foreground(green),
		Warning:  lipgloss.NewStyle().Foreground(yellow),
		Error:    lipgloss.NewStyle().Foreground(red),
		Cyan:     lipgloss.NewStyle().Foreground(cyan),
		HeaderBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			Padding(0, 1),
		PanelBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			Padding(0, 1),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accent).
			Padding(1, 2),
		BadgeOK: lipgloss.NewStyle().
			Foreground(green).
			Background(badgeBg).
			Padding(0, 1).
			Bold(true),
		BadgeWarn: lipgloss.NewStyle().
			Foreground(yellow).
			Background(badgeBg).
			Padding(0, 1).
			Bold(true),
		BadgeErr: lipgloss.NewStyle().
			Foreground(red).
			Background(badgeBg).
			Padding(0, 1).
			Bold(true),
		BadgeAccent: lipgloss.NewStyle().
			Foreground(accent).
			Background(badgeBg).
			Padding(0, 1).
			Bold(true),
		BadgeMuted: lipgloss.NewStyle().
			Foreground(muted).
			Background(badgeBg).
			Padding(0, 1),
		TabActive: lipgloss.NewStyle().
			Foreground(tabActFg).
			Background(tabActBg).
			Bold(true).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(muted).
			Background(badgeBg).
			Padding(0, 1),
		TableHeader: lipgloss.NewStyle().
			Bold(true).
			Foreground(muted),
		RowSelected: lipgloss.NewStyle().
			Foreground(selFg).
			Background(selBg).
			Bold(true),
		BarFilled:   lipgloss.NewStyle().Foreground(green),
		BarEmpty:    lipgloss.NewStyle().Foreground(border),
		KeyHintKey:  lipgloss.NewStyle().Bold(true).Foreground(accent),
		KeyHintDesc: lipgloss.NewStyle().Foreground(muted),
		ToastOK:     lipgloss.NewStyle().Bold(true).Foreground(green),
		ToastErr:    lipgloss.NewStyle().Bold(true).Foreground(red),
		ToastInfo:   lipgloss.NewStyle().Bold(true).Foreground(accent),
		Divider:     lipgloss.NewStyle().Foreground(border),
	}
}

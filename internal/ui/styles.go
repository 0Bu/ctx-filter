package ui

import "github.com/charmbracelet/lipgloss"

// Styles holds adaptive Light/Dark terminal styles without hardcoding a full-screen background.
type Styles struct {
	FgColor     lipgloss.AdaptiveColor
	MutedColor  lipgloss.AdaptiveColor
	BorderColor lipgloss.AdaptiveColor
	AccentColor lipgloss.AdaptiveColor
	CyanColor   lipgloss.AdaptiveColor
	GreenColor  lipgloss.AdaptiveColor
	LocalColor  lipgloss.AdaptiveColor
	YellowColor lipgloss.AdaptiveColor
	RedColor    lipgloss.AdaptiveColor
	BadgeBg     lipgloss.AdaptiveColor
	SelBg       lipgloss.AdaptiveColor
	SelFg       lipgloss.AdaptiveColor
	HeaderBg    lipgloss.AdaptiveColor

	Title             lipgloss.Style
	Subtitle          lipgloss.Style
	Muted             lipgloss.Style
	Bold              lipgloss.Style
	Accent            lipgloss.Style
	Success           lipgloss.Style
	Local             lipgloss.Style
	Warning           lipgloss.Style
	Error             lipgloss.Style
	Cyan              lipgloss.Style
	HeaderBox         lipgloss.Style
	HeaderRule        lipgloss.Style
	PanelBox          lipgloss.Style
	ModalBox          lipgloss.Style
	PanelBorder       lipgloss.Style
	PanelBorderActive lipgloss.Style
	BadgeOK           lipgloss.Style
	BadgeWarn         lipgloss.Style
	BadgeErr          lipgloss.Style
	BadgeAccent       lipgloss.Style
	BadgeMuted        lipgloss.Style
	BadgePause        lipgloss.Style
	ChipActive        lipgloss.Style
	ChipInactive      lipgloss.Style
	TabActive         lipgloss.Style
	TabInactive       lipgloss.Style
	TableHeader       lipgloss.Style
	TableHeaderRow    lipgloss.Style
	RowSelected       lipgloss.Style
	RowSelectedMarker lipgloss.Style
	BarFilled         lipgloss.Style
	BarEmpty          lipgloss.Style
	BarPrestrip       lipgloss.Style
	BarCloud          lipgloss.Style
	BarOutput         lipgloss.Style
	BarWarn           lipgloss.Style
	BarErr            lipgloss.Style
	Sparkline         lipgloss.Style
	ScrollThumb       lipgloss.Style
	ScrollTrack       lipgloss.Style
	KeyHintKey        lipgloss.Style
	KeyHintDesc       lipgloss.Style
	ToastOK           lipgloss.Style
	ToastErr          lipgloss.Style
	ToastInfo         lipgloss.Style
	Divider           lipgloss.Style
}

func NewStyles() Styles {
	fg := lipgloss.AdaptiveColor{Light: "#1F2328", Dark: "#E2E8F0"}
	muted := lipgloss.AdaptiveColor{Light: "#57606A", Dark: "#94A3B8"}
	border := lipgloss.AdaptiveColor{Light: "#D0D7DE", Dark: "#334155"}
	accent := lipgloss.AdaptiveColor{Light: "#0969DA", Dark: "#38BDF8"}
	cyan := lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#22D3EE"}
	green := lipgloss.AdaptiveColor{Light: "#1A7F37", Dark: "#4ADE80"}
	localCol := lipgloss.AdaptiveColor{Light: "#116329", Dark: "#34D399"}
	yellow := lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#FBBF24"}
	red := lipgloss.AdaptiveColor{Light: "#CF222E", Dark: "#F87171"}

	badgeBg := lipgloss.AdaptiveColor{Light: "#EFF3F6", Dark: "#1E293B"}
	headerBg := lipgloss.AdaptiveColor{Light: "#EAEEF2", Dark: "#162032"}
	selBg := lipgloss.AdaptiveColor{Light: "#DDF4FF", Dark: "#1E3A5F"}
	selFg := lipgloss.AdaptiveColor{Light: "#0A3069", Dark: "#F8FAFC"}
	tabActBg := lipgloss.AdaptiveColor{Light: "#0969DA", Dark: "#0284C7"}
	tabActFg := lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#FFFFFF"}

	return Styles{
		FgColor:     fg,
		MutedColor:  muted,
		BorderColor: border,
		AccentColor: accent,
		CyanColor:   cyan,
		GreenColor:  green,
		LocalColor:  localCol,
		YellowColor: yellow,
		RedColor:    red,
		BadgeBg:     badgeBg,
		SelBg:       selBg,
		SelFg:       selFg,
		HeaderBg:    headerBg,

		Title:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		Subtitle: lipgloss.NewStyle().Bold(true).Foreground(fg),
		Muted:    lipgloss.NewStyle().Foreground(muted),
		Bold:     lipgloss.NewStyle().Bold(true).Foreground(fg),
		Accent:   lipgloss.NewStyle().Bold(true).Foreground(accent),
		Success:  lipgloss.NewStyle().Foreground(green),
		Local:    lipgloss.NewStyle().Foreground(localCol),
		Warning:  lipgloss.NewStyle().Foreground(yellow),
		Error:    lipgloss.NewStyle().Foreground(red),
		Cyan:     lipgloss.NewStyle().Foreground(cyan),
		HeaderBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			Padding(0, 1),
		HeaderRule: lipgloss.NewStyle().Foreground(border),
		PanelBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			Padding(0, 1),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accent).
			Padding(1, 2),
		PanelBorder:       lipgloss.NewStyle().Foreground(border),
		PanelBorderActive: lipgloss.NewStyle().Foreground(accent),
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
		BadgePause: lipgloss.NewStyle().
			Foreground(yellow).
			Background(badgeBg).
			Padding(0, 1).
			Bold(true),
		ChipActive: lipgloss.NewStyle().
			Foreground(accent).
			Background(badgeBg).
			Bold(true).
			Padding(0, 1),
		ChipInactive: lipgloss.NewStyle().
			Foreground(muted),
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
		TableHeaderRow: lipgloss.NewStyle().
			Bold(true).
			Foreground(fg).
			Background(headerBg),
		RowSelected: lipgloss.NewStyle().
			Foreground(selFg).
			Background(selBg).
			Bold(true),
		RowSelectedMarker: lipgloss.NewStyle().
			Foreground(accent).
			Background(selBg).
			Bold(true),
		BarFilled:   lipgloss.NewStyle().Foreground(green),
		BarEmpty:    lipgloss.NewStyle().Foreground(border),
		BarPrestrip: lipgloss.NewStyle().Foreground(cyan),
		BarCloud:    lipgloss.NewStyle().Foreground(green),
		BarOutput:   lipgloss.NewStyle().Foreground(border),
		BarWarn:     lipgloss.NewStyle().Foreground(yellow),
		BarErr:      lipgloss.NewStyle().Foreground(red),
		Sparkline:   lipgloss.NewStyle().Foreground(cyan),
		ScrollThumb: lipgloss.NewStyle().Foreground(accent),
		ScrollTrack: lipgloss.NewStyle().Foreground(border),
		KeyHintKey:  lipgloss.NewStyle().Bold(true).Foreground(accent),
		KeyHintDesc: lipgloss.NewStyle().Foreground(muted),
		ToastOK:     lipgloss.NewStyle().Bold(true).Foreground(green),
		ToastErr:    lipgloss.NewStyle().Bold(true).Foreground(red),
		ToastInfo:   lipgloss.NewStyle().Bold(true).Foreground(accent),
		Divider:     lipgloss.NewStyle().Foreground(border),
	}
}

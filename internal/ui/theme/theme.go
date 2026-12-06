// Package theme implements terminal-adaptive styling using ANSI 16 palette
// tokens and live dark/light background detection.
package theme

import (
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/rig/internal/config"
)

// Icons holds the resolved glyph set for UI chrome and status badges.
type Icons struct {
	Cursor     string
	Rail       string
	Prompt     string
	Selected   string
	Unselect   string
	Installed  string
	Update     string
	Protected  string
	Orphan     string
	Bullet     string
	Check      string
	Cross      string
	ScrollBar  string
	ScrollBack string
}

// ResolveIcons picks a safe glyph set based on config, NO_COLOR, and $TERM.
func ResolveIcons(mode config.IconMode) Icons {
	switch mode {
	case config.IconAscii:
		return asciiIcons()
	case config.IconNerd:
		return nerdIcons()
	case config.IconUnicode:
		return unicodeIcons()
	default:
		term := strings.ToLower(os.Getenv("TERM"))
		if term == "dumb" || term == "linux" {
			return asciiIcons()
		}
		return unicodeIcons()
	}
}

func unicodeIcons() Icons {
	return Icons{
		Cursor:     "▸",
		Rail:       "▸",
		Prompt:     "❯",
		Selected:   "✓",
		Unselect:   "·",
		Installed:  "●",
		Update:     "↑",
		Protected:  "⛨",
		Orphan:     "◇",
		Bullet:     "•",
		Check:      "✓",
		Cross:      "✗",
		ScrollBar:  "┃",
		ScrollBack: "│",
	}
}

func nerdIcons() Icons {
	return Icons{
		Cursor:     "▸",
		Rail:       "▸",
		Prompt:     "❯",
		Selected:   "✔",
		Unselect:   "·",
		Installed:  "󰄬",
		Update:     "󰚰",
		Protected:  "󰌾",
		Orphan:     "󰃢",
		Bullet:     "•",
		Check:      "✔",
		Cross:      "✗",
		ScrollBar:  "┃",
		ScrollBack: "│",
	}
}

func asciiIcons() Icons {
	return Icons{
		Cursor:     ">",
		Rail:       ">",
		Prompt:     ">",
		Selected:   "[x]",
		Unselect:   "[ ]",
		Installed:  "*",
		Update:     "^",
		Protected:  "!",
		Orphan:     "~",
		Bullet:     "-",
		Check:      "OK",
		Cross:      "ERR",
		ScrollBar:  "#",
		ScrollBack: "|",
	}
}

// Theme defines all semantic Lip Gloss styles derived from the active terminal
// ANSI 16 palette so the TUI matches the user's terminal theme automatically.
// Readable text labels avoid Faint(true) so text remains legible on translucent terminals.
type Theme struct {
	IsDark bool
	Mono   bool
	Icons  Icons

	AccentColor color.Color
	BorderColor color.Color
	MutedColor  color.Color

	Title           lipgloss.Style
	Subtitle        lipgloss.Style
	Muted           lipgloss.Style
	Rule            lipgloss.Style
	TabActive       lipgloss.Style
	TabInactive     lipgloss.Style
	TabPillActive   lipgloss.Style
	TabPillInactive lipgloss.Style
	FilterActive    lipgloss.Style
	FilterInactive  lipgloss.Style
	PaneBorder      lipgloss.Style
	PaneActive      lipgloss.Style
	RowCursor       lipgloss.Style
	RowActiveName   lipgloss.Style
	RowActiveRow    lipgloss.Style
	RowRail         lipgloss.Style
	RowNormal       lipgloss.Style
	RowDim          lipgloss.Style
	TableHeader     lipgloss.Style
	BadgeInstall    lipgloss.Style
	BadgeRemove     lipgloss.Style
	BadgeUpdate     lipgloss.Style
	BadgeRepo       lipgloss.Style
	BadgeWarn       lipgloss.Style
	BadgeDanger     lipgloss.Style
	BadgeInfo       lipgloss.Style
	ModalBox        lipgloss.Style
	QueueBar        lipgloss.Style
	FooterHint      lipgloss.Style
	KeyName         lipgloss.Style
	Keycap          lipgloss.Style
	ScrollThumb     lipgloss.Style
	ScrollTrack     lipgloss.Style
	DiffAdd         lipgloss.Style
	DiffDel         lipgloss.Style
	DiffMeta        lipgloss.Style
}

// New constructs a Theme adapting to terminal light/dark background and mode.
func New(mode config.ThemeMode, iconMode config.IconMode, isDark bool) Theme {
	icons := ResolveIcons(iconMode)
	mono := mode == config.ThemeMono || os.Getenv("NO_COLOR") != ""

	if mono {
		return newMonoTheme(isDark, icons)
	}

	ld := lipgloss.LightDark(isDark)
	accent := color.Color(lipgloss.Blue)
	secondary := color.Color(lipgloss.Cyan)
	mutedCol := color.Color(lipgloss.BrightBlack)
	subtleText := ld(lipgloss.Black, lipgloss.White)
	borderCol := ld(lipgloss.Black, lipgloss.BrightBlack)
	textDefault := lipgloss.NoColor{}
	if mode == config.ThemeHighContrast {
		// On light terminals BrightCyan+BrightWhite pills are unreadable; use Blue/BrightWhite
		// on light backgrounds and BrightCyan/Black on dark backgrounds.
		accent = ld(lipgloss.Blue, lipgloss.BrightCyan)
		secondary = ld(lipgloss.Blue, lipgloss.BrightCyan)
		mutedCol = ld(lipgloss.Black, lipgloss.White)
		subtleText = textDefault
		borderCol = ld(lipgloss.Black, lipgloss.White)
	}

	cGreen := color.Color(lipgloss.Green)
	cRed := color.Color(lipgloss.Red)
	cYellow := color.Color(lipgloss.Yellow)
	cMagenta := color.Color(lipgloss.Magenta)
	pillFg := ld(lipgloss.BrightWhite, lipgloss.Black)

	return Theme{
		IsDark:      isDark,
		Mono:        false,
		Icons:       icons,
		AccentColor: accent,
		BorderColor: borderCol,
		MutedColor:  mutedCol,

		Title:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		Subtitle: lipgloss.NewStyle().Foreground(subtleText),
		Muted:    lipgloss.NewStyle().Foreground(mutedCol),
		Rule:     lipgloss.NewStyle().Foreground(borderCol).Faint(true),

		TabActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(accent).
			Underline(true).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(mutedCol).
			Padding(0, 1),

		TabPillActive: lipgloss.NewStyle().
			Bold(true).
			Background(accent).
			Foreground(pillFg).
			Padding(0, 1),
		TabPillInactive: lipgloss.NewStyle().
			Foreground(mutedCol).
			Padding(0, 1),

		FilterActive: lipgloss.NewStyle().
			Bold(true).
			Background(secondary).
			Foreground(pillFg).
			Padding(0, 1),
		FilterInactive: lipgloss.NewStyle().
			Foreground(mutedCol).
			Padding(0, 1),

		PaneBorder: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(borderCol).
			Padding(0, 1),
		PaneActive: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accent).
			Padding(0, 1),

		RowCursor: lipgloss.NewStyle().
			Bold(true).
			Reverse(true),
		RowActiveName: lipgloss.NewStyle().
			Bold(true).
			Foreground(accent),
		RowActiveRow: lipgloss.NewStyle().
			Bold(true).
			Background(accent).
			Foreground(pillFg),
		RowRail: lipgloss.NewStyle().
			Bold(true).
			Foreground(accent),
		RowNormal: lipgloss.NewStyle().
			Foreground(textDefault),
		RowDim: lipgloss.NewStyle().
			Foreground(mutedCol),
		TableHeader: lipgloss.NewStyle().
			Bold(true).
			Foreground(mutedCol),

		BadgeInstall: lipgloss.NewStyle().Bold(true).Foreground(cGreen),
		BadgeRemove:  lipgloss.NewStyle().Bold(true).Foreground(cRed),
		BadgeUpdate:  lipgloss.NewStyle().Bold(true).Foreground(cYellow),
		BadgeRepo:    lipgloss.NewStyle().Foreground(cMagenta),
		BadgeWarn:    lipgloss.NewStyle().Bold(true).Foreground(cYellow),
		BadgeDanger:  lipgloss.NewStyle().Bold(true).Foreground(cRed),
		BadgeInfo:    lipgloss.NewStyle().Foreground(secondary),

		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accent).
			Padding(1, 2),

		QueueBar: lipgloss.NewStyle().
			Bold(true).
			Foreground(secondary),
		FooterHint: lipgloss.NewStyle().
			Foreground(mutedCol),
		KeyName: lipgloss.NewStyle().
			Bold(true).
			Foreground(accent),
		Keycap: lipgloss.NewStyle().
			Bold(true).
			Foreground(accent),

		ScrollThumb: lipgloss.NewStyle().Foreground(accent),
		ScrollTrack: lipgloss.NewStyle().Foreground(borderCol).Faint(true),

		DiffAdd:  lipgloss.NewStyle().Foreground(cGreen),
		DiffDel:  lipgloss.NewStyle().Foreground(cRed),
		DiffMeta: lipgloss.NewStyle().Foreground(secondary).Bold(true),
	}
}

func newMonoTheme(isDark bool, icons Icons) Theme {
	plain := lipgloss.NewStyle()
	noCol := lipgloss.NoColor{}
	return Theme{
		IsDark:          isDark,
		Mono:            true,
		Icons:           icons,
		AccentColor:     noCol,
		BorderColor:     noCol,
		MutedColor:      noCol,
		Title:           plain.Bold(true),
		Subtitle:        plain,
		Muted:           plain.Faint(true),
		Rule:            plain.Faint(true),
		TabActive:       plain.Bold(true).Underline(true).Padding(0, 1),
		TabInactive:     plain.Faint(true).Padding(0, 1),
		TabPillActive:   plain.Bold(true).Reverse(true).Padding(0, 1),
		TabPillInactive: plain.Faint(true).Padding(0, 1),
		FilterActive:    plain.Bold(true).Reverse(true).Padding(0, 1),
		FilterInactive:  plain.Faint(true).Padding(0, 1),
		PaneBorder:      plain.Border(lipgloss.RoundedBorder()).Padding(0, 1),
		PaneActive:      plain.Border(lipgloss.RoundedBorder()).Padding(0, 1),
		RowCursor:       plain.Bold(true).Reverse(true),
		RowActiveName:   plain.Bold(true).Underline(true),
		RowActiveRow:    plain.Bold(true).Reverse(true),
		RowRail:         plain.Bold(true),
		RowNormal:       plain,
		RowDim:          plain.Faint(true),
		TableHeader:     plain.Bold(true).Faint(true),
		BadgeInstall:    plain.Bold(true),
		BadgeRemove:     plain.Bold(true),
		BadgeUpdate:     plain.Bold(true),
		BadgeRepo:       plain,
		BadgeWarn:       plain.Bold(true),
		BadgeDanger:     plain.Bold(true),
		BadgeInfo:       plain,
		ModalBox:        plain.Border(lipgloss.RoundedBorder()).Padding(1, 2),
		QueueBar:        plain.Bold(true),
		FooterHint:      plain.Faint(true),
		KeyName:         plain.Bold(true),
		Keycap:          plain.Bold(true),
		ScrollThumb:     plain.Bold(true),
		ScrollTrack:     plain.Faint(true),
		DiffAdd:         plain,
		DiffDel:         plain,
		DiffMeta:        plain.Bold(true),
	}
}

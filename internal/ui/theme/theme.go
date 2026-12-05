// Package theme implements terminal-adaptive styling using ANSI 16 palette
// tokens and live dark/light background detection.
package theme

import (
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/pkgmgr/internal/config"
)

// Icons holds the resolved glyph set for UI chrome and status badges.
type Icons struct {
	Cursor    string
	Selected  string
	Unselect  string
	Installed string
	Update    string
	Protected string
	Orphan    string
	Bullet    string
	Check     string
	Cross     string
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
		if term == "" || term == "dumb" || term == "linux" {
			return asciiIcons()
		}
		return unicodeIcons()
	}
}

func unicodeIcons() Icons {
	return Icons{
		Cursor:    "▶",
		Selected:  "✓",
		Unselect:  "·",
		Installed: "●",
		Update:    "↑",
		Protected: "⛨",
		Orphan:    "◇",
		Bullet:    "•",
		Check:     "✓",
		Cross:     "✗",
	}
}

func nerdIcons() Icons {
	return Icons{
		Cursor:    "▶",
		Selected:  "✔",
		Unselect:  "·",
		Installed: "󰄬",
		Update:    "󰚰",
		Protected: "󰌾",
		Orphan:    "󰃢",
		Bullet:    "•",
		Check:     "✔",
		Cross:     "✗",
	}
}

func asciiIcons() Icons {
	return Icons{
		Cursor:    ">",
		Selected:  "[x]",
		Unselect:  "[ ]",
		Installed: "*",
		Update:    "^",
		Protected: "[!]",
		Orphan:    "~",
		Bullet:    "-",
		Check:     "OK",
		Cross:     "ERR",
	}
}

// Theme defines all semantic Lip Gloss styles derived from the active terminal
// ANSI 16 palette so the TUI matches the user's terminal theme automatically.
type Theme struct {
	IsDark   bool
	Mono     bool
	Icons    Icons

	Title       lipgloss.Style
	Subtitle    lipgloss.Style
	Muted       lipgloss.Style
	TabActive   lipgloss.Style
	TabInactive lipgloss.Style
	FilterActive   lipgloss.Style
	FilterInactive lipgloss.Style
	PaneBorder     lipgloss.Style
	PaneActive     lipgloss.Style
	RowCursor      lipgloss.Style
	RowNormal      lipgloss.Style
	RowDim         lipgloss.Style
	BadgeInstall   lipgloss.Style
	BadgeRemove    lipgloss.Style
	BadgeUpdate    lipgloss.Style
	BadgeRepo      lipgloss.Style
	BadgeWarn      lipgloss.Style
	BadgeDanger    lipgloss.Style
	BadgeInfo      lipgloss.Style
	ModalBox       lipgloss.Style
	QueueBar       lipgloss.Style
	FooterHint     lipgloss.Style
	KeyName        lipgloss.Style
	DiffAdd        lipgloss.Style
	DiffDel        lipgloss.Style
	DiffMeta       lipgloss.Style
}

// New constructs a Theme adapting to terminal light/dark background and mode.
func New(mode config.ThemeMode, iconMode config.IconMode, isDark bool) Theme {
	icons := ResolveIcons(iconMode)
	mono := mode == config.ThemeMono || os.Getenv("NO_COLOR") != ""

	if mono {
		return newMonoTheme(isDark, icons)
	}

	ld := lipgloss.LightDark(isDark)
	accent := lipgloss.Blue
	if mode == config.ThemeHighContrast {
		accent = lipgloss.BrightCyan
	}
	secondary := lipgloss.Cyan
	mutedCol := ld(lipgloss.Black, lipgloss.BrightBlack)
	borderCol := ld(lipgloss.Black, lipgloss.BrightBlack)
	textDefault := lipgloss.NoColor{}

	cGreen := color.Color(lipgloss.Green)
	cRed := color.Color(lipgloss.Red)
	cYellow := color.Color(lipgloss.Yellow)
	cMagenta := color.Color(lipgloss.Magenta)

	return Theme{
		IsDark: isDark,
		Mono:   false,
		Icons:  icons,

		Title:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		Subtitle: lipgloss.NewStyle().Foreground(mutedCol),
		Muted:    lipgloss.NewStyle().Foreground(mutedCol).Faint(true),

		TabActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(accent).
			Underline(true).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(mutedCol).
			Padding(0, 1),

		FilterActive: lipgloss.NewStyle().
			Bold(true).
			Reverse(true).
			Foreground(accent).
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
		RowNormal: lipgloss.NewStyle().
			Foreground(textDefault),
		RowDim: lipgloss.NewStyle().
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

		DiffAdd:  lipgloss.NewStyle().Foreground(cGreen),
		DiffDel:  lipgloss.NewStyle().Foreground(cRed),
		DiffMeta: lipgloss.NewStyle().Foreground(secondary).Bold(true),
	}
}

func newMonoTheme(isDark bool, icons Icons) Theme {
	plain := lipgloss.NewStyle()
	return Theme{
		IsDark:         isDark,
		Mono:           true,
		Icons:          icons,
		Title:          plain.Bold(true),
		Subtitle:       plain.Faint(true),
		Muted:          plain.Faint(true),
		TabActive:      plain.Bold(true).Underline(true).Padding(0, 1),
		TabInactive:    plain.Faint(true).Padding(0, 1),
		FilterActive:   plain.Bold(true).Reverse(true).Padding(0, 1),
		FilterInactive: plain.Faint(true).Padding(0, 1),
		PaneBorder:     plain.Border(lipgloss.RoundedBorder()).Padding(0, 1),
		PaneActive:     plain.Border(lipgloss.RoundedBorder()).Padding(0, 1),
		RowCursor:      plain.Bold(true).Reverse(true),
		RowNormal:      plain,
		RowDim:         plain.Faint(true),
		BadgeInstall:   plain.Bold(true),
		BadgeRemove:    plain.Bold(true),
		BadgeUpdate:    plain.Bold(true),
		BadgeRepo:      plain,
		BadgeWarn:      plain.Bold(true),
		BadgeDanger:    plain.Bold(true),
		BadgeInfo:      plain,
		ModalBox:       plain.Border(lipgloss.RoundedBorder()).Padding(1, 2),
		QueueBar:       plain.Bold(true),
		FooterHint:     plain.Faint(true),
		KeyName:        plain.Bold(true),
		DiffAdd:        plain,
		DiffDel:        plain,
		DiffMeta:       plain.Bold(true),
	}
}

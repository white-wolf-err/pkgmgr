package components

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/netstatus"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

// HeaderTerminalColors carries runtime terminal palette/profile values discovered by Bubble Tea.
// Zero hardcoded hex colors are used; unset fields inherit ANSI-16 theme colors directly.
type HeaderTerminalColors struct {
	TrueColor bool
	HasBg     bool
	Bg        color.Color
	Green     color.Color
	Yellow    color.Color
	Red       color.Color
	Accent    color.Color
}

func composeHeaderWithNetwork(
	th theme.Theme,
	width int,
	leftContent string,
	rightStr string,
	tabRow string,
	hasRow1 bool,
	snap netstatus.Snapshot,
	termColors HeaderTerminalColors,
) string {
	renderPlain := func() string {
		if !hasRow1 {
			return joinSpaceBetween(leftContent, rightStr, width)
		}
		return joinSpaceBetween(leftContent, rightStr, width) + "\n" + ansi.Truncate(tabRow, width, "…")
	}

	if !snap.Enabled {
		return renderPlain()
	}

	lw := lipgloss.Width(leftContent)
	rw := lipgloss.Width(rightStr)
	free := width - lw - rw

	// Collapse to dot-only when Row 0 cannot fit the 30-cell widget + margins without colliding
	// with left content/tabs or right badges.
	if free < netstatus.WidgetWidth+4 {
		if free < 3 {
			return renderPlain()
		}
		gapRight := 2
		if free < 4 {
			gapRight = 1
		}
		gapLeft := free - 1 - gapRight
		dot := renderNetworkDot(th, snap, termColors)
		topLine := leftContent + strings.Repeat(" ", gapLeft) + dot + strings.Repeat(" ", gapRight) + rightStr
		if !hasRow1 {
			return topLine
		}
		return topLine + "\n" + ansi.Truncate(tabRow, width, "…")
	}

	gapRight := 2
	x0 := width - rw - gapRight - netstatus.WidgetWidth
	gapLeft := x0 - lw

	// Clamp whole-widget glitch offset so neighbors (`leftContent` and `[modern]`) never shift.
	shift := snap.GlitchShift
	if gapLeft+shift < 1 {
		shift = 0
	}
	if gapRight-shift < 1 {
		shift = 0
	}
	leftPad := gapLeft + shift
	rightPad := gapRight - shift
	widgetStartCol := lw + leftPad

	tw := lipgloss.Width(tabRow)
	textStartCol := widgetStartCol + 2
	// Row 1 is available for slot-reel staging only when tabs sit cleanly to the left of the widget column.
	canUseRow1 := hasRow1 && (x0-1 >= tw+2) && (x0+netstatus.WidgetWidth <= width)

	row0Text, row0Tone := selectRow0Frame(snap, canUseRow1)
	widgetRow0 := renderNetworkDot(th, snap, termColors) + " " + renderNetworkText(th, row0Text, row0Tone, snap, termColors)
	topLine := leftContent + strings.Repeat(" ", leftPad) + widgetRow0 + strings.Repeat(" ", rightPad) + rightStr

	if !hasRow1 {
		return topLine
	}

	tabLine := ansi.Truncate(tabRow, width, "…")
	if canUseRow1 && snap.RollPhase == netstatus.RollStageOut && snap.Row1Text != "" && textStartCol >= tw+1 && textStartCol+netstatus.TextWidth <= width {
		row1Styled := renderNetworkText(th, snap.Row1Text, snap.Row1Tone, snap, termColors)
		tabLine = tabRow + strings.Repeat(" ", textStartCol-tw) + row1Styled
	}
	return topLine + "\n" + tabLine
}

func selectRow0Frame(snap netstatus.Snapshot, canUseRow1 bool) (string, netstatus.TextTone) {
	if !snap.Animated {
		return snap.Row0Text, snap.Row0Tone
	}
	switch snap.RollPhase {
	case netstatus.RollStageOut:
		return snap.Row0Text, netstatus.ToneDim
	case netstatus.RollSettle:
		if canUseRow1 {
			// Two-row roll: Frame 2 already promotes new text on row 0 in normal color.
			return snap.Row0Text, netstatus.ToneSecondary
		}
		// Single-row fallback: Frame 2 fades new text in dimmed before settling.
		return snap.Row0Text, netstatus.ToneDim
	default:
		return snap.Row0Text, snap.Row0Tone
	}
}

func renderNetworkDot(th theme.Theme, snap netstatus.Snapshot, tc HeaderTerminalColors) string {
	glyph := th.Icons.Installed
	if glyph == "" {
		glyph = "●"
	}

	if th.Mono {
		st := lipgloss.NewStyle()
		if snap.GlitchDim {
			st = st.Faint(true)
		}
		return st.Render(glyph)
	}

	fg := baseDotColor(th, snap.State, tc)
	isGlitch := snap.Animated && snap.GlitchColor != netstatus.GlitchColorNone
	if isGlitch {
		fg = glitchFgColor(th, snap.GlitchColor, tc)
	} else if snap.Animated && tc.TrueColor && snap.PulsePercent > 0 {
		bg := headerBgColor(th, tc)
		fg = blendTowardBg(fg, bg, snap.PulsePercent)
	}

	st := lipgloss.NewStyle().Foreground(fg)
	if snap.GlitchDim {
		st = st.Faint(true)
	}
	return st.Render(glyph)
}

func renderNetworkText(th theme.Theme, text string, tone netstatus.TextTone, snap netstatus.Snapshot, tc HeaderTerminalColors) string {
	if text == "" {
		return ""
	}
	if th.Mono {
		st := lipgloss.NewStyle()
		if tone == netstatus.TonePrimary {
			st = st.Bold(true)
		} else if tone == netstatus.ToneDim || snap.GlitchDim {
			st = st.Faint(true)
		}
		return st.Render(text)
	}

	if snap.Animated && snap.GlitchColor != netstatus.GlitchColorNone {
		fg := glitchFgColor(th, snap.GlitchColor, tc)
		st := lipgloss.NewStyle().Foreground(fg)
		if snap.GlitchDim {
			st = st.Faint(true)
		}
		return st.Render(text)
	}

	switch tone {
	case netstatus.TonePrimary:
		return th.RowNormal.Render(text)
	case netstatus.ToneDim:
		return th.Subtitle.Faint(true).Render(text)
	default:
		return th.Subtitle.Render(text)
	}
}

func baseDotColor(th theme.Theme, state netstatus.State, tc HeaderTerminalColors) color.Color {
	preferTrue := tc.TrueColor
	switch state {
	case netstatus.StateOnline:
		if preferTrue && tc.Green != nil {
			return tc.Green
		}
		return th.BadgeInstall.GetForeground()
	case netstatus.StateOffline:
		if preferTrue && tc.Red != nil {
			return tc.Red
		}
		return th.BadgeDanger.GetForeground()
	default: // StateChecking, StateDegraded
		if preferTrue && tc.Yellow != nil {
			return tc.Yellow
		}
		return th.BadgeUpdate.GetForeground()
	}
}

func glitchFgColor(th theme.Theme, gc netstatus.GlitchColor, tc HeaderTerminalColors) color.Color {
	switch gc {
	case netstatus.GlitchColorDanger:
		if tc.TrueColor && tc.Red != nil {
			return tc.Red
		}
		return th.BadgeDanger.GetForeground()
	case netstatus.GlitchColorAccent:
		if tc.TrueColor && tc.Accent != nil {
			return tc.Accent
		}
		if fg := th.BadgeInfo.GetForeground(); fg != nil {
			return fg
		}
		return th.AccentColor
	default:
		return th.Subtitle.GetForeground()
	}
}

func headerBgColor(th theme.Theme, tc HeaderTerminalColors) color.Color {
	if tc.HasBg && tc.Bg != nil {
		return tc.Bg
	}
	return lipgloss.LightDark(th.IsDark)(lipgloss.BrightWhite, lipgloss.Black)
}

func blendTowardBg(fg, bg color.Color, pct int) color.Color {
	if fg == nil || bg == nil || pct <= 0 {
		return fg
	}
	if pct >= 100 {
		return bg
	}
	ramp := lipgloss.Blend1D(101, fg, bg)
	if len(ramp) == 101 {
		return ramp[pct]
	}
	return fg
}

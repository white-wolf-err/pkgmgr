package components

import (
	"image/color"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/netstatus"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

func testNetSnap(text string, state netstatus.State) netstatus.Snapshot {
	padded := text + strings.Repeat(" ", max(0, netstatus.TextWidth-len(text)))
	return netstatus.Snapshot{
		Enabled:  true,
		Animated: true,
		Style:    config.NetworkStyleReel,
		State:    state,
		Row0Text: padded,
		Row0Tone: netstatus.ToneSecondary,
	}
}

func visualCol(plain, substr string) int {
	idx := strings.Index(plain, substr)
	if idx < 0 {
		return -1
	}
	return lipgloss.Width(plain[:idx])
}

func TestRenderHeaderNetworkAlignmentAndSpacing(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	snap := testNetSnap("NET ONLINE", netstatus.StateOnline)

	for _, shift := range []int{0, -1, 1} {
		s := snap
		s.GlitchShift = shift
		if shift != 0 {
			s.GlitchColor = netstatus.GlitchColorAccent
			s.GlitchDim = true
		}
		out := RenderHeader(th, 140, HeaderState{
			DistroLabel: "Omarchy",
			Variant:     config.VariantModern,
			ActiveTab:   TabInstall,
			Network:     s,
			TotalShown:  149241,
		})
		lines := strings.Split(out, "\n")
		if len(lines) != 2 {
			t.Fatalf("expected 2 header lines, got %d:\n%s", len(lines), out)
		}
		plain0 := ansi.Strip(lines[0])
		if gotW := lipgloss.Width(plain0); gotW != 140 {
			t.Fatalf("row0 width = %d, want 140 (shift=%d): %q", gotW, shift, plain0)
		}
		modernCol := visualCol(plain0, "[modern]")
		dotCol := visualCol(plain0, "● NET ONLINE")
		if modernCol <= 0 || dotCol <= 0 {
			t.Fatalf("missing badge or widget in row0: %q", plain0)
		}
		gapToModern := modernCol - (dotCol + netstatus.WidgetWidth)
		wantGap := 2 - shift
		if gapToModern != wantGap {
			t.Fatalf("shift=%d: gap before [modern] = %d, want %d\nline: %q", shift, gapToModern, wantGap, plain0)
		}
	}
}

func TestRenderHeaderVerticalRollRow1AndFallback(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	snap := testNetSnap("NET ONLINE", netstatus.StateOnline)
	snap.RollPhase = netstatus.RollStageOut
	snap.Row0Tone = netstatus.ToneDim
	snap.Row1Text = "LATENCY 18MS                "
	snap.Row1Tone = netstatus.ToneDim

	// Wide header (150 cols): Row 1 must show dimmed staging text aligned under Row 0 text!
	wide := RenderHeader(th, 150, HeaderState{
		DistroLabel: "Omarchy",
		Variant:     config.VariantModern,
		ActiveTab:   TabInstall,
		Network:     snap,
		TotalShown:  149241,
	})
	wideLines := strings.Split(ansi.Strip(wide), "\n")
	if len(wideLines) != 2 {
		t.Fatalf("wide roll line count = %d", len(wideLines))
	}
	col0 := visualCol(wideLines[0], "NET ONLINE")
	col1 := visualCol(wideLines[1], "LATENCY 18MS")
	if col0 < 0 || col1 != col0 {
		t.Fatalf("expected Row 1 roll staging aligned at cell col %d, got col1=%d\nrow0: %q\nrow1: %q", col0, col1, wideLines[0], wideLines[1])
	}

	// Compact single-line header: must never emit Row 1 nor overflow 1 line!
	compact := RenderHeader(th, 145, HeaderState{
		DistroLabel: "Omarchy",
		Variant:     config.VariantCompact,
		ActiveTab:   TabInstall,
		Network:     snap,
		TotalShown:  10,
	})
	if strings.Contains(compact, "\n") {
		t.Fatalf("compact wide header should remain single-line during roll:\n%s", compact)
	}
}

func TestRenderHeaderNarrowDotOnlyAndASCIIFallback(t *testing.T) {
	thASCII := theme.New(config.ThemeTerminal, config.IconAscii, true)
	snap := testNetSnap("NET DEGRADED", netstatus.StateDegraded)
	out := RenderHeader(thASCII, 45, HeaderState{
		DistroLabel: "Omarchy",
		Variant:     config.VariantModern,
		ActiveTab:   TabInstall,
		Network:     snap,
		TotalShown:  12,
	})
	row0 := ansi.Strip(strings.Split(out, "\n")[0])
	if !strings.Contains(row0, "*") || strings.Contains(row0, "NET DEGRADED") {
		t.Fatalf("narrow ASCII header should collapse text and keep '*': %q", row0)
	}
	if w := lipgloss.Width(row0); w != 45 {
		t.Fatalf("narrow row0 width = %d, want 45", w)
	}

	// Compact 105 cols puts tabs on row 0, leaving < 34 cells -> dot-only without colliding with tabs!
	thUni := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	compactNarrow := RenderHeader(thUni, 105, HeaderState{
		DistroLabel: "Omarchy",
		Variant:     config.VariantCompact,
		ActiveTab:   TabInstall,
		Network:     snap,
		TotalShown:  10,
	})
	compactRow := ansi.Strip(compactNarrow)
	if !strings.Contains(compactRow, "●") || strings.Contains(compactRow, "NET DEGRADED") {
		t.Fatalf("compact header without 30-cell clearance should show dot only: %q", compactRow)
	}
}

func TestBlendTowardBgAndColors(t *testing.T) {
	fg := color.RGBA{R: 166, G: 227, B: 161, A: 255}
	bg := color.RGBA{R: 30, G: 30, B: 46, A: 255}
	blended := blendTowardBg(fg, bg, 40)
	r0, g0, b0, _ := fg.RGBA()
	r1, g1, b1, _ := blended.RGBA()
	if r1 >= r0 && g1 >= g0 && b1 >= b0 {
		t.Fatalf("expected blend toward dark bg to lower luminance, got %+v -> %+v", fg, blended)
	}
}

func componentsTabOrDefault() TabID { return TabInstall }

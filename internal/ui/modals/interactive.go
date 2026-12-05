package modals

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/runner"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// InteractiveModalState holds rendering inputs for the embedded VT terminal modal.
type InteractiveModalState struct {
	Viewport     runner.InteractiveViewport
	Running      bool
	Result       *runner.TxResult
	SpinnerView  string
	ScrollOffset int
	StepSummary  string
}

// InteractiveModalDims returns exact outer box dimensions, inner VT grid dimensions,
// and centered top-left origin coordinates on the physical screen.
func InteractiveModalDims(screenW, screenH int) (boxW, boxH, termCols, termRows, originX, originY int) {
	boxW = min(max(40, screenW-2), 138)
	if boxW > screenW {
		boxW = screenW
	}
	boxH = max(10, screenH-2)
	if boxH > screenH {
		boxH = screenH
	}
	termCols = max(24, boxW-4)
	termRows = max(6, boxH-4)
	originX = max(0, (screenW-boxW)/2)
	originY = max(0, (screenH-boxH)/2)
	return boxW, boxH, termCols, termRows, originX, originY
}

// InteractiveScreenCursor computes the physical screen cursor inside the centered
// interactive terminal modal, returning nil when scrolled or hidden.
func InteractiveScreenCursor(screenW, screenH int, vp runner.InteractiveViewport, running bool, scrollOffset int) *tea.Cursor {
	if !running || scrollOffset > 0 || !vp.CursorVisible {
		return nil
	}
	_, _, termCols, termRows, originX, originY := InteractiveModalDims(screenW, screenH)
	cx := max(0, min(termCols-1, vp.CursorX))
	cy := max(0, min(termRows-1, vp.CursorY))
	c := tea.NewCursor(originX+2+cx, originY+1+cy)
	c.Shape = vp.CursorShape
	c.Blink = vp.CursorBlink
	return c
}

// RenderInteractivePTY renders the live or completed embedded terminal screen inside a
// bordered TUI modal with status & scroll hints.
func RenderInteractivePTY(th theme.Theme, st InteractiveModalState, screenW, screenH int) string {
	boxW, boxH, termCols, termRows, _, _ := InteractiveModalDims(screenW, screenH)

	lines := make([]string, 0, termRows+2)
	for i := 0; i < termRows; i++ {
		raw := ""
		if i < len(st.Viewport.Lines) {
			raw = st.Viewport.Lines[i]
		}
		clipped := ansi.Truncate(raw, termCols, "")
		vis := lipgloss.Width(clipped)
		if vis < termCols {
			clipped += strings.Repeat(" ", termCols-vis)
		}
		lines = append(lines, clipped)
	}

	lines = append(lines, th.Rule.Render(strings.Repeat("─", termCols)))

	var leftStatus, rightHints string
	if st.Running {
		leftStatus = th.BadgeWarn.Render(st.SpinnerView + " Interactive PTY")
		if st.ScrollOffset > 0 {
			leftStatus += " " + th.BadgeInfo.Render(fmt.Sprintf("[Scroll -%d/%d]", st.ScrollOffset, st.Viewport.MaxScroll))
		}
		rightHints = th.Keycap.Render("[Shift+PgUp/Dn]") + " " + th.Muted.Render("scroll") + "  " +
			th.Keycap.Render("[Ctrl-c]") + " " + th.Muted.Render("SIGINT child")
	} else {
		if st.Result != nil && st.Result.Success {
			leftStatus = th.BadgeInstall.Render(fmt.Sprintf("%s Complete (%.1fs)", th.Icons.Check, st.Result.Elapsed.Seconds()))
		} else if st.Result != nil && st.Result.UserAborted {
			code := 130
			if st.Result != nil {
				code = st.Result.ExitCode
			}
			leftStatus = th.BadgeWarn.Render(fmt.Sprintf("Interrupted (exit %d)", code))
		} else {
			code := 1
			if st.Result != nil {
				code = st.Result.ExitCode
			}
			leftStatus = th.BadgeDanger.Render(fmt.Sprintf("%s Failed (exit %d)", th.Icons.Cross, code))
		}
		rightHints = th.Keycap.Render("[j/k/PgUp]") + " " + th.Muted.Render("scroll") + "  " +
			th.Keycap.Render("[Enter / Esc]") + " " + th.Muted.Render("done")
	}

	lw := lipgloss.Width(leftStatus)
	rw := lipgloss.Width(rightHints)
	var footerLine string
	if lw+rw+2 <= termCols {
		footerLine = leftStatus + strings.Repeat(" ", termCols-lw-rw) + rightHints
	} else {
		footerLine = ansi.Truncate(leftStatus+"  "+rightHints, termCols, "…")
	}
	lines = append(lines, footerLine)

	title := "Interactive Terminal [PTY]"
	if st.StepSummary != "" {
		title = "Interactive PTY · " + st.StepSummary
	}
	meta := "Running"
	if !st.Running {
		meta = "Finished"
	}
	if st.ScrollOffset > 0 {
		meta = fmt.Sprintf("Scroll -%d", st.ScrollOffset)
	}

	return components.RenderTitledPanel(th, title, meta, strings.Join(lines, "\n"), boxW, boxH, st.Running)
}

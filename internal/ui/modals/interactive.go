package modals

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

// InteractiveModalState holds rendering inputs for the embedded VT terminal modal.
type InteractiveModalState struct {
	Viewport            runner.InteractiveViewport
	Running             bool
	Result              *runner.TxResult
	SpinnerView         string
	ScrollOffset        int
	StepSummary         string
	DryRunDownloadBytes int64
	DryRunDeltaBytes    int64
	DryRunItems         []backend.DryRunItem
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

func interactiveSummaryAndRows(th theme.Theme, st InteractiveModalState, termCols, termRows int) (summaryLines []string, vtRows int) {
	if !st.Running && st.Result != nil {
		summaryLines = BuildTxSummaryLines(th, TxSummaryInput{
			Result:              st.Result,
			DryRunDownloadBytes: st.DryRunDownloadBytes,
			DryRunDeltaBytes:    st.DryRunDeltaBytes,
			DryRunItems:         st.DryRunItems,
			VisibleTail:         st.Viewport.Lines,
			MaxWidth:            termCols,
			Compact:             termRows < 14,
		})
	}
	vtRows = termRows
	if len(summaryLines) > 0 {
		// Reserve 1 rule line + summary lines while keeping at least 3 VT output rows.
		maxSum := max(1, termRows-4)
		if len(summaryLines) > maxSum {
			summaryLines = summaryLines[:maxSum]
		}
		vtRows = max(3, termRows-1-len(summaryLines))
	}
	return summaryLines, vtRows
}

// InteractiveModalMaxScroll returns the effective maximum scrollback offset for the
// current PTY modal state, accounting for rows hidden by the finished summary pane.
func InteractiveModalMaxScroll(th theme.Theme, st InteractiveModalState, screenW, screenH int) int {
	_, _, termCols, termRows, _, _ := InteractiveModalDims(screenW, screenH)
	summaryLines, vtRows := interactiveSummaryAndRows(th, st, termCols, termRows)
	if len(summaryLines) == 0 || len(st.Viewport.Lines) <= vtRows {
		return st.Viewport.MaxScroll
	}
	if st.Viewport.MaxScroll > 0 {
		return st.Viewport.MaxScroll + (len(st.Viewport.Lines) - vtRows)
	}
	lastNonBlank := findLastNonBlank(st.Viewport.Lines)
	if lastNonBlank < 0 {
		return 0
	}
	return max(0, lastNonBlank+1-vtRows)
}

// RenderInteractivePTY renders the live or completed embedded terminal screen inside a
// bordered TUI modal with status, scroll hints, and a final completion summary.
func RenderInteractivePTY(th theme.Theme, st InteractiveModalState, screenW, screenH int) string {
	boxW, boxH, termCols, termRows, _, _ := InteractiveModalDims(screenW, screenH)

	summaryLines, vtRows := interactiveSummaryAndRows(th, st, termCols, termRows)

	vtSlice := sliceViewportLines(st.Viewport.Lines, vtRows, st.ScrollOffset, st.Viewport.MaxScroll)
	lines := make([]string, 0, termRows+2)
	for i := 0; i < vtRows; i++ {
		raw := ""
		if i < len(vtSlice) {
			raw = vtSlice[i]
		}
		lines = append(lines, components.PadRight(ansi.Truncate(raw, termCols, ""), termCols))
	}

	if len(summaryLines) > 0 {
		lines = append(lines, th.Rule.Render(labeledRule("Transaction Summary", termCols)))
		for _, sl := range summaryLines {
			lines = append(lines, components.PadRight(ansi.Truncate(sl, termCols, "…"), termCols))
		}
	}

	lines = append(lines, th.Rule.Render(strings.Repeat("─", termCols)))

	var leftStatus, rightHints string
	if st.Running {
		leftStatus = th.BadgeWarn.Render(st.SpinnerView + " Interactive PTY")
		if st.ScrollOffset > 0 {
			leftStatus += " " + th.BadgeInfo.Render(fmt.Sprintf("[Scroll -%d/%d]", st.ScrollOffset, st.Viewport.MaxScroll))
		}
		rightHints = th.Keycap.Render("[Shift+PgUp/Dn]") + " " + th.Muted.Render("scroll") + "  " +
			th.Keycap.Render("[Ctrl-c]") + " " + th.Muted.Render("SIGINT (2x force)")
	} else {
		if st.Result != nil && st.Result.Success {
			leftStatus = th.BadgeInstall.Render(fmt.Sprintf("%s Complete (%s)", th.Icons.Check, runner.FormatDuration(st.Result.Elapsed)))
		} else if st.Result != nil && st.Result.UserAborted {
			code := st.Result.ExitCode
			leftStatus = th.BadgeWarn.Render(fmt.Sprintf("Interrupted (exit %d · %s)", code, runner.FormatDuration(st.Result.Elapsed)))
		} else {
			code := 1
			dur := ""
			if st.Result != nil {
				code = st.Result.ExitCode
				dur = " · " + runner.FormatDuration(st.Result.Elapsed)
			}
			leftStatus = th.BadgeDanger.Render(fmt.Sprintf("%s Failed (exit %d%s)", th.Icons.Cross, code, dur))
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

func findLastNonBlank(all []string) int {
	for i := len(all) - 1; i >= 0; i-- {
		if strings.TrimSpace(ansi.Strip(all[i])) != "" {
			return i
		}
	}
	return -1
}

func sliceViewportLines(all []string, vtRows, scrollOffset, maxSB int) []string {
	if len(all) <= vtRows {
		return all
	}
	if scrollOffset <= 0 || maxSB == 0 {
		lastNonBlank := findLastNonBlank(all)
		if lastNonBlank < 0 || lastNonBlank+1 <= vtRows {
			return all[:vtRows]
		}
		end := lastNonBlank + 1
		if scrollOffset > 0 {
			end = max(vtRows, end-scrollOffset)
		}
		start := max(0, end-vtRows)
		return all[start : start+vtRows]
	}
	overshoot := max(0, scrollOffset-maxSB)
	start := max(0, len(all)-vtRows-overshoot)
	return all[start : start+vtRows]
}

func labeledRule(label string, width int) string {
	core := "─ " + label + " "
	cw := lipgloss.Width(core)
	if cw >= width {
		return strings.Repeat("─", width)
	}
	return core + strings.Repeat("─", width-cw)
}

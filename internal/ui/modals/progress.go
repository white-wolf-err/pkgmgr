package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/runner"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// ProgressState stores live non-interactive execution counters and streaming stdout/stderr.
type ProgressState struct {
	Running             bool
	Aborting            bool
	ForceStopping       bool
	Phase               string
	TotalPackages       int
	Downloaded          int
	Processed           int
	HookCurrent         int
	HookTotal           int
	RawLines            []string
	Spinner             spinner.Model
	Result              *runner.TxResult
	HistoryPath         string
	DryRunPreview       bool
	DryRunDownloadBytes int64
	DryRunDeltaBytes    int64
	DryRunItems         []backend.DryRunItem
}

// RenderProgress renders real package counts, streaming stdout/stderr output, and
// a structured transaction completion summary.
func RenderProgress(th theme.Theme, st ProgressState, width, height int) string {
	maxW := min(max(56, width-6), 98)
	innerW := max(28, maxW-6)
	var b strings.Builder

	if st.Running {
		title := st.Spinner.View() + " Running Transaction"
		if st.ForceStopping {
			title = st.Spinner.View() + " Force-Stopping Transaction..."
		} else if st.Aborting {
			title = st.Spinner.View() + " Interrupting Transaction..."
		}
		b.WriteString(th.Title.Render(title) + "\n\n")
	} else if st.Result != nil && st.Result.Success {
		title := th.Icons.Check + " Transaction Complete"
		if st.DryRunPreview {
			title = th.Icons.Check + " Dry-Run Simulation Complete"
		}
		b.WriteString(th.BadgeInstall.Render(title) + "\n\n")
	} else if st.Result != nil && st.Result.UserAborted {
		b.WriteString(th.BadgeWarn.Render("! Transaction Interrupted") + "\n\n")
	} else {
		b.WriteString(th.BadgeDanger.Render(th.Icons.Cross+" Transaction Failed") + "\n\n")
	}

	usedRows := 4 // border+pad(4) + title+blank(2) - counted conservatively below
	if st.Phase != "" && (st.Running || st.Result == nil || !st.Result.Success) {
		b.WriteString(ansi.Truncate(th.BadgeInfo.Render("Phase: ")+th.RowNormal.Render(st.Phase), innerW, "…") + "\n")
		usedRows++
	}

	// Show real counts instead of a fake byte-percentage bar.
	var counts []string
	if st.TotalPackages > 0 {
		counts = append(counts, fmt.Sprintf("Processed: %d/%d", st.Processed, st.TotalPackages))
		if st.Downloaded > 0 {
			counts = append(counts, fmt.Sprintf("Downloaded: %d/%d", st.Downloaded, st.TotalPackages))
		}
	} else if st.Processed > 0 {
		counts = append(counts, fmt.Sprintf("Processed: %d", st.Processed))
	}
	if st.HookTotal > 0 {
		counts = append(counts, fmt.Sprintf("Hooks: %d/%d", st.HookCurrent, st.HookTotal))
	}
	if len(counts) > 0 {
		b.WriteString(ansi.Truncate(th.QueueBar.Render(strings.Join(counts, "   ·   ")), innerW, "…") + "\n")
		usedRows++
	}

	outLines := st.RawLines
	if len(outLines) == 0 && st.Result != nil && len(st.Result.Lines) > 0 {
		outLines = st.Result.Lines
	}

	// Pre-compute summary lines when finished so output tail leaves room for summary + footer.
	var summaryLines []string
	var visibleTail []string
	summaryOverhead := 2 // footer blank + hint
	if st.Result != nil {
		// Reserve rough space first, then finalize exact visibleTail.
		estSummaryRows := 5
		if st.HistoryPath != "" && !st.DryRunPreview {
			estSummaryRows++
		}
		summaryOverhead += estSummaryRows + 2
	}

	if len(outLines) > 0 {
		maxLines := max(4, min(18, height-4-usedRows-summaryOverhead-2))
		start := 0
		if len(outLines) > maxLines {
			start = len(outLines) - maxLines
		}
		visibleTail = outLines[start:]
		b.WriteString("\n" + th.Rule.Render("─── Output ───") + "\n")
		for _, line := range visibleTail {
			b.WriteString(styleOutputLine(th, ansi.Truncate(line, innerW, "…")) + "\n")
		}
	}

	if st.Result != nil {
		summaryLines = BuildTxSummaryLines(th, TxSummaryInput{
			Result:              st.Result,
			DryRunPreview:       st.DryRunPreview,
			DryRunDownloadBytes: st.DryRunDownloadBytes,
			DryRunDeltaBytes:    st.DryRunDeltaBytes,
			DryRunItems:         st.DryRunItems,
			VisibleTail:         visibleTail,
			MaxWidth:            innerW,
			Compact:             height < 22,
		})
		if len(summaryLines) > 0 {
			b.WriteString("\n" + th.Rule.Render("─── Summary ───") + "\n")
			for _, sl := range summaryLines {
				b.WriteString(sl + "\n")
			}
		}
		if st.HistoryPath != "" && !st.DryRunPreview {
			b.WriteString(ansi.Truncate(th.Muted.Render("Log: "+st.HistoryPath), innerW, "…") + "\n")
		}
	}

	b.WriteByte('\n')
	if st.Running {
		if st.Aborting {
			b.WriteString(th.Keycap.Render("[Ctrl-c]") + " " + th.BadgeWarn.Render("force-stop child immediately (SIGTERM/SIGKILL)"))
		} else {
			b.WriteString(th.Keycap.Render("[Ctrl-c]") + " " + th.Muted.Render("interrupt transaction (press again to force-stop)"))
		}
	} else {
		var hints []string
		if st.Result != nil && !st.Result.Success && st.Result.RetryInteractive {
			hints = append(hints, th.Keycap.Render("[r]")+" "+th.Subtitle.Render("Retry interactively (Y/n prompts)"))
		}
		hints = append(hints, th.Keycap.Render("[Enter / Esc]")+" "+th.Subtitle.Render("done"))
		b.WriteString(ansi.Truncate(strings.Join(hints, "   "), innerW, "…"))
	}

	return th.ModalBox.Width(maxW).Render(b.String())
}

func styleOutputLine(th theme.Theme, line string) string {
	lower := strings.ToLower(line)
	switch {
	case strings.HasPrefix(lower, "error:") ||
		strings.HasPrefix(lower, "e: ") ||
		strings.HasPrefix(lower, "sudo:") ||
		strings.HasPrefix(lower, "doas:") ||
		strings.HasPrefix(lower, "fatal:") ||
		strings.HasPrefix(lower, "problem:"):
		return th.BadgeDanger.Render(line)
	case strings.HasPrefix(lower, "warning:") || strings.HasPrefix(lower, "w: "):
		return th.BadgeWarn.Render(line)
	case strings.HasPrefix(line, "$ "):
		return th.Keycap.Render("$ ") + th.Subtitle.Render(strings.TrimPrefix(line, "$ "))
	case strings.HasPrefix(line, ":: "):
		return th.Title.Render(line)
	case strings.HasSuffix(lower, "downloading..."):
		return th.BadgeInfo.Render(line)
	case strings.HasPrefix(lower, "installing ") || strings.HasPrefix(lower, "upgrading ") || strings.Contains(lower, ") installing ") || strings.Contains(lower, ") upgrading "):
		return th.BadgeInstall.Render(line)
	case strings.HasPrefix(lower, "removing ") || strings.Contains(lower, ") removing "):
		return th.BadgeRemove.Render(line)
	default:
		return th.RowNormal.Render(line)
	}
}

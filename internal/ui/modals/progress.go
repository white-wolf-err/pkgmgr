package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"

	"github.com/white-wolf-err/pkgmgr/internal/runner"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// ProgressState stores live non-interactive execution counters and streaming stdout.
type ProgressState struct {
	Running       bool
	Phase         string
	TotalPackages int
	Downloaded    int
	Processed     int
	HookCurrent   int
	HookTotal     int
	RawLines      []string
	Spinner       spinner.Model
	Result        *runner.TxResult
	HistoryPath   string
	DryRunPreview bool
}

// RenderProgress renders real package counts (e.g. 3/5) and syntax-colored live stdout.
func RenderProgress(th theme.Theme, st ProgressState, width, height int) string {
	maxW := min(max(56, width-6), 96)
	var b strings.Builder

	if st.Running {
		b.WriteString(th.Title.Render(st.Spinner.View()+" Running Transaction") + "\n\n")
	} else if st.Result != nil && st.Result.Success {
		title := th.Icons.Check + " Transaction Complete"
		if st.DryRunPreview {
			title = th.Icons.Check + " Dry-Run Simulation Complete"
		}
		b.WriteString(th.BadgeInstall.Render(title) + "\n\n")
	} else if st.Result != nil && st.Result.UserAborted {
		b.WriteString(th.BadgeWarn.Render("Transaction Cancelled") + "\n\n")
	} else {
		b.WriteString(th.BadgeDanger.Render(th.Icons.Cross+" Transaction Failed") + "\n\n")
	}

	if st.Phase != "" {
		b.WriteString(th.BadgeInfo.Render("Phase: ") + th.RowNormal.Render(st.Phase) + "\n")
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
		b.WriteString(th.QueueBar.Render(strings.Join(counts, "   ·   ")) + "\n")
	}

	if len(st.RawLines) > 0 {
		b.WriteString("\n" + th.Rule.Render("─── Output ───") + "\n")
		maxLines := max(6, min(20, height-15))
		start := 0
		if len(st.RawLines) > maxLines {
			start = len(st.RawLines) - maxLines
		}
		for _, line := range st.RawLines[start:] {
			b.WriteString(styleOutputLine(th, line) + "\n")
		}
	}

	if st.Result != nil {
		b.WriteByte('\n')
		if st.Result.Success {
			b.WriteString(th.BadgeInstall.Render(fmt.Sprintf("Elapsed: %.1fs", st.Result.Elapsed.Seconds())) + "\n")
		} else {
			if st.Result.ErrorSummary != "" {
				b.WriteString(th.BadgeDanger.Render("Error: "+st.Result.ErrorSummary) + "\n")
			}
			b.WriteString(th.Subtitle.Render(fmt.Sprintf("Exit code %d after %.1fs", st.Result.ExitCode, st.Result.Elapsed.Seconds())) + "\n")
		}
		if st.HistoryPath != "" && !st.DryRunPreview {
			b.WriteString(th.Muted.Render("Log: "+st.HistoryPath) + "\n")
		}
	}

	b.WriteByte('\n')
	if st.Running {
		b.WriteString(th.Keycap.Render("[Ctrl-c]") + " " + th.Muted.Render("interrupt transaction cleanly (twice to exit)"))
	} else {
		var hints []string
		if st.Result != nil && !st.Result.Success && st.Result.RetryInteractive {
			hints = append(hints, th.Keycap.Render("[r]")+" "+th.Subtitle.Render("retry interactively (PTY)"))
		}
		hints = append(hints, th.Keycap.Render("[Enter / Esc]")+" "+th.Subtitle.Render("done"))
		b.WriteString(strings.Join(hints, "   "))
	}

	return th.ModalBox.Width(maxW).Render(b.String())
}

func styleOutputLine(th theme.Theme, line string) string {
	lower := strings.ToLower(line)
	switch {
	case strings.HasPrefix(lower, "error:"):
		return th.BadgeDanger.Render(line)
	case strings.HasPrefix(lower, "warning:"):
		return th.BadgeWarn.Render(line)
	case strings.HasPrefix(line, ":: "):
		return th.Title.Render(line)
	case strings.HasSuffix(lower, "downloading..."):
		return th.BadgeInfo.Render(line)
	case strings.HasPrefix(lower, "installing ") || strings.HasPrefix(lower, "upgrading "):
		return th.BadgeInstall.Render(line)
	case strings.HasPrefix(lower, "removing "):
		return th.BadgeRemove.Render(line)
	default:
		return th.RowNormal.Render(line)
	}
}

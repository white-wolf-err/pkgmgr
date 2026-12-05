package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"

	"github.com/white-wolf-err/pkgmgr/internal/runner"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// ProgressMilestone records one clean package step shown in the progress modal.
type ProgressMilestone struct {
	Label string
	Done  bool
}

// ProgressState stores live non-interactive execution progress and output.
type ProgressState struct {
	Running       bool
	Phase         string
	CurrentStep   int
	TotalSteps    int
	Milestones    []ProgressMilestone
	RawLines      []string
	ShowRawLog    bool
	Spinner       spinner.Model
	Bar           progress.Model
	Result        *runner.TxResult
	HistoryPath   string
	DryRunPreview bool
}

// RenderProgress renders the structured non-interactive execution view.
func RenderProgress(th theme.Theme, st ProgressState, width, height int) string {
	maxW := min(max(52, width-6), 90)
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
		b.WriteString(th.BadgeInfo.Render("Phase: ") + st.Phase + "\n")
	}
	st.Bar.SetWidth(max(20, maxW-8))
	b.WriteString(st.Bar.View() + "\n\n")

	if len(st.Milestones) > 0 {
		maxItems := max(4, min(10, height-18))
		start := 0
		if len(st.Milestones) > maxItems {
			start = len(st.Milestones) - maxItems
		}
		for i := start; i < len(st.Milestones); i++ {
			m := st.Milestones[i]
			if m.Done {
				b.WriteString("  " + th.BadgeInstall.Render(th.Icons.Check) + " " + m.Label + "\n")
			} else {
				b.WriteString("  " + th.BadgeInfo.Render(st.Spinner.View()) + " " + m.Label + "\n")
			}
		}
		b.WriteByte('\n')
	}

	if st.Result != nil {
		if st.Result.Success {
			b.WriteString(th.Muted.Render(fmt.Sprintf("Elapsed: %.1fs", st.Result.Elapsed.Seconds())) + "\n")
		} else {
			if st.Result.ErrorSummary != "" {
				b.WriteString(th.BadgeDanger.Render("Error: "+st.Result.ErrorSummary) + "\n")
			}
			b.WriteString(th.Muted.Render(fmt.Sprintf("Exit code %d after %.1fs", st.Result.ExitCode, st.Result.Elapsed.Seconds())) + "\n")
		}
		if st.HistoryPath != "" && !st.DryRunPreview {
			b.WriteString(th.Muted.Render("Log: "+st.HistoryPath) + "\n")
		}
	}

	if st.ShowRawLog && len(st.RawLines) > 0 {
		b.WriteString("\n" + th.Muted.Render("─── Raw Output ───") + "\n")
		maxRaw := max(4, min(12, height-20))
		start := 0
		if len(st.RawLines) > maxRaw {
			start = len(st.RawLines) - maxRaw
		}
		for _, line := range st.RawLines[start:] {
			b.WriteString(th.Muted.Render(line) + "\n")
		}
	}

	b.WriteByte('\n')
	if st.Running {
		b.WriteString(th.KeyName.Render("l") + th.Muted.Render(" toggle log   ") +
			th.KeyName.Render("Ctrl-c") + th.Muted.Render(" abort"))
	} else {
		var hints []string
		if st.Result != nil && !st.Result.Success && st.Result.RetryInteractive {
			hints = append(hints, th.KeyName.Render("r")+th.Muted.Render(" retry interactively (PTY)"))
		}
		hints = append(hints, th.KeyName.Render("l")+th.Muted.Render(" toggle raw log"))
		hints = append(hints, th.KeyName.Render("Enter / Esc")+th.Muted.Render(" done"))
		b.WriteString(strings.Join(hints, "   "))
	}

	return th.ModalBox.Width(maxW).Render(b.String())
}

package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

// ProgressState stores live non-interactive execution counters and streaming stdout/stderr.
type ProgressState struct {
	Running             bool
	Aborting            bool
	ForceStopping       bool
	Operation           string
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
// a structured transaction completion summary bounded strictly to width and height.
func RenderProgress(th theme.Theme, st ProgressState, width, height int) string {
	maxW := min(max(56, width-6), 138)
	if width < 62 {
		maxW = max(24, width-2)
	}
	if maxW > width {
		maxW = max(12, width)
	}
	innerW := max(16, maxW-6)

	// ModalBox adds 2 border lines + 2 vertical padding lines = 4 rows.
	availLines := max(4, height-4)

	var titleLine string
	if st.Running {
		title := st.Spinner.View() + " Running Transaction"
		if st.ForceStopping {
			title = st.Spinner.View() + " Force-Stopping Transaction..."
		} else if st.Aborting {
			title = st.Spinner.View() + " Interrupting Transaction..."
		}
		titleLine = th.Title.Render(title)
	} else if st.Result != nil && st.Result.Success {
		title := th.Icons.Check + " Transaction Complete"
		if st.DryRunPreview {
			title = th.Icons.Check + " Dry-Run Simulation Complete"
		}
		titleLine = th.BadgeInstall.Render(title)
	} else if st.Result != nil && st.Result.UserAborted {
		titleLine = th.BadgeWarn.Render("! Transaction Interrupted")
	} else {
		titleLine = th.BadgeDanger.Render(th.Icons.Cross + " Transaction Failed")
	}
	titleLine = ansi.Truncate(titleLine, innerW, "…")

	var metaLines []string
	if st.Phase != "" && (st.Running || st.Result == nil || !st.Result.Success) {
		metaLines = append(metaLines, ansi.Truncate(th.BadgeInfo.Render("Phase: ")+th.RowNormal.Render(st.Phase), innerW, "…"))
	}

	var counts []string
	if st.TotalPackages > 0 {
		if st.Processed > 0 {
			counts = append(counts, fmt.Sprintf("%s: %d/%d", formatProcessedVerb(st.Operation), st.Processed, st.TotalPackages))
		} else {
			counts = append(counts, formatPlannedPackageCount(st.Operation, st.TotalPackages))
		}
		if st.Downloaded > 0 {
			counts = append(counts, fmt.Sprintf("Downloaded: %d/%d", st.Downloaded, st.TotalPackages))
		}
	} else if st.Processed > 0 {
		counts = append(counts, fmt.Sprintf("%s: %d", formatProcessedVerb(st.Operation), st.Processed))
	}
	if st.HookTotal > 0 {
		counts = append(counts, fmt.Sprintf("Hooks: %d/%d", st.HookCurrent, st.HookTotal))
	}
	if len(counts) > 0 {
		metaLines = append(metaLines, ansi.Truncate(th.QueueBar.Render(strings.Join(counts, "   ·   ")), innerW, "…"))
	}

	var footerLine string
	if st.Running {
		if st.Aborting {
			if innerW < 54 {
				footerLine = th.Keycap.Render("[Ctrl-c]") + " " + th.BadgeWarn.Render("force-stop (SIGTERM)")
			} else {
				footerLine = th.Keycap.Render("[Ctrl-c]") + " " + th.BadgeWarn.Render("force-stop child immediately (SIGTERM/SIGKILL)")
			}
		} else {
			if innerW < 54 {
				footerLine = th.Keycap.Render("[Ctrl-c]") + " " + th.Muted.Render("interrupt (2x force-stop)")
			} else {
				footerLine = th.Keycap.Render("[Ctrl-c]") + " " + th.Muted.Render("interrupt transaction (press again to force-stop)")
			}
		}
	} else {
		var hints []string
		if st.Result != nil && !st.Result.Success && st.Result.RetryInteractive {
			if innerW < 58 {
				hints = append(hints, th.Keycap.Render("[r]")+" "+th.Subtitle.Render("Retry (Y/n)"))
			} else {
				hints = append(hints, th.Keycap.Render("[r]")+" "+th.Subtitle.Render("Retry interactively (Y/n prompts)"))
			}
		}
		doneLbl := "[Enter / Esc]"
		if innerW < 42 {
			doneLbl = "[Enter]"
		}
		hints = append(hints, th.Keycap.Render(doneLbl)+" "+th.Subtitle.Render("done"))
		sep := "   "
		if innerW < 58 {
			sep = "  "
		}
		footerLine = strings.Join(hints, sep)
	}
	footerLine = ansi.Truncate(footerLine, innerW, "…")

	outLines := st.RawLines
	if len(outLines) == 0 && st.Result != nil && len(st.Result.Lines) > 0 {
		outLines = st.Result.Lines
	}

	// Build lines prioritizing title, summary, footer, and as much output/log as height permits.
	var lines []string
	lines = append(lines, titleLine)
	if availLines >= 14 {
		lines = append(lines, "")
	}
	// On very short screens with finished results, trim metaLines if needed so Summary+Footer fit.
	if st.Result != nil && availLines <= 10 {
		metaLines = nil
	} else if st.Result != nil && availLines <= 12 && len(metaLines) > 1 {
		metaLines = metaLines[:1]
	}
	lines = append(lines, metaLines...)

	// Budget remaining lines excluding the trailing footer.
	rem := availLines - len(lines) - 1
	if rem < 0 {
		rem = 0
	}

	compactSummary := height < 22 || maxW < 56
	var logLine string
	if st.Result != nil && st.HistoryPath != "" && !st.DryRunPreview {
		logLine = ansi.Truncate(th.Muted.Render("Log: "+st.HistoryPath), innerW, "…")
	}

	// Determine visible output slice first so BuildTxSummaryLines accurately detects
	// error diagnostics that scrolled off above the visible tail window.
	var visibleTail []string
	var showOutGap, showOutRule bool
	if len(outLines) > 0 {
		estSumReserve := 0
		if st.Result != nil {
			estSumReserve = 5
			if !st.Result.Success {
				estSumReserve += 2 // Error + potential Diag line
			}
			if logLine != "" {
				estSumReserve++
			}
			estSumReserve += 2 // rule + gap
		}
		outBudget := rem - estSumReserve
		if outBudget > 0 {
			if outBudget >= 4 {
				outBudget-- // reserve blank line before footer
			}
			if outBudget >= 5 && len(lines) > 0 && lines[len(lines)-1] != "" {
				showOutGap = true
				outBudget--
			}
			if outBudget >= 3 {
				showOutRule = true
				outBudget--
			}
			take := min(len(outLines), min(18, outBudget))
			if take > 0 {
				visibleTail = outLines[len(outLines)-take:]
			}
		}
	}

	outRowsUsed := len(visibleTail)
	if showOutGap {
		outRowsUsed++
	}
	if showOutRule {
		outRowsUsed++
	}

	var summaryBlock []string
	if st.Result != nil {
		summaryLines := BuildTxSummaryLines(th, TxSummaryInput{
			Result:              st.Result,
			DryRunPreview:       st.DryRunPreview,
			DryRunDownloadBytes: st.DryRunDownloadBytes,
			DryRunDeltaBytes:    st.DryRunDeltaBytes,
			DryRunItems:         st.DryRunItems,
			VisibleTail:         visibleTail,
			MaxWidth:            innerW,
			Compact:             compactSummary,
		})
		sumRem := rem - outRowsUsed
		if sumRem > 0 {
			needSummary := len(summaryLines)
			withRule := sumRem >= needSummary+2
			withTopGap := sumRem >= needSummary+4 && (len(lines)+outRowsUsed > 0)
			withLog := logLine != "" && (sumRem >= needSummary+3)

			sumRows := needSummary
			if withRule {
				sumRows++
			}
			if withTopGap {
				sumRows++
			}
			if withLog {
				sumRows++
			}
			if sumRows > sumRem {
				if len(summaryLines) > sumRem {
					summaryLines = summaryLines[:sumRem]
				}
				withRule = false
				withTopGap = false
				withLog = false
			}
			if withTopGap {
				summaryBlock = append(summaryBlock, "")
			}
			if withRule {
				summaryBlock = append(summaryBlock, ansi.Truncate(th.Rule.Render("─── Summary ───"), innerW, "─"))
			}
			summaryBlock = append(summaryBlock, summaryLines...)
			if withLog {
				summaryBlock = append(summaryBlock, logLine)
			}
		}
	}

	if len(visibleTail) > 0 {
		if showOutGap {
			lines = append(lines, "")
		}
		if showOutRule {
			lines = append(lines, ansi.Truncate(th.Rule.Render("─── Output ───"), innerW, "─"))
		}
		for _, line := range visibleTail {
			lines = append(lines, styleOutputLine(th, ansi.Truncate(line, innerW, "…")))
		}
	}

	lines = append(lines, summaryBlock...)
	if len(lines)+2 <= availLines {
		lines = append(lines, "")
	}
	lines = append(lines, footerLine)
	if len(lines) > availLines {
		lines = append(lines[:availLines-1], footerLine)
	}

	return th.ModalBox.Width(maxW).Render(strings.Join(lines, "\n"))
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

func formatProcessedVerb(op string) string {
	switch op {
	case "system_upgrade", "system-upgrade", "upgrade":
		return "Updated"
	case "install":
		return "Installed"
	case "remove":
		return "Removed"
	case "reinstall", "reinstall-all":
		return "Reinstalled"
	default:
		return "Processed"
	}
}

func formatPlannedPackageCount(op string, total int) string {
	pkgWord := "packages"
	if total == 1 {
		pkgWord = "package"
	}
	switch op {
	case "system_upgrade", "system-upgrade", "upgrade":
		return fmt.Sprintf("Updating: %d %s", total, pkgWord)
	case "install":
		return fmt.Sprintf("Installing: %d %s", total, pkgWord)
	case "remove":
		return fmt.Sprintf("Removing: %d %s", total, pkgWord)
	case "reinstall", "reinstall-all":
		return fmt.Sprintf("Reinstalling: %d %s", total, pkgWord)
	default:
		return fmt.Sprintf("Packages: %d", total)
	}
}

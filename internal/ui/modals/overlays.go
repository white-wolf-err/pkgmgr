package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// RenderRepoDiff renders the unified pacman.conf diff preview modal.
func RenderRepoDiff(th theme.Theme, diff backend.RepoChangeDiff, width, height int) string {
	maxW := min(max(54, width-6), 92)
	var b strings.Builder

	b.WriteString(th.Title.Render("Apply Repository Priority Order") + "\n\n")
	b.WriteString(th.Muted.Render("Target: ") + diff.TargetPath + "\n")
	if diff.BackupDir != "" {
		b.WriteString(th.Muted.Render("Backup: ") + diff.BackupDir + "\n")
	}
	if diff.Validated {
		b.WriteString(th.BadgeInstall.Render(th.Icons.Check+" Configuration validated") + "\n")
	}
	b.WriteString("\n" + th.Muted.Render("New order: ") + strings.Join(diff.NewOrder, " > ") + "\n\n")

	lines := strings.Split(diff.UnifiedDiff, "\n")
	maxDiff := max(6, height-18)
	if len(lines) > maxDiff {
		lines = append(lines[:maxDiff], fmt.Sprintf("... (%d more diff lines)", len(lines)-maxDiff))
	}
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "@@"):
			b.WriteString(th.DiffMeta.Render(line) + "\n")
		case strings.HasPrefix(line, "+"):
			b.WriteString(th.DiffAdd.Render(line) + "\n")
		case strings.HasPrefix(line, "-"):
			b.WriteString(th.DiffDel.Render(line) + "\n")
		default:
			b.WriteString(th.Muted.Render(line) + "\n")
		}
	}

	b.WriteString("\n" + th.KeyName.Render("Enter") + th.Muted.Render(" apply & backup   ") +
		th.KeyName.Render("Esc") + th.Muted.Render(" cancel"))

	return th.ModalBox.Width(maxW).Render(b.String())
}

// RenderBackups renders stored pacman.conf backup snapshots for one-key rollback.
func RenderBackups(th theme.Theme, backups []backend.BackupEntry, cursor int, width int) string {
	maxW := min(max(50, width-6), 86)
	var b strings.Builder
	b.WriteString(th.Title.Render("Repository Config Backups") + "\n\n")
	if len(backups) == 0 {
		b.WriteString(th.Muted.Render("No backups recorded yet.") + "\n")
	} else {
		for i, bk := range backups {
			if i >= 12 {
				break
			}
			line := fmt.Sprintf("  %s  %s", bk.Timestamp, bk.Summary)
			if i == cursor {
				b.WriteString(th.RowCursor.Render(th.Icons.Cursor+" "+line[2:]) + "\n")
			} else {
				b.WriteString(line + "\n")
			}
		}
	}
	b.WriteString("\n" + th.KeyName.Render("j/k") + th.Muted.Render(" select   ") +
		th.KeyName.Render("Enter") + th.Muted.Render(" restore backup   ") +
		th.KeyName.Render("Esc") + th.Muted.Render(" close"))
	return th.ModalBox.Width(maxW).Render(b.String())
}

// RenderSettings renders the live settings modal.
func RenderSettings(th theme.Theme, cfg config.Config, cursor int, width int) string {
	maxW := min(max(50, width-6), 74)
	var b strings.Builder
	b.WriteString(th.Title.Render("Settings") + "\n\n")

	prefRepo := cfg.Priorities.PreferredRepo
	if prefRepo == "" {
		prefRepo = "auto"
	}
	rows := []struct {
		label string
		val   string
	}{
		{"Execution Mode", string(cfg.General.ExecutionMode)},
		{"Remove Flags", cfg.General.RemoveFlags},
		{"AUR Helper", string(cfg.General.AURHelper)},
		{"UI Layout", string(cfg.General.UIVariant)},
		{"Theme Mode", string(cfg.General.ThemeMode)},
		{"Icon Set", string(cfg.General.IconMode)},
		{"Preferred Repo", prefRepo},
		{"Explicit repo/pkg", fmt.Sprintf("%v", cfg.Priorities.ExplicitRepoPrefix)},
	}
	for i, r := range rows {
		text := fmt.Sprintf("%-20s  < %s >", r.label+":", r.val)
		if i == cursor {
			b.WriteString(th.RowCursor.Render(th.Icons.Cursor+" "+text) + "\n")
		} else {
			b.WriteString("  " + text + "\n")
		}
	}

	b.WriteString("\n" + th.KeyName.Render("j/k") + th.Muted.Render(" field   ") +
		th.KeyName.Render("h/l / Enter / Space") + th.Muted.Render(" cycle   ") +
		th.KeyName.Render("Esc") + th.Muted.Render(" save & close"))
	return th.ModalBox.Width(maxW).Render(b.String())
}

// RenderCleanup renders orphan removal, cache cleaning, and native reinstallation choices.
func RenderCleanup(th theme.Theme, orphanCount int, nativeCount int, cursor int, width int) string {
	maxW := min(max(46, width-6), 72)
	var b strings.Builder
	b.WriteString(th.Title.Render("System Cleanup") + "\n\n")

	reinstallLabel := "Reinstall All Native Packages"
	if nativeCount > 0 {
		reinstallLabel = fmt.Sprintf("Reinstall All Native Packages (%d pkgs)", nativeCount)
	}
	options := []string{
		fmt.Sprintf("Remove Unused Orphans (%d found)", orphanCount),
		"Clean Package Cache",
		reinstallLabel,
	}
	for i, opt := range options {
		if i == cursor {
			b.WriteString(th.RowCursor.Render(th.Icons.Cursor+" "+opt) + "\n")
		} else {
			b.WriteString("  " + opt + "\n")
		}
	}

	b.WriteString("\n" + th.KeyName.Render("j/k") + th.Muted.Render(" select   ") +
		th.KeyName.Render("Enter") + th.Muted.Render(" run   ") +
		th.KeyName.Render("Esc") + th.Muted.Render(" cancel"))
	return th.ModalBox.Width(maxW).Render(b.String())
}

// RenderSudoPrompt renders the one-time masked sudo password dialog when sudo -n fails.
func RenderSudoPrompt(th theme.Theme, input textinput.Model, errMsg string, width int) string {
	maxW := min(max(44, width-6), 68)
	var b strings.Builder
	b.WriteString(th.Title.Render("Administrator Authentication") + "\n\n")
	b.WriteString("Enter sudo password to execute transaction cleanly:\n\n")
	b.WriteString("  " + input.View() + "\n")
	if errMsg != "" {
		b.WriteString("\n" + th.BadgeDanger.Render(errMsg) + "\n")
	}
	b.WriteString("\n" + th.KeyName.Render("Enter") + th.Muted.Render(" authenticate   ") +
		th.KeyName.Render("Esc") + th.Muted.Render(" cancel"))
	return th.ModalBox.Width(maxW).Render(b.String())
}

// RenderHelp renders the concise Vim-first keyboard shortcut reference.
func RenderHelp(th theme.Theme, width int) string {
	maxW := min(max(56, width-6), 86)
	var b strings.Builder
	b.WriteString(th.Title.Render("Keyboard Shortcuts (Vim-First)") + "\n\n")

	pairs := [][2]string{
		{"j / k / ↓ / ↑", "Move cursor down / up"},
		{"gg / G", "Jump to top / bottom"},
		{"Ctrl-d / Ctrl-u", "Half-page down / up"},
		{"h / l / ← / →", "Cycle filter chip"},
		{"Tab / Shift-Tab", "Cycle main tabs (1-4, H/L, gt/gT also work)"},
		{"/ or i", "Search mode (Esc/Enter locks results; Esc again clears)"},
		{"Space", "Select / toggle package (works after ↑/↓ in search too)"},
		{"x or u", "Unselect all queued packages"},
		{"a", "Select / unselect all pending updates"},
		{"U", "Queue Full System Update"},
		{"J / K", "Scroll Package Info (or reorder Repos)"},
		{"Enter", "Confirm queue / Preview repo diff"},
		{"p / Ctrl-/", "Toggle detail preview pane"},
		{"Ctrl-r / R", "Refresh package catalog & updates"},
		{"c / b", "Cleanup menu / Restore repo backups"},
		{"o", "View operation & install history log"},
		{"v", "Cycle UI layout variation (modern/minimal/workbench/compact)"},
		{"s / ?", "Settings (incl. Preferred Repo) / Help"},
		{"Esc", "Exit active mode, overlay, or filter (never quits)"},
		{"q / Ctrl-c", "Quit application (or interrupt running tx)"},
	}

	for _, p := range pairs {
		b.WriteString(fmt.Sprintf("  %-24s %s\n", th.KeyName.Render(p[0]), p[1]))
	}
	b.WriteString("\n" + th.Muted.Render("Press Esc or ? to close"))
	return th.ModalBox.Width(maxW).Render(b.String())
}

// FilterHistoryEntries filters audit records by mode: 0=All, 1=Transactions, 2=Failures/Interrupts.
func FilterHistoryEntries(entries []history.TxRecord, filter int) []history.TxRecord {
	if filter == 0 {
		return entries
	}
	var out []history.TxRecord
	for _, rec := range entries {
		switch filter {
		case 1:
			if rec.Operation != "session" {
				out = append(out, rec)
			}
		case 2:
			st := strings.ToLower(rec.Status)
			if !rec.Success || st == "failed" || st == "crashed" || st == "interrupted" || st == "terminated" || st == "aborted" {
				out = append(out, rec)
			}
		}
	}
	return out
}

// RenderHistory renders the timestamped operation, package change, and termination log modal.
func RenderHistory(th theme.Theme, allEntries []history.TxRecord, cursor int, filter int, jsonLogPath, textLogPath string, width, height int) string {
	maxW := min(max(60, width-6), 108)
	innerW := max(44, maxW-6)
	var b strings.Builder

	filterLabels := []string{"All", "Transactions", "Issues"}
	if filter < 0 || filter >= len(filterLabels) {
		filter = 0
	}
	var pills []string
	for i, lbl := range filterLabels {
		if i == filter {
			pills = append(pills, th.FilterActive.Render(lbl))
		} else {
			pills = append(pills, th.FilterInactive.Render(lbl))
		}
	}
	b.WriteString(th.Title.Render("Operation & Install History Log") + "   " + strings.Join(pills, " ") + "\n\n")

	entries := FilterHistoryEntries(allEntries, filter)
	if len(entries) == 0 {
		b.WriteString(th.Muted.Render("No matching runs or operations recorded.") + "\n")
	} else {
		if cursor < 0 {
			cursor = 0
		}
		if cursor >= len(entries) {
			cursor = len(entries) - 1
		}
		maxRows := max(5, min(11, height-18))
		start := 0
		if cursor >= maxRows {
			start = cursor - maxRows + 1
		}
		end := min(len(entries), start+maxRows)
		for i := start; i < end; i++ {
			rec := entries[i]
			ts := rec.Timestamp.Local().Format("2006-01-02 15:04:05")
			status := strings.ToUpper(rec.Status)
			if status == "" {
				if rec.Success {
					status = "SUCCESS"
				} else {
					status = "FAILED"
				}
			}
			op := rec.Operation
			if op == "" {
				op = rec.Event
			}
			detail := strings.Join(rec.Packages, ", ")
			if detail == "" {
				detail = strings.Join(rec.Targets, ", ")
			}
			if detail == "" {
				detail = rec.Command
			}
			if rec.Signal != "" {
				detail = "[" + rec.Signal + "] " + detail
			}
			if rec.ErrorDetail != "" && !rec.Success {
				detail += " — " + rec.ErrorDetail
			}
			durStr := ""
			if rec.DurationMs > 0 {
				durStr = fmt.Sprintf(" (%.1fs)", float64(rec.DurationMs)/1000.0)
			}

			statusBadge := th.BadgeInfo.Render(fmt.Sprintf("%-11s", status))
			switch status {
			case "SUCCESS", "CLOSED":
				statusBadge = th.BadgeInstall.Render(fmt.Sprintf("%-11s", status))
			case "FAILED", "CRASHED":
				statusBadge = th.BadgeDanger.Render(fmt.Sprintf("%-11s", status))
			case "INTERRUPTED", "TERMINATED", "ABORTED":
				statusBadge = th.BadgeWarn.Render(fmt.Sprintf("%-11s", status))
			}

			line := fmt.Sprintf("%s  %s  %-15s %s%s", ts, statusBadge, op, detail, durStr)
			line = ansi.Truncate(line, innerW-2, "…")
			if i == cursor {
				active := fmt.Sprintf("%s %s  %-11s  %-15s %s%s", th.Icons.Cursor, ts, status, op, detail, durStr)
				b.WriteString(th.RowActiveRow.Render(ansi.Truncate(active, innerW, "…")) + "\n")
			} else {
				b.WriteString("  " + line + "\n")
			}
		}
		b.WriteString(th.Muted.Render(fmt.Sprintf("\n  Entry %d of %d", cursor+1, len(entries))) + "\n")

		// Selected entry detail inspector.
		sel := entries[cursor]
		b.WriteString("\n" + th.Rule.Render(strings.Repeat("─", innerW)) + "\n")
		meta := fmt.Sprintf("Event: %s · Mode: %s", sel.Event, sel.Mode)
		if sel.ExitCode != 0 {
			meta += fmt.Sprintf(" · Exit: %d", sel.ExitCode)
		}
		if sel.Signal != "" {
			meta += " · Signal: " + sel.Signal
		}
		b.WriteString(th.Subtitle.Render(ansi.Truncate(meta, innerW, "…")) + "\n")
		if sel.Command != "" {
			b.WriteString(th.Muted.Render("Cmd: ") + ansi.Truncate(sel.Command, innerW-5, "…") + "\n")
		}
		if len(sel.Packages) > 0 {
			b.WriteString(th.Muted.Render("Pkgs: ") + ansi.Truncate(strings.Join(sel.Packages, ", "), innerW-6, "…") + "\n")
		} else if len(sel.Targets) > 0 {
			b.WriteString(th.Muted.Render("Targets: ") + ansi.Truncate(strings.Join(sel.Targets, ", "), innerW-9, "…") + "\n")
		}
		if sel.ErrorDetail != "" {
			b.WriteString(th.BadgeDanger.Render(ansi.Truncate("Error: "+sel.ErrorDetail, innerW, "…")) + "\n")
		}
	}

	if jsonLogPath != "" {
		b.WriteString("\n" + th.Muted.Render("JSONL: "+jsonLogPath))
	}
	if textLogPath != "" {
		b.WriteString("\n" + th.Muted.Render("Text : "+textLogPath))
	}
	b.WriteString("\n\n" + th.KeyName.Render("j/k") + th.Muted.Render(" scroll   ") +
		th.KeyName.Render("f / h / l") + th.Muted.Render(" filter   ") +
		th.KeyName.Render("Esc / o") + th.Muted.Render(" close"))
	return th.ModalBox.Width(maxW).Render(b.String())
}

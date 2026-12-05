package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/config"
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
		b.WriteString(th.BadgeInstall.Render(th.Icons.Check+" Validated via pacman-conf") + "\n")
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

// RenderCleanup renders orphan removal and cache cleaning choices.
func RenderCleanup(th theme.Theme, orphanCount int, cursor int, width int) string {
	maxW := min(max(46, width-6), 72)
	var b strings.Builder
	b.WriteString(th.Title.Render("System Cleanup") + "\n\n")

	options := []string{
		fmt.Sprintf("Remove Unused Orphans (%d found)", orphanCount),
		"Trim Package Cache (paccache -rk2 / pacman -Sc)",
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
		{"/ or i", "Search mode (beam cursor; Esc returns to Normal)"},
		{"Space", "Select / toggle package in Transaction Queue"},
		{"x or u", "Unselect all queued packages"},
		{"a", "Select / unselect all pending updates"},
		{"U", "Queue Full System Update (pacman -Syu)"},
		{"J / K", "Reorder repository priority (Repos tab)"},
		{"Enter", "Confirm queue / Preview repo diff"},
		{"p / Ctrl-/", "Toggle detail preview pane"},
		{"Ctrl-r / R", "Refresh package catalog & updates"},
		{"c / b", "Cleanup menu / Restore repo backups"},
		{"v", "Cycle UI layout variation (modern/minimal/workbench/compact)"},
		{"s / ?", "Settings (incl. Preferred Repo) / Help"},
		{"Esc", "Exit active mode, overlay, or filter (never quits)"},
		{"q / Ctrl-c", "Quit application"},
	}

	for _, p := range pairs {
		b.WriteString(fmt.Sprintf("  %-24s %s\n", th.KeyName.Render(p[0]), p[1]))
	}
	b.WriteString("\n" + th.Muted.Render("Press Esc or ? to close"))
	return th.ModalBox.Width(maxW).Render(b.String())
}

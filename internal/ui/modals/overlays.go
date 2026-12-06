package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

func modalBoxDims(screenW, screenH, minPref, maxPref int) (boxW, innerW, availH int) {
	if screenW <= 0 {
		screenW = 80
	}
	if screenH <= 0 {
		screenH = 24
	}
	boxW = min(max(minPref, screenW-6), maxPref)
	if boxW > screenW {
		boxW = max(16, screenW-2)
	}
	if boxW > screenW {
		boxW = screenW
	}
	innerW = max(10, boxW-6)
	availH = max(4, screenH-4)
	return boxW, innerW, availH
}

func wrapModalLines(lines []string, innerW int) []string {
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if ln == "" {
			out = append(out, "")
			continue
		}
		wrapped := ansi.Wrap(ln, innerW, " ")
		for _, wl := range strings.Split(wrapped, "\n") {
			out = append(out, ansi.Truncate(wl, innerW, "…"))
		}
	}
	return out
}

func renderModalLines(th theme.Theme, boxW, availH int, lines []string) string {
	if len(lines) > availH {
		lines = lines[:availH]
	}
	return th.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

// RenderRepoDiff renders the unified pacman.conf diff preview modal.
func RenderRepoDiff(th theme.Theme, diff backend.RepoChangeDiff, width, height int) string {
	boxW, innerW, availH := modalBoxDims(width, height, 54, 92)

	header := []string{ansi.Truncate(th.Title.Render("Apply Repository Priority Order"), innerW, "…")}
	if availH >= 14 {
		header = append(header, "")
	}
	header = append(header, ansi.Truncate(th.Muted.Render("Target: ")+diff.TargetPath, innerW, "…"))
	if diff.BackupDir != "" && availH >= 12 {
		header = append(header, ansi.Truncate(th.Muted.Render("Backup: ")+diff.BackupDir, innerW, "…"))
	}
	if diff.Validated && availH >= 13 {
		header = append(header, ansi.Truncate(th.BadgeInstall.Render(th.Icons.Check+" Configuration validated"), innerW, "…"))
	}
	if availH >= 16 {
		header = append(header, "")
	}
	header = append(header, ansi.Truncate(th.Muted.Render("New order: ")+strings.Join(diff.NewOrder, " > "), innerW, "…"))
	if availH >= 15 {
		header = append(header, "")
	}

	footer := wrapModalLines([]string{
		th.KeyName.Render("Enter") + th.Muted.Render(" apply & backup   ") +
			th.KeyName.Render("Esc") + th.Muted.Render(" cancel"),
	}, innerW)
	gapFooter := availH >= 12
	footerRows := len(footer)
	if gapFooter {
		footerRows++
	}

	diffBudget := max(1, availH-len(header)-footerRows)
	rawLines := strings.Split(diff.UnifiedDiff, "\n")
	if len(rawLines) > diffBudget {
		if diffBudget >= 2 {
			rawLines = append(rawLines[:diffBudget-1], fmt.Sprintf("... (%d more diff lines)", len(rawLines)-(diffBudget-1)))
		} else {
			rawLines = rawLines[:diffBudget]
		}
	}

	lines := make([]string, 0, availH)
	lines = append(lines, header...)
	for _, line := range rawLines {
		trunc := ansi.Truncate(line, innerW, "…")
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "@@"):
			lines = append(lines, th.DiffMeta.Render(trunc))
		case strings.HasPrefix(line, "+"):
			lines = append(lines, th.DiffAdd.Render(trunc))
		case strings.HasPrefix(line, "-"):
			lines = append(lines, th.DiffDel.Render(trunc))
		default:
			lines = append(lines, th.Muted.Render(trunc))
		}
	}
	if gapFooter && len(lines)+len(footer)+1 <= availH {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return renderModalLines(th, boxW, availH, lines)
}

// RenderBackups renders stored pacman.conf backup snapshots for one-key rollback.
func RenderBackups(th theme.Theme, backups []backend.BackupEntry, cursor, width, height int) string {
	boxW, innerW, availH := modalBoxDims(width, height, 50, 86)

	header := []string{ansi.Truncate(th.Title.Render("Repository Config Backups"), innerW, "…")}
	if availH >= 12 {
		header = append(header, "")
	}
	footer := wrapModalLines([]string{
		th.KeyName.Render("j/k") + th.Muted.Render(" select   ") +
			th.KeyName.Render("Enter") + th.Muted.Render(" restore backup   ") +
			th.KeyName.Render("Esc") + th.Muted.Render(" close"),
	}, innerW)
	gapFooter := availH >= 12
	footerRows := len(footer)
	if gapFooter {
		footerRows++
	}
	rowBudget := max(1, availH-len(header)-footerRows)

	lines := make([]string, 0, availH)
	lines = append(lines, header...)
	if len(backups) == 0 {
		lines = append(lines, ansi.Truncate(th.Muted.Render("No backups recorded yet."), innerW, "…"))
	} else {
		off, end, cur := components.ClampWindow(len(backups), cursor, 0, min(12, rowBudget))
		for i := off; i < end; i++ {
			bk := backups[i]
			plain := fmt.Sprintf("%s  %s", bk.Timestamp, bk.Summary)
			if i == cur {
				lines = append(lines, th.RowCursor.Render(ansi.Truncate(th.Icons.Cursor+" "+plain, innerW, "…")))
			} else {
				lines = append(lines, ansi.Truncate("  "+plain, innerW, "…"))
			}
		}
	}
	if gapFooter && len(lines)+len(footer)+1 <= availH {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return renderModalLines(th, boxW, availH, lines)
}

// RenderSettings renders the live settings modal.
func RenderSettings(th theme.Theme, cfg config.Config, cursor, width, height int) string {
	boxW, innerW, availH := modalBoxDims(width, height, 50, 74)

	header := []string{ansi.Truncate(th.Title.Render("Settings"), innerW, "…")}
	if availH >= 13 {
		header = append(header, "")
	}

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
		{"Network Status", boolOnOff(cfg.Network.Enabled)},
		{"Network Style", string(cfg.Network.Style)},
		{"Network Anim", boolOnOff(cfg.Network.Animation)},
	}

	footer := wrapModalLines([]string{
		th.KeyName.Render("j/k") + th.Muted.Render(" field   ") +
			th.KeyName.Render("h/l / Enter / Space") + th.Muted.Render(" cycle   ") +
			th.KeyName.Render("Esc") + th.Muted.Render(" save & close"),
	}, innerW)
	gapFooter := availH >= 13
	footerRows := len(footer)
	if gapFooter {
		footerRows++
	}
	rowBudget := max(1, availH-len(header)-footerRows)

	labelW := 20
	if innerW < 42 {
		labelW = 16
	}
	off, end, cur := components.ClampWindow(len(rows), cursor, 0, rowBudget)
	lines := make([]string, 0, availH)
	lines = append(lines, header...)
	for i := off; i < end; i++ {
		r := rows[i]
		lbl := components.PadRight(r.label+":", labelW)
		text := lbl + "  < " + r.val + " >"
		if i == cur {
			lines = append(lines, th.RowCursor.Render(ansi.Truncate(th.Icons.Cursor+" "+text, innerW, "…")))
		} else {
			lines = append(lines, ansi.Truncate("  "+text, innerW, "…"))
		}
	}
	if gapFooter && len(lines)+len(footer)+1 <= availH {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return renderModalLines(th, boxW, availH, lines)
}

func boolOnOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

// CleanupState captures the active scope and candidate counts for RenderCleanup.
type CleanupState struct {
	Scope       string
	OrphanCount int
	NativeCount int
	PrimaryID   string
	HasAUR      bool
	HasFlatpak  bool
	HasSnap     bool
	Cursor      int
}

func cleanupScopeSummary(st CleanupState) string {
	scope := strings.ToLower(strings.TrimSpace(st.Scope))
	switch scope {
	case "", "all":
		var parts []string
		if st.PrimaryID != "" {
			parts = append(parts, st.PrimaryID)
		}
		if st.HasAUR {
			parts = append(parts, "aur")
		}
		if st.HasFlatpak {
			parts = append(parts, "flatpak")
		}
		if st.HasSnap {
			parts = append(parts, "snap")
		}
		if len(parts) == 0 {
			return "all active backends"
		}
		return strings.Join(parts, " · ")
	case "aur":
		return "AUR helper cache & dependencies (yay/paru)"
	case "flatpak":
		return "Flatpak unused runtimes & extensions (user/system)"
	case "snap":
		return "Snap disabled old revisions (cache cleanup)"
	default:
		return scope + " native package manager"
	}
}

// RenderCleanup renders orphan removal, smart/full cache cleaning, and native reinstallation choices.
func RenderCleanup(th theme.Theme, st CleanupState, width, height int) string {
	maxW := min(max(52, width-6), 78)
	if width < 58 {
		maxW = max(24, width-2)
	}
	if maxW > width {
		maxW = max(12, width)
	}
	innerW := max(16, maxW-6)
	compactH := height > 0 && height <= 15

	var b strings.Builder
	b.WriteString(ansi.Truncate(th.Title.Render("System Cleanup"), innerW, "…") + "\n")
	if !compactH {
		b.WriteString("\n")
	}

	scope := strings.ToLower(strings.TrimSpace(st.Scope))
	scopeLabel := "All Sources"
	if scope != "" && scope != "all" {
		scopeLabel = scope
	}
	scopeRow := th.Muted.Render("Scope:    ") + th.BadgeInfo.Render("< "+scopeLabel+" >")
	if innerW >= 46 {
		scopeRow += th.Muted.Render("  (h/l switch)")
	}
	b.WriteString(ansi.Truncate(scopeRow, innerW, "…") + "\n")
	if !compactH {
		b.WriteString(th.Muted.Render(ansi.Truncate("Includes: "+cleanupScopeSummary(st), innerW, "…")) + "\n\n")
	}

	orphanLabel := fmt.Sprintf("Remove Unused Orphans (%d found)", st.OrphanCount)
	switch scope {
	case "", "all":
		if st.HasFlatpak {
			orphanLabel = fmt.Sprintf("Remove Unused Orphans & Runtimes (%d pkgs)", st.OrphanCount)
		}
	case "aur":
		orphanLabel = "Remove Unused AUR/System Dependencies"
		if st.OrphanCount > 0 {
			orphanLabel = fmt.Sprintf("Remove Unused AUR/System Dependencies (%d)", st.OrphanCount)
		}
	case "flatpak":
		orphanLabel = "Remove Unused Flatpak Runtimes"
	case "snap":
		orphanLabel = "Remove Unused Orphans (N/A for Snap)"
	}

	smartCacheLabel := "Clean Package Cache (Smart Keep)"
	fullCacheLabel := "Purge All Caches (Full Clean)"
	switch scope {
	case "aur":
		smartCacheLabel = "Clean AUR Build Cache (Smart Keep)"
		fullCacheLabel = "Purge Entire AUR Build Cache (Full Clean)"
	case "flatpak":
		smartCacheLabel = "Remove Unused Flatpak Runtimes"
		fullCacheLabel = "Remove Unused Flatpak Runtimes (Full)"
	case "snap":
		smartCacheLabel = "Remove Disabled Snap Revisions"
		fullCacheLabel = "Remove All Disabled Snap Revisions"
	}

	reinstallLabel := "Reinstall All Native Packages"
	if st.NativeCount > 0 {
		reinstallLabel = fmt.Sprintf("Reinstall All Native Packages (%d pkgs)", st.NativeCount)
	}
	options := []string{
		orphanLabel,
		smartCacheLabel,
		fullCacheLabel,
		reinstallLabel,
	}
	for i, opt := range options {
		truncOpt := ansi.Truncate(opt, max(8, innerW-2), "…")
		if i == st.Cursor {
			b.WriteString(th.RowCursor.Render(th.Icons.Cursor+" "+truncOpt) + "\n")
		} else {
			b.WriteString("  " + truncOpt + "\n")
		}
	}

	footer := th.KeyName.Render("j/k") + th.Muted.Render(" select  ") +
		th.KeyName.Render("h/l") + th.Muted.Render(" scope  ") +
		th.KeyName.Render("Enter") + th.Muted.Render(" run  ") +
		th.KeyName.Render("Esc") + th.Muted.Render(" cancel")
	if compactH {
		b.WriteString(ansi.Truncate(footer, innerW, "…"))
	} else {
		b.WriteString("\n" + ansi.Truncate(footer, innerW, "…"))
	}
	return th.ModalBox.Width(maxW).Render(b.String())
}

// RenderSudoPrompt renders the one-time masked sudo password dialog when sudo -n fails.
func RenderSudoPrompt(th theme.Theme, input textinput.Model, errMsg string, width, height int) string {
	boxW, innerW, availH := modalBoxDims(width, height, 44, 68)

	lines := []string{ansi.Truncate(th.Title.Render("Administrator Authentication"), innerW, "…")}
	if availH >= 11 {
		lines = append(lines, "")
	}
	promptMsg := "Enter sudo password to execute transaction cleanly:"
	if innerW < 42 {
		promptMsg = "Enter sudo password:"
	}
	lines = append(lines, wrapModalLines([]string{promptMsg}, innerW)...)
	if availH >= 12 {
		lines = append(lines, "")
	}
	lines = append(lines, "  "+ansi.Truncate(input.View(), max(10, innerW-2), ""))

	var errLines []string
	if errMsg != "" {
		if availH >= 13 {
			errLines = append(errLines, "")
		}
		errLines = append(errLines, wrapModalLines([]string{th.BadgeDanger.Render(errMsg)}, innerW)...)
	}
	footer := wrapModalLines([]string{
		th.KeyName.Render("Enter") + th.Muted.Render(" authenticate   ") +
			th.KeyName.Render("Esc") + th.Muted.Render(" cancel"),
	}, innerW)
	gapFooter := availH >= 11

	// Ensure input and footer stay pinned even if error text wraps.
	maxErr := max(0, availH-len(lines)-len(footer)-boolToInt(gapFooter))
	if len(errLines) > maxErr {
		errLines = errLines[:maxErr]
	}
	lines = append(lines, errLines...)
	if gapFooter && len(lines)+len(footer)+1 <= availH {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return renderModalLines(th, boxW, availH, lines)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

var helpShortcutPairs = [][2]string{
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

// HelpMaxScroll returns the maximum scroll offset for RenderHelpView at width x height.
func HelpMaxScroll(width, height int) int {
	_, innerW, availH := modalBoxDims(width, height, 56, 86)
	headerRows := 1
	if availH >= 24 {
		headerRows++
	}
	footerRows := 1
	if innerW < 34 {
		footerRows = 2
	}
	if availH >= 24 {
		footerRows++
	}
	rowBudget := max(1, availH-headerRows-footerRows)
	return max(0, len(helpShortcutPairs)-rowBudget)
}

// RenderHelp renders the concise Vim-first keyboard shortcut reference.
func RenderHelp(th theme.Theme, width, height int) string {
	return RenderHelpView(th, 0, width, height)
}

// RenderHelpView renders the scrollable Vim-first keyboard shortcut reference bounded to width x height.
func RenderHelpView(th theme.Theme, scroll, width, height int) string {
	boxW, innerW, availH := modalBoxDims(width, height, 56, 86)

	header := []string{ansi.Truncate(th.Title.Render("Keyboard Shortcuts (Vim-First)"), innerW, "…")}
	if availH >= 24 {
		header = append(header, "")
	}

	footerHint := th.Muted.Render("Press Esc or ? to close")
	if len(helpShortcutPairs) > max(1, availH-len(header)-2) {
		footerHint = th.KeyName.Render("j/k") + th.Muted.Render(" scroll   ") + th.KeyName.Render("Esc / ?") + th.Muted.Render(" close")
	}
	footer := wrapModalLines([]string{footerHint}, innerW)
	gapFooter := availH >= 24
	footerRows := len(footer)
	if gapFooter {
		footerRows++
	}
	rowBudget := max(1, availH-len(header)-footerRows)

	maxScroll := max(0, len(helpShortcutPairs)-rowBudget)
	scroll = min(max(0, scroll), maxScroll)
	end := min(len(helpShortcutPairs), scroll+rowBudget)

	keyW := 18
	if innerW < 52 {
		keyW = 14
	}
	lines := make([]string, 0, availH)
	lines = append(lines, header...)
	for i := scroll; i < end; i++ {
		p := helpShortcutPairs[i]
		keyCol := th.KeyName.Render(components.PadRight(p[0], keyW))
		line := "  " + keyCol + " " + p[1]
		lines = append(lines, ansi.Truncate(line, innerW, "…"))
	}
	if gapFooter && len(lines)+len(footer)+1 <= availH {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return renderModalLines(th, boxW, availH, lines)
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
			if rec.Operation != "session" && rec.Event != "tx_start" {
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
	if width < 66 {
		maxW = max(24, width-2)
	}
	if maxW > width {
		maxW = max(12, width)
	}
	innerW := max(16, maxW-6)
	availLines := max(4, height-4)
	compactH := availLines <= 16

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

	var top []string
	titleStr := th.Title.Render("Operation History") + "  " + strings.Join(pills, " ")
	if innerW >= 54 {
		titleStr = th.Title.Render("Operation & Install History Log") + "   " + strings.Join(pills, " ")
	}
	top = append(top, ansi.Truncate(titleStr, innerW, "…"))
	if !compactH {
		top = append(top, "")
	}

	var bottom []string
	entries := FilterHistoryEntries(allEntries, filter)
	if len(entries) > 0 {
		if cursor < 0 {
			cursor = 0
		}
		if cursor >= len(entries) {
			cursor = len(entries) - 1
		}
		sel := entries[cursor]
		if !compactH {
			bottom = append(bottom, th.Muted.Render(fmt.Sprintf("  Entry %d of %d", cursor+1, len(entries))))
			bottom = append(bottom, th.Rule.Render(strings.Repeat("─", innerW)))
		}
		meta := fmt.Sprintf("Event: %s · Mode: %s", sel.Event, sel.Mode)
		if sel.ExitCode != 0 {
			meta += fmt.Sprintf(" · Exit: %d", sel.ExitCode)
		}
		if sel.Signal != "" {
			meta += " · Signal: " + sel.Signal
		}
		bottom = append(bottom, ansi.Truncate(th.Subtitle.Render(meta), innerW, "…"))
		if sel.Command != "" && (!compactH || sel.ErrorDetail == "") {
			bottom = append(bottom, ansi.Truncate(th.Muted.Render("Cmd: ")+sel.Command, innerW, "…"))
		}
		if len(sel.Packages) > 0 && !compactH {
			bottom = append(bottom, ansi.Truncate(th.Muted.Render("Pkgs: ")+strings.Join(sel.Packages, ", "), innerW, "…"))
		} else if len(sel.Targets) > 0 && !compactH {
			bottom = append(bottom, ansi.Truncate(th.Muted.Render("Targets: ")+strings.Join(sel.Targets, ", "), innerW, "…"))
		}
		if sel.ErrorDetail != "" {
			bottom = append(bottom, ansi.Truncate(th.BadgeDanger.Render("Error: "+sel.ErrorDetail), innerW, "…"))
		}
	}
	if !compactH {
		if textLogPath != "" {
			bottom = append(bottom, ansi.Truncate(th.Muted.Render("Text : "+textLogPath), innerW, "…"))
		}
		if jsonLogPath != "" {
			bottom = append(bottom, ansi.Truncate(th.Muted.Render("JSONL: "+jsonLogPath), innerW, "…"))
		}
		bottom = append(bottom, "")
	}
	footer := th.KeyName.Render("j/k") + th.Muted.Render(" scroll   ") +
		th.KeyName.Render("f / h / l") + th.Muted.Render(" filter   ") +
		th.KeyName.Render("Esc / o") + th.Muted.Render(" close")
	bottom = append(bottom, ansi.Truncate(footer, innerW, "…"))

	rowBudget := availLines - len(top) - len(bottom)
	if len(entries) == 0 {
		rowBudget = max(1, rowBudget)
		var lines []string
		lines = append(lines, top...)
		lines = append(lines, ansi.Truncate(th.Muted.Render("No matching runs or operations recorded."), innerW, "…"))
		lines = append(lines, bottom...)
		if len(lines) > availLines {
			lines = lines[:availLines]
		}
		return th.ModalBox.Width(maxW).Render(strings.Join(lines, "\n"))
	}

	if rowBudget < 2 {
		// Reclaim non-essential bottom detail rows on extreme terminal heights.
		keep := max(1, availLines-len(top)-2)
		if keep < len(bottom) {
			bottom = bottom[len(bottom)-min(len(bottom), 2):]
		}
		rowBudget = max(2, availLines-len(top)-len(bottom))
	}
	maxRows := min(11, rowBudget)
	start := 0
	if cursor >= maxRows {
		start = cursor - maxRows + 1
	}
	end := min(len(entries), start+maxRows)

	var lines []string
	lines = append(lines, top...)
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
		if i == cursor {
			active := fmt.Sprintf("%s %s  %-11s  %-15s %s%s", th.Icons.Cursor, ts, status, op, detail, durStr)
			lines = append(lines, th.RowActiveRow.Render(ansi.Truncate(active, innerW, "…")))
		} else {
			lines = append(lines, ansi.Truncate("  "+line, innerW, "…"))
		}
	}
	lines = append(lines, bottom...)
	if len(lines) > availLines {
		excess := len(lines) - availLines
		rowStart := len(top)
		rowCount := end - start
		if excess < rowCount {
			lines = append(lines[:rowStart+rowCount-excess], lines[rowStart+rowCount:]...)
		} else {
			lines = lines[len(lines)-availLines:]
		}
	}
	return th.ModalBox.Width(maxW).Render(strings.Join(lines, "\n"))
}

// Package components implements reusable Bubble Tea rendering primitives.
package components

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// TabID identifies one of the 4 primary screens.
type TabID int

const (
	TabInstall TabID = iota
	TabRemove
	TabUpdates
	TabRepos
)

// HeaderState holds summary values rendered in the top navigation bar.
type HeaderState struct {
	DistroLabel string
	ActiveTab   TabID
	UpdateCount int
	Interactive bool
	DryRun      bool
	Syncing     bool
	SyncSpinner string
	StatusNote  string
	TotalShown  int
}

// RenderHeader renders the compact top bar with tabs and live status badges.
func RenderHeader(th theme.Theme, width int, st HeaderState) string {
	leftBrand := th.Title.Render(appmeta.Name) + " " + th.Muted.Render(st.DistroLabel)

	updatesTitle := "3 Updates"
	if st.UpdateCount > 0 {
		updatesTitle = fmt.Sprintf("3 Updates (%d)", st.UpdateCount)
	}
	tabs := []struct {
		id    TabID
		label string
	}{
		{TabInstall, "1 Install"},
		{TabRemove, "2 Remove"},
		{TabUpdates, updatesTitle},
		{TabRepos, "4 Repos"},
	}

	var tabParts []string
	for _, tab := range tabs {
		if tab.id == st.ActiveTab {
			tabParts = append(tabParts, th.TabActive.Render(tab.label))
		} else {
			tabParts = append(tabParts, th.TabInactive.Render(tab.label))
		}
	}
	tabRow := strings.Join(tabParts, " ")

	var rightBadges []string
	if st.DryRun {
		rightBadges = append(rightBadges, th.BadgeWarn.Render("[DRY-RUN]"))
	}
	if st.Interactive {
		rightBadges = append(rightBadges, th.BadgeInfo.Render("[Interactive PTY]"))
	} else {
		rightBadges = append(rightBadges, th.Muted.Render("[Non-Interactive]"))
	}
	if st.Syncing {
		rightBadges = append(rightBadges, th.BadgeInfo.Render(st.SyncSpinner+" Syncing"))
	} else if st.StatusNote != "" {
		rightBadges = append(rightBadges, th.Muted.Render(st.StatusNote))
	} else if st.TotalShown > 0 {
		rightBadges = append(rightBadges, th.Muted.Render(fmt.Sprintf("%d items", st.TotalShown)))
	}
	rightStr := strings.Join(rightBadges, " ")

	topLine := joinSpaceBetween(leftBrand, rightStr, width)
	if width < 80 {
		return topLine + "\n" + ansi.Truncate(tabRow, width, "…")
	}
	return topLine + "\n" + tabRow
}

// RenderDetailCard renders structured metadata for a selected package without spawning
// external formatters, keeping wrapped continuation lines aligned to the value column.
func RenderDetailCard(th theme.Theme, pkg *backend.Package, loading bool, width, height int) string {
	if pkg == nil {
		return th.Muted.Render("Select a package to inspect details.")
	}

	const labelColW = 14
	innerW := max(26, width-4)
	valW := max(12, innerW-labelColW)
	indentPad := strings.Repeat(" ", labelColW)

	var lines []string
	appendWrapped := func(s string) {
		rendered := lipgloss.NewStyle().Width(innerW).Render(s)
		lines = append(lines, strings.Split(rendered, "\n")...)
	}

	title := pkg.Key.Name
	if pkg.Key.Repo != "" {
		title = fmt.Sprintf("%s/%s", pkg.Key.Repo, pkg.Key.Name)
	}
	header := th.Title.Render(title)
	if pkg.Protected {
		header += "  " + th.BadgeDanger.Render(th.Icons.Protected+" Protected")
	}
	lines = append(lines, header)

	if pkg.Description != "" {
		appendWrapped(pkg.Description)
	}
	lines = append(lines, "")

	writeKV := func(label, val string) {
		if val == "" {
			return
		}
		wrapped := lipgloss.NewStyle().Width(valW).Render(val)
		parts := strings.Split(wrapped, "\n")
		lbl := th.Muted.Render(fmt.Sprintf("%-13s", label+":")) + " "
		lines = append(lines, lbl+parts[0])
		for _, cont := range parts[1:] {
			lines = append(lines, indentPad+cont)
		}
	}

	writeKV("Version", th.RowNormal.Render(pkg.Version))
	if pkg.Installed {
		instStr := th.BadgeInstall.Render(th.Icons.Installed + " Installed (" + pkg.InstalledVersion + ")")
		if pkg.Reason != backend.ReasonUnknown {
			instStr += " " + th.Muted.Render("["+pkg.Reason.String()+"]")
		}
		writeKV("Status", instStr)
	} else {
		writeKV("Status", th.RowNormal.Render("Not installed"))
	}
	if pkg.Upgradable {
		writeKV("Upgrade", th.BadgeUpdate.Render(pkg.InstalledVersion+" -> "+pkg.Version))
	}
	if pkg.Orphan {
		writeKV("Orphan", th.BadgeWarn.Render("Unused dependency"))
	}
	if pkg.ProtectReason != "" {
		writeKV("Protection", th.BadgeDanger.Render(pkg.ProtectReason))
	}
	if pkg.DownloadSize > 0 {
		writeKV("Download", th.RowNormal.Render(arch.FormatBytes(pkg.DownloadSize)))
	}
	if pkg.InstalledSize > 0 {
		writeKV("Installed Sz", th.RowNormal.Render(arch.FormatBytes(pkg.InstalledSize)))
	}
	if len(pkg.Licenses) > 0 {
		writeKV("License", th.RowNormal.Render(strings.Join(pkg.Licenses, ", ")))
	}
	if pkg.URL != "" {
		writeKV("URL", th.BadgeInfo.Render(pkg.URL))
	}
	if len(pkg.DependsOn) > 0 {
		writeKV("Depends On", th.RowNormal.Render(strings.Join(pkg.DependsOn, ", ")))
	}
	if len(pkg.Conflicts) > 0 {
		writeKV("Conflicts", th.BadgeWarn.Render(strings.Join(pkg.Conflicts, ", ")))
	}
	if len(pkg.OptionalDeps) > 0 {
		lines = append(lines, th.Muted.Render("Optional Deps:"))
		limit := min(6, len(pkg.OptionalDeps))
		optW := max(10, innerW-4)
		for i := 0; i < limit; i++ {
			optWrapped := strings.Split(lipgloss.NewStyle().Width(optW).Render(pkg.OptionalDeps[i]), "\n")
			lines = append(lines, "  "+th.Muted.Render(th.Icons.Bullet)+" "+optWrapped[0])
			for _, cont := range optWrapped[1:] {
				lines = append(lines, "    "+cont)
			}
		}
		if len(pkg.OptionalDeps) > limit {
			lines = append(lines, th.Muted.Render(fmt.Sprintf("  ... +%d more", len(pkg.OptionalDeps)-limit)))
		}
	}
	if loading && !pkg.DetailLoaded {
		lines = append(lines, "", th.Muted.Render("Loading full package details..."))
	}

	maxLines := max(1, height-2)
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return strings.Join(lines, "\n")
}

// RenderQueueFooter renders the bottom persistent queue summary and contextual Vim hint line.
func RenderQueueFooter(
	th theme.Theme,
	width int,
	installCount, removeCount, upgradeCount int,
	hasSysUpgrade bool,
	hints string,
) string {
	var parts []string
	if installCount > 0 {
		parts = append(parts, th.BadgeInstall.Render(fmt.Sprintf("+%d install", installCount)))
	}
	if removeCount > 0 {
		parts = append(parts, th.BadgeRemove.Render(fmt.Sprintf("-%d remove", removeCount)))
	}
	if upgradeCount > 0 {
		parts = append(parts, th.BadgeUpdate.Render(fmt.Sprintf("~%d upgrade", upgradeCount)))
	}
	if hasSysUpgrade {
		parts = append(parts, th.BadgeUpdate.Render("~System Upgrade (-Syu)"))
	}

	var queueLine string
	if len(parts) > 0 {
		left := th.QueueBar.Render("Queue: ") + strings.Join(parts, th.Muted.Render(" · "))
		right := th.KeyName.Render("Enter") + th.Muted.Render(" confirm  ") + th.KeyName.Render("x/u") + th.Muted.Render(" unselect all")
		queueLine = joinSpaceBetween(left, right, width)
	} else {
		queueLine = th.Muted.Render("Queue empty — Space to select · Tab to switch tabs · U for system update")
	}

	hintLine := ansi.Truncate(th.FooterHint.Render(hints), width, "…")
	return queueLine + "\n" + hintLine
}

// ClampWindow computes the visible slice [start, end) around cursor within height rows.
func ClampWindow(total, cursor, offset, height int) (int, int, int) {
	if total <= 0 || height <= 0 {
		return 0, 0, 0
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= total {
		cursor = total - 1
	}
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+height {
		offset = cursor - height + 1
	}
	if offset < 0 {
		offset = 0
	}
	end := min(total, offset+height)
	return offset, end, cursor
}

// PadRight truncates or pads text cleanly to visual width w.
func PadRight(s string, w int) string {
	if w <= 0 {
		return ""
	}
	trunc := ansi.Truncate(s, w, "…")
	vis := lipgloss.Width(trunc)
	if vis < w {
		return trunc + strings.Repeat(" ", w-vis)
	}
	return trunc
}

func joinSpaceBetween(left, right string, width int) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if lw+rw+1 >= width {
		return ansi.Truncate(left+" "+right, width, "…")
	}
	return left + strings.Repeat(" ", width-lw-rw) + right
}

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
	"github.com/white-wolf-err/pkgmgr/internal/config"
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
	Variant     config.UIVariant
	ActiveTab   TabID
	UpdateCount int
	Interactive bool
	DryRun      bool
	Syncing     bool
	SyncSpinner string
	StatusNote  string
	TotalShown  int
}

// RenderHeader renders the top navigation bar adapted to the active UIVariant.
func RenderHeader(th theme.Theme, width int, st HeaderState) string {
	leftBrand := th.Title.Render(appmeta.Name) + " " + th.Subtitle.Render(st.DistroLabel)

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

	var rightBadges []string
	if st.DryRun {
		rightBadges = append(rightBadges, th.BadgeWarn.Render("[DRY-RUN]"))
	}
	if st.Variant != "" {
		rightBadges = append(rightBadges, th.BadgeInfo.Render("["+string(st.Variant)+"]"))
	}
	if st.Interactive {
		rightBadges = append(rightBadges, th.BadgeWarn.Render("[PTY]"))
	} else {
		rightBadges = append(rightBadges, th.Muted.Render("[Non-Interactive]"))
	}
	if st.Syncing {
		rightBadges = append(rightBadges, th.BadgeInfo.Render(st.SyncSpinner+" Syncing"))
	} else if st.StatusNote != "" {
		rightBadges = append(rightBadges, th.BadgeInfo.Render(st.StatusNote))
	} else if st.TotalShown > 0 {
		rightBadges = append(rightBadges, th.Subtitle.Render(fmt.Sprintf("%d items", st.TotalShown)))
	}
	rightStr := strings.Join(rightBadges, " ")

	var tabParts []string
	for _, tab := range tabs {
		switch st.Variant {
		case config.VariantMinimal:
			if tab.id == st.ActiveTab {
				tabParts = append(tabParts, th.TabActive.Render(tab.label))
			} else {
				tabParts = append(tabParts, th.TabInactive.Render(tab.label))
			}
		case config.VariantCompact:
			if tab.id == st.ActiveTab {
				tabParts = append(tabParts, th.TabPillActive.Render(tab.label))
			} else {
				tabParts = append(tabParts, th.TabInactive.Render(tab.label))
			}
		default: // modern & workbench
			if tab.id == st.ActiveTab {
				tabParts = append(tabParts, th.TabPillActive.Render(tab.label))
			} else {
				tabParts = append(tabParts, th.TabPillInactive.Render(tab.label))
			}
		}
	}

	if st.Variant == config.VariantCompact && width >= 100 {
		tabRow := strings.Join(tabParts, " ")
		compact := leftBrand + "  " + th.Rule.Render("│") + "  " + tabRow
		return joinSpaceBetween(compact, rightStr, width)
	}

	tabSep := " "
	if st.Variant == config.VariantMinimal {
		tabSep = th.Muted.Render("·")
	}
	tabRow := strings.Join(tabParts, tabSep)
	topLine := joinSpaceBetween(leftBrand, rightStr, width)
	return topLine + "\n" + ansi.Truncate(tabRow, width, "…")
}

// RenderTitledPanel draws a rounded box with title and right-side counter embedded
// directly into the top border line (Lazygit / Btop style).
func RenderTitledPanel(th theme.Theme, title, rightMeta, body string, width, height int, active bool) string {
	w := max(12, width)
	h := max(4, height)
	innerW := max(1, w-4)
	innerH := max(1, h-2)

	borderStyle := th.Muted
	titleStyle := th.Subtitle
	if active {
		borderStyle = th.Title
		titleStyle = th.Title
	}

	var topFill strings.Builder
	leftTitle := ""
	if title != "" {
		leftTitle = " " + titleStyle.Render(title) + " "
	}
	rightTag := ""
	if rightMeta != "" {
		rightTag = " " + th.Muted.Render(rightMeta) + " "
	}
	usedW := lipgloss.Width(leftTitle) + lipgloss.Width(rightTag)
	dashCount := max(0, w-2-usedW)
	leftDash := 1
	if dashCount < 1 {
		leftDash = 0
	}
	midDash := max(0, dashCount-leftDash-1)
	rightDash := max(0, dashCount-leftDash-midDash)

	topFill.WriteString(borderStyle.Render("╭" + strings.Repeat("─", leftDash)))
	topFill.WriteString(leftTitle)
	topFill.WriteString(borderStyle.Render(strings.Repeat("─", midDash)))
	topFill.WriteString(rightTag)
	topFill.WriteString(borderStyle.Render(strings.Repeat("─", rightDash) + "╮"))

	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) > innerH {
		bodyLines = bodyLines[:innerH]
	}
	for len(bodyLines) < innerH {
		bodyLines = append(bodyLines, "")
	}

	vBar := borderStyle.Render("│")
	var out []string
	out = append(out, ansi.Truncate(topFill.String(), w, ""))
	for _, line := range bodyLines {
		padded := PadRight(line, innerW)
		out = append(out, vBar+" "+padded+" "+vBar)
	}
	out = append(out, borderStyle.Render("╰"+strings.Repeat("─", max(0, w-2))+"╯"))
	return strings.Join(out, "\n")
}

// RenderHairlinePanel draws a borderless editorial panel with a clean title rule.
func RenderHairlinePanel(th theme.Theme, title, rightMeta, body string, width, height int, active bool) string {
	w := max(12, width)
	h := max(4, height)
	innerH := max(1, h-2)

	tStyle := th.Subtitle
	if active {
		tStyle = th.Title
	}
	head := joinSpaceBetween(tStyle.Render(title), th.Muted.Render(rightMeta), w)
	rule := th.Rule.Render(strings.Repeat("─", w))

	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) > innerH {
		bodyLines = bodyLines[:innerH]
	}
	for len(bodyLines) < innerH {
		bodyLines = append(bodyLines, "")
	}
	for i := range bodyLines {
		bodyLines[i] = PadRight(bodyLines[i], w)
	}

	out := make([]string, 0, h)
	out = append(out, head, rule)
	out = append(out, bodyLines...)
	return strings.Join(out, "\n")
}

// AttachScrollbar appends a proportional vertical scrollbar column to list lines.
func AttachScrollbar(th theme.Theme, content string, total, offset, height, width int) string {
	lines := strings.Split(content, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}

	contentW := max(4, width-2)
	if total <= height || height <= 0 {
		for i := range lines {
			lines[i] = PadRight(lines[i], width)
		}
		return strings.Join(lines, "\n")
	}

	thumbSize := max(1, (height*height)/total)
	if thumbSize > height {
		thumbSize = height
	}
	maxOff := max(1, total-height)
	thumbStart := (offset * (height - thumbSize)) / maxOff
	thumbEnd := thumbStart + thumbSize

	for i := 0; i < height; i++ {
		bar := th.ScrollTrack.Render(th.Icons.ScrollBack)
		if i >= thumbStart && i < thumbEnd {
			bar = th.ScrollThumb.Render(th.Icons.ScrollBar)
		}
		lines[i] = PadRight(lines[i], contentW) + " " + bar
	}
	return strings.Join(lines, "\n")
}

// RenderDetailCard renders structured metadata for a selected package without spawning
// external formatters, keeping wrapped continuation lines aligned to the value column.
func RenderDetailCard(th theme.Theme, pkg *backend.Package, loading bool, width, height int, compact bool) string {
	if pkg == nil {
		return th.Muted.Render("Select a package to inspect details.")
	}

	const labelColW = 14
	innerW := max(26, width)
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
	if pkg.Installed {
		header += "  " + th.BadgeInstall.Render("["+th.Icons.Installed+" Installed]")
	}
	if pkg.Upgradable {
		header += "  " + th.BadgeUpdate.Render("["+th.Icons.Update+" Update]")
	}
	if pkg.Protected {
		header += "  " + th.BadgeDanger.Render("["+th.Icons.Protected+" Protected]")
	}
	lines = append(lines, header)

	if pkg.Description != "" {
		appendWrapped(th.RowNormal.Render(pkg.Description))
	}
	if !compact {
		lines = append(lines, th.Rule.Render(strings.Repeat("─", min(innerW, 44))))
	}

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
			instStr += " " + th.Subtitle.Render("["+pkg.Reason.String()+"]")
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
	if !compact && len(pkg.Licenses) > 0 {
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
	if !compact && len(pkg.OptionalDeps) > 0 {
		lines = append(lines, th.Muted.Render("Optional Deps:"))
		limit := min(6, len(pkg.OptionalDeps))
		optW := max(10, innerW-4)
		for i := 0; i < limit; i++ {
			optWrapped := strings.Split(lipgloss.NewStyle().Width(optW).Render(pkg.OptionalDeps[i]), "\n")
			lines = append(lines, "  "+th.Muted.Render(th.Icons.Bullet)+" "+th.RowNormal.Render(optWrapped[0]))
			for _, cont := range optWrapped[1:] {
				lines = append(lines, "    "+th.RowNormal.Render(cont))
			}
		}
		if len(pkg.OptionalDeps) > limit {
			lines = append(lines, th.Muted.Render(fmt.Sprintf("  ... +%d more", len(pkg.OptionalDeps)-limit)))
		}
	}
	if loading && !pkg.DetailLoaded {
		lines = append(lines, "", th.BadgeInfo.Render("Loading full package details..."))
	}

	maxLines := max(1, height)
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return strings.Join(lines, "\n")
}

// RenderQueueFooter renders the bottom persistent queue summary and keycap HUD strip.
func RenderQueueFooter(
	th theme.Theme,
	width int,
	installCount, removeCount, upgradeCount int,
	hasSysUpgrade bool,
	hintPairs [][2]string,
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
		right := th.Keycap.Render("[Enter]") + " " + th.Subtitle.Render("confirm") + "  " +
			th.Keycap.Render("[x/u]") + " " + th.Subtitle.Render("unselect all")
		queueLine = joinSpaceBetween(left, right, width)
	} else {
		queueLine = th.Muted.Render("Queue empty — Space to select · Tab to switch tabs · U for system update")
	}

	var keyParts []string
	for _, p := range hintPairs {
		keyParts = append(keyParts, th.Keycap.Render("["+p[0]+"]")+" "+th.FooterHint.Render(p[1]))
	}
	hintLine := ansi.Truncate(strings.Join(keyParts, "  "), width, "…")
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

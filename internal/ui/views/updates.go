package views

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// RenderUpdatesBar renders the summary banner and quick-action hints for Updates.
func RenderUpdatesBar(th theme.Theme, updates []backend.UpdateItem, sysUpgradeQueued bool, width, height int, compactChrome bool) string {
	var body string
	if len(updates) == 0 {
		body = th.BadgeInstall.Render(th.Icons.Check+" System is up to date") +
			"   " + th.Keycap.Render("[R]") + " " + th.Muted.Render("Check again") +
			"  " + th.Keycap.Render("[U]") + " " + th.Muted.Render("Force -Syu") +
			"  " + th.Keycap.Render("[c]") + " " + th.Muted.Render("Clean cache")
	} else {
		status := th.BadgeUpdate.Render(fmt.Sprintf("%d package update(s) available", len(updates)))
		if sysUpgradeQueued {
			status += "  " + th.BadgeInstall.Render("[Full System Update Queued]")
		}
		body = status + "   " + th.Keycap.Render("[U]") + " " + th.Subtitle.Render("System Update") + "  " +
			th.Keycap.Render("[a]") + " " + th.Subtitle.Render("Select all") + "  " +
			th.Keycap.Render("[c]") + " " + th.Subtitle.Render("Clean cache")
	}
	if compactChrome || height < 22 {
		return " " + ansi.Truncate(body, max(16, width-1), "…")
	}
	return components.RenderTitledPanel(th, "System Updates", "", body, width, 3, false)
}

// RenderUpdatesList renders pending package updates with old -> new version deltas,
// download sizes, descriptions (when space allows), and a polished cursor bar.
func RenderUpdatesList(
	th theme.Theme,
	updates []backend.UpdateItem,
	cursor int,
	offset int,
	height int,
	width int,
	showDesc bool,
	queued func(backend.PkgKey) bool,
) (string, int, int) {
	if len(updates) == 0 {
		return th.Muted.Render("No pending package updates.\nPress R to refresh or U to run full system upgrade."), 0, 0
	}

	hdrRows := ListHeaderRows(height)
	dataH := max(1, height-hdrRows)
	off, end, cur := components.ClampWindow(len(updates), cursor, offset, dataH)
	innerW := max(26, width-2)

	repoW := 10
	deltaW := min(28, max(16, (innerW*30)/100))
	if innerW < 54 {
		repoW = 8
		deltaW = 16
	}
	showSize := innerW >= 59
	sizeW := 0
	if showSize {
		sizeW = 7
	}

	fixedNonDesc := 3 + repoW + 1 + 1 + deltaW
	if showSize {
		fixedNonDesc += sizeW + 1
	}
	visibleNames := make([]string, 0, end-off)
	for rowIdx := off; rowIdx < end; rowIdx++ {
		visibleNames = append(visibleNames, updates[rowIdx].Key.Name)
	}
	nameW, descW := computeNameDescWidths(visibleNames, fixedNonDesc, showDesc, innerW, 24, 40, 20)

	var lines []string
	if hdrRows > 0 {
		hdrCols := fmt.Sprintf("   %s %s",
			components.PadRight("REPO", repoW),
			components.PadRight("PACKAGE", nameW),
		)
		if descW > 0 {
			hdrCols += " " + components.PadRight("DESCRIPTION", descW)
		}
		hdrCols += " " + components.PadRight("CURRENT -> NEW", deltaW)
		if showSize {
			hdrCols += " " + components.PadRight("SIZE", sizeW)
		}
		lines = append(lines, th.TableHeader.Render(components.PadRight(hdrCols, innerW)))
	}

	for rowIdx := off; rowIdx < end; rowIdx++ {
		u := updates[rowIdx]
		isCursor := rowIdx == cur

		markPlain, markStyled, nameStyle := queuedMarkStyle(th, backend.OpUpgrade, queued(u.Key))

		repo := u.Key.Repo
		if repo == "" {
			repo = "repo"
		}
		repoStr := components.PadRight("["+repo+"]", repoW)
		nameStr := components.PadRight(u.Key.Name, nameW)
		delta := u.CurrentVersion + " -> " + u.NewVersion
		if u.Ignored {
			delta += " [ignored]"
		}
		deltaStr := components.PadRight(delta, deltaW)

		szPlain := ""
		if showSize {
			szLabel := arch.FormatCompactBytes(u.DownloadSize)
			if szLabel == "" {
				szLabel = "-"
			}
			szPlain = components.PadRight(szLabel, sizeW)
		}

		descPlain := ""
		if descW > 0 {
			d := u.Description
			if d == "" {
				d = "—"
			}
			descPlain = components.PadRight(d, descW)
		}

		if isCursor {
			rowPlain := th.Icons.Cursor + markPlain + " " + repoStr + " " + nameStr
			if descW > 0 {
				rowPlain += " " + descPlain
			}
			rowPlain += " " + deltaStr
			if showSize {
				rowPlain += " " + szPlain
			}
			lines = append(lines, th.RowActiveRow.Render(components.PadRight(rowPlain, innerW)))
			continue
		}

		repoStyled := th.BadgeRepo.Render(repoStr)
		if repo == "aur" {
			repoStyled = th.BadgeInfo.Render(repoStr)
		}

		var b strings.Builder
		b.WriteString(" ")
		b.WriteString(markStyled)
		b.WriteString(" ")
		b.WriteString(repoStyled)
		b.WriteString(" ")
		b.WriteString(nameStyle.Render(nameStr))
		if descW > 0 {
			b.WriteString(" ")
			b.WriteString(th.Muted.Render(descPlain))
		}
		b.WriteString(" ")
		b.WriteString(th.BadgeUpdate.Render(deltaStr))
		if showSize {
			b.WriteString(" ")
			b.WriteString(th.Muted.Render(szPlain))
		}
		lines = append(lines, ansi.Truncate(b.String(), innerW, "…"))
	}
	body := components.AttachScrollbar(th, strings.Join(lines, "\n"), len(updates)+hdrRows, off, height, width)
	return body, off, cur
}

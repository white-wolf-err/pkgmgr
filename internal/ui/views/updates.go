package views

import (
	"fmt"
	"strings"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// RenderUpdatesBar renders the summary banner and quick-action hints for Updates.
func RenderUpdatesBar(th theme.Theme, updates []backend.UpdateItem, sysUpgradeQueued bool) string {
	if len(updates) == 0 {
		return th.BadgeInstall.Render(th.Icons.Check+" System is up to date") +
			"   " + th.Keycap.Render("[R]") + " " + th.Muted.Render("Check again") +
			"  " + th.Keycap.Render("[U]") + " " + th.Muted.Render("Force -Syu") +
			"  " + th.Keycap.Render("[c]") + " " + th.Muted.Render("Clean cache")
	}
	status := th.BadgeUpdate.Render(fmt.Sprintf("%d package update(s) available", len(updates)))
	if sysUpgradeQueued {
		status += "  " + th.BadgeInstall.Render("[Full System Update Queued]")
	}
	return status + "   " + th.Keycap.Render("[U]") + " " + th.Subtitle.Render("System Update") + "  " +
		th.Keycap.Render("[a]") + " " + th.Subtitle.Render("Select all") + "  " +
		th.Keycap.Render("[c]") + " " + th.Subtitle.Render("Clean cache")
}

// RenderUpdatesList renders pending package updates with old -> new version deltas.
func RenderUpdatesList(
	th theme.Theme,
	updates []backend.UpdateItem,
	cursor int,
	offset int,
	height int,
	width int,
	queued func(backend.PkgKey) bool,
) (string, int, int) {
	if len(updates) == 0 {
		return th.Muted.Render("No pending package updates.\nPress R to refresh or U to run full system sync (-Syu)."), 0, 0
	}

	off, end, cur := components.ClampWindow(len(updates), cursor, offset, height)
	innerW := max(26, width-2)

	repoW := 11
	deltaW := min(30, max(18, (innerW*35)/100))
	if innerW < 60 {
		repoW = 9
		deltaW = 18
	}
	nameW := max(10, innerW-4-repoW-deltaW-3)

	var lines []string
	for rowIdx := off; rowIdx < end; rowIdx++ {
		u := updates[rowIdx]
		isCursor := rowIdx == cur

		cursorGlyph := " "
		if isCursor {
			cursorGlyph = th.RowRail.Render(th.Icons.Rail)
		}
		mark := " "
		if queued(u.Key) {
			mark = th.BadgeUpdate.Render("~")
		}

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

		nameStyled := th.RowNormal.Render(nameStr)
		if isCursor {
			nameStyled = th.RowActiveName.Render(nameStr)
		}

		lines = append(lines, fmt.Sprintf("%s%s %s %s %s",
			cursorGlyph,
			mark,
			th.BadgeRepo.Render(repoStr),
			nameStyled,
			th.BadgeUpdate.Render(deltaStr),
		))
	}
	body := components.AttachScrollbar(th, strings.Join(lines, "\n"), len(updates), off, height, width)
	return body, off, cur
}

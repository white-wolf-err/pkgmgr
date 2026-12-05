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
			"   " + th.Muted.Render("[R] Check again · [U] Force -Syu · [c] Clean cache")
	}
	status := th.BadgeUpdate.Render(fmt.Sprintf("%d package update(s) available", len(updates)))
	if sysUpgradeQueued {
		status += "  " + th.BadgeInstall.Render("[Full System Update Queued]")
	}
	return status + "   " + th.KeyName.Render("U") + th.Muted.Render(" Full System Update  ") +
		th.KeyName.Render("a") + th.Muted.Render(" Select all  ") +
		th.KeyName.Render("c") + th.Muted.Render(" Clean cache")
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
	innerW := max(24, width)

	repoW := 10
	deltaW := 26
	if innerW < 60 {
		repoW = 8
		deltaW = 18
	}
	nameW := max(10, innerW-4-repoW-deltaW-3)

	var lines []string
	for rowIdx := off; rowIdx < end; rowIdx++ {
		u := updates[rowIdx]
		isCursor := rowIdx == cur

		cursorGlyph := " "
		if isCursor {
			cursorGlyph = th.Icons.Cursor
		}
		mark := " "
		if queued(u.Key) {
			mark = "~"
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

		if isCursor {
			raw := fmt.Sprintf("%s%s %s %s %s", cursorGlyph, mark, repoStr, nameStr, deltaStr)
			lines = append(lines, th.RowCursor.Render(components.PadRight(raw, innerW)))
			continue
		}

		markStyled := " "
		if mark == "~" {
			markStyled = th.BadgeUpdate.Render("~")
		}
		lines = append(lines, fmt.Sprintf("%s%s %s %s %s",
			cursorGlyph,
			markStyled,
			th.BadgeRepo.Render(repoStr),
			th.RowNormal.Render(nameStr),
			th.BadgeUpdate.Render(deltaStr),
		))
	}
	return strings.Join(lines, "\n"), off, cur
}

// Package views implements the four main tab screens (Install, Remove, Updates, Repos).
package views

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/search"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// InstallFilterChip represents a filter tab on the Install screen.
type InstallFilterChip struct {
	Label  string
	Repo   string
	OnlyIn bool
	NotIn  bool
}

// RenderInstallFilterBar renders the search input and active repo/status filter chips.
func RenderInstallFilterBar(
	th theme.Theme,
	input textinput.Model,
	searchFocused bool,
	chips []InstallFilterChip,
	activeChip int,
	width int,
) string {
	promptPrefix := "/"
	if searchFocused {
		promptPrefix = th.KeyName.Render("INSERT") + " "
	}
	searchBox := promptPrefix + input.View()

	var chipParts []string
	for i, c := range chips {
		if i == activeChip {
			chipParts = append(chipParts, th.FilterActive.Render(c.Label))
		} else {
			chipParts = append(chipParts, th.FilterInactive.Render(c.Label))
		}
	}
	chipsLine := strings.Join(chipParts, " ")
	if width < 80 {
		return searchBox + "\n" + chipsLine
	}
	return searchBox + "   " + chipsLine
}

// RenderInstallList renders the virtualized rows for the Install catalog.
func RenderInstallList(
	th theme.Theme,
	pkgs []backend.Package,
	matches []search.Match,
	cursor int,
	offset int,
	height int,
	width int,
	queued func(backend.PkgKey) bool,
) (string, int, int) {
	if len(matches) == 0 {
		return th.Muted.Render("No matching packages found."), 0, 0
	}

	off, end, cur := components.ClampWindow(len(matches), cursor, offset, height)
	innerW := max(24, width)

	repoW := 10
	verW := 14
	badgeW := 3
	if innerW < 52 {
		repoW = 8
		verW = 10
	}
	nameW := max(10, innerW-4-repoW-verW-badgeW-4)

	var lines []string
	for rowIdx := off; rowIdx < end; rowIdx++ {
		pkg := pkgs[matches[rowIdx].Index]
		isCursor := rowIdx == cur

		cursorGlyph := " "
		if isCursor {
			cursorGlyph = th.Icons.Cursor
		}
		mark := " "
		if queued(pkg.Key) {
			mark = "+"
		}

		repoStr := components.PadRight("["+pkg.Key.Repo+"]", repoW)
		nameStr := components.PadRight(pkg.Key.Name, nameW)
		verStr := components.PadRight(pkg.Version, verW)

		badge := " "
		if pkg.Upgradable {
			badge = th.Icons.Update
		} else if pkg.Installed {
			badge = th.Icons.Installed
		}

		if isCursor {
			rawLine := fmt.Sprintf("%s%s %s %s %s %s", cursorGlyph, mark, repoStr, nameStr, verStr, badge)
			lines = append(lines, th.RowCursor.Render(components.PadRight(rawLine, innerW)))
			continue
		}

		markStyled := " "
		if mark == "+" {
			markStyled = th.BadgeInstall.Render("+")
		}
		badgeStyled := " "
		switch badge {
		case th.Icons.Update:
			badgeStyled = th.BadgeUpdate.Render(badge)
		case th.Icons.Installed:
			badgeStyled = th.BadgeInstall.Render(badge)
		}

		line := fmt.Sprintf("%s%s %s %s %s %s",
			cursorGlyph,
			markStyled,
			th.BadgeRepo.Render(repoStr),
			th.RowNormal.Render(nameStr),
			th.RowDim.Render(verStr),
			badgeStyled,
		)
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), off, cur
}

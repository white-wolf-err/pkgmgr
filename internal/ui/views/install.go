// Package views implements the four main tab screens (Install, Remove, Updates, Repos).
package views

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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
	showChips bool,
) string {
	promptPrefix := th.Muted.Render("/") + " "
	if searchFocused {
		promptPrefix = th.Keycap.Render("INSERT") + " "
	}
	searchBox := promptPrefix + input.View()
	if !showChips {
		return ansi.Truncate(searchBox, width, "…")
	}

	var chipParts []string
	for i, c := range chips {
		if i == activeChip {
			chipParts = append(chipParts, th.FilterActive.Render(c.Label))
		} else {
			chipParts = append(chipParts, th.FilterInactive.Render(c.Label))
		}
	}
	chipsLine := strings.Join(chipParts, " ")
	combined := searchBox + "   " + chipsLine
	if lipgloss.Width(combined) > width {
		return ansi.Truncate(searchBox, width, "…") + "\n" + ansi.Truncate(chipsLine, width, "…")
	}
	return combined
}

// RenderInstallList renders virtualized rows for the Install catalog with proportional
// columns, optional inline descriptions (compact layout), preserved semantic colors on
// the active rail, and a right-edge scrollbar.
func RenderInstallList(
	th theme.Theme,
	pkgs []backend.Package,
	matches []search.Match,
	cursor int,
	offset int,
	height int,
	width int,
	showDesc bool,
	queuedOp func(backend.PkgKey) (backend.TxOp, bool),
) (string, int, int) {
	if len(matches) == 0 {
		return th.Muted.Render("No matching packages found."), 0, 0
	}

	off, end, cur := components.ClampWindow(len(matches), cursor, offset, height)
	innerW := max(26, width-2) // reserve 2 cols for scrollbar track

	repoW := 11
	verW := min(18, max(12, innerW/4))
	if innerW < 54 {
		repoW = 9
		verW = 11
	}

	var nameW, descW int
	if showDesc && innerW >= 82 {
		nameW = min(28, max(16, innerW/4))
		descW = max(12, innerW-4-repoW-nameW-verW-6)
	} else {
		nameW = max(12, innerW-4-repoW-verW-5)
	}

	var lines []string
	for rowIdx := off; rowIdx < end; rowIdx++ {
		pkg := pkgs[matches[rowIdx].Index]
		isCursor := rowIdx == cur

		cursorGlyph := " "
		if isCursor {
			cursorGlyph = th.RowRail.Render(th.Icons.Rail)
		}
		mark := " "
		if op, ok := queuedOp(pkg.Key); ok {
			switch op {
			case backend.OpRemove:
				mark = th.BadgeRemove.Render("-")
			case backend.OpUpgrade:
				mark = th.BadgeUpdate.Render("~")
			default:
				mark = th.BadgeInstall.Render("+")
			}
		}

		repoStr := components.PadRight("["+pkg.Key.Repo+"]", repoW)
		nameStr := components.PadRight(pkg.Key.Name, nameW)
		verStr := components.PadRight(pkg.Version, verW)

		badge := " "
		if pkg.Upgradable {
			badge = th.BadgeUpdate.Render(th.Icons.Update)
		} else if pkg.Installed {
			badge = th.BadgeInstall.Render(th.Icons.Installed)
		}

		nameStyled := th.RowNormal.Render(nameStr)
		if isCursor {
			nameStyled = th.RowActiveName.Render(nameStr)
		}

		if showDesc && descW > 0 {
			descStr := components.PadRight(pkg.Description, descW)
			line := fmt.Sprintf("%s%s %s %s %s %s %s",
				cursorGlyph,
				mark,
				th.BadgeRepo.Render(repoStr),
				nameStyled,
				th.Subtitle.Render(verStr),
				badge,
				th.Muted.Render(descStr),
			)
			lines = append(lines, line)
			continue
		}

		line := fmt.Sprintf("%s%s %s %s %s %s",
			cursorGlyph,
			mark,
			th.BadgeRepo.Render(repoStr),
			nameStyled,
			th.Subtitle.Render(verStr),
			badge,
		)
		lines = append(lines, line)
	}

	body := components.AttachScrollbar(th, strings.Join(lines, "\n"), len(matches), off, height, width)
	return body, off, cur
}

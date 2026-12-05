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

// RemoveFilterKind selects which subset of installed packages is shown.
type RemoveFilterKind int

const (
	RemoveFilterAll RemoveFilterKind = iota
	RemoveFilterExplicit
	RemoveFilterDeps
	RemoveFilterForeign
	RemoveFilterOrphans
)

var RemoveFilterLabels = []string{"All", "Explicit", "Deps", "Foreign", "Orphans"}

// RenderRemoveFilterBar renders the search box, filter pills, and active removal flags.
func RenderRemoveFilterBar(
	th theme.Theme,
	input textinput.Model,
	searchFocused bool,
	activeFilter int,
	removeFlags string,
	width int,
	showChips bool,
) string {
	prefix := th.Muted.Render("/") + " "
	if searchFocused {
		prefix = th.Keycap.Render("INSERT") + " "
	}
	flagBadge := th.BadgeRemove.Render("Mode: " + removeFlags)
	if !showChips {
		return ansi.Truncate(prefix+input.View()+"   "+flagBadge, width, "…")
	}

	var chips []string
	for i, lbl := range RemoveFilterLabels {
		if i == activeFilter {
			chips = append(chips, th.FilterActive.Render(lbl))
		} else {
			chips = append(chips, th.FilterInactive.Render(lbl))
		}
	}
	chipsLine := strings.Join(chips, " ")
	combined := prefix + input.View() + "  " + chipsLine + "  " + flagBadge
	if lipgloss.Width(combined) > width {
		return ansi.Truncate(prefix+input.View()+"  "+flagBadge, width, "…") + "\n" + ansi.Truncate(chipsLine, width, "…")
	}
	return combined
}

// RenderRemoveList renders installed packages with reason, orphan, and protection badges.
func RenderRemoveList(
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
		return th.Muted.Render("No installed packages match the active filter."), 0, 0
	}

	off, end, cur := components.ClampWindow(len(matches), cursor, offset, height)
	innerW := max(26, width-2)

	verW := min(18, max(12, innerW/4))
	tagW := 11
	if innerW < 54 {
		verW = 11
		tagW = 8
	}

	var nameW, descW int
	if showDesc && innerW >= 82 {
		nameW = min(28, max(16, innerW/4))
		descW = max(10, innerW-4-verW-tagW-nameW-5)
	} else {
		nameW = max(12, innerW-4-verW-tagW-4)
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
			if op == backend.OpInstall {
				mark = th.BadgeInstall.Render("+")
			} else {
				mark = th.BadgeRemove.Render("-")
			}
		}

		tagText := pkg.Reason.String()
		if pkg.Orphan {
			tagText = th.Icons.Orphan + " orphan"
		}
		if pkg.Protected {
			tagText = th.Icons.Protected + " lock"
		}

		nameStr := components.PadRight(pkg.Key.Name, nameW)
		verStr := components.PadRight(pkg.Version, verW)
		tagStr := components.PadRight(tagText, tagW)

		nameStyled := th.RowNormal.Render(nameStr)
		if isCursor {
			nameStyled = th.RowActiveName.Render(nameStr)
		}

		tagStyled := th.Muted.Render(tagStr)
		if pkg.Protected {
			tagStyled = th.BadgeDanger.Render(tagStr)
		} else if pkg.Orphan {
			tagStyled = th.BadgeWarn.Render(tagStr)
		}

		if showDesc && descW > 0 {
			descStr := components.PadRight(pkg.Description, descW)
			lines = append(lines, fmt.Sprintf("%s%s %s %s %s %s",
				cursorGlyph,
				mark,
				nameStyled,
				th.Subtitle.Render(verStr),
				tagStyled,
				th.Muted.Render(descStr),
			))
			continue
		}

		lines = append(lines, fmt.Sprintf("%s%s %s %s %s",
			cursorGlyph,
			mark,
			nameStyled,
			th.Subtitle.Render(verStr),
			tagStyled,
		))
	}
	body := components.AttachScrollbar(th, strings.Join(lines, "\n"), len(matches), off, height, width)
	return body, off, cur
}

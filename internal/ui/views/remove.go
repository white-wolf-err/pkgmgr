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

// RemoveFilterKind selects which subset of installed packages is shown.
type RemoveFilterKind int

const (
	RemoveFilterExplicit RemoveFilterKind = iota
	RemoveFilterAll
	RemoveFilterDeps
	RemoveFilterForeign
	RemoveFilterOrphans
)

var RemoveFilterLabels = []string{"Explicit", "All", "Deps", "Foreign", "Orphans"}

// RenderRemoveFilterBar renders the search box, filter pills, and active removal flags.
func RenderRemoveFilterBar(
	th theme.Theme,
	input textinput.Model,
	searchFocused bool,
	activeFilter int,
	removeFlags string,
	width int,
) string {
	prefix := "/"
	if searchFocused {
		prefix = th.KeyName.Render("INSERT") + " "
	}
	var chips []string
	for i, lbl := range RemoveFilterLabels {
		if i == activeFilter {
			chips = append(chips, th.FilterActive.Render(lbl))
		} else {
			chips = append(chips, th.FilterInactive.Render(lbl))
		}
	}
	flagBadge := th.BadgeRemove.Render("Mode: " + removeFlags)
	if width < 85 {
		return prefix + input.View() + "  " + flagBadge + "\n" + strings.Join(chips, " ")
	}
	return prefix + input.View() + "  " + strings.Join(chips, " ") + "  " + flagBadge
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
	queued func(backend.PkgKey) bool,
) (string, int, int) {
	if len(matches) == 0 {
		return th.Muted.Render("No installed packages match the active filter."), 0, 0
	}

	off, end, cur := components.ClampWindow(len(matches), cursor, offset, height)
	innerW := max(24, width)

	verW := 14
	tagW := 10
	if innerW < 52 {
		verW = 10
		tagW = 7
	}
	nameW := max(10, innerW-4-verW-tagW-3)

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
			mark = "-"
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

		if isCursor {
			raw := fmt.Sprintf("%s%s %s %s %s", cursorGlyph, mark, nameStr, verStr, tagStr)
			lines = append(lines, th.RowCursor.Render(components.PadRight(raw, innerW)))
			continue
		}

		markStyled := " "
		if mark == "-" {
			markStyled = th.BadgeRemove.Render("-")
		}
		tagStyled := th.RowDim.Render(tagStr)
		if pkg.Protected {
			tagStyled = th.BadgeDanger.Render(tagStr)
		} else if pkg.Orphan {
			tagStyled = th.BadgeWarn.Render(tagStr)
		}

		lines = append(lines, fmt.Sprintf("%s%s %s %s %s",
			cursorGlyph,
			markStyled,
			th.RowNormal.Render(nameStr),
			th.RowDim.Render(verStr),
			tagStyled,
		))
	}
	return strings.Join(lines, "\n"), off, cur
}

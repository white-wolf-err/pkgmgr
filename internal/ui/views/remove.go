package views

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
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

// RenderRemoveFilterBar renders the TUI search box, filter pills, and active removal flags.
func RenderRemoveFilterBar(
	th theme.Theme,
	input textinput.Model,
	searchFocused bool,
	activeFilter int,
	removeFlags string,
	width int,
	height int,
	showChips bool,
	compactChrome bool,
) (string, int, int) {
	flagBadge := th.BadgeRemove.Render("Mode: " + removeFlags)
	return components.RenderSearchAndFilterBar(th, components.SearchFilterBarOpts{
		InputView:       input.View(),
		Query:           input.Value(),
		SearchFocused:   searchFocused,
		Chips:           RemoveFilterLabels,
		ActiveChip:      activeFilter,
		FilterTitle:     "Scope [h/l]",
		FilterRightMeta: flagBadge,
		Width:           width,
		Height:          height,
		ShowChips:       showChips,
		CompactChrome:   compactChrome,
	})
}

// RenderRemoveList renders installed packages with repository origin, installed size,
// optional description, orphan/protection status badge, and a polished cursor bar.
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

	hdrRows := ListHeaderRows(height)
	dataH := max(1, height-hdrRows)
	off, end, cur := components.ClampWindow(len(matches), cursor, offset, dataH)
	innerW := max(26, width-2)

	repoW := 10
	if innerW < 52 {
		repoW = 9
	}
	showSize := innerW >= 55
	sizeW := 0
	if showSize {
		sizeW = 7
	}

	// fixed columns: prefix(3) + repo + sp(1) + badge(1) + sp(1) + [sp(1)+size]
	fixedNonDesc := 3 + repoW + 1 + 1 + 1
	if showSize {
		fixedNonDesc += sizeW + 1
	}
	visibleNames := make([]string, 0, end-off)
	for rowIdx := off; rowIdx < end; rowIdx++ {
		visibleNames = append(visibleNames, pkgs[matches[rowIdx].Index].Key.Name)
	}
	nameW, descW := computeNameDescWidths(visibleNames, fixedNonDesc, showDesc, innerW, 26, 44, 24)

	var lines []string
	if hdrRows > 0 {
		hdrCols := "   " + components.PadRight("REPO", repoW) + " " + components.PadRight("PACKAGE", nameW)
		if descW > 0 {
			hdrCols += " " + components.PadRight("DESCRIPTION", descW)
		}
		if showSize {
			hdrCols += " " + components.PadRight("SIZE", sizeW)
		}
		hdrCols += " S"
		lines = append(lines, th.TableHeader.Render(components.PadRight(hdrCols, innerW)))
	}

	for rowIdx := off; rowIdx < end; rowIdx++ {
		pkg := pkgs[matches[rowIdx].Index]
		isCursor := rowIdx == cur

		op, isQueued := queuedOp(pkg.Key)
		markPlain, markStyled, nameStyle := queuedMarkStyle(th, op, isQueued)

		repo := pkg.Key.Repo
		if repo == "" {
			if pkg.Foreign {
				repo = "foreign"
			} else {
				repo = "local"
			}
		}
		repoStr := components.PadRight("["+repo+"]", repoW)
		nameStr := components.PadRight(pkg.Key.Name, nameW)

		szPlain := ""
		if showSize {
			szLabel := arch.FormatCompactBytes(pkg.InstalledSize)
			if szLabel == "" {
				szLabel = "-"
			}
			szPlain = components.PadRight(szLabel, sizeW)
		}

		badgePlain := " "
		badgeStyled := " "
		switch {
		case pkg.Upgradable:
			badgePlain = components.PadRight(th.Icons.Update, 1)
			badgeStyled = th.BadgeUpdate.Render(badgePlain)
		case pkg.Protected:
			badgePlain = components.PadRight(th.Icons.Protected, 1)
			badgeStyled = th.BadgeDanger.Render(badgePlain)
		case pkg.Orphan:
			badgePlain = components.PadRight(th.Icons.Orphan, 1)
			badgeStyled = th.BadgeWarn.Render(badgePlain)
		case pkg.Installed:
			badgePlain = components.PadRight(th.Icons.Installed, 1)
			badgeStyled = th.BadgeInstall.Render(badgePlain)
		}

		descPlain := ""
		if descW > 0 {
			d := pkg.Description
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
			if showSize {
				rowPlain += " " + szPlain
			}
			rowPlain += " " + badgePlain
			lines = append(lines, th.RowActiveRow.Render(components.PadRight(rowPlain, innerW)))
			continue
		}

		repoStyled := th.BadgeRepo.Render(repoStr)
		if repo == "aur" || pkg.Key.Backend == "flatpak" || pkg.Key.Backend == "snap" {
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
		if showSize {
			b.WriteString(" ")
			b.WriteString(th.Muted.Render(szPlain))
		}
		b.WriteString(" ")
		b.WriteString(badgeStyled)
		lines = append(lines, ansi.Truncate(b.String(), innerW, "…"))
	}
	body := components.AttachScrollbar(th, strings.Join(lines, "\n"), len(matches)+hdrRows, off, height, width)
	return body, off, cur
}

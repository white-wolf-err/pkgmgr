// Package views implements the four main tab screens (Install, Remove, Updates, Repos).
package views

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/search"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// InstallFilterChip represents a filter tab on the Install screen.
type InstallFilterChip struct {
	Label   string
	Repo    string
	Backend string
	OnlyIn  bool
	NotIn   bool
	OnlyUpd bool
}

// RenderInstallFilterBar renders the TUI search input and repo/status filter chips,
// returning the rendered block and beam cursor offsets (X, Y) relative to its top-left.
func RenderInstallFilterBar(
	th theme.Theme,
	input textinput.Model,
	searchFocused bool,
	chips []InstallFilterChip,
	activeChip int,
	width int,
	height int,
	showChips bool,
	compactChrome bool,
) (string, int, int) {
	labels := make([]string, len(chips))
	for i, c := range chips {
		labels[i] = c.Label
	}
	return components.RenderSearchAndFilterBar(th, components.SearchFilterBarOpts{
		InputView:     input.View(),
		Query:         input.Value(),
		SearchFocused: searchFocused,
		Chips:         labels,
		ActiveChip:    activeChip,
		FilterTitle:   "Filter [h/l]",
		Width:         width,
		Height:        height,
		ShowChips:     showChips,
		CompactChrome: compactChrome,
	})
}

// ListHeaderRows reports how many sticky header lines RenderInstallList prepends for height.
func ListHeaderRows(height int) int {
	if height >= 4 {
		return 1
	}
	return 0
}

// RenderInstallList renders virtualized rows for the Install catalog with proportional
// columns, package description & size columns when space allows, a polished cursor bar,
// and a right-edge scrollbar.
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

	hdrRows := ListHeaderRows(height)
	dataH := max(1, height-hdrRows)
	off, end, cur := components.ClampWindow(len(matches), cursor, offset, dataH)
	innerW := max(26, width-2) // reserve 2 cols for scrollbar track

	repoW := 10
	if innerW < 52 {
		repoW = 9
	}
	verW := min(14, max(10, innerW/6))
	if innerW < 52 {
		verW = 10
	}

	showSize := innerW >= 55
	sizeW := 0
	if showSize {
		sizeW = 7
	}

	// fixed columns: prefix(3) + repo + sp(1) + name + ver + [sp(1)+size] + sp(1) + S(1)
	fixedNonDesc := 3 + repoW + 1 + 1 + verW + 2
	if showSize {
		fixedNonDesc += sizeW + 1
	}
	visibleNames := make([]string, 0, end-off)
	for rowIdx := off; rowIdx < end; rowIdx++ {
		visibleNames = append(visibleNames, pkgs[matches[rowIdx].Index].Key.Name)
	}
	nameW, descW := computeNameDescWidths(visibleNames, fixedNonDesc, showDesc, innerW, 26, 42, 22)

	var lines []string
	if hdrRows > 0 {
		hdrCols := fmt.Sprintf("   %s %s",
			components.PadRight("REPO", repoW),
			components.PadRight("PACKAGE", nameW),
		)
		if descW > 0 {
			hdrCols += " " + components.PadRight("DESCRIPTION", descW)
		}
		hdrCols += " " + components.PadRight("VERSION", verW)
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

		repoStr := components.PadRight("["+pkg.Key.Repo+"]", repoW)
		nameStr := components.PadRight(pkg.Key.Name, nameW)
		verStr := components.PadRight(pkg.Version, verW)

		szBytes := pkg.DownloadSize
		if szBytes <= 0 {
			szBytes = pkg.InstalledSize
		}
		szPlain := ""
		if showSize {
			szLabel := arch.FormatCompactBytes(szBytes)
			if szLabel == "" {
				szLabel = "-"
			}
			szPlain = components.PadRight(szLabel, sizeW)
		}

		badgePlain := " "
		badgeStyled := " "
		if pkg.Upgradable {
			badgePlain = components.PadRight(th.Icons.Update, 1)
			badgeStyled = th.BadgeUpdate.Render(badgePlain)
		} else if pkg.Installed {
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
			rowPlain += " " + verStr
			if showSize {
				rowPlain += " " + szPlain
			}
			rowPlain += " " + badgePlain
			lines = append(lines, th.RowActiveRow.Render(components.PadRight(rowPlain, innerW)))
			continue
		}

		repoStyled := th.BadgeRepo.Render(repoStr)
		if pkg.Key.Repo == "aur" || pkg.Key.Backend == "flatpak" || pkg.Key.Backend == "snap" {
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
		b.WriteString(th.Subtitle.Render(verStr))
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

package views

import (
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// computeNameDescWidths allocates package-name and optional description widths
// so long package names get generous breathing room before DESCRIPTION (placed
// immediately before VERSION), and omits DESCRIPTION when real estate is low.
func computeNameDescWidths(
	visibleNames []string,
	fixedNonDesc int,
	showDesc bool,
	innerW int,
	minName int,
	maxNameWithDesc int,
	minDesc int,
) (nameW int, descW int) {
	if !showDesc || innerW < 92 {
		return max(12, innerW-fixedNonDesc), 0
	}

	longest := 0
	for _, n := range visibleNames {
		if l := utf8.RuneCountInString(n); l > longest {
			longest = l
		}
	}

	avail := innerW - fixedNonDesc - 1
	maxAllowed := min(maxNameWithDesc, avail-minDesc)
	if maxAllowed < minName {
		return max(12, innerW-fixedNonDesc), 0
	}

	nameW = min(max(minName, longest+1), maxAllowed)
	descW = max(minDesc, avail-nameW)
	return nameW, descW
}

func queuedMarkStyle(th theme.Theme, op backend.TxOp, queued bool) (plain string, styled string, nameStyle lipgloss.Style) {
	if !queued {
		return " ", " ", th.RowNormal
	}
	switch op {
	case backend.OpRemove:
		return "-", th.BadgeRemove.Render("-"), th.BadgeRemove
	case backend.OpUpgrade:
		return th.Icons.Update, th.BadgeUpdate.Render(th.Icons.Update), th.BadgeUpdate
	default:
		return "+", th.BadgeInstall.Render("+"), th.BadgeInstall
	}
}

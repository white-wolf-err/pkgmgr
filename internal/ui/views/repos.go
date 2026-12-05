package views

import (
	"fmt"
	"strings"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// RenderReposBar renders status and priority-reorder controls for the Repos tab.
func RenderReposBar(th theme.Theme, dirty bool, backupCount int) string {
	base := th.Subtitle.Render("Configured system repositories (#1 wins when multiple repos ship the same package)")
	if dirty {
		return th.BadgeWarn.Render("* Priority order modified — Enter to preview diff & apply") +
			"  " + th.Keycap.Render("[r]") + " " + th.Muted.Render("reset")
	}
	if backupCount > 0 {
		return base + "  " + th.Keycap.Render("[b]") + " " + th.Subtitle.Render(fmt.Sprintf("backups (%d)", backupCount))
	}
	return base
}

// RenderReposList renders configured repositories in priority order.
func RenderReposList(
	th theme.Theme,
	repos []backend.RepoInfo,
	cursor int,
	offset int,
	height int,
	width int,
) (string, int, int) {
	if len(repos) == 0 {
		return th.Muted.Render("No repositories detected in configuration."), 0, 0
	}

	off, end, cur := components.ClampWindow(len(repos), cursor, offset, height)
	innerW := max(24, width-2)

	prioW := 4
	nameW := 16
	countW := 11
	detailW := max(8, innerW-4-prioW-nameW-countW-4)

	var lines []string
	for rowIdx := off; rowIdx < end; rowIdx++ {
		repo := repos[rowIdx]
		isCursor := rowIdx == cur

		cursorGlyph := " "
		if isCursor {
			cursorGlyph = th.RowRail.Render(th.Icons.Rail)
		}

		prioStr := components.PadRight(fmt.Sprintf("#%d", rowIdx+1), prioW)
		nameStr := components.PadRight("["+repo.ID+"]", nameW)
		countStr := components.PadRight(fmt.Sprintf("%d pkgs", repo.PackageCount), countW)
		detailStr := components.PadRight(repo.Detail, detailW)

		repoStyled := th.BadgeRepo.Render(nameStr)
		if isCursor {
			repoStyled = th.RowActiveName.Render(nameStr)
		}

		lines = append(lines, fmt.Sprintf("%s %s %s %s %s",
			cursorGlyph,
			th.BadgeInfo.Render(prioStr),
			repoStyled,
			th.Subtitle.Render(countStr),
			th.Muted.Render(detailStr),
		))
	}
	body := components.AttachScrollbar(th, strings.Join(lines, "\n"), len(repos), off, height, width)
	return body, off, cur
}

// RenderRepoDetail renders details for the highlighted repository and priority tips.
func RenderRepoDetail(th theme.Theme, repo *backend.RepoInfo, rank int, total int) string {
	if repo == nil {
		return th.Muted.Render("Select a repository to inspect its configuration.")
	}
	var b strings.Builder
	b.WriteString(th.Title.Render("["+repo.ID+"]") + "\n\n")
	b.WriteString(fmt.Sprintf("%-14s #%d of %d\n", "Priority:", rank+1, total))
	b.WriteString(fmt.Sprintf("%-14s %s\n", "Backend:", repo.Backend))
	b.WriteString(fmt.Sprintf("%-14s %s\n", "Config File:", repo.Source))
	b.WriteString(fmt.Sprintf("%-14s %d\n", "Packages:", repo.PackageCount))
	if repo.Detail != "" {
		b.WriteString(fmt.Sprintf("%-14s %s\n", "Directives:", repo.Detail))
	}
	b.WriteString("\n" + th.Subtitle.Render("Priority Controls:") + "\n")
	b.WriteString("  " + th.Keycap.Render("[K / J]") + "    Move repository higher / lower\n")
	b.WriteString("  " + th.Keycap.Render("[Enter]") + "    Preview diff, validate & apply\n")
	b.WriteString("  " + th.Keycap.Render("[b]") + "        View & restore config backups\n")
	b.WriteString("  " + th.Keycap.Render("[r]") + "        Reset unsaved order changes\n")
	return b.String()
}

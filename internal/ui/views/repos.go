package views

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// RenderReposBar renders status and priority-reorder controls for the Repos tab.
func RenderReposBar(th theme.Theme, dirty bool, backupCount int, width, height int, compactChrome bool) string {
	base := th.Subtitle.Render("Configured repositories (#1 wins on overlapping packages)")
	body := base
	if dirty {
		body = th.BadgeWarn.Render("* Priority order modified — Enter to preview diff & apply") +
			"  " + th.Keycap.Render("[r]") + " " + th.Muted.Render("reset")
	} else if backupCount > 0 {
		body = base + "  " + th.Keycap.Render("[b]") + " " + th.Subtitle.Render(fmt.Sprintf("backups (%d)", backupCount))
	}
	if compactChrome || height < 22 {
		return " " + ansi.Truncate(body, max(16, width-1), "…")
	}
	return components.RenderTitledPanel(th, "Repository Priority", "", body, width, 3, false)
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

	hdrRows := ListHeaderRows(height)
	dataH := max(1, height-hdrRows)
	off, end, cur := components.ClampWindow(len(repos), cursor, offset, dataH)
	innerW := max(24, width-2)

	prioW := 4
	nameW := 15
	for rowIdx := off; rowIdx < end; rowIdx++ {
		w := len(repos[rowIdx].ID) + 2
		if w > nameW {
			nameW = w
		}
	}
	maxNameW := max(16, innerW/3)
	if nameW > maxNameW {
		nameW = maxNameW
	}
	countW := 10
	detailW := max(6, innerW-3-prioW-nameW-countW-3)

	var lines []string
	if hdrRows > 0 {
		hdr := fmt.Sprintf("  %s %s %s %s",
			components.PadRight("#", prioW),
			components.PadRight("REPOSITORY", nameW),
			components.PadRight("PACKAGES", countW),
			components.PadRight("DIRECTIVES", detailW),
		)
		lines = append(lines, th.TableHeader.Render(components.PadRight(hdr, innerW)))
	}

	for rowIdx := off; rowIdx < end; rowIdx++ {
		repo := repos[rowIdx]
		isCursor := rowIdx == cur

		prioStr := components.PadRight(fmt.Sprintf("#%d", rowIdx+1), prioW)
		nameStr := components.PadRight("["+repo.ID+"]", nameW)
		countStr := components.PadRight(fmt.Sprintf("%d pkgs", repo.PackageCount), countW)
		detailStr := components.PadRight(repo.Detail, detailW)

		if isCursor {
			rowPlain := th.Icons.Cursor + " " + prioStr + " " + nameStr + " " + countStr + " " + detailStr
			lines = append(lines, th.RowActiveRow.Render(components.PadRight(rowPlain, innerW)))
			continue
		}

		lines = append(lines, ansi.Truncate(fmt.Sprintf("  %s %s %s %s",
			th.BadgeInfo.Render(prioStr),
			th.BadgeRepo.Render(nameStr),
			th.Subtitle.Render(countStr),
			th.Muted.Render(detailStr),
		), innerW, "…"))
	}
	body := components.AttachScrollbar(th, strings.Join(lines, "\n"), len(repos)+hdrRows, off, height, width)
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

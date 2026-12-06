package app

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/views"
)

func (m Model) listMetaCounter() string {
	switch m.activeTab {
	case components.TabInstall:
		if len(m.availMatches) == 0 {
			return "0/0"
		}
		return fmt.Sprintf("%d/%d", m.installCursor+1, len(m.availMatches))
	case components.TabRemove:
		if len(m.instMatches) == 0 {
			return "0/0"
		}
		return fmt.Sprintf("%d/%d", m.removeCursor+1, len(m.instMatches))
	case components.TabUpdates:
		if len(m.updates) == 0 {
			return "0/0"
		}
		return fmt.Sprintf("%d/%d", m.updatesCursor+1, len(m.updates))
	case components.TabRepos:
		if len(m.repos) == 0 {
			return "0/0"
		}
		return fmt.Sprintf("%d/%d", m.reposCursor+1, len(m.repos))
	default:
		return ""
	}
}

func (m Model) listPanelTitle() string {
	switch m.activeTab {
	case components.TabInstall:
		return "Packages"
	case components.TabRemove:
		return "Installed (" + views.RemoveFilterLabels[m.removeFilter] + ")"
	case components.TabUpdates:
		return "Pending Updates"
	case components.TabRepos:
		return "Repositories"
	default:
		return "Items"
	}
}

func (m Model) detailPanelTitle() string {
	if m.activeTab == components.TabRepos {
		if m.reposCursor >= 0 && m.reposCursor < len(m.repos) {
			return "Repository · [" + m.repos[m.reposCursor].ID + "]"
		}
		return "Repository Info"
	}
	if m.cfg.General.UIVariant == config.VariantModern {
		return "Package Info"
	}
	switch m.activeTab {
	case components.TabInstall:
		if pkg := m.selectedInstallPkg(); pkg != nil {
			if pkg.Key.Repo != "" {
				return pkg.Key.Repo + "/" + pkg.Key.Name
			}
			return pkg.Key.Name
		}
	case components.TabRemove:
		if pkg := m.selectedRemovePkg(); pkg != nil {
			return pkg.Key.Name
		}
	case components.TabUpdates:
		if pkg := m.selectedUpdatePkg(); pkg != nil {
			return pkg.Key.Name
		}
	}
	return "Details"
}

type modernSplitMode uint8

const (
	modernListOnly modernSplitMode = iota
	modernSideBySide
	modernStacked
)

// resolveModernSplit returns the responsive layout mode and panel dimensions for Modern layout:
// - Side-by-side when horizontal space fits (w >= 96, bodyH >= 8)
// - Horizontal split (Packages on top, Package Info below) in narrow/tiled windows when vertical space fits (bodyH >= 14)
// - List-only (info column hidden) when neither side nor vertical space fits (or preview toggled off)
func resolveModernSplit(w, bodyH int, showPreview bool) (mode modernSplitMode, listBoxH int) {
	if !showPreview || bodyH < 8 {
		return modernListOnly, bodyH
	}
	if w >= 96 {
		return modernSideBySide, bodyH
	}
	if bodyH >= 14 {
		topH := max(6, (bodyH*52)/100)
		if bodyH-topH < 6 {
			return modernListOnly, bodyH
		}
		return modernStacked, topH
	}
	return modernListOnly, bodyH
}

func (m Model) renderResponsiveBody(w, bodyH int) string {
	switch m.cfg.General.UIVariant {
	case config.VariantMinimal:
		return m.renderBodyMinimal(w, bodyH)
	case config.VariantWorkbench:
		return m.renderBodyWorkbench(w, bodyH)
	case config.VariantCompact:
		return m.renderBodyCompact(w, bodyH)
	default:
		return m.renderBodyModern(w, bodyH)
	}
}

func resolveSelectedSplit(availH int, qCount int, tab components.TabID) (infoH int, selH int) {
	if availH < 12 || (tab == components.TabRepos && qCount == 0) {
		return availH, 0
	}
	if qCount == 0 {
		selH = min(5, max(4, availH/6))
	} else {
		selH = min(max(6, (availH*38)/100), max(5, qCount+3))
	}
	if availH-selH < 7 {
		selH = availH - 7
	}
	if selH < 4 {
		return availH, 0
	}
	return availH - selH, selH
}

func showDescForPane(paneW int, stacked bool) bool {
	return !stacked && paneW >= 100
}

func (m Model) selectedTitle(paneW int) string {
	if paneW < 28 {
		return "Selected"
	}
	return "Selected Packages"
}

// Variation 1: Modern — Lazygit-style rounded titled panels with clean gutters & responsive tiling.
func (m Model) renderBodyModern(w, bodyH int) string {
	mode, topH := resolveModernSplit(w, bodyH, m.showPreview)
	qCount := m.selectedQueueCount()
	switch mode {
	case modernSideBySide:
		leftW := max(48, (w*56)/100)
		rightW := max(24, w-leftW-1)
		if leftW+1+rightW > w {
			leftW = w - rightW - 1
		}
		leftBody := m.renderActiveList(leftW-4, bodyH-2, showDescForPane(leftW, false))
		leftBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), leftBody, leftW, bodyH, true)

		infoH, selH := resolveSelectedSplit(bodyH, qCount, m.activeTab)
		infoBody := m.renderActiveDetail(rightW-4, infoH-2, false)
		rightCol := components.RenderTitledPanel(m.theme, m.detailPanelTitle(), "", infoBody, rightW, infoH, false)
		if selH > 0 {
			selBody := m.renderSelectedPanelBody(rightW-4, selH-2)
			selBox := components.RenderTitledPanel(m.theme, m.selectedTitle(rightW), m.selectedPanelMeta(), selBody, rightW, selH, qCount > 0)
			rightCol = lipgloss.JoinVertical(lipgloss.Left, rightCol, selBox)
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, leftBox, " ", rightCol)

	case modernStacked:
		botH := max(6, bodyH-topH)
		topBody := m.renderActiveList(w-4, topH-2, false)
		topBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), topBody, w, topH, true)

		infoH, selH := botH, 0
		if qCount > 0 && botH >= 14 {
			infoH, selH = resolveSelectedSplit(botH, qCount, m.activeTab)
		}
		botBody := m.renderActiveDetail(w-4, infoH-2, true)
		botCol := components.RenderTitledPanel(m.theme, m.detailPanelTitle(), "", botBody, w, infoH, false)
		if selH > 0 {
			selBody := m.renderSelectedPanelBody(w-4, selH-2)
			selBox := components.RenderTitledPanel(m.theme, m.selectedTitle(w), m.selectedPanelMeta(), selBody, w, selH, true)
			botCol = lipgloss.JoinVertical(lipgloss.Left, botCol, selBox)
		}
		return lipgloss.JoinVertical(lipgloss.Left, topBox, botCol)

	default:
		body := m.renderActiveList(w-4, bodyH-2, showDescForPane(w, false))
		return components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), body, w, bodyH, true)
	}
}

// Variation 2: Minimal — Borderless editorial layout using hairline rules & whitespace.
func (m Model) renderBodyMinimal(w, bodyH int) string {
	qCount := m.selectedQueueCount()
	if w >= 110 && m.showPreview {
		leftW := (w - 3) / 2
		rightW := w - leftW - 3
		leftBody := m.renderActiveList(leftW, bodyH-2, showDescForPane(leftW+4, false))
		leftPane := components.RenderHairlinePanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), leftBody, leftW, bodyH, true)

		infoH, selH := resolveSelectedSplit(bodyH, qCount, m.activeTab)
		rightBody := m.renderActiveDetail(rightW, infoH-2, false)
		rightPane := components.RenderHairlinePanel(m.theme, m.detailPanelTitle(), "", rightBody, rightW, infoH, false)
		if selH > 0 {
			selBody := m.renderSelectedPanelBody(rightW, selH-2)
			selPane := components.RenderHairlinePanel(m.theme, m.selectedTitle(rightW), m.selectedPanelMeta(), selBody, rightW, selH, qCount > 0)
			rightPane = lipgloss.JoinVertical(lipgloss.Left, rightPane, selPane)
		}

		gutter := make([]string, bodyH)
		vDiv := m.theme.Rule.Render("│")
		for i := range gutter {
			gutter[i] = " " + vDiv + " "
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, leftPane, strings.Join(gutter, "\n"), rightPane)
	}
	if w >= 80 && m.showPreview && bodyH >= 9 {
		topH := max(5, (bodyH*55)/100)
		if bodyH-topH < 4 {
			topH = bodyH - 4
		}
		botH := bodyH - topH
		topPane := components.RenderHairlinePanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(w, topH-2, false), w, topH, true)
		botPane := components.RenderHairlinePanel(m.theme, m.detailPanelTitle(), "", m.renderActiveDetail(w, botH-2, true), w, botH, false)
		return lipgloss.JoinVertical(lipgloss.Left, topPane, botPane)
	}
	return components.RenderHairlinePanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(w, bodyH-2, showDescForPane(w+4, false)), w, bodyH, true)
}

// Variation 3: Workbench — 3-column cockpit (Sources + Live Basket | Packages | Inspector).
func (m Model) renderBodyWorkbench(w, bodyH int) string {
	if w < 115 {
		return m.renderBodyModern(w, bodyH)
	}
	railW := 24
	if w >= 124 {
		railW = 26
	}
	remW := w - railW
	if !m.showPreview {
		listW := remW
		railCol := m.renderWorkbenchRail(railW, bodyH)
		listBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(listW-4, bodyH-2, showDescForPane(listW, false)), listW, bodyH, true)
		return lipgloss.JoinHorizontal(lipgloss.Top, railCol, listBox)
	}

	centerW := (remW * 56) / 100
	rightW := remW - centerW
	railCol := m.renderWorkbenchRail(railW, bodyH)
	centerBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(centerW-4, bodyH-2, showDescForPane(centerW, false)), centerW, bodyH, true)
	rightBox := components.RenderTitledPanel(m.theme, m.detailPanelTitle(), "", m.renderActiveDetail(rightW-4, bodyH-2, false), rightW, bodyH, false)
	return lipgloss.JoinHorizontal(lipgloss.Top, railCol, centerBox, rightBox)
}

func formatCompactCount(n int) string {
	if n >= 10000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}

func (m Model) renderWorkbenchRail(railW, bodyH int) string {
	basketH := max(3, min(12, bodyH/3))
	if bodyH-basketH < 3 {
		basketH = max(3, bodyH-3)
	}
	sourcesH := max(3, bodyH-basketH)

	var srcLines []string
	switch m.activeTab {
	case components.TabInstall:
		for i, c := range m.installChips {
			prefix := "  "
			lbl := c.Label
			if c.Repo != "" {
				cnt := 0
				for _, r := range m.repos {
					if r.ID == c.Repo || strings.HasPrefix(r.ID, c.Repo+" (") {
						cnt += r.PackageCount
					}
				}
				if cnt == 0 {
					for _, pk := range m.available {
						if pk.Key.Repo == c.Repo {
							cnt++
						}
					}
				}
				if cnt > 0 {
					lbl = fmt.Sprintf("%-11s %5s", c.Label, formatCompactCount(cnt))
				}
			}
			if i == m.installChipIdx {
				srcLines = append(srcLines, m.theme.RowRail.Render(m.theme.Icons.Rail)+" "+m.theme.RowActiveName.Render(lbl))
			} else {
				srcLines = append(srcLines, prefix+m.theme.Subtitle.Render(lbl))
			}
		}
	case components.TabRemove:
		for i, lbl := range views.RemoveFilterLabels {
			if i == m.removeFilter {
				srcLines = append(srcLines, m.theme.RowRail.Render(m.theme.Icons.Rail)+" "+m.theme.RowActiveName.Render(lbl))
			} else {
				srcLines = append(srcLines, "  "+m.theme.Subtitle.Render(lbl))
			}
		}
	case components.TabUpdates:
		srcLines = append(srcLines,
			m.theme.BadgeUpdate.Render(fmt.Sprintf("%d update(s)", len(m.updates))),
			"",
			m.theme.Keycap.Render("[U]")+" "+m.theme.Subtitle.Render("Full -Syu"),
			m.theme.Keycap.Render("[a]")+" "+m.theme.Subtitle.Render("Select all"),
		)
	case components.TabRepos:
		srcLines = append(srcLines,
			m.theme.BadgeInfo.Render(fmt.Sprintf("%d repo(s)", len(m.repos))),
			"",
			m.theme.Keycap.Render("[K/J]")+" "+m.theme.Subtitle.Render("Reorder"),
			m.theme.Keycap.Render("[Enter]")+" "+m.theme.Subtitle.Render("Apply"),
		)
	}

	basketBody := components.RenderSelectedPackages(m.theme, m.sortedQueueActions(), m.sysUpgrade, railW-4, basketH-2)
	sourcesTitle := "Sources (h/l)"
	if m.activeTab == components.TabUpdates || m.activeTab == components.TabRepos {
		sourcesTitle = "Actions"
	}
	topPanel := components.RenderTitledPanel(m.theme, sourcesTitle, "", strings.Join(srcLines, "\n"), railW, sourcesH, false)
	botPanel := components.RenderTitledPanel(m.theme, "Basket", m.selectedPanelMeta(), basketBody, railW, basketH, len(m.queue) > 0 || m.sysUpgrade)
	return lipgloss.JoinVertical(lipgloss.Left, topPanel, botPanel)
}

// Variation 4: Compact — K9s-style full-width list with optional descriptions + bottom detail strip.
func (m Model) renderBodyCompact(w, bodyH int) string {
	showDesc := w >= 108
	if !m.showPreview || bodyH < 12 {
		body := m.renderActiveList(w-4, bodyH-2, showDesc)
		return components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), body, w, bodyH, true)
	}
	topH := max(7, (bodyH*60)/100)
	botH := max(5, bodyH-topH)
	topBody := m.renderActiveList(w-4, topH-2, showDesc)
	topBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), topBody, w, topH, true)

	qCount := m.selectedQueueCount()
	infoH, selH := botH, 0
	if qCount > 0 && botH >= 14 {
		infoH, selH = resolveSelectedSplit(botH, qCount, m.activeTab)
	}
	botBody := m.renderActiveDetail(w-4, infoH-2, true)
	botCol := components.RenderTitledPanel(m.theme, m.detailPanelTitle(), "", botBody, w, infoH, false)
	if selH > 0 {
		selBody := m.renderSelectedPanelBody(w-4, selH-2)
		selBox := components.RenderTitledPanel(m.theme, m.selectedTitle(w), m.selectedPanelMeta(), selBody, w, selH, true)
		botCol = lipgloss.JoinVertical(lipgloss.Left, botCol, selBox)
	}
	return lipgloss.JoinVertical(lipgloss.Left, topBox, botCol)
}

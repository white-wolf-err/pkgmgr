package app

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/views"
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
	case components.TabRepos:
		if m.reposCursor >= 0 && m.reposCursor < len(m.repos) {
			return "[" + m.repos[m.reposCursor].ID + "]"
		}
	}
	return "Details"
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

// Variation 1: Modern — Lazygit-style rounded titled panels with embedded counters.
func (m Model) renderBodyModern(w, bodyH int) string {
	if w >= 110 && m.showPreview {
		leftW := (w * 52) / 100
		rightW := w - leftW
		leftBody := m.renderActiveList(leftW-4, bodyH-2, false)
		rightBody := m.renderActiveDetail(rightW-4, bodyH-2, false)
		leftBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), leftBody, leftW, bodyH, true)
		rightBox := components.RenderTitledPanel(m.theme, m.detailPanelTitle(), "", rightBody, rightW, bodyH, false)
		return lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
	}
	if w >= 80 && m.showPreview {
		topH := max(5, (bodyH*56)/100)
		botH := max(4, bodyH-topH)
		topBody := m.renderActiveList(w-4, topH-2, false)
		botBody := m.renderActiveDetail(w-4, botH-2, true)
		topBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), topBody, w, topH, true)
		botBox := components.RenderTitledPanel(m.theme, m.detailPanelTitle(), "", botBody, w, botH, false)
		return lipgloss.JoinVertical(lipgloss.Left, topBox, botBox)
	}
	body := m.renderActiveList(w-4, bodyH-2, false)
	return components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), body, w, bodyH, true)
}

// Variation 2: Minimal — Borderless editorial layout using hairline rules & whitespace.
func (m Model) renderBodyMinimal(w, bodyH int) string {
	if w >= 110 && m.showPreview {
		leftW := (w - 3) / 2
		rightW := w - leftW - 3
		leftBody := m.renderActiveList(leftW, bodyH-2, false)
		rightBody := m.renderActiveDetail(rightW, bodyH-2, false)
		leftPane := components.RenderHairlinePanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), leftBody, leftW, bodyH, true)
		rightPane := components.RenderHairlinePanel(m.theme, m.detailPanelTitle(), "", rightBody, rightW, bodyH, false)

		gutter := make([]string, bodyH)
		vDiv := m.theme.Rule.Render("│")
		for i := range gutter {
			gutter[i] = " " + vDiv + " "
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, leftPane, strings.Join(gutter, "\n"), rightPane)
	}
	if w >= 80 && m.showPreview {
		topH := max(5, (bodyH*55)/100)
		botH := max(4, bodyH-topH)
		topPane := components.RenderHairlinePanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(w, topH-2, false), w, topH, true)
		botPane := components.RenderHairlinePanel(m.theme, m.detailPanelTitle(), "", m.renderActiveDetail(w, botH-2, true), w, botH, false)
		return lipgloss.JoinVertical(lipgloss.Left, topPane, botPane)
	}
	return components.RenderHairlinePanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(w, bodyH-2, false), w, bodyH, true)
}

// Variation 3: Workbench — 3-column cockpit (Sources + Live Basket | Packages | Inspector).
func (m Model) renderBodyWorkbench(w, bodyH int) string {
	if w < 115 {
		return m.renderBodyModern(w, bodyH)
	}
	railW := 22
	remW := w - railW
	if !m.showPreview {
		listW := remW
		railCol := m.renderWorkbenchRail(railW, bodyH)
		listBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(listW-4, bodyH-2, false), listW, bodyH, true)
		return lipgloss.JoinHorizontal(lipgloss.Top, railCol, listBox)
	}

	centerW := (remW * 56) / 100
	rightW := remW - centerW
	railCol := m.renderWorkbenchRail(railW, bodyH)
	centerBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), m.renderActiveList(centerW-4, bodyH-2, false), centerW, bodyH, true)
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
	basketH := max(5, min(10, bodyH/3))
	sourcesH := max(6, bodyH-basketH)

	var srcLines []string
	switch m.activeTab {
	case components.TabInstall:
		for i, c := range m.installChips {
			prefix := "  "
			lbl := c.Label
			if c.Repo != "" {
				for _, r := range m.repos {
					if r.ID == c.Repo {
						lbl = fmt.Sprintf("%-10s %5s", c.Label, formatCompactCount(r.PackageCount))
						break
					}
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

	var basketLines []string
	if m.sysUpgrade {
		basketLines = append(basketLines, m.theme.BadgeUpdate.Render("~ System -Syu"))
	}
	for _, act := range m.queue {
		switch act.Op {
		case backend.OpInstall:
			basketLines = append(basketLines, m.theme.BadgeInstall.Render("+ "+act.Pkg.Key.Name))
		case backend.OpRemove:
			basketLines = append(basketLines, m.theme.BadgeRemove.Render("- "+act.Pkg.Key.Name))
		case backend.OpUpgrade:
			basketLines = append(basketLines, m.theme.BadgeUpdate.Render("~ "+act.Pkg.Key.Name))
		}
	}
	if len(basketLines) == 0 {
		basketLines = append(basketLines, m.theme.Muted.Render("(empty)"))
	}

	sourcesTitle := "Sources (h/l)"
	if m.activeTab == components.TabUpdates || m.activeTab == components.TabRepos {
		sourcesTitle = "Actions"
	}
	topPanel := components.RenderTitledPanel(m.theme, sourcesTitle, "", strings.Join(srcLines, "\n"), railW, sourcesH, false)
	botPanel := components.RenderTitledPanel(m.theme, "Basket", fmt.Sprintf("%d", len(m.queue)), strings.Join(basketLines, "\n"), railW, basketH, len(m.queue) > 0 || m.sysUpgrade)
	return lipgloss.JoinVertical(lipgloss.Left, topPanel, botPanel)
}

// Variation 4: Compact — K9s-style full-width list with inline descriptions + bottom detail strip.
func (m Model) renderBodyCompact(w, bodyH int) string {
	if !m.showPreview || bodyH < 12 {
		body := m.renderActiveList(w-4, bodyH-2, true)
		return components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), body, w, bodyH, true)
	}
	topH := max(7, (bodyH*60)/100)
	botH := max(5, bodyH-topH)
	topBody := m.renderActiveList(w-4, topH-2, true)
	botBody := m.renderActiveDetail(w-4, botH-2, true)
	topBox := components.RenderTitledPanel(m.theme, m.listPanelTitle(), m.listMetaCounter(), topBody, w, topH, true)
	botBox := components.RenderTitledPanel(m.theme, m.detailPanelTitle(), "", botBody, w, botH, false)
	return lipgloss.JoinVertical(lipgloss.Left, topBox, botBox)
}

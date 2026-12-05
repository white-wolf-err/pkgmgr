package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/modals"
	"github.com/white-wolf-err/pkgmgr/internal/ui/views"
)

// View renders the full-screen Bubble Tea v2 view cleanly inside the alternate screen.
func (m Model) View() tea.View {
	w := max(40, m.width)
	h := max(14, m.height)

	var content string
	if m.modal != ModalNone {
		content = m.renderActiveModal(w, h)
	} else {
		content = m.renderMainLayout(w, h)
	}

	v := tea.NewView(content)
	v.AltScreen = true
	if m.modal == ModalNone && m.isSearchActive() {
		v.Cursor = m.searchBeamCursor()
	}
	return v
}

func (m Model) searchBeamCursor() *tea.Cursor {
	var c *tea.Cursor
	switch m.activeTab {
	case components.TabInstall:
		c = m.installInput.Cursor()
	case components.TabRemove:
		c = m.removeInput.Cursor()
	}
	if c == nil {
		return nil
	}
	// Header occupies 2 rows (brand/status row + tabs row); "INSERT " is 7 columns.
	c.Position.X += 7
	c.Position.Y += 2
	c.Shape = tea.CursorBar
	c.Blink = true
	return c
}

func (m Model) renderMainLayout(w, h int) string {
	totalShown := 0
	switch m.activeTab {
	case components.TabInstall:
		totalShown = len(m.availMatches)
	case components.TabRemove:
		totalShown = len(m.instMatches)
	case components.TabUpdates:
		totalShown = len(m.updates)
	case components.TabRepos:
		totalShown = len(m.repos)
	}

	header := components.RenderHeader(m.theme, w, components.HeaderState{
		DistroLabel: m.caps.OS.PrettyName,
		ActiveTab:   m.activeTab,
		UpdateCount: len(m.updates),
		Interactive: m.isInteractiveDefault(),
		DryRun:      m.opts.DryRun,
		Syncing:     m.syncing,
		SyncSpinner: m.syncSpinner.View(),
		StatusNote:  m.statusMsg,
		TotalShown:  totalShown,
	})

	var filterBar string
	switch m.activeTab {
	case components.TabInstall:
		filterBar = views.RenderInstallFilterBar(m.theme, m.installInput, m.installSearch, m.installChips, m.installChipIdx, w)
	case components.TabRemove:
		filterBar = views.RenderRemoveFilterBar(m.theme, m.removeInput, m.removeSearch, m.removeFilter, m.cfg.General.RemoveFlags, w)
	case components.TabUpdates:
		filterBar = views.RenderUpdatesBar(m.theme, m.updates, m.sysUpgrade)
	case components.TabRepos:
		filterBar = views.RenderReposBar(m.theme, m.reposDirty, len(m.backups))
	}

	headerLines := strings.Count(header, "\n") + 1
	filterLines := strings.Count(filterBar, "\n") + 1
	footerLines := 2
	bodyH := max(6, h-headerLines-filterLines-footerLines-2)

	body := m.renderResponsiveBody(w, bodyH)

	ins, rem, upg := m.queueCounts()
	footer := components.RenderQueueFooter(m.theme, w, ins, rem, upg, m.sysUpgrade, m.contextualHints())

	return lipgloss.JoinVertical(lipgloss.Left, header, filterBar, body, footer)
}

func (m Model) renderResponsiveBody(w, bodyH int) string {
	// Wide split (>= 110 cols): side-by-side list + detail card.
	if w >= 110 && m.showPreview {
		leftW := (w * 54) / 100
		rightW := w - leftW
		listBox := m.theme.PaneActive.Width(leftW).Height(bodyH).Render(m.renderActiveList(leftW-4, bodyH-2))
		detailBox := m.theme.PaneBorder.Width(rightW).Height(bodyH).Render(m.renderActiveDetail(rightW-4, bodyH-2))
		return lipgloss.JoinHorizontal(lipgloss.Top, listBox, detailBox)
	}

	// Medium stacked (80..109 cols): top list + bottom detail card.
	if w >= 80 && m.showPreview {
		topH := max(5, (bodyH*56)/100)
		botH := max(4, bodyH-topH)
		listBox := m.theme.PaneActive.Width(w).Height(topH).Render(m.renderActiveList(w-4, topH-2))
		detailBox := m.theme.PaneBorder.Width(w).Height(botH).Render(m.renderActiveDetail(w-4, botH-2))
		return lipgloss.JoinVertical(lipgloss.Left, listBox, detailBox)
	}

	// Compact (< 80 cols or preview hidden): single full-width pane.
	return m.theme.PaneActive.Width(w).Height(bodyH).Render(m.renderActiveList(w-4, bodyH-2))
}

func (m Model) renderActiveList(innerW, innerH int) string {
	switch m.activeTab {
	case components.TabInstall:
		out, _, _ := views.RenderInstallList(m.theme, m.available, m.availMatches, m.installCursor, m.installOffset, innerH, innerW, m.isQueued)
		return out
	case components.TabRemove:
		out, _, _ := views.RenderRemoveList(m.theme, m.installed, m.instMatches, m.removeCursor, m.removeOffset, innerH, innerW, m.isQueued)
		return out
	case components.TabUpdates:
		out, _, _ := views.RenderUpdatesList(m.theme, m.updates, m.updatesCursor, m.updatesOffset, innerH, innerW, m.isQueued)
		return out
	case components.TabRepos:
		out, _, _ := views.RenderReposList(m.theme, m.repos, m.reposCursor, m.reposOffset, innerH, innerW)
		return out
	default:
		return ""
	}
}

func (m Model) renderActiveDetail(innerW, innerH int) string {
	switch m.activeTab {
	case components.TabInstall:
		return components.RenderDetailCard(m.theme, m.selectedInstallPkg(), m.detailLoading, innerW, innerH)
	case components.TabRemove:
		return components.RenderDetailCard(m.theme, m.selectedRemovePkg(), m.detailLoading, innerW, innerH)
	case components.TabUpdates:
		return components.RenderDetailCard(m.theme, m.selectedUpdatePkg(), m.detailLoading, innerW, innerH)
	case components.TabRepos:
		var repo *backend.RepoInfo
		if m.reposCursor >= 0 && m.reposCursor < len(m.repos) {
			r := m.repos[m.reposCursor]
			repo = &r
		}
		return views.RenderRepoDetail(m.theme, repo, m.reposCursor, len(m.repos))
	default:
		return ""
	}
}

func (m Model) renderActiveModal(w, h int) string {
	var box string
	switch m.modal {
	case ModalHelp:
		box = modals.RenderHelp(m.theme, w)
	case ModalSettings:
		box = modals.RenderSettings(m.theme, m.cfg, m.settingsCur, w)
	case ModalCleanup:
		box = modals.RenderCleanup(m.theme, countOrphans(m.installed), m.cleanupCur, w)
	case ModalBackups:
		box = modals.RenderBackups(m.theme, m.backups, m.backupCursor, w)
	case ModalRepoDiff:
		box = modals.RenderRepoDiff(m.theme, m.pendingDiff, w, h)
	case ModalSudoPrompt:
		box = modals.RenderSudoPrompt(m.theme, m.sudoInput, m.sudoErr, w)
	case ModalConfirm:
		box = modals.RenderConfirm(m.theme, m.confirm, w, h)
	case ModalProgress:
		box = modals.RenderProgress(m.theme, m.progress, w, h)
	}
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

func (m Model) contextualHints() string {
	if m.isSearchActive() {
		return "type to filter · ↑/↓ or Ctrl-j/k move · Tab switch tab · Enter/Esc exit search"
	}
	switch m.activeTab {
	case components.TabInstall:
		return "j/k move · gg/G jump · / search · h/l filter · Space select · Tab tab · U update · s settings · q quit"
	case components.TabRemove:
		return fmt.Sprintf("j/k move · / search · h/l filter · Space select (%s) · Tab tab · c cleanup · q quit", m.cfg.General.RemoveFlags)
	case components.TabUpdates:
		return "j/k move · Space select · a all · U full system update (-Syu) · Tab tab · R refresh · c clean cache · q quit"
	case components.TabRepos:
		return "j/k select · K/J move priority · Enter preview diff & apply · Tab tab · b backups · r reset · q quit"
	default:
		return "? help · q quit"
	}
}

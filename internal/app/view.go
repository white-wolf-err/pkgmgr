package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/modals"
	"github.com/white-wolf-err/pkgmgr/internal/ui/views"
)

// View renders the full-screen Bubble Tea v2 view cleanly inside the alternate screen.
func (m Model) View() tea.View {
	w := max(40, m.width)
	h := max(14, m.height)

	var content string
	var cursor *tea.Cursor
	if m.modal != ModalNone {
		content = m.renderActiveModal(w, h)
	} else {
		var headerLines int
		content, headerLines = m.renderMainLayout(w, h)
		if m.isSearchActive() {
			cursor = m.searchBeamCursor(headerLines)
		}
	}

	v := tea.NewView(content)
	v.AltScreen = true
	v.Cursor = cursor
	return v
}

func (m Model) renderMainLayout(w, h int) (string, int) {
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
		Variant:     m.cfg.General.UIVariant,
		ActiveTab:   m.activeTab,
		UpdateCount: len(m.updates),
		Interactive: m.isInteractiveDefault(),
		DryRun:      m.opts.DryRun,
		Syncing:     m.syncing,
		SyncSpinner: m.syncSpinner.View(),
		StatusNote:  m.statusMsg,
		TotalShown:  totalShown,
	})

	// Workbench wide mode displays filter chips in the left Sources rail instead of top bar.
	showTopChips := !(m.cfg.General.UIVariant == config.VariantWorkbench && w >= 115)

	var filterBar string
	switch m.activeTab {
	case components.TabInstall:
		filterBar = views.RenderInstallFilterBar(m.theme, m.installInput, m.installSearch, m.installChips, m.installChipIdx, w, showTopChips)
	case components.TabRemove:
		filterBar = views.RenderRemoveFilterBar(m.theme, m.removeInput, m.removeSearch, m.removeFilter, m.cfg.General.RemoveFlags, w, showTopChips)
	case components.TabUpdates:
		filterBar = views.RenderUpdatesBar(m.theme, m.updates, m.sysUpgrade)
	case components.TabRepos:
		filterBar = views.RenderReposBar(m.theme, m.reposDirty, len(m.backups))
	}

	headerLines := strings.Count(header, "\n") + 1
	filterLines := strings.Count(filterBar, "\n") + 1
	footerLines := 2
	bodyH := max(6, h-headerLines-filterLines-footerLines)

	body := m.renderResponsiveBody(w, bodyH)

	ins, rem, upg := m.queueCounts()
	footer := components.RenderQueueFooter(m.theme, w, ins, rem, upg, m.sysUpgrade, m.contextualHints())

	return lipgloss.JoinVertical(lipgloss.Left, header, filterBar, body, footer), headerLines
}

func (m Model) searchBeamCursor(headerLines int) *tea.Cursor {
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
	// "INSERT " prefix is 7 columns wide.
	c.Position.X += 7
	c.Position.Y += headerLines
	c.Shape = tea.CursorBar
	c.Blink = true
	return c
}

func (m Model) renderActiveList(innerW, innerH int, showDesc bool) string {
	switch m.activeTab {
	case components.TabInstall:
		out, _, _ := views.RenderInstallList(m.theme, m.available, m.availMatches, m.installCursor, m.installOffset, innerH, innerW, showDesc, m.queuedOp)
		return out
	case components.TabRemove:
		out, _, _ := views.RenderRemoveList(m.theme, m.installed, m.instMatches, m.removeCursor, m.removeOffset, innerH, innerW, showDesc, m.queuedOp)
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

func (m Model) renderActiveDetail(innerW, innerH int, compact bool) string {
	switch m.activeTab {
	case components.TabInstall:
		return components.RenderDetailCard(m.theme, m.selectedInstallPkg(), m.detailLoading, innerW, innerH, compact)
	case components.TabRemove:
		return components.RenderDetailCard(m.theme, m.selectedRemovePkg(), m.detailLoading, innerW, innerH, compact)
	case components.TabUpdates:
		return components.RenderDetailCard(m.theme, m.selectedUpdatePkg(), m.detailLoading, innerW, innerH, compact)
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

func (m Model) contextualHints() [][2]string {
	if m.isSearchActive() {
		return [][2]string{
			{"Type", "filter"},
			{"↑/↓", "move"},
			{"Tab", "switch tab"},
			{"Esc", "normal mode"},
		}
	}
	switch m.activeTab {
	case components.TabInstall:
		return [][2]string{
			{"j/k", "move"},
			{"/", "search"},
			{"h/l", "filter"},
			{"Space", "select"},
			{"Tab", "tab"},
			{"U", "sys-update"},
			{"v", "layout"},
			{"s", "settings"},
			{"?", "help"},
			{"q", "quit"},
		}
	case components.TabRemove:
		return [][2]string{
			{"j/k", "move"},
			{"/", "search"},
			{"h/l", "filter"},
			{"Space", "select (" + m.cfg.General.RemoveFlags + ")"},
			{"c", "cleanup"},
			{"Tab", "tab"},
			{"v", "layout"},
			{"q", "quit"},
		}
	case components.TabUpdates:
		return [][2]string{
			{"j/k", "move"},
			{"Space", "select"},
			{"a", "all"},
			{"U", "system update"},
			{"R", "refresh"},
			{"c", "cache"},
			{"v", "layout"},
			{"q", "quit"},
		}
	case components.TabRepos:
		return [][2]string{
			{"j/k", "select"},
			{"K/J", "priority"},
			{"Enter", "apply diff"},
			{"b", "backups"},
			{"r", "reset"},
			{"v", "layout"},
			{"q", "quit"},
		}
	default:
		return [][2]string{{"?", "help"}, {"q", "quit"}}
	}
}

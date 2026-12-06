package app

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/modals"
	"github.com/white-wolf-err/rig/internal/ui/views"
)

// View renders the full-screen Bubble Tea v2 view cleanly inside the alternate screen.
func (m Model) View() tea.View {
	w := max(40, m.width)
	h := max(14, m.height)

	var content string
	var cursor *tea.Cursor
	if m.modal != ModalNone {
		content = m.renderActiveModal(w, h)
		if m.modal == ModalInteractivePTY && m.interactiveSess != nil {
			vp := m.interactiveSess.Viewport(m.ptyScroll)
			cursor = modals.InteractiveScreenCursor(w, h, vp, m.interactiveSess.IsRunning(), m.ptyScroll)
		}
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

func (m Model) renderChromeTop(w, h int) (header, filterBar string, headerLines, spacerLines, filterLines, cursorX, cursorY int) {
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

	netSnap, netColors := m.currentNetSnapshot()
	header = components.RenderHeader(m.theme, w, components.HeaderState{
		DistroLabel: m.caps.OS.PrettyName,
		Variant:     m.cfg.General.UIVariant,
		ActiveTab:   m.activeTab,
		UpdateCount: len(m.updates),
		Network:     netSnap,
		TermColors:  netColors,
		Interactive: m.isInteractiveDefault(),
		DryRun:      m.opts.DryRun,
		Syncing:     m.syncing,
		SyncSpinner: m.syncSpinner.View(),
		StatusNote:  m.statusMsg,
		TotalShown:  totalShown,
	})

	// Workbench wide mode displays filter chips in the left Sources rail instead of top bar.
	showTopChips := !(m.cfg.General.UIVariant == config.VariantWorkbench && w >= 115)
	compactChrome := m.cfg.General.UIVariant == config.VariantMinimal || m.cfg.General.UIVariant == config.VariantCompact

	switch m.activeTab {
	case components.TabInstall:
		filterBar, cursorX, cursorY = views.RenderInstallFilterBar(m.theme, m.installInput, m.installSearch, m.installChips, m.installChipIdx, w, h, showTopChips, compactChrome)
	case components.TabRemove:
		filterBar, cursorX, cursorY = views.RenderRemoveFilterBar(m.theme, m.removeInput, m.removeSearch, m.removeFilter, m.cfg.General.RemoveFlags, w, h, showTopChips, compactChrome)
	case components.TabUpdates:
		filterBar = views.RenderUpdatesBar(m.theme, m.updates, m.sysUpgrade, w, h, compactChrome)
	case components.TabRepos:
		filterBar = views.RenderReposBar(m.theme, m.reposDirty, len(m.backups), w, h, compactChrome)
	}

	headerLines = strings.Count(header, "\n") + 1
	spacerLines = m.chromeSpacingLines(h)
	filterLines = strings.Count(filterBar, "\n") + 1
	return header, filterBar, headerLines, spacerLines, filterLines, cursorX, cursorY
}

func (m Model) renderMainLayout(w, h int) (string, int) {
	if m.net != nil && !m.syncing {
		key := m.bodyCacheKey(w, h)
		m.net.mu.Lock()
		hit := m.net.cachedOk && m.net.cachedKey == key
		cachedFilt := m.net.cachedFilt
		cachedBody := m.net.cachedBody
		cachedFoot := m.net.cachedFoot
		cachedPack := m.net.cachedPack
		m.net.mu.Unlock()
		if hit {
			totalShown := m.headerTotalShown()
			netSnap, netColors := m.currentNetSnapshot()
			header := components.RenderHeader(m.theme, w, components.HeaderState{
				DistroLabel: m.caps.OS.PrettyName,
				Variant:     m.cfg.General.UIVariant,
				ActiveTab:   m.activeTab,
				UpdateCount: len(m.updates),
				Network:     netSnap,
				TermColors:  netColors,
				Interactive: m.isInteractiveDefault(),
				DryRun:      m.opts.DryRun,
				Syncing:     m.syncing,
				SyncSpinner: m.syncSpinner.View(),
				StatusNote:  m.statusMsg,
				TotalShown:  totalShown,
			})
			headerLines := strings.Count(header, "\n") + 1
			spacerLines := m.chromeSpacingLines(h)
			if spacerLines > 0 {
				return lipgloss.JoinVertical(lipgloss.Left, header, "", cachedFilt, cachedBody, cachedFoot), headerLines + spacerLines + cachedPack
			}
			return lipgloss.JoinVertical(lipgloss.Left, header, cachedFilt, cachedBody, cachedFoot), headerLines + cachedPack
		}
	}

	header, filterBar, headerLines, spacerLines, filterLines, cursorX, cursorY := m.renderChromeTop(w, h)
	footerLines := 2
	bodyH := max(6, h-headerLines-spacerLines-filterLines-footerLines)

	body := m.renderResponsiveBody(w, bodyH)

	ins, rem, upg := m.queueCounts()
	footer := components.RenderQueueFooter(m.theme, w, ins, rem, upg, m.sysUpgrade, m.contextualHints())

	if m.net != nil && !m.syncing {
		key := m.bodyCacheKey(w, h)
		m.net.mu.Lock()
		m.net.cachedKey = key
		m.net.cachedFilt = filterBar
		m.net.cachedBody = body
		m.net.cachedFoot = footer
		m.net.cachedPack = cursorY + (cursorX << 16)
		m.net.cachedOk = true
		m.net.mu.Unlock()
	}

	if spacerLines > 0 {
		return lipgloss.JoinVertical(lipgloss.Left, header, "", filterBar, body, footer), headerLines + spacerLines + cursorY + (cursorX << 16)
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, filterBar, body, footer), headerLines + cursorY + (cursorX << 16)
}

func (m Model) headerTotalShown() int {
	switch m.activeTab {
	case components.TabInstall:
		return len(m.availMatches)
	case components.TabRemove:
		return len(m.instMatches)
	case components.TabUpdates:
		return len(m.updates)
	case components.TabRepos:
		return len(m.repos)
	default:
		return 0
	}
}

func (m Model) searchBeamCursor(packedOffset int) *tea.Cursor {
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
	cursorX := packedOffset >> 16
	cursorY := packedOffset & 0xffff
	w := max(40, m.width)
	h := max(14, m.height)
	c.Position.X = min(w-1, max(0, c.Position.X+cursorX))
	c.Position.Y = min(h-1, max(0, c.Position.Y+cursorY))
	c.Shape = tea.CursorBar
	c.Blink = true
	return c
}

func (m Model) renderActiveList(innerW, innerH int, showDesc bool) string {
	switch m.activeTab {
	case components.TabInstall:
		if len(m.availMatches) == 0 && m.syncing {
			msg := "Loading package catalog..."
			if m.opts.InitialSource != "" {
				msg = "Loading " + m.opts.InitialSource + " catalog..."
			}
			return m.theme.BadgeInfo.Render("  " + m.syncSpinner.View() + " " + msg)
		}
		out, _, _ := views.RenderInstallList(m.theme, m.available, m.availMatches, m.installCursor, m.installOffset, innerH, innerW, showDesc, m.queuedOp)
		return out
	case components.TabRemove:
		if len(m.instMatches) == 0 && m.syncing {
			return m.theme.BadgeInfo.Render("  " + m.syncSpinner.View() + " Loading installed packages...")
		}
		out, _, _ := views.RenderRemoveList(m.theme, m.installed, m.instMatches, m.removeCursor, m.removeOffset, innerH, innerW, showDesc, m.queuedOp)
		return out
	case components.TabUpdates:
		out, _, _ := views.RenderUpdatesList(m.theme, m.updates, m.updatesCursor, m.updatesOffset, innerH, innerW, showDesc, m.isQueued)
		return out
	case components.TabRepos:
		out, _, _ := views.RenderReposList(m.theme, m.repos, m.reposCursor, m.reposOffset, innerH, innerW)
		return out
	default:
		return ""
	}
}

func (m Model) renderActiveDetail(innerW, innerH int, compact bool) string {
	var pkg *backend.Package
	switch m.activeTab {
	case components.TabInstall:
		pkg = m.selectedInstallPkg()
	case components.TabRemove:
		pkg = m.selectedRemovePkg()
	case components.TabUpdates:
		pkg = m.selectedUpdatePkg()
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
	var opts components.DetailCardOpts
	opts = components.DetailCardOpts{
		Loading:      m.detailLoading,
		Width:        innerW,
		Height:       innerH,
		Compact:      compact,
		ScrollOffset: m.detailScroll,
	}
	if pkg != nil {
		if op, ok := m.queuedOp(pkg.Key); ok {
			opts.IsQueued = true
			opts.QueuedOp = op
		}
	}
	out, _ := components.RenderDetailCardView(m.theme, pkg, opts)
	return out
}

func (m Model) renderSelectedPanelBody(innerW, innerH int) string {
	return components.RenderSelectedPackages(m.theme, m.sortedQueueActions(), m.sysUpgrade, innerW, innerH)
}

func (m Model) selectedQueueCount() int {
	n := len(m.queue)
	if m.sysUpgrade {
		n++
	}
	return n
}

func (m Model) selectedPanelMeta() string {
	ins, rem, upg := m.queueCounts()
	if ins == 0 && rem == 0 && upg == 0 && !m.sysUpgrade {
		return "empty"
	}
	var parts []string
	if ins > 0 {
		parts = append(parts, "+"+strconv.Itoa(ins))
	}
	if rem > 0 {
		parts = append(parts, "-"+strconv.Itoa(rem))
	}
	if upg > 0 || m.sysUpgrade {
		u := upg
		if m.sysUpgrade {
			u++
		}
		parts = append(parts, m.theme.Icons.Update+strconv.Itoa(u))
	}
	return strings.Join(parts, " ")
}

func (m Model) renderActiveModal(w, h int) string {
	var box string
	switch m.modal {
	case ModalHelp:
		box = modals.RenderHelpView(m.theme, m.helpScroll, w, h)
	case ModalSettings:
		box = modals.RenderSettings(m.theme, m.cfg, m.settingsCur, w, h)
	case ModalCleanup:
		scope := m.activeCleanupScope()
		box = modals.RenderCleanup(m.theme, modals.CleanupState{
			Scope:       scope,
			OrphanCount: countOrphansForScope(m.installed, scope),
			NativeCount: len(nativeInstalledPackages(m.installed, m.provider)),
			PrimaryID:   primaryProviderID(m.provider),
			HasAUR:      m.hasCleanupScope("aur"),
			HasFlatpak:  m.hasCleanupScope("flatpak"),
			HasSnap:     m.hasCleanupScope("snap"),
			Cursor:      m.cleanupCur,
		}, w, h)
	case ModalBackups:
		box = modals.RenderBackups(m.theme, m.backups, m.backupCursor, w, h)
	case ModalRepoDiff:
		box = modals.RenderRepoDiff(m.theme, m.pendingDiff, w, h)
	case ModalSudoPrompt:
		box = modals.RenderSudoPrompt(m.theme, m.sudoInput, m.sudoErr, w, h)
	case ModalConfirm:
		box = modals.RenderConfirm(m.theme, m.confirm, w, h)
	case ModalProgress:
		box = modals.RenderProgress(m.theme, m.progress, w, h)
	case ModalInteractivePTY:
		if m.interactiveSess != nil {
			vp := m.interactiveSess.Viewport(m.ptyScroll)
			box = modals.RenderInteractivePTY(m.theme, modals.InteractiveModalState{
				Viewport:            vp,
				Running:             m.interactiveSess.IsRunning(),
				Result:              m.ptyResult,
				SpinnerView:         m.progress.Spinner.View(),
				ScrollOffset:        m.ptyScroll,
				StepSummary:         m.ptySummary,
				DryRunDownloadBytes: m.confirm.DryRun.NetDownloadBytes,
				DryRunDeltaBytes:    m.confirm.DryRun.NetInstalledDeltaBytes,
				DryRunItems:         m.confirm.DryRun.Items,
			}, w, h)
		}
	case ModalHistory:
		var jsonLog, textLog string
		if m.history != nil {
			jsonLog = m.history.LogPath()
			textLog = m.history.HumanLogPath()
		}
		box = modals.RenderHistory(m.theme, m.historyEntries, m.historyCursor, m.historyFilter, jsonLog, textLog, w, h)
	}
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

func (m Model) activeQuery() string {
	switch m.activeTab {
	case components.TabInstall:
		return m.installInput.Value()
	case components.TabRemove:
		return m.removeInput.Value()
	default:
		return ""
	}
}

func (m Model) contextualHints() [][2]string {
	if m.isSearchActive() {
		return [][2]string{
			{"Type", "filter"},
			{"↑/↓", "move"},
			{"Space", "select(↑/↓)"},
			{"Enter/Esc", "lock results"},
			{"Tab", "switch tab"},
		}
	}
	hasQuery := m.activeQuery() != ""
	switch m.activeTab {
	case components.TabInstall:
		hints := [][2]string{
			{"j/k", "move"},
			{"/", "search"},
		}
		if hasQuery {
			hints = append(hints, [2]string{"Esc", "clear filter"})
		}
		return append(hints,
			[2]string{"h/l", "filter"},
			[2]string{"Space", "select"},
			[2]string{"J/K", "scroll info"},
			[2]string{"Tab", "tab"},
			[2]string{"U", "sys-update"},
			[2]string{"v", "layout"},
			[2]string{"o", "logs"},
			[2]string{"?", "help"},
			[2]string{"q", "quit"},
		)
	case components.TabRemove:
		hints := [][2]string{
			{"j/k", "move"},
			{"/", "search"},
		}
		if hasQuery {
			hints = append(hints, [2]string{"Esc", "clear filter"})
		}
		return append(hints,
			[2]string{"h/l", "filter"},
			[2]string{"Space", "select (" + m.cfg.General.RemoveFlags + ")"},
			[2]string{"J/K", "scroll info"},
			[2]string{"c", "cleanup"},
			[2]string{"Tab", "tab"},
			[2]string{"v", "layout"},
			[2]string{"o", "logs"},
			[2]string{"q", "quit"},
		)
	case components.TabUpdates:
		return [][2]string{
			{"j/k", "move"},
			{"Space", "select"},
			{"a", "all"},
			{"U", "system update"},
			{"J/K", "scroll info"},
			{"R", "refresh"},
			{"c", "cache"},
			{"v", "layout"},
			{"o", "logs"},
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
			{"o", "logs"},
			{"q", "quit"},
		}
	default:
		return [][2]string{{"?", "help"}, {"q", "quit"}}
	}
}

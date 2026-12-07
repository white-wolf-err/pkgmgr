package app

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/modals"
	"github.com/white-wolf-err/rig/internal/ui/views"
)

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if m.modal == ModalInteractivePTY {
		return m.handleInteractiveModalKey(msg, key)
	}
	if key == "ctrl+c" {
		if m.modal == ModalProgress && !m.progress.Running {
			m.modal = ModalNone
			return m, nil
		}
		if m.modal == ModalProgress && m.progress.Running {
			return m.interruptProgressTx()
		}
		if m.tracker != nil {
			m.tracker.EndSession("interrupted", "SIGINT", "user pressed Ctrl+C")
		}
		m.stopNetwork()
		return m, tea.Quit
	}

	if m.modal != ModalNone {
		return m.handleModalKey(msg, key)
	}

	if m.isSearchActive() {
		return m.handleSearchInputKey(msg, key)
	}

	// Handle pending Vim 'g' sequence (`gg`, `gt`, `gT`).
	if m.pendingG {
		m.pendingG = false
		switch key {
		case "g":
			m.jumpTop()
			return m, m.inspectSelectedCmd()
		case "t":
			return m.switchTab(components.TabID((int(m.activeTab) + 1) % 4))
		case "T":
			return m.switchTab(components.TabID((int(m.activeTab) + 3) % 4))
		case "esc":
			return m, nil
		}
	}

	switch key {
	case "g":
		m.pendingG = true
		return m, nil
	case "q":
		if m.tracker != nil {
			m.tracker.EndSession("closed", "", "")
		}
		m.stopNetwork()
		return m, tea.Quit
	case "esc":
		if m.activeTab == components.TabInstall {
			if m.installInput.Value() != "" {
				m.installInput.SetValue("")
				return m, m.runInstallSearchCmd()
			}
			if m.installChipIdx != 0 {
				m.installChipIdx = 0
				return m, m.runInstallSearchCmd()
			}
		}
		if m.activeTab == components.TabRemove {
			if m.removeInput.Value() != "" {
				m.removeInput.SetValue("")
				return m, m.runRemoveSearchCmd()
			}
			if m.removeFilter != 0 {
				m.removeFilter = 0
				return m, m.runRemoveSearchCmd()
			}
		}
		return m, nil
	case "?":
		m.helpScroll = 0
		m.modal = ModalHelp
		return m, nil
	case "s":
		m.settingsCur = 0
		m.modal = ModalSettings
		return m, nil
	case "o":
		if m.history != nil {
			recs, err := m.history.ReadRecent(200)
			if err == nil {
				m.historyEntries = recs
			} else {
				m.historyEntries = nil
			}
		}
		m.historyCursor = 0
		m.historyFilter = 0
		m.modal = ModalHistory
		return m, nil
	case "v":
		m.cycleVariant(1)
		_ = config.Save(m.configPath, m.cfg)
		m.syncInputWidths()
		m.updateListLengthsAndClamp()
		m.statusMsg = "Layout: " + string(m.cfg.General.UIVariant)
		return m, nil
	case "p", "ctrl+/":
		m.showPreview = !m.showPreview
		return m, nil
	case "ctrl+r", "R":
		return m, m.forceSyncAfterMutationCmd()
	case "1":
		return m.switchTab(components.TabInstall)
	case "2":
		return m.switchTab(components.TabRemove)
	case "3":
		return m.switchTab(components.TabUpdates)
	case "4":
		return m.switchTab(components.TabRepos)
	case "H", "shift+tab":
		return m.switchTab(components.TabID((int(m.activeTab) + 3) % 4))
	case "L", "tab":
		return m.switchTab(components.TabID((int(m.activeTab) + 1) % 4))
	case "x", "u":
		n := len(m.queue)
		if m.sysUpgrade {
			n++
		}
		m.queue = make(map[string]backend.TxAction)
		m.sysUpgrade = false
		if n > 0 {
			m.statusMsg = fmt.Sprintf("Unselected %d queued item(s)", n)
		} else {
			m.statusMsg = "Queue is already empty"
		}
		return m, nil
	case "U":
		return m.openSystemUpgradeConfirm()
	case "/", "i":
		if m.activeTab == components.TabInstall {
			m.installSearch = true
			m.searchNavigated = false
			m.installInput.Placeholder = "type to filter..."
			return m, m.installInput.Focus()
		}
		if m.activeTab == components.TabRemove {
			m.removeSearch = true
			m.searchNavigated = false
			m.removeInput.Placeholder = "type to filter..."
			return m, m.removeInput.Focus()
		}
		return m, nil
	case "j", "down":
		m.moveCursor(1)
		return m, m.inspectSelectedCmd()
	case "k", "up":
		m.moveCursor(-1)
		return m, m.inspectSelectedCmd()
	case "G":
		m.jumpBottom()
		return m, m.inspectSelectedCmd()
	case "ctrl+d", "pgdown":
		m.moveCursor(max(1, m.listHeight()/2))
		return m, m.inspectSelectedCmd()
	case "ctrl+u", "pgup":
		m.moveCursor(-max(1, m.listHeight()/2))
		return m, m.inspectSelectedCmd()
	case "h", "left":
		return m.cycleFilter(-1)
	case "l", "right":
		return m.cycleFilter(1)
	case "space":
		return m.toggleCurrentSelection(true)
	case "a":
		return m.toggleSelectAllUpdates()
	case "J", "]":
		if m.activeTab == components.TabRepos && key == "J" {
			m.moveRepoPriority(1)
		} else {
			m.detailScroll++
		}
		return m, nil
	case "K", "[":
		if m.activeTab == components.TabRepos && key == "K" {
			m.moveRepoPriority(-1)
		} else {
			m.detailScroll = max(0, m.detailScroll-1)
		}
		return m, nil
	case "r":
		if m.activeTab == components.TabRepos && m.reposDirty {
			return m, m.startSyncCmd()
		}
		return m, nil
	case "b":
		if m.activeTab == components.TabRepos {
			m.backupCursor = 0
			m.modal = ModalBackups
		}
		return m, nil
	case "c":
		m.cleanupCur = 0
		m.cleanupScopes = m.cleanupScopeList()
		m.cleanupScopeIdx = 0
		m.modal = ModalCleanup
		return m, nil
	case "enter":
		return m.handlePrimaryEnter()
	}
	return m, nil
}

func (m Model) isSearchActive() bool {
	return (m.activeTab == components.TabInstall && m.installSearch) ||
		(m.activeTab == components.TabRemove && m.removeSearch)
}

func (m Model) handleSearchInputKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "enter":
		m.installSearch = false
		m.removeSearch = false
		m.searchNavigated = false
		m.installInput.Placeholder = "type / to search packages..."
		m.removeInput.Placeholder = "type / to filter installed..."
		m.installInput.Blur()
		m.removeInput.Blur()
		return m, nil
	case "tab":
		return m.switchTab(components.TabID((int(m.activeTab) + 1) % 4))
	case "shift+tab":
		return m.switchTab(components.TabID((int(m.activeTab) + 3) % 4))
	case "up", "ctrl+k":
		m.moveCursor(-1)
		m.searchNavigated = true
		return m, m.inspectSelectedCmd()
	case "down", "ctrl+j":
		m.moveCursor(1)
		m.searchNavigated = true
		return m, m.inspectSelectedCmd()
	case "pgup":
		m.moveCursor(-max(1, m.listHeight()/2))
		m.searchNavigated = true
		return m, m.inspectSelectedCmd()
	case "pgdown":
		m.moveCursor(max(1, m.listHeight()/2))
		m.searchNavigated = true
		return m, m.inspectSelectedCmd()
	case "ctrl+space", "ctrl+@":
		m.searchNavigated = true
		return m.toggleCurrentSelection(true)
	case "space":
		if m.searchNavigated {
			return m.toggleCurrentSelection(true)
		}
	}

	if m.activeTab == components.TabInstall {
		prev := m.installInput.Value()
		var cmd tea.Cmd
		m.installInput, cmd = m.installInput.Update(msg)
		if m.installInput.Value() != prev {
			m.searchNavigated = false
			return m, tea.Batch(cmd, m.runInstallSearchCmd())
		}
		return m, cmd
	}

	prev := m.removeInput.Value()
	var cmd tea.Cmd
	m.removeInput, cmd = m.removeInput.Update(msg)
	if m.removeInput.Value() != prev {
		m.searchNavigated = false
		return m, tea.Batch(cmd, m.runRemoveSearchCmd())
	}
	return m, cmd
}

func (m Model) handleModalKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch m.modal {
	case ModalHelp:
		maxS := modals.HelpMaxScroll(max(40, m.width), max(14, m.height))
		switch key {
		case "esc", "?", "q", "enter":
			m.modal = ModalNone
		case "j", "down":
			m.helpScroll = min(maxS, m.helpScroll+1)
		case "k", "up":
			m.helpScroll = max(0, m.helpScroll-1)
		case "ctrl+d", "pgdown":
			m.helpScroll = min(maxS, m.helpScroll+5)
		case "ctrl+u", "pgup":
			m.helpScroll = max(0, m.helpScroll-5)
		case "g":
			m.helpScroll = 0
		case "G":
			m.helpScroll = maxS
		}
		return m, nil

	case ModalSettings:
		return m.handleSettingsKey(key)

	case ModalCleanup:
		return m.handleCleanupKey(key)

	case ModalBackups:
		return m.handleBackupsKey(key)

	case ModalRepoDiff:
		switch key {
		case "esc", "q":
			m.modal = ModalNone
		case "enter":
			return m.executeRepoApply()
		}
		return m, nil

	case ModalSudoPrompt:
		switch key {
		case "esc":
			m.modal = ModalNone
			m.sudoChecking = false
			m.sudoRetryCount = 0
			m.sudoErr = ""
			m.sudoInput.SetValue("")
			m.clearQuickQueue()
			return m, nil
		case "enter":
			if m.sudoChecking {
				return m, nil
			}
			pw := m.sudoInput.Value()
			m.sudoChecking = true
			m.sudoErr = "Verifying credentials..."
			return m, func() tea.Msg {
				err := runner.ValidateSudoPassword(context.Background(), pw)
				return sudoAuthMsg{pw: pw, err: err}
			}
		default:
			var cmd tea.Cmd
			m.sudoInput, cmd = m.sudoInput.Update(msg)
			return m, cmd
		}

	case ModalConfirm:
		return m.handleConfirmKey(msg, key)

	case ModalProgress:
		if m.progress.Running {
			return m, nil
		}
		if key == "r" && m.progress.Result != nil && !m.progress.Result.Success && m.progress.Result.RetryInteractive {
			specs, err := m.buildInteractiveRetrySpecs()
			if err != nil {
				m.statusMsg = "Interactive retry failed: " + err.Error()
				return m, nil
			}
			m.modal = ModalNone
			return m.launchInteractive(specs, m.pendingTarget)
		}
		if key == "enter" || key == "esc" || key == "q" {
			m.modal = ModalNone
			m.quickQueueKey = ""
			m.quickSysUpgrade = false
			m.pruneStaleQueue()
			return m, m.inspectSelectedCmd()
		}
		return m, nil

	case ModalInteractivePTY:
		return m.handleInteractiveModalKey(msg, key)

	case ModalHistory:
		filtered := modals.FilterHistoryEntries(m.historyEntries, m.historyFilter)
		switch key {
		case "esc", "o", "q", "enter":
			m.modal = ModalNone
		case "f", "h", "left", "l", "right", "tab":
			delta := 1
			if key == "h" || key == "left" {
				delta = -1
			}
			m.historyFilter = (m.historyFilter + delta + 3) % 3
			m.historyCursor = 0
		case "j", "down":
			if m.historyCursor+1 < len(filtered) {
				m.historyCursor++
			}
		case "k", "up":
			if m.historyCursor > 0 {
				m.historyCursor--
			}
		case "ctrl+d", "pgdown":
			if len(filtered) > 0 {
				m.historyCursor = min(len(filtered)-1, m.historyCursor+5)
			}
		case "ctrl+u", "pgup":
			m.historyCursor = max(0, m.historyCursor-5)
		case "g":
			m.historyCursor = 0
		case "G":
			if len(filtered) > 0 {
				m.historyCursor = len(filtered) - 1
			}
		}
		return m, nil
	}
	return m, nil
}

func (m Model) handleConfirmKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.modal = ModalNone
		m.clearQuickQueue()
		return m, nil
	case "tab":
		if m.confirm.HasProtected {
			if m.confirm.ProtectedInput.Focused() {
				m.confirm.ProtectedInput.Blur()
				return m, nil
			}
			return m, m.confirm.ProtectedInput.Focus()
		}
	case "b":
		if m.confirm.OmarchyGuard {
			m.confirm.BypassOmarchyGuard = !m.confirm.BypassOmarchyGuard
			m.rebuildConfirmCommands()
			return m, nil
		}
	case "i":
		if !m.confirm.HasProtected || !m.confirm.ProtectedInput.Focused() {
			m.confirm.Interactive = !m.confirm.Interactive
			m.rebuildConfirmCommands()
			return m, nil
		}
	case "enter":
		if m.confirm.OmarchyGuard && !m.confirm.BypassOmarchyGuard {
			m.modal = ModalNone
			m.clearQuickQueue()
			m.statusMsg = "Update stopped by Omarchy hook — run 'omarchy update' (or press [b] in Confirm to bypass)"
			return m, nil
		}
		if m.confirm.HasProtected && strings.TrimSpace(m.confirm.ProtectedInput.Value()) != "CONFIRM" {
			m.confirm.ProtectedErr = "Type CONFIRM in uppercase to unlock protected package removal."
			return m, nil
		}
		m.modal = ModalNone
		targets := stringsJoinTargets(m.confirm.Actions, m.confirm.SysUpgrade)
		if len(m.confirm.Actions) == 0 && m.confirm.SysUpgrade {
			m.pendingRetry = txRetryOrigin{
				kind:               txSourceSystemUpgrade,
				sysUpgrade:         true,
				explicitPrefix:     m.cfg.Priorities.ExplicitRepoPrefix,
				bypassOmarchyGuard: m.confirm.BypassOmarchyGuard,
			}
		} else {
			m.pendingRetry = txRetryOrigin{
				kind:               txSourceConfirm,
				actions:            append([]backend.TxAction(nil), m.confirm.Actions...),
				sysUpgrade:         m.confirm.SysUpgrade,
				explicitPrefix:     m.cfg.Priorities.ExplicitRepoPrefix,
				bypassOmarchyGuard: m.confirm.BypassOmarchyGuard,
			}
		}
		if m.confirm.Interactive && !m.opts.DryRun {
			return m.launchInteractive(m.confirm.Commands, targets)
		}
		return m.beginNonInteractiveOrSudo(m.confirm.Commands, targets, "tx")
	}

	if m.confirm.HasProtected {
		var cmd tea.Cmd
		m.confirm.ProtectedInput, cmd = m.confirm.ProtectedInput.Update(msg)
		m.confirm.ProtectedErr = ""
		return m, cmd
	}
	return m, nil
}

func (m Model) handleSettingsKey(key string) (tea.Model, tea.Cmd) {
	const numRows = 11
	switch key {
	case "esc", "s", "q":
		m.modal = ModalNone
		_ = config.Save(m.configPath, m.cfg)
		return m, nil
	case "j", "down":
		m.settingsCur = (m.settingsCur + 1) % numRows
	case "k", "up":
		m.settingsCur = (m.settingsCur + numRows - 1) % numRows
	case "h", "left", "l", "right", "enter", "space":
		delta := 1
		if key == "h" || key == "left" {
			delta = -1
		}
		needResort, needResync, netCmd := m.cycleSetting(m.settingsCur, delta)
		_ = config.Save(m.configPath, m.cfg)
		if needResync {
			m.detailCache = make(map[string]backend.Package)
			m.rebuildInstallChips(m.repos)
			return m, tea.Batch(netCmd, m.forceSyncAfterMutationCmd())
		}
		if needResort {
			m.detailCache = make(map[string]backend.Package)
			if m.cacheStore != nil {
				_ = m.cacheStore.Invalidate()
			}
			m.applyPreferredRepoPriority()
			m.rebuildInstallChips(m.repos)
			m.refreshCatalogIndexesAndMatches()
			m.installCursor, m.installOffset = 0, 0
			m.removeCursor, m.removeOffset = 0, 0
			m.updateListLengthsAndClamp()
			return m, tea.Batch(netCmd, m.inspectSelectedCmd())
		}
		return m, netCmd
	}
	return m, nil
}

func (m *Model) cycleVariant(delta int) {
	idx := 0
	for i, v := range config.UIVariants {
		if v == m.cfg.General.UIVariant {
			idx = i
		}
	}
	m.cfg.General.UIVariant = config.UIVariants[(idx+delta+len(config.UIVariants))%len(config.UIVariants)]
}

func (m *Model) cycleSetting(row, delta int) (needResort bool, needResync bool, netCmd tea.Cmd) {
	switch row {
	case 0:
		if m.cfg.General.ExecutionMode == config.ExecNonInteractive {
			m.cfg.General.ExecutionMode = config.ExecInteractive
		} else {
			m.cfg.General.ExecutionMode = config.ExecNonInteractive
		}
	case 1:
		flags := []string{"-Rs", "-Rns", "-R"}
		idx := 0
		for i, f := range flags {
			if f == m.cfg.General.RemoveFlags {
				idx = i
			}
		}
		m.cfg.General.RemoveFlags = flags[(idx+delta+len(flags))%len(flags)]
	case 2:
		helpers := []config.AURHelperMode{config.AURAuto, config.AURParu, config.AURYay, config.AUROff}
		idx := 0
		for i, h := range helpers {
			if h == m.cfg.General.AURHelper {
				idx = i
			}
		}
		m.cfg.General.AURHelper = helpers[(idx+delta+len(helpers))%len(helpers)]
		if setter, ok := m.provider.(interface{ SetAURHelper(string) }); ok {
			setter.SetAURHelper(string(m.cfg.General.AURHelper))
		}
		return false, true, nil
	case 3:
		m.cycleVariant(delta)
		m.syncInputWidths()
		m.updateListLengthsAndClamp()
	case 4:
		modes := []config.ThemeMode{config.ThemeTerminal, config.ThemeHighContrast, config.ThemeMono}
		idx := 0
		for i, tm := range modes {
			if tm == m.cfg.General.ThemeMode {
				idx = i
			}
		}
		m.cfg.General.ThemeMode = modes[(idx+delta+len(modes))%len(modes)]
		m.rebuildTheme()
	case 5:
		icons := []config.IconMode{config.IconAuto, config.IconUnicode, config.IconNerd, config.IconAscii}
		idx := 0
		for i, im := range icons {
			if im == m.cfg.General.IconMode {
				idx = i
			}
		}
		m.cfg.General.IconMode = icons[(idx+delta+len(icons))%len(icons)]
		m.rebuildTheme()
	case 6:
		choices := []string{"auto"}
		for _, r := range m.repos {
			choices = append(choices, r.ID)
		}
		idx := 0
		for i, c := range choices {
			if c == m.cfg.Priorities.PreferredRepo {
				idx = i
			}
		}
		m.cfg.Priorities.PreferredRepo = choices[(idx+delta+len(choices))%len(choices)]
		return true, false, nil
	case 7:
		m.cfg.Priorities.ExplicitRepoPrefix = !m.cfg.Priorities.ExplicitRepoPrefix
	case 8:
		m.cfg.Network.Enabled = !m.cfg.Network.Enabled
		return false, false, m.reconfigureNetwork()
	case 9:
		styles := config.NetworkStyles
		idx := 0
		for i, st := range styles {
			if st == m.cfg.Network.Style {
				idx = i
			}
		}
		m.cfg.Network.Style = styles[(idx+delta+len(styles))%len(styles)]
		return false, false, m.reconfigureNetwork()
	case 10:
		m.cfg.Network.Animation = !m.cfg.Network.Animation
		return false, false, m.reconfigureNetwork()
	}
	return false, false, nil
}

func (m Model) handleCleanupKey(key string) (tea.Model, tea.Cmd) {
	const numCleanupOpts = 4
	switch key {
	case "esc", "q":
		m.modal = ModalNone
	case "j", "down":
		m.cleanupCur = (m.cleanupCur + 1) % numCleanupOpts
	case "k", "up":
		m.cleanupCur = (m.cleanupCur + numCleanupOpts - 1) % numCleanupOpts
	case "h", "left":
		if len(m.cleanupScopes) > 1 {
			m.cleanupScopeIdx = (m.cleanupScopeIdx + len(m.cleanupScopes) - 1) % len(m.cleanupScopes)
		}
	case "l", "right":
		if len(m.cleanupScopes) > 1 {
			m.cleanupScopeIdx = (m.cleanupScopeIdx + 1) % len(m.cleanupScopes)
		}
	case "enter":
		m.modal = ModalNone
		interactive := m.isInteractiveDefault()
		m.confirm.DryRun = backend.DryRunResult{}
		scope := m.activeCleanupScope()
		switch m.cleanupCur {
		case 0:
			orphans := orphansForScope(m.installed, scope)
			var (
				specs []backend.CommandSpec
				err   error
			)
			if mp, ok := m.provider.(*backend.MultiProvider); ok {
				specs, err = mp.BuildCleanupOrphansForSource(context.Background(), scope, orphans, interactive)
			} else {
				specs, err = m.provider.BuildCleanupOrphans(orphans, interactive)
			}
			if err != nil {
				m.statusMsg = err.Error()
				return m, nil
			}
			targets := append([]string(nil), orphans...)
			if len(targets) == 0 {
				targets = []string{"clean-orphans"}
			}
			m.pendingRetry = txRetryOrigin{
				kind:         txSourceCleanupOrphans,
				cleanupPkgs:  append([]string(nil), orphans...),
				cleanupScope: scope,
			}
			if interactive && !m.opts.DryRun {
				return m.launchInteractive(specs, targets)
			}
			return m.beginNonInteractiveOrSudo(specs, targets, "tx")
		case 1, 2:
			mode := backend.CacheCleanSmart
			if m.cleanupCur == 2 {
				mode = backend.CacheCleanFull
			}
			var (
				specs []backend.CommandSpec
				err   error
			)
			if mp, ok := m.provider.(*backend.MultiProvider); ok {
				specs, err = mp.BuildCleanupCacheForSource(context.Background(), scope, mode, interactive)
			} else if dc, ok := m.provider.(backend.DeepCacheCleaner); ok {
				specs, err = dc.BuildCleanupCacheMode(mode, interactive)
			} else {
				specs, err = m.provider.BuildCleanupCache(interactive)
			}
			if err != nil {
				m.statusMsg = err.Error()
				return m, nil
			}
			m.pendingRetry = txRetryOrigin{
				kind:         txSourceCleanupCache,
				cleanupScope: scope,
				cleanupMode:  mode,
			}
			if interactive && !m.opts.DryRun {
				return m.launchInteractive(specs, []string{"clean-cache"})
			}
			return m.beginNonInteractiveOrSudo(specs, []string{"clean-cache"}, "tx")
		case 3:
			if scope == "aur" || scope == "flatpak" || scope == "snap" {
				primaryID := primaryProviderID(m.provider)
				if primaryID == "" {
					primaryID = "All Sources"
				}
				m.statusMsg = fmt.Sprintf("Reinstall only applies to native OS packages — switch Scope to All Sources or %s.", primaryID)
				return m, nil
			}
			rp, ok := m.provider.(backend.ReinstallProvider)
			if !ok {
				m.statusMsg = "Native package reinstallation is not supported on this backend."
				return m, nil
			}
			native := nativeInstalledPackages(m.installed, m.provider)
			specs, err := rp.BuildReinstall(native, interactive)
			if err != nil {
				m.statusMsg = err.Error()
				return m, nil
			}
			m.pendingRetry = txRetryOrigin{
				kind:        txSourceReinstallAll,
				cleanupPkgs: append([]string(nil), native...),
			}
			if interactive && !m.opts.DryRun {
				return m.launchInteractive(specs, []string{"reinstall-all"})
			}
			return m.beginNonInteractiveOrSudo(specs, []string{"reinstall-all"}, "tx")
		}
	}
	return m, nil
}

func (m Model) handleBackupsKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.modal = ModalNone
	case "j", "down":
		if m.backupCursor+1 < len(m.backups) {
			m.backupCursor++
		}
	case "k", "up":
		if m.backupCursor > 0 {
			m.backupCursor--
		}
	case "enter":
		if m.backupCursor < len(m.backups) {
			if runner.NeedsSudoPrompt([]backend.CommandSpec{{NeedsRoot: true}}, m.sudoPass != "") {
				m.pendingAction = "repo_rollback"
				m.modal = ModalSudoPrompt
				m.sudoErr = ""
				return m, m.sudoInput.Focus()
			}
			return m, m.rollbackBackupCmd(m.backups[m.backupCursor].ID)
		}
	}
	return m, nil
}

func (m Model) switchTab(tab components.TabID) (tea.Model, tea.Cmd) {
	m.activeTab = tab
	m.pendingG = false
	m.installSearch = false
	m.removeSearch = false
	m.searchNavigated = false
	m.detailScroll = 0
	m.installInput.Placeholder = "type / to search packages..."
	m.removeInput.Placeholder = "type / to filter installed..."
	m.installInput.Blur()
	m.removeInput.Blur()
	m.resetTabCursor(tab)
	m.updateListLengthsAndClamp()
	return m, m.inspectSelectedCmd()
}

func (m *Model) moveCursor(delta int) {
	m.detailScroll = 0
	switch m.activeTab {
	case components.TabInstall:
		if len(m.availMatches) == 0 {
			return
		}
		m.installCursor = max(0, min(len(m.availMatches)-1, m.installCursor+delta))
	case components.TabRemove:
		if len(m.instMatches) == 0 {
			return
		}
		m.removeCursor = max(0, min(len(m.instMatches)-1, m.removeCursor+delta))
	case components.TabUpdates:
		if len(m.updates) == 0 {
			return
		}
		m.updatesCursor = max(0, min(len(m.updates)-1, m.updatesCursor+delta))
	case components.TabRepos:
		if len(m.repos) == 0 {
			return
		}
		m.reposCursor = max(0, min(len(m.repos)-1, m.reposCursor+delta))
	}
	m.updateListLengthsAndClamp()
}

func (m *Model) jumpTop() {
	m.detailScroll = 0
	switch m.activeTab {
	case components.TabInstall:
		m.installCursor, m.installOffset = 0, 0
	case components.TabRemove:
		m.removeCursor, m.removeOffset = 0, 0
	case components.TabUpdates:
		m.updatesCursor, m.updatesOffset = 0, 0
	case components.TabRepos:
		m.reposCursor, m.reposOffset = 0, 0
	}
}

func (m *Model) jumpBottom() {
	m.detailScroll = 0
	switch m.activeTab {
	case components.TabInstall:
		m.installCursor = max(0, len(m.availMatches)-1)
	case components.TabRemove:
		m.removeCursor = max(0, len(m.instMatches)-1)
	case components.TabUpdates:
		m.updatesCursor = max(0, len(m.updates)-1)
	case components.TabRepos:
		m.reposCursor = max(0, len(m.repos)-1)
	}
	m.updateListLengthsAndClamp()
}

func (m Model) cycleFilter(delta int) (tea.Model, tea.Cmd) {
	m.detailScroll = 0
	switch m.activeTab {
	case components.TabInstall:
		if len(m.installChips) == 0 {
			return m, nil
		}
		m.installChipIdx = (m.installChipIdx + delta + len(m.installChips)) % len(m.installChips)
		return m, m.runInstallSearchCmd()
	case components.TabRemove:
		n := len(views.RemoveFilterLabels)
		m.removeFilter = (m.removeFilter + delta + n) % n
		return m, m.runRemoveSearchCmd()
	}
	return m, nil
}

func (m Model) toggleCurrentSelection(advance bool) (tea.Model, tea.Cmd) {
	switch m.activeTab {
	case components.TabInstall:
		pkg := m.selectedInstallPkg()
		if pkg == nil {
			return m, nil
		}
		k := pkg.Key.String()
		if existing, ok := m.queue[k]; ok && existing.Op == backend.OpInstall {
			delete(m.queue, k)
		} else {
			m.removeConflictingName(pkg.Key.Name, backend.OpRemove)
			m.queue[k] = backend.TxAction{Op: backend.OpInstall, Pkg: *pkg}
		}
		if advance {
			m.moveCursor(1)
		}
	case components.TabRemove:
		pkg := m.selectedRemovePkg()
		if pkg == nil {
			return m, nil
		}
		k := pkg.Key.String()
		if existing, ok := m.queue[k]; ok && existing.Op == backend.OpRemove {
			delete(m.queue, k)
		} else {
			m.removeConflictingName(pkg.Key.Name, backend.OpInstall)
			m.queue[k] = backend.TxAction{
				Op:          backend.OpRemove,
				Pkg:         *pkg,
				RemoveFlags: m.cfg.General.RemoveFlags,
			}
		}
		if advance {
			m.moveCursor(1)
		}
	case components.TabUpdates:
		if m.updatesCursor < 0 || m.updatesCursor >= len(m.updates) {
			return m, nil
		}
		u := m.updates[m.updatesCursor]
		k := u.Key.String()
		if _, ok := m.queue[k]; ok {
			delete(m.queue, k)
		} else {
			m.queue[k] = backend.TxAction{
				Op:  backend.OpUpgrade,
				Pkg: backend.Package{Key: u.Key, Version: u.NewVersion, InstalledVersion: u.CurrentVersion, Installed: true},
			}
		}
		if advance {
			m.moveCursor(1)
		}
	}
	return m, m.inspectSelectedCmd()
}

func (m *Model) removeConflictingName(name string, op backend.TxOp) {
	for k, act := range m.queue {
		if act.Op == op && act.Pkg.Key.Name == name {
			delete(m.queue, k)
		}
	}
}

func (m Model) toggleSelectAllUpdates() (tea.Model, tea.Cmd) {
	if m.activeTab != components.TabUpdates || len(m.updates) == 0 {
		return m, nil
	}
	allSelected := true
	for _, u := range m.updates {
		if _, ok := m.queue[u.Key.String()]; !ok {
			allSelected = false
			break
		}
	}
	if allSelected {
		for _, u := range m.updates {
			delete(m.queue, u.Key.String())
		}
	} else {
		for _, u := range m.updates {
			m.queue[u.Key.String()] = backend.TxAction{
				Op:  backend.OpUpgrade,
				Pkg: backend.Package{Key: u.Key, Version: u.NewVersion, InstalledVersion: u.CurrentVersion, Installed: true},
			}
		}
	}
	return m, nil
}

func (m *Model) moveRepoPriority(delta int) {
	next := m.reposCursor + delta
	if next < 0 || next >= len(m.repos) {
		return
	}
	m.repos[m.reposCursor], m.repos[next] = m.repos[next], m.repos[m.reposCursor]
	m.reposCursor = next

	curOrder := make([]string, len(m.repos))
	for i, r := range m.repos {
		curOrder[i] = r.ID
	}
	m.reposDirty = !sameOrder(curOrder, m.origRepoOrder)
}

func (m Model) handlePrimaryEnter() (tea.Model, tea.Cmd) {
	if m.activeTab == components.TabRepos {
		if !m.reposDirty {
			m.statusMsg = "Reorder with J/K first, then Enter to preview & apply"
			return m, nil
		}
		order := make([]string, len(m.repos))
		for i, r := range m.repos {
			order[i] = r.ID
		}
		return m, func() tea.Msg {
			diff, err := m.repoManager.PreviewReorder(context.Background(), order)
			return repoPreviewMsg{diff: diff, err: err}
		}
	}

	if len(m.queue) > 0 || m.sysUpgrade {
		return m.openConfirmFromQueue()
	}

	// Single-item quick action when queue is empty.
	switch m.activeTab {
	case components.TabInstall:
		if pkg := m.selectedInstallPkg(); pkg != nil {
			k := pkg.Key.String()
			m.queue[k] = backend.TxAction{Op: backend.OpInstall, Pkg: *pkg}
			m.quickQueueKey = k
			return m.openConfirmFromQueue()
		}
	case components.TabRemove:
		if pkg := m.selectedRemovePkg(); pkg != nil {
			k := pkg.Key.String()
			m.queue[k] = backend.TxAction{
				Op:          backend.OpRemove,
				Pkg:         *pkg,
				RemoveFlags: m.cfg.General.RemoveFlags,
			}
			m.quickQueueKey = k
			return m.openConfirmFromQueue()
		}
	case components.TabUpdates:
		if len(m.updates) > 0 {
			return m.openSystemUpgradeConfirm()
		}
	}
	return m, nil
}

package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/cache"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/runner"
	"github.com/white-wolf-err/pkgmgr/internal/search"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/modals"
	"github.com/white-wolf-err/pkgmgr/internal/ui/views"
)

// Async Bubble Tea messages.
type cacheLoadedMsg struct {
	snap cache.CatalogSnapshot
	ok   bool
}

type primarySyncedMsg struct {
	available []backend.Package
	installed []backend.Package
	repos     []backend.RepoInfo
	err       error
}

type catalogSyncedMsg struct {
	available []backend.Package
	installed []backend.Package
	updates   []backend.UpdateItem
	repos     []backend.RepoInfo
	backups   []backend.BackupEntry
	err       error
}

type searchResultMsg struct {
	tab     components.TabID
	gen     uint64
	matches []search.Match
}

type inspectLoadedMsg struct {
	pkg backend.Package
	err error
}

type dryRunDoneMsg struct {
	res backend.DryRunResult
	err error
}

type txProgressMsg struct {
	ev runner.ProgressEvent
}

type txFinishedMsg struct {
	res runner.TxResult
}

type repoPreviewMsg struct {
	diff backend.RepoChangeDiff
	err  error
}

type repoAppliedMsg struct {
	op       string
	command  string
	targets  []string
	packages []string
	msg      string
	err      error
}

type sudoAuthMsg struct {
	pw  string
	err error
}

type ptyStepDoneMsg struct {
	err error
}

type ptyStreamMsg struct{}

type ptyFinishedMsg struct {
	res runner.TxResult
}

// Update handles Bubble Tea messages, Vim navigation, search updates, and transactions.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		inW := m.searchInputWidth(m.width)
		m.installInput.SetWidth(inW)
		m.removeInput.SetWidth(inW)
		m.updateListLengthsAndClamp()
		if m.interactiveSess != nil {
			_, _, cols, rows, _, _ := modals.InteractiveModalDims(m.width, m.height)
			m.interactiveSess.Resize(cols, rows)
		}
		return m, nil

	case tea.InterruptMsg:
		if m.modal == ModalInteractivePTY && m.interactiveSess != nil && m.interactiveSess.IsRunning() {
			m.ptyScroll = 0
			m.interactiveSess.Interrupt()
			return m, nil
		}
		if m.modal == ModalProgress && m.progress.Running {
			return m.interruptProgressTx()
		}
		if m.tracker != nil {
			m.tracker.EndSession("interrupted", "SIGINT", "process received SIGINT")
		}
		return m, tea.Quit

	case tea.PasteMsg:
		if m.modal == ModalInteractivePTY && m.interactiveSess != nil && m.interactiveSess.IsRunning() {
			m.ptyScroll = 0
			m.interactiveSess.Paste(msg.Content)
			return m, nil
		}
		return m, nil

	case tea.BackgroundColorMsg:
		m.isDark = msg.IsDark()
		m.rebuildTheme()
		return m, nil

	case spinner.TickMsg:
		var cmds []tea.Cmd
		if m.syncing {
			var cmd tea.Cmd
			m.syncSpinner, cmd = m.syncSpinner.Update(msg)
			cmds = append(cmds, cmd)
		}
		if m.modal == ModalProgress && m.progress.Running {
			var cmd tea.Cmd
			m.progress.Spinner, cmd = m.progress.Spinner.Update(msg)
			cmds = append(cmds, cmd)
		}
		if m.modal == ModalInteractivePTY && m.interactiveSess != nil && m.interactiveSess.IsRunning() {
			var cmd tea.Cmd
			m.progress.Spinner, cmd = m.progress.Spinner.Update(msg)
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)

	case cacheLoadedMsg:
		if msg.ok && (m.caps.OS.ID == "" || msg.snap.DistroID == "" || msg.snap.DistroID == m.caps.OS.ID) {
			if len(msg.snap.Repos) > 0 {
				m.repos = msg.snap.Repos
				m.origRepoOrder = make([]string, len(msg.snap.Repos))
				for i, r := range msg.snap.Repos {
					m.origRepoOrder[i] = r.ID
				}
			}
			m.available = msg.snap.Available
			m.installed = msg.snap.Installed
			if len(msg.snap.Repos) > 0 {
				m.rebuildInstallChips(msg.snap.Repos)
			}
			m.applySnapshot(msg.snap.Available, msg.snap.Installed, msg.snap.Updates)
			// Warm cache hit: keep cached catalog visible while refreshing full state asynchronously.
			return m, m.startSyncCmd()
		}
		// Cold first start (no valid cache): load primary OS catalog first for instant UI, then extras/updates.
		return m, m.startPrimarySyncCmd()

	case primarySyncedMsg:
		if msg.err == nil && (len(msg.available) > 0 || len(msg.installed) > 0) {
			m.repos = msg.repos
			m.origRepoOrder = make([]string, len(msg.repos))
			for i, r := range msg.repos {
				m.origRepoOrder[i] = r.ID
			}
			m.reposDirty = false
			m.available = msg.available
			m.installed = msg.installed
			m.rebuildInstallChips(msg.repos)
			m.applySnapshot(msg.available, msg.installed, nil)
		}
		return m, tea.Batch(m.inspectSelectedCmd(), m.execFullSyncCmd())

	case catalogSyncedMsg:
		m.syncing = false
		if msg.err != nil {
			m.statusMsg = "Sync warning: " + msg.err.Error()
			return m, nil
		}
		m.repos = msg.repos
		m.backups = msg.backups
		m.origRepoOrder = make([]string, len(msg.repos))
		for i, r := range msg.repos {
			m.origRepoOrder[i] = r.ID
		}
		m.reposDirty = false
		m.available = msg.available
		m.installed = msg.installed
		m.rebuildInstallChips(msg.repos)
		m.applySnapshot(msg.available, msg.installed, msg.updates)
		if m.opts.InitialStatus != "" {
			// Preserve explicit CLI warning (e.g. missing AUR helper notice).
			m.statusMsg = m.opts.InitialStatus
		} else {
			m.statusMsg = ""
		}
		return m, m.inspectSelectedCmd()

	case searchResultMsg:
		switch msg.tab {
		case components.TabInstall:
			if msg.gen != m.installGen {
				return m, nil
			}
			m.availMatches = msg.matches
			m.installCursor, m.installOffset = 0, 0
			m.detailScroll = 0
		case components.TabRemove:
			if msg.gen != m.removeGen {
				return m, nil
			}
			m.instMatches = msg.matches
			m.removeCursor, m.removeOffset = 0, 0
			m.detailScroll = 0
		}
		return m, m.inspectSelectedCmd()

	case inspectLoadedMsg:
		m.detailLoading = false
		if msg.err == nil {
			m.detailCache[msg.pkg.Key.String()] = msg.pkg
		}
		return m, nil

	case dryRunDoneMsg:
		if m.modal == ModalConfirm {
			m.confirm.DryRunLoading = false
			if msg.err != nil {
				m.confirm.DryRun.Warnings = append(m.confirm.DryRun.Warnings, msg.err.Error())
			} else {
				m.confirm.DryRun = msg.res
			}
		}
		return m, nil

	case txProgressMsg:
		if m.modal == ModalProgress {
			m.applyProgressEvent(msg.ev)
			return m, waitProgressCmd(m.progressCh)
		}
		return m, nil

	case txFinishedMsg:
		m.progress.Running = false
		m.txCancel = nil
		m.txForceStop = nil
		m.activeTxRunID = ""
		m.txAborting = false
		m.txForceStopping = false
		m.progress.Aborting = false
		m.progress.ForceStopping = false
		res := msg.res
		m.progress.Result = &res
		if res.Success {
			if m.progress.TotalPackages > 0 && m.progress.Processed < m.progress.TotalPackages {
				m.progress.Processed = m.progress.TotalPackages
			}
			if !m.opts.DryRun {
				m.queue = make(map[string]backend.TxAction)
				m.sysUpgrade = false
				if m.cacheStore != nil {
					_ = m.cacheStore.Invalidate()
				}
				runner.NotifyDesktop(m.caps, appmeta.Name, "Transaction completed successfully.")
				return m, m.startSyncCmd()
			}
		} else if !res.UserAborted && runner.IsAuthFailure(res.Lines) {
			wasEmptyPass := m.sudoPass == ""
			m.sudoPass = ""
			if wasEmptyPass && len(m.pendingSpecs) > 0 {
				if m.pendingAction == "" {
					m.pendingAction = "tx"
				}
				m.modal = ModalSudoPrompt
				m.sudoErr = "Sudo password required to execute transaction."
				m.sudoInput.SetValue("")
				return m, m.sudoInput.Focus()
			}
		}
		return m, nil

	case repoPreviewMsg:
		if msg.err != nil {
			m.statusMsg = "Preview failed: " + msg.err.Error()
			return m, nil
		}
		m.pendingDiff = msg.diff
		m.modal = ModalRepoDiff
		return m, nil

	case repoAppliedMsg:
		if m.tracker != nil && msg.op != "" {
			status := "success"
			errStr := ""
			if msg.err != nil {
				status = "failed"
				errStr = msg.err.Error()
			}
			m.tracker.RecordInstant(msg.op, msg.op, "non_interactive", status, msg.command, msg.targets, msg.packages, msg.err == nil, errStr)
		}
		if msg.err != nil {
			m.statusMsg = "Repo update failed: " + msg.err.Error()
			return m, nil
		}
		m.modal = ModalNone
		m.statusMsg = msg.msg
		if m.cacheStore != nil {
			_ = m.cacheStore.Invalidate()
		}
		return m, m.startSyncCmd()

	case sudoAuthMsg:
		if msg.err != nil {
			m.sudoErr = msg.err.Error()
			m.sudoInput.SetValue("")
			return m, nil
		}
		m.modal = ModalNone
		m.sudoErr = ""
		m.sudoPass = msg.pw
		m.sudoInput.SetValue("")
		switch m.pendingAction {
		case "repo_apply":
			return m, m.applyRepoDiffCmd()
		case "repo_rollback":
			if m.backupCursor < len(m.backups) {
				return m, m.rollbackBackupCmd(m.backups[m.backupCursor].ID)
			}
		default:
			return m.launchNonInteractive(m.pendingSpecs, m.pendingTarget)
		}
		return m, nil

	case ptyStepDoneMsg:
		if msg.err != nil {
			exitCode := 1
			var exitErr *exec.ExitError
			if errors.As(msg.err, &exitErr) {
				exitCode = exitErr.ExitCode()
			}
			status := "failed"
			sig := ""
			if exitCode == 130 {
				status = "interrupted"
				sig = "SIGINT"
			}
			if m.tracker != nil && m.activeTxRunID != "" {
				m.tracker.FinishOperation(m.activeTxRunID, status, false, exitCode, msg.err.Error(), sig, nil)
			} else {
				runner.RecordHistory(m.history, "interactive_pty", "interactive transaction", m.ptyTargets, runner.TxResult{
					ExitCode:     exitCode,
					UserAborted:  exitCode == 130,
					ErrorSummary: msg.err.Error(),
				})
			}
			m.activeTxRunID = ""
			m.statusMsg = "Interactive command failed: " + msg.err.Error()
			m.ptyQueue = nil
			return m, nil
		}
		if len(m.ptyQueue) > 0 {
			m.ptyQueue = m.ptyQueue[1:]
		}
		if len(m.ptyQueue) > 0 {
			return m, m.runNextPtyCmd()
		}
		if m.tracker != nil && m.activeTxRunID != "" {
			m.tracker.FinishOperation(m.activeTxRunID, "success", true, 0, "", "", m.ptyTargets)
		} else {
			runner.RecordHistory(m.history, "interactive_pty", "interactive transaction", m.ptyTargets, runner.TxResult{Success: true, AppliedPackages: m.ptyTargets})
		}
		m.activeTxRunID = ""
		m.queue = make(map[string]backend.TxAction)
		m.sysUpgrade = false
		if m.cacheStore != nil {
			_ = m.cacheStore.Invalidate()
		}
		m.statusMsg = "Interactive transaction complete."
		return m, m.startSyncCmd()

	case ptyStreamMsg:
		if m.modal == ModalInteractivePTY && m.interactiveSess != nil {
			if m.interactiveSess.IsRunning() {
				return m, waitInteractiveEventCmd(m.interactiveSess)
			}
			if res, ok := m.interactiveSess.Result(); ok && m.ptyResult == nil {
				return m.applyInteractiveFinished(res)
			}
		}
		return m, nil

	case ptyFinishedMsg:
		return m.applyInteractiveFinished(msg.res)

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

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
		return m, tea.Quit
	case "esc":
		if m.pendingG {
			m.pendingG = false
			return m, nil
		}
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
		m.updateListLengthsAndClamp()
		m.statusMsg = "Layout: " + string(m.cfg.General.UIVariant)
		return m, nil
	case "p", "ctrl+/":
		m.showPreview = !m.showPreview
		return m, nil
	case "ctrl+r", "R":
		return m, m.startSyncCmd()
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
		if m.activeTab == components.TabRemove || m.activeTab == components.TabUpdates {
			m.cleanupCur = 0
			m.modal = ModalCleanup
		}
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
		if key == "esc" || key == "?" || key == "q" || key == "enter" {
			m.modal = ModalNone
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
			m.sudoErr = ""
			m.sudoInput.SetValue("")
			return m, nil
		case "enter":
			pw := m.sudoInput.Value()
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
		return m, nil
	case "i":
		if !m.confirm.HasProtected || !m.confirm.ProtectedInput.Focused() {
			m.confirm.Interactive = !m.confirm.Interactive
			m.rebuildConfirmCommands()
			return m, nil
		}
	case "enter":
		if m.confirm.HasProtected && strings.TrimSpace(m.confirm.ProtectedInput.Value()) != "CONFIRM" {
			m.confirm.ProtectedErr = "Type CONFIRM in uppercase to unlock protected package removal."
			return m, nil
		}
		m.modal = ModalNone
		targets := stringsJoinTargets(m.confirm.Actions, m.confirm.SysUpgrade)
		if len(m.confirm.Actions) == 0 && m.confirm.SysUpgrade {
			m.pendingRetry = txRetryOrigin{
				kind:           txSourceSystemUpgrade,
				sysUpgrade:     true,
				explicitPrefix: m.cfg.Priorities.ExplicitRepoPrefix,
			}
		} else {
			m.pendingRetry = txRetryOrigin{
				kind:           txSourceConfirm,
				actions:        append([]backend.TxAction(nil), m.confirm.Actions...),
				sysUpgrade:     m.confirm.SysUpgrade,
				explicitPrefix: m.cfg.Priorities.ExplicitRepoPrefix,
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
	const numRows = 8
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
		needResort, needResync := m.cycleSetting(m.settingsCur, delta)
		_ = config.Save(m.configPath, m.cfg)
		if needResync {
			m.detailCache = make(map[string]backend.Package)
			m.rebuildInstallChips(m.repos)
			return m, m.startSyncCmd()
		}
		if needResort {
			m.applyPreferredRepoPriority()
			m.availIdx = search.NewIndex(m.available)
			m.instIdx = search.NewIndex(m.installed)
			m.rebuildInstallChips(m.repos)
			if m.installCancel != nil {
				m.installCancel()
				m.installCancel = nil
			}
			if m.removeCancel != nil {
				m.removeCancel()
				m.removeCancel = nil
			}
			m.installGen++
			m.removeGen++
			if m.availIdx != nil {
				m.availMatches = m.availIdx.Search(context.Background(), m.installInput.Value(), m.syncInstallOpts())
			}
			if m.instIdx != nil {
				m.instMatches = m.filterRemoveMatches(context.Background(), m.removeInput.Value())
			}
			m.installCursor, m.installOffset = 0, 0
			m.removeCursor, m.removeOffset = 0, 0
			m.updateListLengthsAndClamp()
			return m, m.inspectSelectedCmd()
		}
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

func (m *Model) cycleSetting(row, delta int) (needResort bool, needResync bool) {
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
		return false, true
	case 3:
		m.cycleVariant(delta)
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
		return true, false
	case 7:
		m.cfg.Priorities.ExplicitRepoPrefix = !m.cfg.Priorities.ExplicitRepoPrefix
	}
	return false, false
}

func (m Model) handleCleanupKey(key string) (tea.Model, tea.Cmd) {
	const numCleanupOpts = 3
	switch key {
	case "esc", "q":
		m.modal = ModalNone
	case "j", "down":
		m.cleanupCur = (m.cleanupCur + 1) % numCleanupOpts
	case "k", "up":
		m.cleanupCur = (m.cleanupCur + numCleanupOpts - 1) % numCleanupOpts
	case "enter":
		m.modal = ModalNone
		interactive := m.isInteractiveDefault()
		m.confirm.DryRun = backend.DryRunResult{}
		switch m.cleanupCur {
		case 0:
			orphans := hasPendingOrphans(m.installed)
			specs, err := m.provider.BuildCleanupOrphans(orphans, interactive)
			if err != nil {
				m.statusMsg = err.Error()
				return m, nil
			}
			m.pendingRetry = txRetryOrigin{
				kind:        txSourceCleanupOrphans,
				cleanupPkgs: append([]string(nil), orphans...),
			}
			if interactive && !m.opts.DryRun {
				return m.launchInteractive(specs, orphans)
			}
			return m.beginNonInteractiveOrSudo(specs, orphans, "tx")
		case 1:
			specs, err := m.provider.BuildCleanupCache(interactive)
			if err != nil {
				m.statusMsg = err.Error()
				return m, nil
			}
			m.pendingRetry = txRetryOrigin{kind: txSourceCleanupCache}
			if interactive && !m.opts.DryRun {
				return m.launchInteractive(specs, []string{"clean-cache"})
			}
			return m.beginNonInteractiveOrSudo(specs, []string{"clean-cache"}, "tx")
		case 2:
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
			m.queue[pkg.Key.String()] = backend.TxAction{Op: backend.OpInstall, Pkg: *pkg}
			return m.openConfirmFromQueue()
		}
	case components.TabRemove:
		if pkg := m.selectedRemovePkg(); pkg != nil {
			m.queue[pkg.Key.String()] = backend.TxAction{
				Op:          backend.OpRemove,
				Pkg:         *pkg,
				RemoveFlags: m.cfg.General.RemoveFlags,
			}
			return m.openConfirmFromQueue()
		}
	case components.TabUpdates:
		if len(m.updates) > 0 {
			return m.openSystemUpgradeConfirm()
		}
	}
	return m, nil
}

func (m Model) openSystemUpgradeConfirm() (tea.Model, tea.Cmd) {
	m.sysUpgrade = true
	return m.openConfirmFromQueue()
}

func (m Model) openConfirmFromQueue() (tea.Model, tea.Cmd) {
	actions := make([]backend.TxAction, 0, len(m.queue))
	hasProtected := false
	for _, act := range m.queue {
		actions = append(actions, act)
		if act.Op == backend.OpRemove && act.Pkg.Protected {
			hasProtected = true
		}
	}
	m.confirm.Actions = actions
	m.confirm.SysUpgrade = m.sysUpgrade
	m.confirm.DryRun = backend.DryRunResult{}
	m.confirm.DryRunLoading = true
	m.confirm.Interactive = m.isInteractiveDefault()
	m.confirm.DryRunFlag = m.opts.DryRun
	m.confirm.HasProtected = hasProtected
	m.confirm.ProtectedErr = ""
	m.confirm.ProtectedInput.SetValue("")
	var focusCmd tea.Cmd
	if hasProtected {
		focusCmd = m.confirm.ProtectedInput.Focus()
	} else {
		m.confirm.ProtectedInput.Blur()
	}
	m.rebuildConfirmCommands()
	m.modal = ModalConfirm

	dryActions := append([]backend.TxAction(nil), actions...)
	if m.sysUpgrade {
		dryActions = append(dryActions, backend.TxAction{Op: backend.OpSystemUpgrade})
	}
	dryCmd := func() tea.Msg {
		res, err := m.provider.DryRun(context.Background(), dryActions, m.cfg.Priorities.ExplicitRepoPrefix)
		return dryRunDoneMsg{res: res, err: err}
	}
	return m, tea.Batch(focusCmd, dryCmd)
}

func (m *Model) rebuildConfirmCommands() {
	if len(m.confirm.Actions) == 0 && m.confirm.SysUpgrade {
		if cmds, err := m.provider.BuildSystemUpgrade(m.confirm.Interactive); err == nil && len(cmds) > 0 {
			m.confirm.Commands = cmds
			return
		}
	}
	actions := append([]backend.TxAction(nil), m.confirm.Actions...)
	if m.confirm.SysUpgrade {
		actions = append(actions, backend.TxAction{Op: backend.OpSystemUpgrade})
	}
	cmds, _ := m.provider.BuildTx(actions, m.confirm.Interactive, m.cfg.Priorities.ExplicitRepoPrefix)
	m.confirm.Commands = cmds
}

func (m Model) buildInteractiveRetrySpecs() ([]backend.CommandSpec, error) {
	var specs []backend.CommandSpec
	var err error
	switch m.pendingRetry.kind {
	case txSourceSystemUpgrade:
		specs, err = m.provider.BuildSystemUpgrade(true)
	case txSourceConfirm:
		actions := append([]backend.TxAction(nil), m.pendingRetry.actions...)
		if m.pendingRetry.sysUpgrade {
			actions = append(actions, backend.TxAction{Op: backend.OpSystemUpgrade})
		}
		if len(actions) > 0 {
			specs, err = m.provider.BuildTx(actions, true, m.pendingRetry.explicitPrefix)
		}
	case txSourceCleanupOrphans:
		specs, err = m.provider.BuildCleanupOrphans(m.pendingRetry.cleanupPkgs, true)
	case txSourceCleanupCache:
		specs, err = m.provider.BuildCleanupCache(true)
	case txSourceReinstallAll:
		if rp, ok := m.provider.(backend.ReinstallProvider); ok {
			specs, err = rp.BuildReinstall(m.pendingRetry.cleanupPkgs, true)
		} else {
			return nil, fmt.Errorf("reinstall is not supported on this backend")
		}
	}
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 && len(m.pendingSpecs) > 0 {
		specs = stripNonInteractiveFlags(m.pendingSpecs)
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no commands available to retry")
	}
	return specs, nil
}

func stripNonInteractiveFlags(specs []backend.CommandSpec) []backend.CommandSpec {
	out := make([]backend.CommandSpec, 0, len(specs))
	skipNext := map[string]bool{
		"--answerdiff":    true,
		"--answerclean":   true,
		"--answeredit":    true,
		"--answerupgrade": true,
	}
	dropFlag := map[string]bool{
		"--noconfirm":       true,
		"--noprogressbar":   true,
		"-y":                true,
		"--yes":             true,
		"--non-interactive": true,
		"--skipreview":      true,
	}
	for _, s := range specs {
		var args []string
		for i := 0; i < len(s.Args); i++ {
			a := s.Args[i]
			if skipNext[a] {
				i++
				continue
			}
			if a == "--color" && i+1 < len(s.Args) && s.Args[i+1] == "never" {
				i++
				continue
			}
			if dropFlag[a] {
				continue
			}
			args = append(args, a)
		}
		var env []string
		for _, kv := range s.Env {
			if kv == "DEBIAN_FRONTEND=noninteractive" {
				continue
			}
			env = append(env, kv)
		}
		s.Args = args
		s.Env = env
		out = append(out, s)
	}
	return out
}

func (m Model) interruptProgressTx() (tea.Model, tea.Cmd) {
	if !m.txAborting {
		m.txAborting = true
		m.progress.Aborting = true
		m.progress.Phase = "Interrupting transaction (SIGINT) — press Ctrl-C again to force-stop"
		if m.txCancel != nil {
			m.txCancel()
		}
		return m, nil
	}
	if !m.txForceStopping {
		m.txForceStopping = true
		m.progress.ForceStopping = true
		m.progress.Phase = "Force-stopping transaction (SIGTERM/SIGKILL)..."
		if m.txForceStop != nil {
			m.txForceStop()
		}
		return m, nil
	}
	if m.txForceStop != nil {
		m.txForceStop()
	}
	if m.tracker != nil {
		m.tracker.EndSession("interrupted", "SIGINT", "user pressed Ctrl+C")
	}
	return m, tea.Quit
}

func (m Model) executeRepoApply() (tea.Model, tea.Cmd) {
	if m.opts.DryRun {
		if m.tracker != nil {
			m.tracker.RecordInstant("dry_run", "repo_reorder", "dry_run", "dry_run", "preview pacman.conf reorder", m.pendingDiff.NewOrder, nil, true, "")
		}
		m.modal = ModalNone
		m.statusMsg = "[DRY-RUN] Validated pacman.conf diff — no changes written"
		return m, nil
	}
	if runner.NeedsSudoPrompt([]backend.CommandSpec{{NeedsRoot: true}}, m.sudoPass != "") {
		m.pendingAction = "repo_apply"
		m.modal = ModalSudoPrompt
		m.sudoErr = ""
		return m, m.sudoInput.Focus()
	}
	return m, m.applyRepoDiffCmd()
}

func (m Model) applyRepoDiffCmd() tea.Cmd {
	diff := m.pendingDiff
	sudoPass := m.sudoPass
	cmdDesc := fmt.Sprintf("reorder %s -> %s", strings.Join(diff.OldOrder, ","), strings.Join(diff.NewOrder, ","))
	return func() tea.Msg {
		ctx := backend.WithSudoPassword(context.Background(), sudoPass)
		if err := m.repoManager.ApplyReorder(ctx, diff); err != nil {
			return repoAppliedMsg{op: "repo_reorder", command: cmdDesc, targets: diff.NewOrder, err: err}
		}
		m.cfg.Priorities.PacmanRepoOrder = append([]string(nil), diff.NewOrder...)
		_ = config.Save(m.configPath, m.cfg)
		return repoAppliedMsg{
			op:       "repo_reorder",
			command:  cmdDesc,
			targets:  diff.NewOrder,
			packages: diff.NewOrder,
			msg:      "Updated repository priority order (backup saved)",
		}
	}
}

func (m Model) rollbackBackupCmd(id string) tea.Cmd {
	sudoPass := m.sudoPass
	return func() tea.Msg {
		if m.opts.DryRun {
			return repoAppliedMsg{op: "dry_run", command: "verify backup " + id, targets: []string{id}, msg: "[DRY-RUN] Backup " + id + " verified"}
		}
		ctx := backend.WithSudoPassword(context.Background(), sudoPass)
		if err := m.repoManager.RollbackBackup(ctx, id); err != nil {
			return repoAppliedMsg{op: "repo_rollback", command: "rollback " + id, targets: []string{id}, err: err}
		}
		return repoAppliedMsg{
			op:       "repo_rollback",
			command:  "rollback " + id,
			targets:  []string{id},
			packages: []string{id},
			msg:      "Restored repository config backup " + id,
		}
	}
}

func inferOperationName(targets []string) string {
	hasInst, hasRem, hasUpg := false, false, false
	for _, t := range targets {
		switch {
		case t == "system-upgrade":
			return "system_upgrade"
		case t == "clean-cache":
			return "cleanup_cache"
		case strings.HasPrefix(t, "install:"):
			hasInst = true
		case strings.HasPrefix(t, "remove:"):
			hasRem = true
		case strings.HasPrefix(t, "upgrade:"):
			hasUpg = true
		}
	}
	switch {
	case hasInst && !hasRem && !hasUpg:
		return "install"
	case hasRem && !hasInst && !hasUpg:
		return "remove"
	case hasUpg && !hasInst && !hasRem:
		return "upgrade"
	case hasInst || hasRem || hasUpg:
		return "mixed_tx"
	default:
		return "transaction"
	}
}

func plannedFromDryRun(dry backend.DryRunResult, targets []string) []string {
	if len(dry.Items) == 0 {
		return append([]string(nil), targets...)
	}
	out := make([]string, 0, len(dry.Items))
	for _, it := range dry.Items {
		name := it.Key.Name
		if it.Key.Repo != "" {
			name = it.Key.Repo + "/" + it.Key.Name
		}
		if it.Action != "" {
			out = append(out, it.Action+":"+name)
		} else {
			out = append(out, name)
		}
	}
	return out
}

func joinSpecsCmd(specs []backend.CommandSpec) string {
	parts := make([]string, 0, len(specs))
	for _, s := range specs {
		parts = append(parts, s.CommandLine())
	}
	return strings.Join(parts, " && ")
}

func (m Model) beginNonInteractiveOrSudo(specs []backend.CommandSpec, targets []string, action string) (tea.Model, tea.Cmd) {
	m.pendingAction = action
	m.pendingSpecs = specs
	m.pendingTarget = targets

	if m.opts.DryRun {
		lines := make([]string, 0, len(specs))
		for _, s := range specs {
			lines = append(lines, "[DRY-RUN] "+s.CommandLine())
		}
		if m.tracker != nil {
			planned := plannedFromDryRun(m.confirm.DryRun, targets)
			m.tracker.RecordInstant("dry_run", inferOperationName(targets), "dry_run", "dry_run", joinSpecsCmd(specs), targets, planned, true, "")
		}
		m.progress = modals.ProgressState{
			Running:             false,
			Phase:               "Simulated dry-run",
			TotalPackages:       len(specs),
			Processed:           len(specs),
			RawLines:            lines,
			DryRunPreview:       true,
			DryRunDownloadBytes: m.confirm.DryRun.NetDownloadBytes,
			DryRunDeltaBytes:    m.confirm.DryRun.NetInstalledDeltaBytes,
			DryRunItems:         m.confirm.DryRun.Items,
			Spinner:             m.progress.Spinner,
			Result: &runner.TxResult{
				Success: true,
				Elapsed: 50 * time.Millisecond,
			},
		}
		m.modal = ModalProgress
		return m, nil
	}

	if archP, ok := m.provider.(interface {
		CheckLock(context.Context) backend.LockInfo
	}); ok {
		if lock := archP.CheckLock(context.Background()); lock.Locked {
			m.statusMsg = lock.Summary()
			return m, nil
		}
	}

	if runner.NeedsSudoPrompt(specs, m.sudoPass != "") {
		m.sudoErr = ""
		m.modal = ModalSudoPrompt
		return m, m.sudoInput.Focus()
	}

	return m.launchNonInteractive(specs, targets)
}

func (m Model) launchNonInteractive(specs []backend.CommandSpec, targets []string) (tea.Model, tea.Cmd) {
	m.pendingSpecs = specs
	m.pendingTarget = targets

	planned := plannedFromDryRun(m.confirm.DryRun, targets)
	totalPkgs := len(m.confirm.DryRun.Items)
	if totalPkgs == 0 {
		totalPkgs = len(targets)
	}

	forceCh := make(chan struct{})
	var forceOnce sync.Once
	txCtx, txCancel := context.WithCancel(runner.WithForceStop(context.Background(), forceCh))
	m.txCancel = txCancel
	m.txForceStop = func() { forceOnce.Do(func() { close(forceCh) }) }
	m.txAborting = false
	m.txForceStopping = false
	opName := inferOperationName(targets)
	var runID string
	if m.tracker != nil {
		runID = m.tracker.BeginOperation(opName, "non_interactive", joinSpecsCmd(specs), targets, planned, txCancel)
	}
	m.activeTxRunID = runID

	ch := make(chan tea.Msg, 256)
	m.progressCh = ch
	m.progress = modals.ProgressState{
		Running:             true,
		Phase:               "Preparing transaction",
		TotalPackages:       totalPkgs,
		Spinner:             m.progress.Spinner,
		HistoryPath:         m.progress.HistoryPath,
		DryRunDownloadBytes: m.confirm.DryRun.NetDownloadBytes,
		DryRunDeltaBytes:    m.confirm.DryRun.NetInstalledDeltaBytes,
		DryRunItems:         m.confirm.DryRun.Items,
	}
	m.modal = ModalProgress
	sudoPass := m.sudoPass

	go func() {
		res := runner.RunNonInteractiveWithAuth(txCtx, specs, m.history, m.tracker, runID, opName, targets, planned, txCancel, sudoPass, func(ev runner.ProgressEvent) {
			ch <- txProgressMsg{ev: ev}
		})
		ch <- txFinishedMsg{res: res}
		close(ch)
	}()

	return m, tea.Batch(m.progress.Spinner.Tick, waitProgressCmd(ch))
}

func (m Model) launchInteractive(specs []backend.CommandSpec, targets []string) (tea.Model, tea.Cmd) {
	if len(specs) == 0 {
		return m, nil
	}
	m.pendingSpecs = specs
	m.pendingTarget = targets
	if archP, ok := m.provider.(interface {
		CheckLock(context.Context) backend.LockInfo
	}); ok {
		if lock := archP.CheckLock(context.Background()); lock.Locked {
			m.statusMsg = lock.Summary()
			return m, nil
		}
	}

	opName := inferOperationName(targets)
	planned := plannedFromDryRun(m.confirm.DryRun, targets)
	txCtx, txCancel := context.WithCancel(context.Background())
	var runID string
	if m.tracker != nil {
		runID = m.tracker.BeginOperation(opName, "interactive_pty", joinSpecsCmd(specs), targets, planned, txCancel)
	}

	_, _, cols, rows, _, _ := modals.InteractiveModalDims(max(40, m.width), max(14, m.height))
	sess, err := runner.StartInteractiveSession(txCtx, specs, m.history, m.tracker, runID, targets, cols, rows)
	if err == nil {
		m.interactiveSess = sess
		m.ptyResult = nil
		m.ptyScroll = 0
		m.ptySummary = opName
		m.txCancel = txCancel
		m.txForceStop = nil
		m.activeTxRunID = runID
		m.modal = ModalInteractivePTY
		return m, tea.Batch(m.progress.Spinner.Tick, waitInteractiveEventCmd(sess))
	}

	// Fallback to native external terminal handoff on environments without /dev/ptmx.
	txCancel()
	m.ptyQueue = append([]backend.CommandSpec(nil), specs...)
	m.ptyTargets = targets
	m.activeTxRunID = runID
	return m, m.runNextPtyCmd()
}

func waitInteractiveEventCmd(sess *runner.InteractiveSession) tea.Cmd {
	return func() tea.Msg {
		if sess == nil {
			return nil
		}
		select {
		case <-sess.Done():
			res, _ := sess.Result()
			return ptyFinishedMsg{res: res}
		case <-sess.Updates():
			if !sess.IsRunning() {
				if res, ok := sess.Result(); ok {
					return ptyFinishedMsg{res: res}
				}
			}
			return ptyStreamMsg{}
		}
	}
}

func (m Model) applyInteractiveFinished(res runner.TxResult) (tea.Model, tea.Cmd) {
	m.ptyResult = &res
	m.txCancel = nil
	m.activeTxRunID = ""
	if res.Success {
		m.queue = make(map[string]backend.TxAction)
		m.sysUpgrade = false
		if m.cacheStore != nil {
			_ = m.cacheStore.Invalidate()
		}
		runner.NotifyDesktop(m.caps, appmeta.Name, "Interactive transaction completed successfully.")
		m.statusMsg = "Interactive transaction complete."
		return m, m.startSyncCmd()
	}
	if res.UserAborted {
		m.statusMsg = "Interactive transaction interrupted."
	} else {
		m.statusMsg = "Interactive command failed: " + res.ErrorSummary
	}
	return m, nil
}

func (m Model) handleInteractiveModalKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	if m.interactiveSess == nil {
		m.modal = ModalNone
		return m, nil
	}
	_, _, _, rows, _, _ := modals.InteractiveModalDims(max(40, m.width), max(14, m.height))
	halfPage := max(1, rows/2)

	if m.interactiveSess.IsRunning() {
		switch key {
		case "ctrl+c":
			m.ptyScroll = 0
			m.interactiveSess.Interrupt()
			return m, nil
		case "shift+pgup", "ctrl+pgup":
			vp := m.interactiveSess.Viewport(m.ptyScroll)
			m.ptyScroll = min(vp.MaxScroll, m.ptyScroll+halfPage)
			return m, nil
		case "shift+pgdown", "ctrl+pgdown":
			m.ptyScroll = max(0, m.ptyScroll-halfPage)
			return m, nil
		default:
			m.ptyScroll = 0
			m.interactiveSess.SendKey(msg)
			return m, nil
		}
	}

	switch key {
	case "j", "down":
		m.ptyScroll = max(0, m.ptyScroll-1)
	case "k", "up":
		vp := m.interactiveSess.Viewport(m.ptyScroll)
		m.ptyScroll = min(vp.MaxScroll, m.ptyScroll+1)
	case "pgup", "ctrl+u":
		vp := m.interactiveSess.Viewport(m.ptyScroll)
		m.ptyScroll = min(vp.MaxScroll, m.ptyScroll+halfPage)
	case "pgdown", "ctrl+d":
		m.ptyScroll = max(0, m.ptyScroll-halfPage)
	case "g":
		vp := m.interactiveSess.Viewport(m.ptyScroll)
		m.ptyScroll = vp.MaxScroll
	case "G":
		m.ptyScroll = 0
	case "enter", "esc", "q":
		m.interactiveSess.Close()
		m.interactiveSess = nil
		m.ptyResult = nil
		m.ptyScroll = 0
		m.ptySummary = ""
		m.modal = ModalNone
	case "ctrl+c":
		m.interactiveSess.Close()
		m.interactiveSess = nil
		m.ptyResult = nil
		m.ptyScroll = 0
		m.ptySummary = ""
		m.modal = ModalNone
	}
	return m, nil
}

func (m Model) runNextPtyCmd() tea.Cmd {
	if len(m.ptyQueue) == 0 {
		return nil
	}
	cmd := runner.BuildExecCmd(context.Background(), m.ptyQueue[0], false)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return ptyStepDoneMsg{err: err}
	})
}

func (m *Model) applyProgressEvent(ev runner.ProgressEvent) {
	if ev.Line != "" {
		m.progress.RawLines = append(m.progress.RawLines, ev.Line)
		if len(m.progress.RawLines) > 500 {
			m.progress.RawLines = m.progress.RawLines[len(m.progress.RawLines)-500:]
		}
	}
	switch ev.Kind {
	case runner.EventStepStart, runner.EventPhase:
		if ev.Phase != "" {
			m.progress.Phase = ev.Phase
		}
	case runner.EventPackageTotal:
		if ev.Total > 0 {
			m.progress.TotalPackages = ev.Total
		}
	case runner.EventDownload:
		m.progress.Downloaded++
		if m.progress.TotalPackages > 0 && m.progress.Downloaded > m.progress.TotalPackages {
			m.progress.Downloaded = m.progress.TotalPackages
		}
	case runner.EventPkgProgress:
		if ev.Total > 0 {
			m.progress.TotalPackages = ev.Total
		}
		if ev.Current > 0 {
			m.progress.Processed = ev.Current
		} else {
			m.progress.Processed++
		}
		if ev.PkgAction != "" && ev.PkgName != "" {
			m.progress.Phase = ev.PkgAction + " " + ev.PkgName
		}
	case runner.EventHookProgress:
		m.progress.HookCurrent = ev.Current
		m.progress.HookTotal = ev.Total
		if ev.Phase != "" {
			m.progress.Phase = ev.Phase
		}
	}
}

func waitProgressCmd(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func (m Model) loadInitialCmd() tea.Cmd {
	return func() tea.Msg {
		if m.cacheStore == nil {
			return cacheLoadedMsg{ok: false}
		}
		snap, ok, _ := m.cacheStore.Load()
		return cacheLoadedMsg{snap: snap, ok: ok}
	}
}

func (m *Model) startPrimarySyncCmd() tea.Cmd {
	if m.syncing {
		return nil
	}
	m.syncing = true
	if mp, ok := m.provider.(*backend.MultiProvider); ok {
		return tea.Batch(m.syncSpinner.Tick, func() tea.Msg {
			ctx := context.Background()
			avail, inst, repos, err := mp.ListPrimaryCatalog(ctx, m.repoManager)
			return primarySyncedMsg{
				available: avail,
				installed: inst,
				repos:     repos,
				err:       err,
			}
		})
	}
	return tea.Batch(m.syncSpinner.Tick, m.execFullSyncCmd())
}

func (m *Model) startSyncCmd() tea.Cmd {
	if m.syncing {
		return nil
	}
	m.syncing = true
	return tea.Batch(m.syncSpinner.Tick, m.execFullSyncCmd())
}

func (m *Model) execFullSyncCmd() tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		var (
			avail   []backend.Package
			inst    []backend.Package
			updates []backend.UpdateItem
			repos   []backend.RepoInfo
			backups []backend.BackupEntry
			err     error
		)
		if mp, ok := m.provider.(*backend.MultiProvider); ok {
			avail, inst, updates, repos, backups, err = mp.SyncAllFast(ctx, m.repoManager)
		} else {
			avail, err = m.provider.ListAvailable(ctx)
			if err == nil {
				inst, err = m.provider.ListInstalled(ctx)
			}
			if err == nil {
				updates, _ = m.provider.ListUpdates(ctx)
				repos, _ = m.repoManager.ListRepos(ctx)
				backups, _ = m.repoManager.ListBackups(ctx)
			}
		}
		if err != nil {
			return catalogSyncedMsg{err: err}
		}

		if m.cacheStore != nil {
			repoOrder := make([]string, len(repos))
			for i, r := range repos {
				repoOrder[i] = r.ID
			}
			_ = m.cacheStore.Save(cache.CatalogSnapshot{
				CreatedAt: time.Now().UTC(),
				DistroID:  m.caps.OS.ID,
				RepoOrder: repoOrder,
				Repos:     repos,
				Available: avail,
				Installed: inst,
				Updates:   updates,
			})
		}

		return catalogSyncedMsg{
			available: avail,
			installed: inst,
			updates:   updates,
			repos:     repos,
			backups:   backups,
		}
	}
}

func (m *Model) applySnapshot(avail, inst []backend.Package, updates []backend.UpdateItem) {
	var prevAvailKey, prevInstKey, prevUpdKey backend.PkgKey
	if (m.installCursor > 0 || m.installOffset > 0) && m.installCursor < len(m.availMatches) {
		idx := m.availMatches[m.installCursor].Index
		if idx >= 0 && idx < len(m.available) {
			prevAvailKey = m.available[idx].Key
		}
	}
	if (m.removeCursor > 0 || m.removeOffset > 0) && m.removeCursor < len(m.instMatches) {
		idx := m.instMatches[m.removeCursor].Index
		if idx >= 0 && idx < len(m.installed) {
			prevInstKey = m.installed[idx].Key
		}
	}
	if (m.updatesCursor > 0 || m.updatesOffset > 0) && m.updatesCursor < len(m.updates) {
		prevUpdKey = m.updates[m.updatesCursor].Key
	}

	m.available = avail
	m.installed = inst
	m.applyPreferredRepoPriority()

	byName := make(map[string][]backend.Package, len(m.available))
	availMeta := make(map[string]backend.Package, len(m.available))
	for _, p := range m.available {
		byName[p.Key.Name] = append(byName[p.Key.Name], p)
		if p.Key.Repo != "" {
			availMeta[p.Key.Repo+"/"+p.Key.Name] = p
		}
		if _, exists := availMeta[p.Key.Name]; !exists {
			availMeta[p.Key.Name] = p
		}
	}
	m.byPkgName = byName

	enriched := make([]backend.UpdateItem, len(updates))
	copy(enriched, updates)
	for i := range enriched {
		u := &enriched[i]
		var match backend.Package
		var ok bool
		if u.Key.Repo != "" {
			match, ok = availMeta[u.Key.Repo+"/"+u.Key.Name]
		}
		if !ok {
			match, ok = availMeta[u.Key.Name]
		}
		if ok {
			if u.Description == "" {
				u.Description = match.Description
			}
			if u.DownloadSize <= 0 {
				u.DownloadSize = match.DownloadSize
			}
		}
	}
	m.updates = enriched

	instByKey := make(map[string]backend.Package, len(m.installed))
	instNativeByName := make(map[string]backend.Package, len(m.installed))
	instByBackendName := make(map[string]backend.Package, len(m.installed))
	updateByKey := make(map[string]backend.UpdateItem, len(m.updates))
	updateByName := make(map[string]backend.UpdateItem, len(m.updates))
	for _, u := range m.updates {
		updateByKey[u.Key.String()] = u
		if _, exists := updateByName[u.Key.Name]; !exists {
			updateByName[u.Key.Name] = u
		}
	}

	for i := range m.installed {
		ip := &m.installed[i]
		if _, ok := updateByKey[ip.Key.String()]; ok {
			ip.Upgradable = true
		} else if u, ok := updateByName[ip.Key.Name]; ok && (u.Key.Backend == "" || u.Key.Backend == ip.Key.Backend) {
			ip.Upgradable = true
		}
		instByKey[ip.Key.String()] = *ip
		if !ip.Foreign && ip.Key.Backend != "aur" && ip.Key.Backend != "flatpak" && ip.Key.Backend != "snap" {
			instNativeByName[ip.Key.Name] = *ip
		}
		if ip.Key.Backend != "" {
			instByBackendName[ip.Key.Backend+"\x00"+ip.Key.Name] = *ip
		}
	}

	// Reconcile Installed & Upgradable status onto m.available so both fresh
	// syncs and cached snapshots always show accurate status badges in Install.
	for i := range m.available {
		ap := &m.available[i]
		var instPkg backend.Package
		var foundInst bool
		if ip, ok := instByKey[ap.Key.String()]; ok {
			instPkg, foundInst = ip, true
		} else if ap.Key.Backend == "aur" {
			if ip, ok := instByBackendName["aur\x00"+ap.Key.Name]; ok {
				instPkg, foundInst = ip, true
			}
		} else if ap.Key.Backend == "flatpak" || ap.Key.Backend == "snap" {
			if ip, ok := instByBackendName[ap.Key.Backend+"\x00"+ap.Key.Name]; ok && (ap.Key.Repo == "" || ip.Key.Repo == "" || ap.Key.Repo == ip.Key.Repo) {
				instPkg, foundInst = ip, true
			}
		} else if ip, ok := instNativeByName[ap.Key.Name]; ok {
			instPkg, foundInst = ip, true
		}

		if foundInst {
			ap.Installed = true
			if instPkg.InstalledVersion != "" {
				ap.InstalledVersion = instPkg.InstalledVersion
			} else if ap.InstalledVersion == "" {
				ap.InstalledVersion = instPkg.Version
			}
			if ap.Reason == backend.ReasonUnknown && instPkg.Reason != backend.ReasonUnknown {
				ap.Reason = instPkg.Reason
			}
			ap.Protected = ap.Protected || instPkg.Protected
			if ap.ProtectReason == "" {
				ap.ProtectReason = instPkg.ProtectReason
			}
			ap.Orphan = ap.Orphan || instPkg.Orphan
			if ap.InstalledSize <= 0 && instPkg.InstalledSize > 0 {
				ap.InstalledSize = instPkg.InstalledSize
			}
			if instPkg.Upgradable {
				if ap.Key.Backend == "pacman" && ap.Version != "" && ap.InstalledVersion != "" && ap.Version == ap.InstalledVersion {
					ap.Upgradable = false
				} else {
					ap.Upgradable = true
				}
			}
		}
		if ap.Installed {
			if u, ok := updateByKey[ap.Key.String()]; ok {
				if ap.Key.Backend != "pacman" || ap.Version == "" || ap.InstalledVersion == "" || ap.Version != ap.InstalledVersion {
					ap.Upgradable = true
				} else if u.NewVersion == ap.Version {
					ap.Upgradable = true
				}
			}
		}
	}

	m.availIdx = search.NewIndex(m.available)
	m.instIdx = search.NewIndex(m.installed)
	m.availMatches = m.availIdx.Search(context.Background(), m.installInput.Value(), m.syncInstallOpts())
	m.instMatches = m.filterRemoveMatches(context.Background(), m.removeInput.Value())

	if prevAvailKey.Name != "" {
		m.installCursor = restoreMatchCursor(m.available, m.availMatches, prevAvailKey)
	} else {
		m.installCursor, m.installOffset = 0, 0
	}
	if prevInstKey.Name != "" {
		m.removeCursor = restoreMatchCursor(m.installed, m.instMatches, prevInstKey)
	} else {
		m.removeCursor, m.removeOffset = 0, 0
	}
	if prevUpdKey.Name != "" {
		restored := false
		for i, u := range m.updates {
			if u.Key == prevUpdKey || u.Key.Name == prevUpdKey.Name {
				m.updatesCursor = i
				restored = true
				break
			}
		}
		if !restored {
			m.updatesCursor, m.updatesOffset = 0, 0
		}
	} else {
		m.updatesCursor, m.updatesOffset = 0, 0
	}
	m.updateListLengthsAndClamp()
}

func restoreMatchCursor(pkgs []backend.Package, matches []search.Match, prev backend.PkgKey) int {
	nameIdx := -1
	for i, mt := range matches {
		k := pkgs[mt.Index].Key
		if k == prev {
			return i
		}
		if nameIdx < 0 && k.Name == prev.Name {
			nameIdx = i
		}
	}
	if nameIdx >= 0 {
		return nameIdx
	}
	return 0
}

func (m *Model) runInstallSearchCmd() tea.Cmd {
	if m.availIdx == nil {
		return nil
	}
	if m.installCancel != nil {
		m.installCancel()
	}
	m.installGen++
	gen := m.installGen
	ctx, cancel := context.WithCancel(context.Background())
	m.installCancel = cancel
	q := m.installInput.Value()
	opts := m.syncInstallOpts()
	idx := m.availIdx
	return func() tea.Msg {
		matches := idx.Search(ctx, q, opts)
		return searchResultMsg{tab: components.TabInstall, gen: gen, matches: matches}
	}
}

func (m *Model) runRemoveSearchCmd() tea.Cmd {
	if m.instIdx == nil {
		return nil
	}
	if m.removeCancel != nil {
		m.removeCancel()
	}
	m.removeGen++
	gen := m.removeGen
	ctx, cancel := context.WithCancel(context.Background())
	m.removeCancel = cancel
	q := m.removeInput.Value()
	return func() tea.Msg {
		matches := m.filterRemoveMatches(ctx, q)
		return searchResultMsg{tab: components.TabRemove, gen: gen, matches: matches}
	}
}

func (m *Model) filterRemoveMatches(ctx context.Context, q string) []search.Match {
	opts := m.syncRemoveOpts()
	raw := m.instIdx.Search(ctx, q, opts)
	if views.RemoveFilterKind(m.removeFilter) != views.RemoveFilterOrphans {
		return raw
	}
	out := make([]search.Match, 0, len(raw))
	for _, match := range raw {
		if m.installed[match.Index].Orphan {
			out = append(out, match)
		}
	}
	return out
}

func (m *Model) inspectSelectedCmd() tea.Cmd {
	var pkg *backend.Package
	switch m.activeTab {
	case components.TabInstall:
		pkg = m.selectedInstallPkg()
	case components.TabRemove:
		pkg = m.selectedRemovePkg()
	case components.TabUpdates:
		pkg = m.selectedUpdatePkg()
	}
	if pkg == nil || pkg.DetailLoaded || m.provider == nil {
		return nil
	}
	if _, ok := m.detailCache[pkg.Key.String()]; ok {
		return nil
	}
	m.detailLoading = true
	key := pkg.Key
	return func() tea.Msg {
		full, err := m.provider.Inspect(context.Background(), key)
		return inspectLoadedMsg{pkg: full, err: err}
	}
}

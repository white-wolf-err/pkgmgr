package app

import (
	"errors"
	"os/exec"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/white-wolf-err/rig/internal/appmeta"
	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/search"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/modals"
)

// Async Bubble Tea messages.
type cacheLoadedMsg struct {
	snap cache.CatalogSnapshot
	ok   bool
}

type primarySyncedMsg struct {
	gen       uint64
	available []backend.Package
	installed []backend.Package
	repos     []backend.RepoInfo
	err       error
}

type catalogSyncedMsg struct {
	gen       uint64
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
	newOrder []string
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
	case netAnimTickMsg:
		if m.net == nil || msg.seq != m.net.animSeq || !m.cfg.Network.Enabled {
			return m, nil
		}
		now := time.Now()
		m.net.machine.Step(now)
		return m, m.scheduleNextNetTickCmd(now)

	case netProbeScheduleMsg:
		if m.net == nil || msg.seq != m.net.probeSeq || !m.cfg.Network.Enabled {
			return m, nil
		}
		return m, m.runNetProbeCmd(msg.seq)

	case netProbeDoneMsg:
		if m.net == nil || msg.seq != m.net.probeSeq || !m.cfg.Network.Enabled {
			return m, nil
		}
		now := time.Now()
		m.net.machine.ApplyProbe(now, msg.res)
		cmds := []tea.Cmd{m.scheduleNextProbeCmd(msg.seq)}
		if m.net.animSeq == 0 {
			m.net.animSeq++
		}
		if cmd := m.scheduleNextNetTickCmd(now); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)
	}

	m.uiGen++

	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		if m.opts.TermProfile == 0 && m.net != nil {
			tc := msg.Profile == colorprofile.TrueColor
			m.net.trueColor = tc
			return m, m.reconfigureNetwork()
		}
		return m, nil

	case uv.UnknownOscEvent:
		m.applyOSC4PaletteReply(string(msg))
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.syncInputWidths()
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
		m.stopNetwork()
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
		if m.net != nil {
			m.net.termColors.Bg = msg.Color
			m.net.termColors.HasBg = msg.Color != nil
		}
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
		if msg.gen != m.syncGen {
			return m, nil
		}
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
			m.applySnapshot(msg.available, msg.installed, filterUpdatesByInstalled(m.updates, msg.installed))
		}
		return m, tea.Batch(m.inspectSelectedCmd(), m.execFullSyncCmd(msg.gen))

	case catalogSyncedMsg:
		if msg.gen != m.syncGen {
			return m, nil
		}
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
		} else if strings.HasPrefix(m.statusMsg, "Sync warning:") {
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
				m.confirm.SizeEstimate = estimateDryRunSizes(msg.res, m.confirm.Actions, m.available, m.installed)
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
				m.finishSuccessfulTx(res)
				runner.NotifyDesktop(m.caps, appmeta.Name, "Transaction completed successfully.")
				return m, m.forceSyncAfterMutationCmd()
			}
		} else if !res.UserAborted && runner.IsAuthFailure(res.Lines) {
			wasEmptyPass := m.sudoPass == ""
			m.sudoPass = ""
			if (wasEmptyPass || m.sudoRetryCount < 1) && len(m.pendingSpecs) > 0 {
				if m.pendingAction == "" {
					m.pendingAction = "tx"
				}
				if !wasEmptyPass {
					m.sudoRetryCount++
					m.sudoErr = "Sudo authentication failed — please re-enter password."
				} else {
					m.sudoErr = "Sudo password required to execute transaction."
				}
				m.modal = ModalSudoPrompt
				m.sudoInput.SetValue("")
				return m, m.sudoInput.Focus()
			}
		} else if !m.opts.DryRun && !res.UserAborted {
			m.reconcileFailedTxOutput(res.Lines)
			return m, m.forceSyncAfterMutationCmd()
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
			if runner.IsAuthFailure([]string{msg.err.Error()}) {
				wasEmptyPass := m.sudoPass == ""
				m.sudoPass = ""
				if wasEmptyPass || m.sudoRetryCount < 1 {
					if !wasEmptyPass {
						m.sudoRetryCount++
						m.sudoErr = "Sudo authentication failed — please re-enter password."
					} else {
						m.sudoErr = "Sudo password required to apply repository changes."
					}
					if msg.op == "repo_rollback" {
						m.pendingAction = "repo_rollback"
					} else {
						m.pendingAction = "repo_apply"
					}
					m.modal = ModalSudoPrompt
					m.sudoInput.SetValue("")
					return m, m.sudoInput.Focus()
				}
			}
			m.statusMsg = "Repo update failed: " + msg.err.Error()
			return m, nil
		}
		m.sudoRetryCount = 0
		m.modal = ModalNone
		m.statusMsg = msg.msg
		if len(msg.newOrder) > 0 {
			m.cfg.Priorities.PacmanRepoOrder = append([]string(nil), msg.newOrder...)
		}
		m.origRepoOrder = make([]string, len(m.repos))
		for i, r := range m.repos {
			m.origRepoOrder[i] = r.ID
		}
		m.reposDirty = false
		m.detailCache = make(map[string]backend.Package)
		m.applyPreferredRepoPriority()
		m.rebuildInstallChips(m.repos)
		m.refreshCatalogIndexesAndMatches()
		m.installCursor, m.installOffset = 0, 0
		m.updateListLengthsAndClamp()
		return m, m.forceSyncAfterMutationCmd()

	case sudoAuthMsg:
		m.sudoChecking = false
		if m.modal != ModalSudoPrompt {
			return m, nil
		}
		if msg.err != nil {
			m.sudoErr = msg.err.Error()
			m.sudoInput.SetValue("")
			return m, m.sudoInput.Focus()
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
		m.finishSuccessfulTx(runner.TxResult{Success: true, AppliedPackages: m.ptyTargets})
		m.statusMsg = "Interactive transaction complete."
		return m, m.forceSyncAfterMutationCmd()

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

func (m *Model) clearQuickQueue() {
	if m.quickQueueKey != "" {
		delete(m.queue, m.quickQueueKey)
		m.quickQueueKey = ""
	}
	if m.quickSysUpgrade {
		m.sysUpgrade = false
		m.quickSysUpgrade = false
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
		case t == "clean-orphans":
			return "cleanup_orphans"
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

func countPackageTargets(targets []string) int {
	n := 0
	for _, t := range targets {
		switch t {
		case "", "system-upgrade", "clean-cache", "clean-orphans", "reinstall-all":
			continue
		default:
			n++
		}
	}
	return n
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

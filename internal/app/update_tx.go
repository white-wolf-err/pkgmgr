package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/rig/internal/appmeta"
	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/ui/modals"
)

func (m Model) openSystemUpgradeConfirm() (tea.Model, tea.Cmd) {
	if !m.sysUpgrade {
		m.quickSysUpgrade = true
	}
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
	m.confirm.OmarchyGuard = m.caps.HasOmarchyGuard && backend.TransactionUsesArchUpgrade(primaryProviderID(m.provider), actions, m.sysUpgrade)
	m.confirm.BypassOmarchyGuard = false
	m.confirm.DryRun = backend.DryRunResult{}
	m.confirm.SizeEstimate = modals.SizeEstimate{}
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

func estimateDryRunSizes(result backend.DryRunResult, actions []backend.TxAction, available, installed []backend.Package) modals.SizeEstimate {
	estimate := modals.SizeEstimate{InstallComplete: true, RemoveComplete: true}
	resolved := make(map[string]bool)
	hasInstall, hasRemove := false, false
	var addRemove func(backend.PkgKey, string, int64)

	addInstall := func(pkg backend.PkgKey, version string, fallback int64, upgrade bool) {
		target, ok := findEstimatePackage(available, pkg, version)
		size := fallback
		if ok && target.InstalledSize > 0 {
			size = target.InstalledSize
		}
		if size > 0 {
			estimate.InstallBytes += size
			estimate.Available = true
		} else {
			estimate.InstallComplete = false
		}
		if upgrade {
			addRemove(pkg, "", 0)
		}
	}
	addRemove = func(pkg backend.PkgKey, version string, fallback int64) {
		removed, ok := findEstimatePackage(installed, pkg, version)
		size := fallback
		if ok && removed.InstalledSize > 0 {
			size = removed.InstalledSize
		}
		if size > 0 {
			estimate.RemoveBytes += size
			estimate.Available = true
		} else {
			estimate.RemoveComplete = false
		}
	}

	for _, item := range result.Items {
		category, isUpgrade, ok := estimateAction(item.Action)
		if !ok {
			continue
		}
		resolved[estimateActionKey(item.Key, category)] = true
		switch category {
		case "install":
			hasInstall = true
			fallback := estimateActionPackage(actions, item.Key, category)
			addInstall(item.Key, estimateTargetVersion(item.Version), fallback.InstalledSize, isUpgrade)
			if isUpgrade {
				hasRemove = true
			}
		case "remove":
			hasRemove = true
			fallback := estimateActionPackage(actions, item.Key, category)
			addRemove(item.Key, item.Version, fallback.InstalledSize)
		}
	}

	for _, action := range actions {
		switch action.Op {
		case backend.OpInstall, backend.OpUpgrade:
			hasInstall = true
			category := "install"
			if resolved[estimateActionKey(action.Pkg.Key, category)] {
				continue
			}
			isUpgrade := action.Op == backend.OpUpgrade
			addInstall(action.Pkg.Key, action.Pkg.Version, action.Pkg.InstalledSize, isUpgrade)
			if isUpgrade {
				hasRemove = true
			}
		case backend.OpRemove:
			hasRemove = true
			if resolved[estimateActionKey(action.Pkg.Key, "remove")] {
				continue
			}
			addRemove(action.Pkg.Key, action.Pkg.Version, action.Pkg.InstalledSize)
		case backend.OpSystemUpgrade:
			hasInstall = true
		}
	}

	if len(result.Warnings) > 0 || len(result.BlockingErrors) > 0 {
		if hasInstall {
			estimate.InstallComplete = false
		}
		if hasRemove {
			estimate.RemoveComplete = false
		}
	}
	return estimate
}

func estimateAction(action string) (category string, upgrade bool, ok bool) {
	switch strings.ToLower(action) {
	case "install":
		return "install", false, true
	case "upgrade", "flatpak-upgrade":
		return "install", true, true
	case "remove", "purge":
		return "remove", false, true
	default:
		return "", false, false
	}
}

func estimateTargetVersion(version string) string {
	if _, target, ok := strings.Cut(version, " -> "); ok {
		return target
	}
	return version
}

func estimateActionKey(key backend.PkgKey, category string) string {
	return key.Backend + "\x00" + key.Scope + "\x00" + key.Name + "\x00" + category
}

func estimateActionPackage(actions []backend.TxAction, key backend.PkgKey, category string) backend.Package {
	for _, action := range actions {
		actionCategory := "install"
		if action.Op == backend.OpRemove {
			actionCategory = "remove"
		} else if action.Op != backend.OpInstall && action.Op != backend.OpUpgrade {
			continue
		}
		if actionCategory == category && estimateActionKey(action.Pkg.Key, category) == estimateActionKey(key, category) {
			return action.Pkg
		}
	}
	return backend.Package{}
}

func findEstimatePackage(packages []backend.Package, key backend.PkgKey, version string) (backend.Package, bool) {
	var best backend.Package
	bestScore := -1
	for _, pkg := range packages {
		if pkg.Key.Name != key.Name ||
			(key.Backend != "" && pkg.Key.Backend != key.Backend) ||
			(key.Scope != "" && pkg.Key.Scope != key.Scope) ||
			(version != "" && pkg.Version != version) {
			continue
		}
		score := 0
		if key.Repo != "" && pkg.Key.Repo == key.Repo {
			score += 2
		}
		if score > bestScore {
			best = pkg
			bestScore = score
		}
	}
	return best, bestScore >= 0
}

func (m *Model) rebuildConfirmCommands() {
	var cmds []backend.CommandSpec
	if len(m.confirm.Actions) == 0 && m.confirm.SysUpgrade {
		if c, err := m.provider.BuildSystemUpgrade(m.confirm.Interactive); err == nil && len(c) > 0 {
			cmds = c
		}
	}
	if len(cmds) == 0 {
		actions := append([]backend.TxAction(nil), m.confirm.Actions...)
		if m.confirm.SysUpgrade {
			actions = append(actions, backend.TxAction{Op: backend.OpSystemUpgrade})
		}
		cmds, _ = m.provider.BuildTx(actions, m.confirm.Interactive, m.cfg.Priorities.ExplicitRepoPrefix)
	}
	if m.confirm.OmarchyGuard && m.confirm.BypassOmarchyGuard {
		cmds = backend.WithOmarchyBypass(cmds)
	}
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
		if mp, ok := m.provider.(*backend.MultiProvider); ok {
			specs, err = mp.BuildCleanupOrphansForSource(context.Background(), m.pendingRetry.cleanupScope, m.pendingRetry.cleanupPkgs, true)
		} else {
			specs, err = m.provider.BuildCleanupOrphans(m.pendingRetry.cleanupPkgs, true)
		}
	case txSourceCleanupCache:
		if mp, ok := m.provider.(*backend.MultiProvider); ok {
			specs, err = mp.BuildCleanupCacheForSource(context.Background(), m.pendingRetry.cleanupScope, m.pendingRetry.cleanupMode, true)
		} else if dc, ok := m.provider.(backend.DeepCacheCleaner); ok {
			specs, err = dc.BuildCleanupCacheMode(m.pendingRetry.cleanupMode, true)
		} else {
			specs, err = m.provider.BuildCleanupCache(true)
		}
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
	if m.pendingRetry.bypassOmarchyGuard {
		specs = backend.WithOmarchyBypass(specs)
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
	m.stopNetwork()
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
	cfgCopy := m.cfg
	cmdDesc := fmt.Sprintf("reorder %s -> %s", strings.Join(diff.OldOrder, ","), strings.Join(diff.NewOrder, ","))
	return func() tea.Msg {
		ctx := backend.WithSudoPassword(context.Background(), sudoPass)
		if err := m.repoManager.ApplyReorder(ctx, diff); err != nil {
			return repoAppliedMsg{op: "repo_reorder", command: cmdDesc, targets: diff.NewOrder, err: err}
		}
		newOrder := append([]string(nil), diff.NewOrder...)
		cfgCopy.Priorities.PacmanRepoOrder = newOrder
		_ = config.Save(m.configPath, cfgCopy)
		return repoAppliedMsg{
			op:       "repo_reorder",
			command:  cmdDesc,
			targets:  diff.NewOrder,
			packages: diff.NewOrder,
			newOrder: newOrder,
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
		dryCount := len(m.confirm.DryRun.Items)
		if dryCount == 0 {
			dryCount = countPackageTargets(targets)
		}
		m.progress = modals.ProgressState{
			Running:             false,
			Operation:           inferOperationName(targets),
			Phase:               "Simulated dry-run",
			TotalPackages:       dryCount,
			Processed:           dryCount,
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
			m.clearQuickQueue()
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
		totalPkgs = countPackageTargets(targets)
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
		Operation:           opName,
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
			m.clearQuickQueue()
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
		if !m.opts.DryRun {
			m.finishSuccessfulTx(res)
			runner.NotifyDesktop(m.caps, appmeta.Name, "Interactive transaction completed successfully.")
			m.statusMsg = "Interactive transaction complete."
			return m, m.forceSyncAfterMutationCmd()
		}
		m.statusMsg = "Interactive transaction complete."
		return m, nil
	}
	if res.UserAborted {
		m.statusMsg = "Interactive transaction interrupted."
		if m.interactiveSess != nil {
			m.reconcileFailedTxOutput(res.Lines)
		}
		return m, m.forceSyncAfterMutationCmd()
	}
	m.statusMsg = "Interactive command failed: " + res.ErrorSummary
	if !m.opts.DryRun {
		if m.interactiveSess != nil {
			m.reconcileFailedTxOutput(res.Lines)
		}
		return m, m.forceSyncAfterMutationCmd()
	}
	return m, nil
}

func (m Model) handleInteractiveModalKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	if m.interactiveSess == nil {
		m.modal = ModalNone
		return m, m.scheduleNextNetTickCmd(time.Now())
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

	maxScroll := modals.InteractiveModalMaxScroll(m.theme, modals.InteractiveModalState{
		Viewport:            m.interactiveSess.Viewport(0),
		Running:             false,
		Result:              m.ptyResult,
		DryRunDownloadBytes: m.confirm.DryRun.NetDownloadBytes,
		DryRunDeltaBytes:    m.confirm.DryRun.NetInstalledDeltaBytes,
		DryRunItems:         m.confirm.DryRun.Items,
	}, max(40, m.width), max(14, m.height))

	switch key {
	case "j", "down":
		m.ptyScroll = max(0, m.ptyScroll-1)
	case "k", "up":
		m.ptyScroll = min(maxScroll, m.ptyScroll+1)
	case "pgup", "ctrl+u":
		m.ptyScroll = min(maxScroll, m.ptyScroll+halfPage)
	case "pgdown", "ctrl+d":
		m.ptyScroll = max(0, m.ptyScroll-halfPage)
	case "g":
		m.ptyScroll = maxScroll
	case "G":
		m.ptyScroll = 0
	case "enter", "esc", "q", "ctrl+c":
		m.interactiveSess.Close()
		m.interactiveSess = nil
		m.ptyResult = nil
		m.ptyScroll = 0
		m.ptySummary = ""
		m.modal = ModalNone
		m.quickQueueKey = ""
		m.quickSysUpgrade = false
		m.pruneStaleQueue()
		return m, tea.Batch(m.inspectSelectedCmd(), m.scheduleNextNetTickCmd(time.Now()))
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
		if ev.Total > 0 && m.progress.TotalPackages == 0 {
			m.progress.TotalPackages = ev.Total
		}
		if ev.Current > 0 {
			m.progress.Downloaded = ev.Current
		} else {
			m.progress.Downloaded++
		}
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

func (m *Model) clearCompletedTxState() {
	m.queue = make(map[string]backend.TxAction)
	m.sysUpgrade = false
	m.quickQueueKey = ""
	m.quickSysUpgrade = false
	m.sudoRetryCount = 0
	m.confirm.Actions = nil
	m.confirm.SysUpgrade = false
	m.confirm.Commands = nil
	m.pendingSpecs = nil
	m.pendingTarget = nil
	m.pendingAction = ""
	m.pendingRetry = txRetryOrigin{}
	m.detailCache = make(map[string]backend.Package)
}

func (m *Model) finishSuccessfulTx(res runner.TxResult) {
	actions := append([]backend.TxAction(nil), m.pendingRetry.actions...)
	sysUpd := m.pendingRetry.sysUpgrade
	var orphans []string
	if m.pendingRetry.kind == txSourceCleanupOrphans {
		orphans = append([]string(nil), m.pendingRetry.cleanupPkgs...)
	}
	if len(actions) == 0 && !sysUpd && len(m.queue) > 0 {
		for _, a := range m.queue {
			actions = append(actions, a)
		}
		sysUpd = m.sysUpgrade
	}
	m.clearCompletedTxState()
	m.applyOptimisticTxOutcome(actions, sysUpd, orphans, res.AppliedPackages)
}

func (m *Model) applyOptimisticTxOutcome(actions []backend.TxAction, sysUpgrade bool, cleanupOrphans []string, applied []string) {
	removedKeys := make(map[string]bool)
	removedNames := make(map[string]bool)
	installedByKey := make(map[string]backend.Package)
	installedByName := make(map[string]backend.Package)

	for _, a := range actions {
		switch a.Op {
		case backend.OpRemove:
			removedKeys[a.Pkg.Key.String()] = true
			if a.Pkg.Key.Name != "" {
				removedNames[a.Pkg.Key.Name] = true
			}
		case backend.OpInstall, backend.OpUpgrade:
			p := a.Pkg
			p.Installed = true
			p.Upgradable = false
			if p.Version != "" {
				p.InstalledVersion = p.Version
			}
			if p.Reason == backend.ReasonUnknown {
				p.Reason = backend.ReasonExplicit
			}
			installedByKey[p.Key.String()] = p
			if p.Key.Name != "" {
				installedByName[p.Key.Name] = p
			}
		case backend.OpSystemUpgrade:
			sysUpgrade = true
		}
	}
	for _, orph := range cleanupOrphans {
		if orph != "" {
			removedNames[orph] = true
		}
	}
	for _, item := range applied {
		switch {
		case strings.HasPrefix(item, "-"):
			name := strings.TrimPrefix(item, "-")
			if slash := strings.LastIndexByte(name, '/'); slash >= 0 {
				name = name[slash+1:]
			}
			if name != "" {
				removedNames[name] = true
			}
		case strings.HasPrefix(item, "+"), strings.HasPrefix(item, "~"):
			name := item[1:]
			if slash := strings.LastIndexByte(name, '/'); slash >= 0 {
				name = name[slash+1:]
			}
			if name != "" && !installedByName[name].Installed {
				installedByName[name] = backend.Package{
					Key:       backend.PkgKey{Name: name},
					Installed: true,
					Reason:    backend.ReasonExplicit,
				}
			}
		}
	}

	nextInst := make([]backend.Package, 0, len(m.installed)+len(installedByKey))
	seenInst := make(map[string]bool, len(m.installed))
	for _, ip := range m.installed {
		if removedKeys[ip.Key.String()] || removedNames[ip.Key.Name] {
			continue
		}
		if up, ok := installedByKey[ip.Key.String()]; ok {
			if up.Version != "" {
				ip.Version = up.Version
				ip.InstalledVersion = up.Version
			}
			ip.Upgradable = false
		} else if up, ok := installedByName[ip.Key.Name]; ok && (up.Key.Backend == "" || up.Key.Backend == ip.Key.Backend) {
			if up.Version != "" {
				ip.Version = up.Version
				ip.InstalledVersion = up.Version
			}
			ip.Upgradable = false
		} else if sysUpgrade && ip.Upgradable {
			ip.Upgradable = false
		}
		seenInst[ip.Key.String()] = true
		seenInst[ip.Key.Backend+"\x00"+ip.Key.Name] = true
		nextInst = append(nextInst, ip)
	}
	for _, p := range installedByKey {
		if seenInst[p.Key.String()] || seenInst[p.Key.Backend+"\x00"+p.Key.Name] {
			continue
		}
		seenInst[p.Key.String()] = true
		nextInst = append(nextInst, p)
	}
	m.installed = nextInst

	for i := range m.available {
		ap := &m.available[i]
		if removedKeys[ap.Key.String()] || removedNames[ap.Key.Name] {
			ap.Installed = false
			ap.InstalledVersion = ""
			ap.Upgradable = false
			ap.Orphan = false
			continue
		}
		if _, ok := installedByKey[ap.Key.String()]; ok {
			ap.Installed = true
			if ap.Version != "" {
				ap.InstalledVersion = ap.Version
			}
			ap.Upgradable = false
			continue
		}
		if p, ok := installedByName[ap.Key.Name]; ok && (p.Key.Backend == "" || p.Key.Backend == ap.Key.Backend) {
			ap.Installed = true
			if ap.Version != "" {
				ap.InstalledVersion = ap.Version
			}
			ap.Upgradable = false
		} else if sysUpgrade && ap.Upgradable {
			if ap.Version != "" {
				ap.InstalledVersion = ap.Version
			}
			ap.Upgradable = false
		}
	}

	if sysUpgrade {
		m.updates = nil
	} else if len(removedNames) > 0 || len(installedByName) > 0 {
		nextUpd := make([]backend.UpdateItem, 0, len(m.updates))
		for _, u := range m.updates {
			if removedKeys[u.Key.String()] || removedNames[u.Key.Name] {
				continue
			}
			if _, ok := installedByKey[u.Key.String()]; ok {
				continue
			}
			if _, ok := installedByName[u.Key.Name]; ok {
				continue
			}
			nextUpd = append(nextUpd, u)
		}
		m.updates = nextUpd
	}

	m.applySnapshot(m.available, m.installed, m.updates)
}

func extractMissingPackageNames(lines []string) map[string]bool {
	missingNames := make(map[string]bool)
	add := func(raw string) {
		name := strings.TrimSpace(strings.Trim(raw, "'\".,:"))
		if slash := strings.LastIndexByte(name, '/'); slash >= 0 {
			name = name[slash+1:]
		}
		if idx := strings.IndexAny(name, " \t"); idx >= 0 {
			name = name[:idx]
		}
		if name != "" {
			missingNames[name] = true
		}
	}
	for _, ln := range lines {
		trim := strings.TrimSpace(ln)
		lo := strings.ToLower(trim)
		switch {
		case strings.Contains(lo, "target not found:"):
			if idx := strings.Index(lo, "target not found:"); idx >= 0 {
				add(trim[idx+len("target not found:"):])
			}
		case strings.Contains(lo, "unable to locate package "):
			if idx := strings.Index(lo, "unable to locate package "); idx >= 0 {
				add(trim[idx+len("unable to locate package "):])
			}
		case strings.HasPrefix(lo, "package '") && strings.Contains(lo, "' is not installed"):
			rest := trim[len("Package '"):]
			if end := strings.IndexByte(rest, '\''); end > 0 {
				add(rest[:end])
			}
		case strings.Contains(lo, "no match for argument:"):
			if idx := strings.Index(lo, "no match for argument:"); idx >= 0 {
				add(trim[idx+len("no match for argument:"):])
			}
		case strings.Contains(lo, "unable to resolve argument "):
			if idx := strings.Index(lo, "unable to resolve argument "); idx >= 0 {
				add(trim[idx+len("unable to resolve argument "):])
			}
		case strings.HasPrefix(lo, "package '") && strings.Contains(lo, "' not found"):
			rest := trim[len("Package '"):]
			if end := strings.IndexByte(rest, '\''); end > 0 {
				add(rest[:end])
			}
		case strings.Contains(lo, "' not found in package names"):
			if start := strings.IndexByte(trim, '\''); start >= 0 {
				rest := trim[start+1:]
				if end := strings.IndexByte(rest, '\''); end > 0 {
					add(rest[:end])
				}
			}
		case strings.Contains(lo, "no such package:"):
			if idx := strings.Index(lo, "no such package:"); idx >= 0 {
				add(trim[idx+len("no such package:"):])
			}
		}
	}
	return missingNames
}

func (m *Model) reconcileFailedTxOutput(lines []string) {
	m.quickQueueKey = ""
	m.quickSysUpgrade = false
	missingNames := extractMissingPackageNames(lines)
	if len(missingNames) == 0 {
		return
	}
	nextInst := make([]backend.Package, 0, len(m.installed))
	for _, ip := range m.installed {
		if missingNames[ip.Key.Name] {
			continue
		}
		nextInst = append(nextInst, ip)
	}
	m.installed = nextInst
	for i := range m.available {
		if missingNames[m.available[i].Key.Name] {
			m.available[i].Installed = false
			m.available[i].InstalledVersion = ""
			m.available[i].Upgradable = false
			m.available[i].Orphan = false
		}
	}
	for k, a := range m.queue {
		if a.Op == backend.OpRemove && missingNames[a.Pkg.Key.Name] {
			delete(m.queue, k)
		}
	}
	m.applySnapshot(m.available, m.installed, m.updates)
}

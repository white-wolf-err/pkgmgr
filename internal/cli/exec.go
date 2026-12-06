package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/runner"
)

// ExitError wraps a command error while preserving its subprocess exit code.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("command exited with code %d", e.Code)
}

func (e *ExitError) ExitCode() int {
	if e.Code <= 0 {
		return 1
	}
	return e.Code
}

func (e *ExitError) Unwrap() error {
	return e.Err
}

// RunnerHooks isolates side-effecting OS command execution for unit tests.
type RunnerHooks struct {
	NeedsSudo         func(specs []backend.CommandSpec) bool
	ValidateSudo      func(ctx context.Context, pw string) error
	ReadPassword      func(prompt string) (string, error)
	RunNonInteractive func(ctx context.Context, specs []backend.CommandSpec, store *history.Store, tracker *history.RunTracker, operation string, targets []string, planned []string, sudoPass string, emit func(runner.ProgressEvent)) runner.TxResult
	RunInteractive    func(ctx context.Context, specs []backend.CommandSpec, in io.Reader, out, errW io.Writer) error
	LookPath          func(file string) (string, error)
	IsTTY             func(in io.Reader, out io.Writer) bool
	PickWithFzf       func(ctx context.Context, cfg FzfPickConfig) ([]string, error)
}

type txPlanInfo struct {
	OpName             string
	Targets            []string
	Planned            []string
	Actions            []backend.TxAction
	PendingUpdateCount int
	DryRun             backend.DryRunResult
	HasDryRun          bool
}

func defaultRunnerHooks() RunnerHooks {
	return RunnerHooks{
		NeedsSudo: func(specs []backend.CommandSpec) bool {
			return runner.NeedsSudoPrompt(specs, false)
		},
		ValidateSudo: runner.ValidateSudoPassword,
		ReadPassword: readTerminalPassword,
		RunNonInteractive: func(ctx context.Context, specs []backend.CommandSpec, store *history.Store, tracker *history.RunTracker, operation string, targets []string, planned []string, sudoPass string, emit func(runner.ProgressEvent)) runner.TxResult {
			return runner.RunNonInteractiveWithAuth(ctx, specs, store, tracker, "", operation, targets, planned, nil, sudoPass, emit)
		},
		RunInteractive: func(ctx context.Context, specs []backend.CommandSpec, in io.Reader, out, errW io.Writer) error {
			for _, spec := range specs {
				cmd := runner.BuildExecCmd(ctx, spec, false)
				cmd.Stdin = in
				cmd.Stdout = out
				cmd.Stderr = errW
				if err := cmd.Run(); err != nil {
					return fmt.Errorf("%s failed: %w", spec.CommandLine(), err)
				}
			}
			return nil
		},
		LookPath:    exec.LookPath,
		IsTTY:       isInteractiveTTY,
		PickWithFzf: runFzfPicker,
	}
}

func resolveRunnerHooks(h RunnerHooks) RunnerHooks {
	def := defaultRunnerHooks()
	if h.NeedsSudo == nil {
		h.NeedsSudo = def.NeedsSudo
	}
	if h.ValidateSudo == nil {
		h.ValidateSudo = def.ValidateSudo
	}
	if h.ReadPassword == nil {
		h.ReadPassword = def.ReadPassword
	}
	if h.RunNonInteractive == nil {
		h.RunNonInteractive = def.RunNonInteractive
	}
	if h.RunInteractive == nil {
		h.RunInteractive = def.RunInteractive
	}
	if h.LookPath == nil {
		h.LookPath = def.LookPath
	}
	if h.IsTTY == nil {
		h.IsTTY = def.IsTTY
	}
	if h.PickWithFzf == nil {
		h.PickWithFzf = def.PickWithFzf
	}
	return h
}

func readTerminalPassword(prompt string) (string, error) {
	if f, ok := os.Stdin, term.IsTerminal(os.Stdin.Fd()); ok {
		fmt.Fprint(os.Stderr, prompt)
		pw, err := term.ReadPassword(f.Fd())
		fmt.Fprintln(os.Stderr)
		return string(pw), err
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", errors.New("sudo password required in non-interactive session without a terminal; run from a terminal or configure passwordless sudo")
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	pw, err := term.ReadPassword(tty.Fd())
	fmt.Fprintln(tty)
	return string(pw), err
}

func confirmYesNo(prompt string, in io.Reader, out io.Writer) bool {
	if in == nil {
		return false
	}
	fmt.Fprint(out, prompt)
	r := bufio.NewReader(in)
	line, _ := r.ReadString('\n')
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

func confirmExactWord(prompt, word string, in io.Reader, out io.Writer) bool {
	if in == nil {
		return false
	}
	fmt.Fprint(out, prompt)
	r := bufio.NewReader(in)
	line, _ := r.ReadString('\n')
	return strings.TrimSpace(line) == word
}

func executeSpecs(
	ctx context.Context,
	specs []backend.CommandSpec,
	plan txPlanInfo,
	opts Options,
	env Env,
	st styler,
) error {
	if len(specs) == 0 {
		fmt.Fprintln(env.Out, st.render(st.muted, "Nothing to do."))
		return nil
	}

	if opts.DryRun {
		fmt.Fprintln(env.Out, st.render(st.warn, "[DRY-RUN] Planned commands:"))
		var cmdLines []string
		for _, s := range specs {
			line := s.CommandLine()
			cmdLines = append(cmdLines, line)
			fmt.Fprintf(env.Out, "  $ %s\n", line)
		}
		if env.Tracker != nil {
			env.Tracker.RecordInstant("dry_run", plan.OpName, "cli+dry-run", "success", strings.Join(cmdLines, " && "), plan.Targets, plan.Planned, true, "")
		}
		return nil
	}

	hooks := resolveRunnerHooks(env.Hooks)
	auditPath := resolveAuditLogPath(env)

	if opts.Interactive {
		for _, s := range specs {
			fmt.Fprintf(env.Out, "%s %s\n", st.render(st.cmd, "$"), s.CommandLine())
		}
		runID := ""
		if env.Tracker != nil {
			var lines []string
			for _, s := range specs {
				lines = append(lines, s.CommandLine())
			}
			runID = env.Tracker.BeginOperation(plan.OpName, "cli-interactive", strings.Join(lines, " && "), plan.Targets, plan.Planned, nil)
		}
		start := time.Now()
		err := hooks.RunInteractive(ctx, specs, env.In, env.Out, env.Err)
		elapsed := time.Since(start)

		status := "success"
		summaryStatus := "Success"
		errDetail := ""
		exitCode := 0
		cancelled := false
		if err != nil {
			exitCode, cancelled = extractCLIExitStatus(ctx, err)
			if cancelled {
				status = "interrupted"
				summaryStatus = "Cancelled"
			} else {
				status = "failed"
				summaryStatus = "Failed"
			}
			errDetail = err.Error()
		}
		if env.Tracker != nil && runID != "" {
			sig := ""
			if cancelled {
				sig = "SIGINT"
			}
			env.Tracker.FinishOperation(runID, status, err == nil, exitCode, errDetail, sig, nil)
		}

		res := runner.TxResult{
			Success:      err == nil,
			UserAborted:  cancelled,
			ExitCode:     exitCode,
			Elapsed:      elapsed,
			ErrorSummary: errDetail,
		}
		sum := buildTxSummary(summaryStatus, res, plan, auditPath)
		formatTxSummary(env.Out, st, sum)
		if err != nil {
			return &ExitError{Code: exitCode, Err: err}
		}
		return nil
	}

	sudoPass := ""
	if hooks.NeedsSudo != nil && hooks.NeedsSudo(specs) {
		who := "root"
		if u, uErr := user.Current(); uErr == nil && u.Username != "" {
			who = u.Username
		}
		prompt := fmt.Sprintf("[sudo] password for %s: ", who)
		var authErr error
		for attempt := 0; attempt < 3; attempt++ {
			pw, err := hooks.ReadPassword(prompt)
			if err != nil {
				return err
			}
			if hooks.ValidateSudo != nil {
				if vErr := hooks.ValidateSudo(ctx, pw); vErr != nil {
					authErr = vErr
					fmt.Fprintln(env.Err, st.render(st.err, "Incorrect sudo password, please try again."))
					continue
				}
			}
			sudoPass = pw
			authErr = nil
			break
		}
		if authErr != nil {
			return fmt.Errorf("sudo authentication failed: %w", authErr)
		}
	}

	start := time.Now()
	var outMu sync.Mutex
	res := hooks.RunNonInteractive(ctx, specs, env.History, env.Tracker, plan.OpName, plan.Targets, plan.Planned, sudoPass, func(ev runner.ProgressEvent) {
		if ev.Line == "" {
			return
		}
		outMu.Lock()
		if ev.Kind == runner.EventError && env.Err != nil {
			fmt.Fprintln(env.Err, st.render(st.err, ev.Line))
		} else {
			fmt.Fprintln(env.Out, ev.Line)
		}
		outMu.Unlock()
	})
	if res.Elapsed <= 0 {
		res.Elapsed = time.Since(start)
	}

	summaryStatus := "Success"
	if res.UserAborted {
		summaryStatus = "Cancelled"
		if res.ExitCode == 0 {
			res.ExitCode = 130
		}
	} else if !res.Success {
		summaryStatus = "Failed"
		if res.ExitCode == 0 {
			res.ExitCode = 1
		}
		if !res.RetryInteractive {
			res.RetryInteractive = runner.SuggestInteractiveRetry(res.Lines)
		}
	}

	sum := buildTxSummary(summaryStatus, res, plan, auditPath)
	formatTxSummary(env.Out, st, sum)

	if res.UserAborted {
		return &ExitError{Code: res.ExitCode, Err: fmt.Errorf("operation cancelled")}
	}
	if !res.Success {
		if res.ErrorSummary != "" {
			return &ExitError{Code: res.ExitCode, Err: fmt.Errorf("%s", res.ErrorSummary)}
		}
		return &ExitError{Code: res.ExitCode, Err: fmt.Errorf("command exited with code %d", res.ExitCode)}
	}
	return nil
}

func resolveAuditLogPath(env Env) string {
	if env.History != nil {
		return env.History.HumanLogPath()
	}
	if dir, err := history.DefaultDir(); err == nil {
		return filepath.Join(dir, "operations.log")
	}
	return ""
}

func extractCLIExitStatus(ctx context.Context, err error) (code int, cancelled bool) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return 130, true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			sig := ws.Signal()
			if sig == syscall.SIGINT || sig == syscall.SIGTERM || sig == syscall.SIGHUP {
				return 128 + int(sig), true
			}
			return 128 + int(sig), false
		}
		c := exitErr.ExitCode()
		if c == 130 {
			return 130, true
		}
		if c > 0 {
			return c, false
		}
	}
	if strings.Contains(strings.ToLower(err.Error()), "cancel") || strings.Contains(strings.ToLower(err.Error()), "interrupt") {
		return 130, true
	}
	return 1, false
}

type parsedTxMetrics struct {
	InstalledCount   int
	UpgradedCount    int
	RemovedCount     int
	ReinstalledCount int
	DownloadBytes    int64
	HasDownload      bool
	NetDeltaBytes    int64
	HasNetDelta      bool
	NothingToDo      bool
}

var (
	rePacDownload = regexp.MustCompile(`(?i)Total Download Size:\s+([0-9.]+)\s+([KMGTP]?i?B)`)
	rePacInstSize = regexp.MustCompile(`(?i)Total Installed Size:\s+([0-9.]+)\s+([KMGTP]?i?B)`)
	rePacNetSize  = regexp.MustCompile(`(?i)Net Upgrade Size:\s+(-?[0-9.]+)\s+([KMGTP]?i?B)`)
	rePacRemSize  = regexp.MustCompile(`(?i)Total Removed Size:\s+([0-9.]+)\s+([KMGTP]?i?B)`)

	reAptNeedGet   = regexp.MustCompile(`(?i)Need to get\s+(?:[0-9.]+\s*[kKMGT]?B/)?([0-9.]+)\s*([kKMGT]?B)\s+of archives`)
	reAptDiskUsed  = regexp.MustCompile(`(?i)After this operation,\s+([0-9.]+)\s*([kKMGT]?B)\s+of additional disk space will be used`)
	reAptDiskFreed = regexp.MustCompile(`(?i)After this operation,\s+([0-9.]+)\s*([kKMGT]?B)\s+(?:of )?disk space will be freed`)
	reAptCounts    = regexp.MustCompile(`(?i)(\d+)\s+upgraded,\s+(\d+)\s+newly installed,\s+(\d+)\s+to remove`)

	reDnfDownload = regexp.MustCompile(`(?i)Total download size:\s+([0-9.]+)\s*([KMGTP]?i?B?)`)
	reDnfInst     = regexp.MustCompile(`(?i)Installed size:\s+([0-9.]+)\s*([KMGTP]?i?B?)`)
	reDnfFreed    = regexp.MustCompile(`(?i)Freed space:\s+([0-9.]+)\s*([KMGTP]?i?B?)`)

	reZypDownload = regexp.MustCompile(`(?i)Overall download size:\s+([0-9.]+)\s*([KMGTP]?i?B)`)
	reZypUsed     = regexp.MustCompile(`(?i)additional\s+([0-9.]+)\s*([KMGTP]?i?B)\s+will be used`)
	reZypFreed    = regexp.MustCompile(`(?i)([0-9.]+)\s*([KMGTP]?i?B)\s+will be freed`)

	reDnfAction = regexp.MustCompile(`(?i)^\s*(Installing|Upgrading|Reinstalling|Erasing|Removing|Downgrading)\s*:\s*([^\s(]+)`)
)

func parseByteUnit(numStr, unitStr string) (int64, bool) {
	val, err := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
	if err != nil {
		return 0, false
	}
	u := strings.ToLower(strings.TrimSpace(unitStr))
	mult := 1.0
	switch u {
	case "", "b":
		mult = 1
	case "k", "kb", "kib":
		mult = 1024
	case "m", "mb", "mib":
		mult = 1024 * 1024
	case "g", "gb", "gib":
		mult = 1024 * 1024 * 1024
	case "t", "tb", "tib":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, false
	}
	return int64(val * mult), true
}

func parseTxOutputMetrics(applied []string, lines []string) parsedTxMetrics {
	var m parsedTxMetrics

	seenPkg := make(map[string]struct{})
	countAction := func(act, pkg string) {
		k := act + ":" + pkg
		if pkg != "" {
			if _, ok := seenPkg[k]; ok {
				return
			}
			seenPkg[k] = struct{}{}
		}
		switch act {
		case "installing", "install":
			m.InstalledCount++
		case "upgrading", "upgrade", "downgrading", "downgrade":
			m.UpgradedCount++
		case "removing", "remove", "purging", "deleting", "erasing":
			m.RemovedCount++
		case "reinstalling", "reinstall":
			m.ReinstalledCount++
		}
	}

	for _, ap := range applied {
		if act, pkg, ok := strings.Cut(ap, ":"); ok {
			countAction(strings.ToLower(act), pkg)
		} else if ap != "" {
			countAction("installing", ap)
		}
	}

	var pacInst, pacNet, pacRem int64
	var hasPacInst, hasPacNet, hasPacRem bool
	var aptUp, aptInst, aptRem int
	var hasAptCounts bool

	for _, line := range lines {
		lo := strings.ToLower(strings.TrimSpace(line))
		if lo == "" {
			continue
		}
		if strings.Contains(lo, "there is nothing to do") ||
			strings.Contains(lo, "nothing to do.") ||
			strings.Contains(lo, "all packages are up to date") {
			m.NothingToDo = true
		}

		if sub := rePacDownload.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.DownloadBytes = b
				m.HasDownload = true
			}
		}
		if sub := rePacNetSize.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				pacNet = b
				hasPacNet = true
			}
		}
		if sub := rePacInstSize.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				pacInst = b
				hasPacInst = true
			}
		}
		if sub := rePacRemSize.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				pacRem = b
				hasPacRem = true
			}
		}

		if sub := reAptNeedGet.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.DownloadBytes = b
				m.HasDownload = true
			}
		}
		if sub := reAptDiskUsed.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.NetDeltaBytes = b
				m.HasNetDelta = true
			}
		}
		if sub := reAptDiskFreed.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.NetDeltaBytes = -b
				m.HasNetDelta = true
			}
		}
		if sub := reAptCounts.FindStringSubmatch(line); len(sub) == 4 {
			aptUp, _ = strconv.Atoi(sub[1])
			aptInst, _ = strconv.Atoi(sub[2])
			aptRem, _ = strconv.Atoi(sub[3])
			hasAptCounts = true
			if aptUp == 0 && aptInst == 0 && aptRem == 0 {
				m.NothingToDo = true
			}
		}

		if sub := reDnfDownload.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.DownloadBytes = b
				m.HasDownload = true
			}
		}
		if sub := reDnfInst.FindStringSubmatch(line); len(sub) == 3 && !m.HasNetDelta {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.NetDeltaBytes = b
				m.HasNetDelta = true
			}
		}
		if sub := reDnfFreed.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.NetDeltaBytes = -b
				m.HasNetDelta = true
			}
		}

		if sub := reZypDownload.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.DownloadBytes = b
				m.HasDownload = true
			}
		}
		if sub := reZypUsed.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.NetDeltaBytes = b
				m.HasNetDelta = true
			}
		}
		if sub := reZypFreed.FindStringSubmatch(line); len(sub) == 3 {
			if b, ok := parseByteUnit(sub[1], sub[2]); ok {
				m.NetDeltaBytes = -b
				m.HasNetDelta = true
			}
		}

		if len(applied) == 0 {
			ev := runner.ParsePacmanLine(line)
			if ev.Kind == runner.EventPkgProgress && ev.PkgAction != "" && ev.PkgName != "" {
				countAction(ev.PkgAction, ev.PkgName)
			} else if sub := reDnfAction.FindStringSubmatch(line); len(sub) == 3 {
				countAction(strings.ToLower(sub[1]), sub[2])
			}
		}
	}

	if hasPacNet {
		m.NetDeltaBytes = pacNet
		m.HasNetDelta = true
	} else if hasPacRem && !hasPacInst {
		m.NetDeltaBytes = -pacRem
		m.HasNetDelta = true
	} else if hasPacInst && !m.HasNetDelta {
		m.NetDeltaBytes = pacInst
		m.HasNetDelta = true
	}

	if hasAptCounts && (m.InstalledCount+m.UpgradedCount+m.RemovedCount+m.ReinstalledCount == 0) {
		m.UpgradedCount = aptUp
		m.InstalledCount = aptInst
		m.RemovedCount = aptRem
	}

	return m
}

func buildTxSummary(status string, res runner.TxResult, plan txPlanInfo, auditPath string) txSummary {
	metrics := parseTxOutputMetrics(res.AppliedPackages, res.Lines)

	// Fall back to DryRun / planned counts when transaction succeeded without
	// line-level progress markers (for example interactive TTY passthrough or
	// backends without pacman-style step lines).
	totalParsed := metrics.InstalledCount + metrics.UpgradedCount + metrics.RemovedCount + metrics.ReinstalledCount
	if res.Success && totalParsed == 0 && !metrics.NothingToDo {
		if plan.HasDryRun && len(plan.DryRun.Items) > 0 {
			for _, it := range plan.DryRun.Items {
				switch strings.ToLower(it.Action) {
				case "install":
					metrics.InstalledCount++
				case "upgrade", "update":
					metrics.UpgradedCount++
				case "remove":
					metrics.RemovedCount++
				case "reinstall":
					metrics.ReinstalledCount++
				}
			}
		} else if len(plan.Actions) > 0 {
			for _, a := range plan.Actions {
				switch a.Op {
				case backend.OpInstall:
					metrics.InstalledCount++
				case backend.OpUpgrade:
					metrics.UpgradedCount++
				case backend.OpRemove:
					metrics.RemovedCount++
				}
			}
		} else {
			switch plan.OpName {
			case "reinstall", "reinstall-all":
				metrics.ReinstalledCount = len(plan.Planned)
			case "cleanup-orphans":
				metrics.RemovedCount = len(plan.Planned)
			case "system-upgrade":
				metrics.UpgradedCount = plan.PendingUpdateCount
			}
		}
	}

	dlBytes := metrics.DownloadBytes
	netDelta := metrics.NetDeltaBytes
	hasSize := metrics.HasDownload || metrics.HasNetDelta
	plannedOnly := false

	if !hasSize && plan.HasDryRun && (plan.DryRun.NetDownloadBytes > 0 || plan.DryRun.NetInstalledDeltaBytes != 0) {
		dlBytes = plan.DryRun.NetDownloadBytes
		netDelta = plan.DryRun.NetInstalledDeltaBytes
		hasSize = true
		plannedOnly = !res.Success
	}
	if !metrics.HasNetDelta && netDelta == 0 && len(plan.Actions) > 0 {
		var estDelta int64
		for _, a := range plan.Actions {
			if a.Pkg.InstalledSize > 0 {
				if a.Op == backend.OpRemove {
					estDelta -= a.Pkg.InstalledSize
				} else if a.Op == backend.OpInstall && !a.Pkg.Installed {
					estDelta += a.Pkg.InstalledSize
				}
			}
		}
		if estDelta != 0 {
			netDelta = estDelta
			hasSize = true
			if !res.Success {
				plannedOnly = true
			}
		}
	}

	beforeState, afterState := resolveBeforeAfterState(status, res, plan, metrics)

	var diagLines []string
	if status != "Success" && len(res.Lines) > 0 {
		startIdx := max(0, len(res.Lines)-8)
		for _, l := range res.Lines[startIdx:] {
			if strings.TrimSpace(l) != "" {
				diagLines = append(diagLines, l)
			}
		}
	}

	applied := append([]string(nil), res.AppliedPackages...)
	if len(applied) == 0 && res.Success && !metrics.NothingToDo {
		for _, a := range plan.Actions {
			applied = append(applied, a.Op.String()+":"+a.Pkg.Key.Name)
		}
		if len(applied) == 0 && (plan.OpName == "reinstall" || plan.OpName == "reinstall-all" || plan.OpName == "cleanup-orphans") {
			prefix := "reinstalling:"
			if plan.OpName == "cleanup-orphans" {
				prefix = "removing:"
			}
			for _, name := range plan.Planned {
				applied = append(applied, prefix+name)
			}
		}
	}

	return txSummary{
		Status:           status,
		ExitCode:         res.ExitCode,
		Elapsed:          res.Elapsed,
		StateBefore:      beforeState,
		StateAfter:       afterState,
		InstalledCount:   metrics.InstalledCount,
		UpgradedCount:    metrics.UpgradedCount,
		RemovedCount:     metrics.RemovedCount,
		ReinstalledCount: metrics.ReinstalledCount,
		DownloadBytes:    dlBytes,
		NetDeltaBytes:    netDelta,
		HasSize:          hasSize,
		SizePlannedOnly:  plannedOnly,
		AppliedPackages:  applied,
		ErrorSummary:     res.ErrorSummary,
		DiagLines:        diagLines,
		RetryInteractive: res.RetryInteractive,
		AuditLogPath:     auditPath,
	}
}

func resolveBeforeAfterState(status string, res runner.TxResult, plan txPlanInfo, metrics parsedTxMetrics) (string, string) {
	ok := status == "Success"
	switch plan.OpName {
	case "install":
		allNotInst := len(plan.Actions) > 0
		allInst := len(plan.Actions) > 0
		anyUpgradable := false
		for _, a := range plan.Actions {
			if a.Pkg.Installed {
				allNotInst = false
				if a.Pkg.Upgradable {
					anyUpgradable = true
				}
			} else {
				allInst = false
			}
		}
		before := "Not installed"
		if allInst {
			if anyUpgradable {
				before = "Installed (outdated)"
			} else {
				before = "Installed"
			}
		} else if !allNotInst && len(plan.Actions) > 1 {
			before = "Mixed (not installed / installed)"
		}
		if ok {
			return before, "Installed"
		}
		if len(res.AppliedPackages) > 0 {
			return before, "Partially installed"
		}
		return before, before
	case "remove", "cleanup-orphans":
		before := "Installed"
		if ok {
			if metrics.RemovedCount == 0 && metrics.NothingToDo {
				return before, "Installed"
			}
			return before, "Removed"
		}
		if len(res.AppliedPackages) > 0 {
			return before, "Partially removed"
		}
		return before, "Installed"
	case "reinstall", "reinstall-all":
		if ok {
			return "Installed", "Installed (reinstalled)"
		}
		return "Installed", "Installed"
	case "system-upgrade":
		before := "Installed"
		if plan.PendingUpdateCount > 0 {
			before = fmt.Sprintf("Installed (%d update(s) pending)", plan.PendingUpdateCount)
		}
		if ok {
			return before, "Installed (up to date)"
		}
		return before, before
	case "cleanup-cache":
		if ok {
			return "Cached packages present", "Cache cleaned"
		}
		return "Cached packages present", "Unchanged"
	default:
		if ok {
			return "Pending", "Completed"
		}
		return "Pending", status
	}
}

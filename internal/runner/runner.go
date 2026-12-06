package runner

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

// TxStats captures structured counts and byte deltas observed across a transaction.
type TxStats struct {
	InstalledCount      int
	UpgradedCount       int
	RemovedCount        int
	FailedCount         int
	DownloadBytes       int64
	HasDownloadBytes    bool
	InstalledDeltaBytes int64
	HasSizeDelta        bool
}

// TxResult captures the final outcome of a transaction execution.
type TxResult struct {
	Success          bool
	UserAborted      bool
	RetryInteractive bool
	ExitCode         int
	Elapsed          time.Duration
	Lines            []string
	ErrorLines       []string
	AppliedPackages  []string
	Stats            TxStats
	ErrorSummary     string
	CommandsExecuted []string
}

type forceStopCtxKey struct{}

// WithForceStop attaches a channel to ctx that, when closed, immediately
// escalates cancellation to SIGTERM/SIGKILL on the running child process group.
func WithForceStop(ctx context.Context, ch <-chan struct{}) context.Context {
	if ch == nil {
		return ctx
	}
	return context.WithValue(ctx, forceStopCtxKey{}, ch)
}

func forceStopFromCtx(ctx context.Context) <-chan struct{} {
	if ctx == nil {
		return nil
	}
	ch, _ := ctx.Value(forceStopCtxKey{}).(<-chan struct{})
	return ch
}

func hasSudoBin() bool {
	_, err := exec.LookPath("sudo")
	return err == nil
}

func hasDoasBin() bool {
	_, err := exec.LookPath("doas")
	return err == nil
}

// NeedsSudoPassword reports whether root elevation is needed and `sudo -n`
// cannot authenticate inside a new detached session without prompting.
func NeedsSudoPassword(specs []backend.CommandSpec) bool {
	return NeedsSudoPrompt(specs, false)
}

// NeedsSudoPrompt reports whether any command requires sudo/doas elevation
// inside a detached PTY session and no cached session password is available yet.
func NeedsSudoPrompt(specs []backend.CommandSpec, hasCachedPass bool) bool {
	if os.Geteuid() == 0 || hasCachedPass {
		return false
	}
	needsRoot := false
	for _, s := range specs {
		if s.NeedsRoot || s.NeedsSudoAuth {
			needsRoot = true
			break
		}
	}
	if !needsRoot {
		return false
	}
	if !hasSudoBin() && hasDoasBin() {
		cmd := exec.Command("doas", "-n", "true")
		setDetachedSession(cmd)
		return cmd.Run() != nil
	}
	cmd := exec.Command("sudo", "-n", "true")
	setDetachedSession(cmd)
	return cmd.Run() != nil
}

// ValidateSudoPassword verifies the user's privilege elevation password via
// `sudo -S -k -v`, or via PTY when `doas` is the available elevation binary.
func ValidateSudoPassword(ctx context.Context, password string) error {
	if !hasSudoBin() && hasDoasBin() {
		return validateDoasPassword(ctx, password)
	}
	cmd := exec.CommandContext(ctx, "sudo", "-S", "-k", "-p", "", "-v")
	cmd.Stdin = strings.NewReader(password + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sudo authentication failed: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

func validateDoasPassword(ctx context.Context, password string) error {
	master, slave, err := openPTY()
	if err != nil {
		return fmt.Errorf("doas validation failed: %w", err)
	}
	vCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(vCtx, "doas", "true")
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	attachPTY(cmd, slave)
	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return fmt.Errorf("doas authentication failed: %w", err)
	}
	_ = slave.Close()

	var fed atomic.Int32
	doneRead := make(chan struct{})
	go func() {
		defer close(doneRead)
		scanOutput(master, func(line string) {
			if isPasswordPromptLine(line) {
				if fed.Add(1) == 1 {
					_, _ = master.WriteString(password + "\n")
				} else {
					cancel()
				}
			}
		})
	}()

	waitErr := cmd.Wait()
	_ = master.Close()
	<-doneRead
	if waitErr != nil {
		return fmt.Errorf("doas authentication failed: invalid credentials")
	}
	return nil
}

func isPasswordPromptLine(line string) bool {
	lo := strings.ToLower(strings.TrimSpace(line))
	if lo == "password:" || strings.Contains(lo, "[sudo] password") {
		return true
	}
	return strings.Contains(lo, "doas (") && strings.Contains(lo, "password")
}

// IsAuthFailure reports whether captured runner output failed due to a sudo authentication failure.
func IsAuthFailure(lines []string) bool {
	for _, l := range lines {
		lo := strings.ToLower(l)
		if strings.Contains(lo, "incorrect password") ||
			strings.Contains(lo, "a password is required") ||
			strings.Contains(lo, "authentication failure") ||
			strings.Contains(lo, "timed out reading password") ||
			strings.Contains(lo, "no password was provided") ||
			isPasswordPromptLine(lo) {
			return true
		}
	}
	return false
}

func createAskpassHelper() (dir, script string, err error) {
	dir, err = os.MkdirTemp("", "pkgmgr-askpass-*")
	if err != nil {
		return "", "", err
	}
	_ = os.Chmod(dir, 0o700)
	script = filepath.Join(dir, "askpass.sh")
	// Read password strictly from environment so plaintext never touches disk.
	body := "#!/bin/sh\nexec printf '%s\\n' \"$PKGMGR_SUDO_PASS\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return dir, script, nil
}

// createSudoAuthScripts creates a private 0700 directory containing a sudo
// wrapper script (used for `yay --sudo`, `paru --sudo`, and `PACMAN_AUTH`) and,
// when sudoPass is non-empty, an environment-only SUDO_ASKPASS script.
func createSudoAuthScripts(sudoPass string) (dir, askpassPath, sudoWrapPath string, err error) {
	dir, err = os.MkdirTemp("", "pkgmgr-auth-*")
	if err != nil {
		return "", "", "", err
	}
	_ = os.Chmod(dir, 0o700)

	var wrapBody string
	if sudoPass != "" {
		askpassPath = filepath.Join(dir, "askpass.sh")
		askBody := "#!/bin/sh\nexec printf '%s\\n' \"$PKGMGR_SUDO_PASS\"\n"
		if err := os.WriteFile(askpassPath, []byte(askBody), 0o700); err != nil {
			_ = os.RemoveAll(dir)
			return "", "", "", err
		}
		if hasSudoBin() || !hasDoasBin() {
			wrapBody = "#!/bin/sh\nexec sudo -A \"$@\"\n"
		} else {
			wrapBody = "#!/bin/sh\nexec doas \"$@\"\n"
		}
	} else {
		if hasSudoBin() || !hasDoasBin() {
			wrapBody = "#!/bin/sh\nexec sudo -n \"$@\"\n"
		} else {
			wrapBody = "#!/bin/sh\nexec doas -n \"$@\"\n"
		}
	}

	sudoWrapPath = filepath.Join(dir, "sudo-wrap.sh")
	if err := os.WriteFile(sudoWrapPath, []byte(wrapBody), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", "", err
	}
	return dir, askpassPath, sudoWrapPath, nil
}

// BuildExecCmd creates an *exec.Cmd ready for interactive `tea.ExecProcess` or
// non-interactive execution.
func BuildExecCmd(ctx context.Context, spec backend.CommandSpec, nonInteractive bool) *exec.Cmd {
	return BuildExecCmdWithAuth(ctx, spec, nonInteractive, "", "")
}

// BuildExecCmdWithAuth builds an *exec.Cmd wired with optional SUDO_ASKPASS
// elevation so both direct `sudo <cmd>` and helpers (`yay`, `paru`) authenticate
// seamlessly inside newly allocated PTYs without passwordless sudoers rules.
func BuildExecCmdWithAuth(ctx context.Context, spec backend.CommandSpec, nonInteractive bool, askpassPath string, sudoPass string) *exec.Cmd {
	return buildExecCmdWithWrappers(ctx, spec, nonInteractive, askpassPath, "", sudoPass)
}

func buildExecCmdWithWrappers(ctx context.Context, spec backend.CommandSpec, nonInteractive bool, askpassPath string, sudoWrapPath string, sudoPass string) *exec.Cmd {
	var cmd *exec.Cmd
	if spec.NeedsRoot && os.Geteuid() != 0 {
		elevBin := "sudo"
		if !hasSudoBin() && hasDoasBin() {
			elevBin = "doas"
		}
		args := make([]string, 0, len(spec.Args)+3)
		if nonInteractive {
			if elevBin == "sudo" {
				if askpassPath != "" {
					args = append(args, "-A")
				} else {
					args = append(args, "-n")
				}
			} else if sudoPass == "" {
				args = append(args, "-n")
			}
		}
		args = append(args, spec.Name)
		args = append(args, spec.Args...)
		cmd = exec.CommandContext(ctx, elevBin, args...)
	} else {
		args := append([]string(nil), spec.Args...)
		if nonInteractive && spec.NeedsSudoAuth && os.Geteuid() != 0 {
			base := filepath.Base(spec.Name)
			if base == "yay" || base == "paru" {
				if askpassPath != "" {
					args = append([]string{"--sudoflags", "-A"}, args...)
				} else {
					// Fail immediately instead of blocking 5 minutes on sudo passwd_timeout.
					args = append([]string{"--sudoflags", "-n"}, args...)
				}
				if sudoWrapPath != "" {
					args = append([]string{"--sudo", sudoWrapPath}, args...)
				}
			}
		}
		cmd = exec.CommandContext(ctx, spec.Name, args...)
	}
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	if askpassPath != "" && sudoPass != "" {
		cmd.Env = append(cmd.Env, "SUDO_ASKPASS="+askpassPath, "PKGMGR_SUDO_PASS="+sudoPass)
	}
	if nonInteractive && sudoWrapPath != "" && spec.NeedsSudoAuth && os.Geteuid() != 0 {
		cmd.Env = append(cmd.Env, "PACMAN_AUTH="+sudoWrapPath)
	}
	cmd.Env = append(cmd.Env, spec.Env...)
	return cmd
}

// RunNonInteractive executes command specs sequentially inside a pseudo-TTY when
// available so package managers flush stdout lines immediately without pipe buffering.
func RunNonInteractive(
	ctx context.Context,
	specs []backend.CommandSpec,
	store *history.Store,
	targets []string,
	emit func(ProgressEvent),
) TxResult {
	return RunNonInteractiveTracked(ctx, specs, store, nil, "", "transaction", targets, nil, nil, emit)
}

// RunNonInteractiveTracked executes command specs sequentially while streaming live
// progress events and recording crash-safe start/package/finish/interrupt entries.
func RunNonInteractiveTracked(
	ctx context.Context,
	specs []backend.CommandSpec,
	store *history.Store,
	tracker *history.RunTracker,
	runID string,
	operation string,
	targets []string,
	planned []string,
	cancel context.CancelFunc,
	emit func(ProgressEvent),
) TxResult {
	return RunNonInteractiveWithAuth(ctx, specs, store, tracker, runID, operation, targets, planned, cancel, "", emit)
}

// RunNonInteractiveWithAuth executes command specs sequentially inside fresh PTYs,
// supplying session-scoped SUDO_ASKPASS credentials when sudoPass is provided.
func RunNonInteractiveWithAuth(
	ctx context.Context,
	specs []backend.CommandSpec,
	store *history.Store,
	tracker *history.RunTracker,
	runID string,
	operation string,
	targets []string,
	planned []string,
	cancel context.CancelFunc,
	sudoPass string,
	emit func(ProgressEvent),
) TxResult {
	start := time.Now()
	var res TxResult
	seenApplied := make(map[string]struct{})

	var askpassDir, askpassPath, sudoWrapPath string
	needAuth := false
	for _, s := range specs {
		if s.NeedsRoot || s.NeedsSudoAuth {
			needAuth = true
			break
		}
	}
	if needAuth && os.Geteuid() != 0 {
		if dir, ap, wrap, err := createSudoAuthScripts(sudoPass); err == nil {
			askpassDir = dir
			askpassPath = ap
			sudoWrapPath = wrap
			defer os.RemoveAll(askpassDir)
		}
	}

	cmdParts := make([]string, 0, len(specs))
	for _, s := range specs {
		cmdParts = append(cmdParts, s.CommandLine())
	}
	fullCmd := strings.Join(cmdParts, " && ")
	if tracker != nil && runID == "" && len(specs) > 0 {
		runID = tracker.BeginOperation(operation, "non_interactive", fullCmd, targets, planned, cancel)
	}

	forceCh := forceStopFromCtx(ctx)
	for i, spec := range specs {
		res.CommandsExecuted = append(res.CommandsExecuted, spec.CommandLine())
		if emit != nil {
			emit(ProgressEvent{
				Kind:    EventStepStart,
				Phase:   spec.Description,
				Current: i + 1,
				Total:   len(specs),
				Line:    "$ " + spec.CommandLine(),
			})
		}

		stepCtx, stepCancel := context.WithCancel(ctx)
		stepDone := make(chan struct{})
		var authPromptDetected atomic.Bool
		var passFeedCount atomic.Int32
		var cancelOnce sync.Once

		var reader io.ReadCloser
		var closeAfterStart io.Closer
		var masterFile *os.File

		master, slave, ptyErr := openPTY()
		if ptyErr == nil {
			masterFile = master
			reader = master
			closeAfterStart = slave
		} else {
			pr, pw := io.Pipe()
			reader = pr
			closeAfterStart = pw
		}

		cmd := buildExecCmdWithWrappers(stepCtx, spec, true, askpassPath, sudoWrapPath, sudoPass)
		if ptyErr == nil {
			attachPTY(cmd, slave)
		} else {
			pw := closeAfterStart.(*io.PipeWriter)
			cmd.Stdout = pw
			cmd.Stderr = pw
		}
		cmd.Cancel = func() error {
			cancelOnce.Do(func() {
				if masterFile != nil {
					sendPTYByte(masterFile, 0x03)
				}
				_ = interruptCmdGroup(masterFile, cmd)
				termDelay := 400 * time.Millisecond
				if authPromptDetected.Load() {
					termDelay = 80 * time.Millisecond
				}
				go escalateStop(masterFile, cmd, stepDone, forceCh, termDelay, 350*time.Millisecond, nil)
			})
			return nil
		}
		cmd.WaitDelay = 1500 * time.Millisecond

		if err := cmd.Start(); err != nil {
			close(stepDone)
			stepCancel()
			_ = closeAfterStart.Close()
			_ = reader.Close()
			res.ExitCode = -1
			res.UserAborted = errors.Is(ctx.Err(), context.Canceled)
			status := "failed"
			sig := ""
			if res.UserAborted {
				res.ExitCode = 130
				res.ErrorSummary = "Transaction interrupted by user (SIGINT)"
				status = "interrupted"
				sig = "SIGINT"
			} else {
				res.ErrorSummary = err.Error()
			}
			res.Elapsed = time.Since(start)
			FinalizeTxStats(&res, targets)
			if tracker != nil && runID != "" {
				tracker.FinishOperation(runID, status, false, res.ExitCode, res.ErrorSummary, sig, res.AppliedPackages)
			} else {
				RecordHistory(store, "non_interactive", spec.CommandLine(), targets, res)
			}
			return res
		}
		_ = closeAfterStart.Close()

		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			scanOutput(reader, func(line string) {
				res.Lines = append(res.Lines, line)
				ev := ParsePacmanLine(line)
				if ev.Kind == EventPkgProgress && ev.PkgAction != "" && ev.PkgName != "" {
					entry := ev.PkgAction + ":" + ev.PkgName
					if _, ok := seenApplied[entry]; !ok {
						seenApplied[entry] = struct{}{}
						res.AppliedPackages = append(res.AppliedPackages, entry)
					}
					if tracker != nil {
						tracker.RecordPackageChange(ev.PkgAction, ev.PkgName)
					}
				}
				if emit != nil && ev.Line != "" {
					emit(ev)
				}
				if isPasswordPromptLine(line) {
					if sudoPass != "" && masterFile != nil && passFeedCount.Add(1) == 1 {
						_, _ = masterFile.WriteString(sudoPass + "\n")
					} else if authPromptDetected.CompareAndSwap(false, true) {
						if emit != nil {
							emit(ProgressEvent{
								Kind: EventError,
								Line: "Sudo/doas password prompt detected — interrupting to prompt for credentials",
							})
						}
						stepCancel()
					}
				}
			})
		}()

		waitErr := cmd.Wait()
		close(stepDone)
		stepCancel()

		// Allow buffered PTY bytes to flush, then close reader to unblock if a grandchild held slave.
		if masterFile != nil {
			select {
			case <-readDone:
				_ = reader.Close()
			case <-time.After(200 * time.Millisecond):
				_ = reader.Close()
				<-readDone
			}
		} else {
			_ = reader.Close()
			<-readDone
		}

		if waitErr != nil {
			authPrompted := authPromptDetected.Load()
			exitCode, signaledInt := extractExitStatus(waitErr)
			res.ExitCode = exitCode
			res.UserAborted = !authPrompted && (signaledInt || errors.Is(ctx.Err(), context.Canceled))
			res.RetryInteractive = !res.UserAborted && !authPrompted && !IsAuthFailure(res.Lines) && SuggestInteractiveRetry(res.Lines)
			if authPrompted {
				res.ErrorSummary = "Administrator authentication required (sudo password needed)"
			} else if res.UserAborted {
				res.ErrorSummary = "Transaction interrupted by user (SIGINT)"
			} else {
				res.ErrorSummary = extractLastError(res.Lines, waitErr.Error())
			}
			res.Elapsed = time.Since(start)
			FinalizeTxStats(&res, targets)
			status := "failed"
			sig := ""
			if res.UserAborted {
				status = "interrupted"
				sig = "SIGINT"
			}
			if tracker != nil && runID != "" {
				tracker.FinishOperation(runID, status, false, res.ExitCode, res.ErrorSummary, sig, res.AppliedPackages)
			} else {
				RecordHistory(store, "non_interactive", spec.CommandLine(), targets, res)
			}
			return res
		}
	}

	res.Success = true
	res.Elapsed = time.Since(start)
	FinalizeTxStats(&res, targets)
	if len(specs) > 0 {
		if tracker != nil && runID != "" {
			tracker.FinishOperation(runID, "success", true, 0, "", "", res.AppliedPackages)
		} else {
			RecordHistory(store, "non_interactive", strings.Join(res.CommandsExecuted, " && "), targets, res)
		}
	}
	return res
}

func escalateStop(
	master *os.File,
	cmd *exec.Cmd,
	stepDone <-chan struct{},
	forceCh <-chan struct{},
	termDelay time.Duration,
	killDelay time.Duration,
	onEscalate func(),
) {
	if cmd == nil {
		return
	}
	if termDelay > 0 {
		timer := time.NewTimer(termDelay)
		select {
		case <-stepDone:
			timer.Stop()
			return
		case <-forceCh:
			timer.Stop()
		case <-timer.C:
		}
	}

	select {
	case <-stepDone:
		return
	default:
	}
	if onEscalate != nil {
		onEscalate()
	}
	_ = terminateCmdGroup(master, cmd)

	if killDelay > 0 {
		timer := time.NewTimer(killDelay)
		select {
		case <-stepDone:
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	select {
	case <-stepDone:
		return
	default:
	}
	_ = killCmdGroup(master, cmd)
}

func scanOutput(r io.Reader, fn func(string)) {
	scanner := bufio.NewScanner(r)
	scanner.Split(scanLinesOrCR)
	buf := make([]byte, 0, 16*1024)
	scanner.Buffer(buf, 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(ansi.Strip(scanner.Text()))
		if line != "" {
			fn(line)
		}
	}
}

func scanLinesOrCR(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if !atEOF {
		trimmed := strings.TrimRight(ansi.Strip(string(data)), " \t")
		if strings.HasSuffix(trimmed, ":") && isPasswordPromptLine(trimmed) {
			return len(data), data, nil
		}
		return 0, nil, nil
	}
	return len(data), data, nil
}

func extractLastError(lines []string, fallback string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		lower := strings.ToLower(lines[i])
		if isDiagnosticErrorLine(lower) ||
			strings.Contains(lower, "timed out reading password") ||
			strings.Contains(lower, "permission denied") ||
			strings.Contains(lower, "failed to ") ||
			strings.Contains(lower, "could not ") {
			return lines[i]
		}
	}
	if len(lines) > 0 {
		return lines[len(lines)-1]
	}
	return fallback
}

// RecordHistory appends a completed or failed transaction record to store.
func RecordHistory(store *history.Store, mode, cmd string, targets []string, res TxResult) {
	if store == nil {
		return
	}
	status := "failed"
	sig := ""
	if res.Success {
		status = "success"
	} else if res.UserAborted {
		status = "interrupted"
		sig = "SIGINT"
	}
	_ = store.AppendTx(history.TxRecord{
		Event:       "tx_done",
		Status:      status,
		Operation:   "transaction",
		Mode:        mode,
		Command:     cmd,
		Targets:     targets,
		Packages:    res.AppliedPackages,
		Success:     res.Success,
		ExitCode:    res.ExitCode,
		DurationMs:  res.Elapsed.Milliseconds(),
		Signal:      sig,
		ErrorDetail: res.ErrorSummary,
	})
}

// NotifyDesktop sends a non-blocking desktop notification when DBUS and notify-send exist.
func NotifyDesktop(caps backend.SystemCapabilities, title, body string) {
	if !caps.HasNotifySend || !caps.DBusAvailable {
		return
	}
	cmd := exec.Command("notify-send", title, body, "-i", "system-software-install")
	_ = cmd.Start()
}

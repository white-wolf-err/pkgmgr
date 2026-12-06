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
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

// TxResult captures the final outcome of a transaction execution.
type TxResult struct {
	Success          bool
	UserAborted      bool
	RetryInteractive bool
	ExitCode         int
	Elapsed          time.Duration
	Lines            []string
	AppliedPackages  []string
	ErrorSummary     string
	CommandsExecuted []string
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

// ValidateSudoPassword verifies the user's sudo password via `sudo -S -k -v`.
func ValidateSudoPassword(ctx context.Context, password string) error {
	cmd := exec.CommandContext(ctx, "sudo", "-S", "-k", "-p", "", "-v")
	cmd.Stdin = strings.NewReader(password + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sudo authentication failed: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

// IsAuthFailure reports whether captured runner output failed due to a sudo authentication failure.
func IsAuthFailure(lines []string) bool {
	for _, l := range lines {
		lo := strings.ToLower(l)
		if strings.Contains(lo, "incorrect password") ||
			strings.Contains(lo, "a password is required") ||
			strings.Contains(lo, "authentication failure") {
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

// BuildExecCmd creates an *exec.Cmd ready for interactive `tea.ExecProcess` or
// non-interactive execution.
func BuildExecCmd(ctx context.Context, spec backend.CommandSpec, nonInteractive bool) *exec.Cmd {
	return BuildExecCmdWithAuth(ctx, spec, nonInteractive, "", "")
}

// BuildExecCmdWithAuth builds an *exec.Cmd wired with optional SUDO_ASKPASS
// elevation so both direct `sudo <cmd>` and helpers (`yay`, `paru`) authenticate
// seamlessly inside newly allocated PTYs without passwordless sudoers rules.
func BuildExecCmdWithAuth(ctx context.Context, spec backend.CommandSpec, nonInteractive bool, askpassPath string, sudoPass string) *exec.Cmd {
	var cmd *exec.Cmd
	if spec.NeedsRoot && os.Geteuid() != 0 {
		elevBin := "sudo"
		if !hasSudoBin() && hasDoasBin() {
			elevBin = "doas"
		}
		args := make([]string, 0, len(spec.Args)+3)
		if nonInteractive {
			if elevBin == "sudo" && askpassPath != "" {
				args = append(args, "-A")
			} else {
				args = append(args, "-n")
			}
		}
		args = append(args, spec.Name)
		args = append(args, spec.Args...)
		cmd = exec.CommandContext(ctx, elevBin, args...)
	} else {
		args := append([]string(nil), spec.Args...)
		if nonInteractive && askpassPath != "" && spec.NeedsSudoAuth && os.Geteuid() != 0 {
			base := filepath.Base(spec.Name)
			if base == "yay" || base == "paru" {
				args = append([]string{"--sudoflags", "-A"}, args...)
			}
		}
		cmd = exec.CommandContext(ctx, spec.Name, args...)
	}
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	if askpassPath != "" && sudoPass != "" {
		cmd.Env = append(cmd.Env, "SUDO_ASKPASS="+askpassPath, "PKGMGR_SUDO_PASS="+sudoPass)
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

	var askpassDir, askpassPath string
	if sudoPass != "" {
		needAuth := false
		for _, s := range specs {
			if s.NeedsRoot || s.NeedsSudoAuth {
				needAuth = true
				break
			}
		}
		if needAuth {
			if dir, path, err := createAskpassHelper(); err == nil {
				askpassDir = dir
				askpassPath = path
				defer os.RemoveAll(askpassDir)
			}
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

		cmd := BuildExecCmdWithAuth(ctx, spec, true, askpassPath, sudoPass)
		cmd.Cancel = func() error {
			return interruptCmd(cmd)
		}
		cmd.WaitDelay = 3 * time.Second

		var reader io.ReadCloser
		var closeAfterStart io.Closer

		master, slave, ptyErr := openPTY()
		if ptyErr == nil {
			attachPTY(cmd, slave)
			reader = master
			closeAfterStart = slave
		} else {
			pr, pw := io.Pipe()
			cmd.Stdout = pw
			cmd.Stderr = pw
			reader = pr
			closeAfterStart = pw
		}

		if err := cmd.Start(); err != nil {
			_ = closeAfterStart.Close()
			_ = reader.Close()
			res.ExitCode = -1
			res.ErrorSummary = err.Error()
			res.Elapsed = time.Since(start)
			if tracker != nil && runID != "" {
				tracker.FinishOperation(runID, "failed", false, res.ExitCode, res.ErrorSummary, "", res.AppliedPackages)
			} else {
				RecordHistory(store, "non_interactive", spec.CommandLine(), targets, res)
			}
			return res
		}
		_ = closeAfterStart.Close()

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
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
			})
		}()

		waitErr := cmd.Wait()
		// Close PTY master after child exits so Linux EIO/EOF unblocks scanner cleanly.
		wg.Wait()
		_ = reader.Close()

		if waitErr != nil {
			exitCode, signaledInt := extractExitStatus(waitErr)
			res.ExitCode = exitCode
			res.UserAborted = signaledInt || errors.Is(ctx.Err(), context.Canceled)
			res.RetryInteractive = !res.UserAborted && SuggestInteractiveRetry(res.Lines)
			if res.UserAborted {
				res.ErrorSummary = "Transaction interrupted by user (SIGINT)"
			} else {
				res.ErrorSummary = extractLastError(res.Lines, waitErr.Error())
			}
			res.Elapsed = time.Since(start)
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
	if len(specs) > 0 {
		if tracker != nil && runID != "" {
			tracker.FinishOperation(runID, "success", true, 0, "", "", res.AppliedPackages)
		} else {
			RecordHistory(store, "non_interactive", strings.Join(res.CommandsExecuted, " && "), targets, res)
		}
	}
	return res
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
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func extractLastError(lines []string, fallback string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.ToLower(lines[i]), "error:") {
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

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
	ErrorSummary     string
	CommandsExecuted []string
}

// NeedsSudoPassword reports whether root elevation is needed and `sudo -n`
// cannot authenticate without prompting.
func NeedsSudoPassword(specs []backend.CommandSpec) bool {
	if os.Geteuid() == 0 {
		return false
	}
	needsRoot := false
	for _, s := range specs {
		if s.NeedsRoot {
			needsRoot = true
			break
		}
	}
	if !needsRoot {
		return false
	}
	cmd := exec.Command("sudo", "-n", "true")
	return cmd.Run() != nil
}

// ValidateSudoPassword primes sudo's credential cache using a single non-PTY
// `sudo -S -v` check so subsequent non-interactive commands run cleanly.
func ValidateSudoPassword(ctx context.Context, password string) error {
	cmd := exec.CommandContext(ctx, "sudo", "-S", "-p", "", "-v")
	cmd.Stdin = strings.NewReader(password + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sudo authentication failed: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

// BuildExecCmd creates an *exec.Cmd ready for interactive `tea.ExecProcess` or
// non-interactive execution.
func BuildExecCmd(ctx context.Context, spec backend.CommandSpec, nonInteractive bool) *exec.Cmd {
	var cmd *exec.Cmd
	if spec.NeedsRoot && os.Geteuid() != 0 {
		args := make([]string, 0, len(spec.Args)+3)
		if nonInteractive {
			args = append(args, "-n")
		}
		args = append(args, spec.Name)
		args = append(args, spec.Args...)
		cmd = exec.CommandContext(ctx, "sudo", args...)
	} else {
		cmd = exec.CommandContext(ctx, spec.Name, spec.Args...)
	}
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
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
	start := time.Now()
	var res TxResult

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

		cmd := BuildExecCmd(ctx, spec, true)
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
			RecordHistory(store, "non_interactive", spec.CommandLine(), targets, res)
			return res
		}
		_ = closeAfterStart.Close()

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			scanOutput(reader, func(line string) {
				res.Lines = append(res.Lines, line)
				if emit != nil {
					ev := ParsePacmanLine(line)
					if ev.Line != "" {
						emit(ev)
					}
				}
			})
		}()

		waitErr := cmd.Wait()
		// Close PTY master after child exits so Linux EIO/EOF unblocks scanner cleanly.
		wg.Wait()
		_ = reader.Close()

		if waitErr != nil {
			exitCode := 1
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				exitCode = exitErr.ExitCode()
			}
			res.ExitCode = exitCode
			res.UserAborted = exitCode == 130
			res.RetryInteractive = SuggestInteractiveRetry(res.Lines)
			res.ErrorSummary = extractLastError(res.Lines, waitErr.Error())
			res.Elapsed = time.Since(start)
			RecordHistory(store, "non_interactive", spec.CommandLine(), targets, res)
			return res
		}
	}

	res.Success = true
	res.Elapsed = time.Since(start)
	if len(specs) > 0 {
		RecordHistory(store, "non_interactive", strings.Join(res.CommandsExecuted, " && "), targets, res)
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
	_ = store.AppendTx(history.TxRecord{
		Mode:        mode,
		Command:     cmd,
		Targets:     targets,
		Success:     res.Success,
		ExitCode:    res.ExitCode,
		DurationMs:  res.Elapsed.Milliseconds(),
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

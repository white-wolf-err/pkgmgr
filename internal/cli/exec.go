package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"sync"

	"github.com/charmbracelet/x/term"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/runner"
)

// ExecutionCallbacks isolates side-effecting OS command execution for unit tests.
type RunnerHooks struct {
	NeedsSudo         func(specs []backend.CommandSpec) bool
	ValidateSudo      func(ctx context.Context, pw string) error
	ReadPassword      func(prompt string) (string, error)
	RunNonInteractive func(ctx context.Context, specs []backend.CommandSpec, store *history.Store, tracker *history.RunTracker, operation string, targets []string, planned []string, sudoPass string, emit func(runner.ProgressEvent)) runner.TxResult
	RunInteractive    func(ctx context.Context, specs []backend.CommandSpec, in io.Reader, out, errW io.Writer) error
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
	}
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
	opName string,
	targets []string,
	planned []string,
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
			env.Tracker.RecordInstant("dry_run", opName, "cli+dry-run", "success", strings.Join(cmdLines, " && "), targets, planned, true, "")
		}
		return nil
	}

	hooks := env.Hooks
	if hooks.RunNonInteractive == nil {
		def := defaultRunnerHooks()
		hooks = def
	}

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
			runID = env.Tracker.BeginOperation(opName, "cli-interactive", strings.Join(lines, " && "), targets, planned, nil)
		}
		err := hooks.RunInteractive(ctx, specs, env.In, env.Out, env.Err)
		if env.Tracker != nil && runID != "" {
			status := "success"
			errDetail := ""
			exitCode := 0
			if err != nil {
				status = "failed"
				errDetail = err.Error()
				exitCode = 1
			}
			env.Tracker.FinishOperation(runID, status, err == nil, exitCode, errDetail, "", nil)
		}
		return err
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

	var outMu sync.Mutex
	res := hooks.RunNonInteractive(ctx, specs, env.History, env.Tracker, opName, targets, planned, sudoPass, func(ev runner.ProgressEvent) {
		if ev.Line == "" {
			return
		}
		outMu.Lock()
		fmt.Fprintln(env.Out, ev.Line)
		outMu.Unlock()
	})
	if res.UserAborted {
		return fmt.Errorf("operation cancelled")
	}
	if !res.Success {
		if res.ErrorSummary != "" {
			return fmt.Errorf("%s", res.ErrorSummary)
		}
		return fmt.Errorf("command exited with code %d", res.ExitCode)
	}
	return nil
}

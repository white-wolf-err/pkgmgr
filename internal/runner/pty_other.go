//go:build !linux

package runner

import (
	"errors"
	"os"
	"os/exec"
)

func openPTY() (*os.File, *os.File, error) {
	return nil, nil, errors.New("pty allocation only implemented on linux")
}

func openPTYWithSize(_, _ int) (*os.File, *os.File, error) {
	return nil, nil, errors.New("pty allocation only implemented on linux")
}

func resizePTY(_ *os.File, _, _ int) {}

func attachPTY(_ *exec.Cmd, _ *os.File) {}

func sendPTYByte(_ *os.File, _ byte) {}

func interruptCmd(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Signal(os.Interrupt)
}

func interruptCmdGroup(_ *os.File, cmd *exec.Cmd) error {
	return interruptCmd(cmd)
}

func terminateCmdGroup(_ *os.File, cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func killCmdGroup(_ *os.File, cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func setDetachedSession(_ *exec.Cmd) {}

func extractExitStatus(waitErr error) (exitCode int, interrupted bool) {
	exitCode = 1
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		exitCode = exitErr.ExitCode()
	}
	if exitCode == 130 {
		interrupted = true
	}
	return exitCode, interrupted
}

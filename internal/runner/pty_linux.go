//go:build linux

package runner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func openPTY() (master *os.File, slave *os.File, err error) {
	return openPTYWithSize(100, 32)
}

func openPTYWithSize(cols, rows int) (master *os.File, slave *os.File, err error) {
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 32
	}
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	cleanupMaster := true
	defer func() {
		if cleanupMaster {
			_ = ptmx.Close()
		}
	}()

	ptyNum, err := unix.IoctlGetInt(int(ptmx.Fd()), unix.TIOCGPTN)
	if err != nil {
		return nil, nil, err
	}
	if err := unix.IoctlSetPointerInt(int(ptmx.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		return nil, nil, err
	}

	ptsPath := fmt.Sprintf("/dev/pts/%d", ptyNum)
	pts, err := os.OpenFile(ptsPath, os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}

	_ = unix.IoctlSetWinsize(int(pts.Fd()), unix.TIOCSWINSZ, &unix.Winsize{
		Row: uint16(rows),
		Col: uint16(cols),
	})

	cleanupMaster = false
	return ptmx, pts, nil
}

func resizePTY(master *os.File, cols, rows int) {
	if master == nil || cols <= 0 || rows <= 0 {
		return
	}
	rc, err := master.SyscallConn()
	if err != nil {
		return
	}
	_ = rc.Control(func(fd uintptr) {
		_ = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{
			Row: uint16(rows),
			Col: uint16(cols),
		})
	})
}

func attachPTY(cmd *exec.Cmd, slave *os.File) {
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}
}

func sendPTYByte(master *os.File, b byte) {
	if master == nil {
		return
	}
	_, _ = master.Write([]byte{b})
}

func signalCmdGroup(master *os.File, cmd *exec.Cmd, sig syscall.Signal) error {
	ownPgid := syscall.Getpgrp()

	// Signal the PTY foreground process group first if distinct from our own pgid.
	if master != nil {
		if rc, err := master.SyscallConn(); err == nil {
			_ = rc.Control(func(fd uintptr) {
				if fgPgid, gErr := unix.IoctlGetInt(int(fd), unix.TIOCGPGRP); gErr == nil && fgPgid > 0 && fgPgid != ownPgid {
					_ = syscall.Kill(-fgPgid, sig)
				}
			})
		}
	}

	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid > 0 && pid != ownPgid {
		if err := syscall.Kill(-pid, sig); err == nil {
			return nil
		}
	}
	return cmd.Process.Signal(sig)
}

func interruptCmd(cmd *exec.Cmd) error {
	return signalCmdGroup(nil, cmd, syscall.SIGINT)
}

func interruptCmdGroup(master *os.File, cmd *exec.Cmd) error {
	return signalCmdGroup(master, cmd, syscall.SIGINT)
}

func terminateCmdGroup(master *os.File, cmd *exec.Cmd) error {
	return signalCmdGroup(master, cmd, syscall.SIGTERM)
}

func killCmdGroup(master *os.File, cmd *exec.Cmd) error {
	return signalCmdGroup(master, cmd, syscall.SIGKILL)
}

func setDetachedSession(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func extractExitStatus(waitErr error) (exitCode int, interrupted bool) {
	exitCode = 1
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		exitCode = exitErr.ExitCode()
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			sig := ws.Signal()
			exitCode = 128 + int(sig)
			if sig == syscall.SIGINT {
				interrupted = true
			}
		}
	}
	if exitCode == 130 {
		interrupted = true
	}
	return exitCode, interrupted
}

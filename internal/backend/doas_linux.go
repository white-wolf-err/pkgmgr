//go:build linux

package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

func openElevatePTY() (master *os.File, slave *os.File, err error) {
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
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
	pts, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptyNum), os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	cleanup = false
	return ptmx, pts, nil
}

// runDoasWithPTY executes `doas <name> <args...>` under a controlling PTY so
// doas can prompt on /dev/tty and receive the session password without flags.
func runDoasWithPTY(ctx context.Context, env []string, password, name string, args ...string) (stdout, stderr string, exitCode int, err error) {
	master, slave, pErr := openElevatePTY()
	if pErr != nil {
		return RunLocaleCmd(ctx, env, "doas", append([]string{"-n", name}, args...)...)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "doas", append([]string{name}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	cmd.Env = append(cmd.Env, env...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdin = slave
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if startErr := cmd.Start(); startErr != nil {
		_ = slave.Close()
		_ = master.Close()
		return "", "", -1, startErr
	}
	_ = slave.Close()

	var ptyBuf bytes.Buffer
	var fed atomic.Int32
	doneRead := make(chan struct{})
	go func() {
		defer close(doneRead)
		buf := make([]byte, 1024)
		var pending string
		for {
			n, rErr := master.Read(buf)
			if n > 0 {
				ptyBuf.Write(buf[:n])
				pending += strings.ToLower(string(buf[:n]))
				if strings.Contains(pending, "password") {
					pending = ""
					if fed.Add(1) == 1 {
						_, _ = master.WriteString(password + "\n")
					} else {
						cancel()
					}
				}
			}
			if rErr != nil {
				return
			}
		}
	}()

	waitErr := cmd.Wait()
	_ = master.Close()
	<-doneRead

	stderrStr := errBuf.String()
	if waitErr != nil {
		if strings.TrimSpace(stderrStr) == "" && strings.TrimSpace(ptyBuf.String()) != "" {
			stderrStr = ptyBuf.String()
		}
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return outBuf.String(), stderrStr, exitCode, waitErr
}

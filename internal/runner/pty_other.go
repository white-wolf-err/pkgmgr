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

func attachPTY(_ *exec.Cmd, _ *os.File) {}

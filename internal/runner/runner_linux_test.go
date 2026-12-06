//go:build linux

package runner

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/white-wolf-err/rig/internal/backend"
)

func tcflushInput(fd uintptr) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, unix.TCFLSH, uintptr(unix.TCIFLUSH))
	if errno != 0 {
		return errno
	}
	return nil
}

func init() {
	if os.Getenv("RIG_TEST_TCFLUSH_HELPER") != "1" {
		return
	}
	r := bufio.NewReader(os.Stdin)

	fmt.Print("Cache directory: /var/cache/pacman/pkg/\n")
	fmt.Print(":: Do you want to remove ALL files from cache? [y/N] \x1b[?25h")
	_ = os.Stdout.Sync()
	time.Sleep(5 * time.Millisecond)
	if err := tcflushInput(os.Stdin.Fd()); err != nil {
		fmt.Printf("tcflush error: %v\n", err)
		os.Exit(3)
	}
	a1, _ := r.ReadString('\n')

	fmt.Print("removing all files from cache...\n")
	fmt.Print("Database directory: /var/lib/pacman/\n")
	fmt.Print(":: Do you want to remove unused repositories? [Y/n] \x1b[?25h")
	_ = os.Stdout.Sync()
	time.Sleep(5 * time.Millisecond)
	if err := tcflushInput(os.Stdin.Fd()); err != nil {
		fmt.Printf("tcflush error: %v\n", err)
		os.Exit(3)
	}
	a2, _ := r.ReadString('\n')

	if strings.TrimSpace(a1) != "y" || strings.TrimSpace(a2) != "y" {
		fmt.Printf("unexpected answers: %q %q\n", a1, a2)
		os.Exit(2)
	}
	fmt.Print("PURGED_TCFLUSH\n")
	os.Exit(0)
}

func TestRunNonInteractiveAutoConfirmHandlesTCFlushOverPTY(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	specs := []backend.CommandSpec{{
		Name:               exe,
		Args:               []string{"-test.run=^$"},
		Env:                []string{"RIG_TEST_TCFLUSH_HELPER=1"},
		AutoConfirmPrompts: true,
		Description:        "Simulated pacman -Scc with tcflush(TCIFLUSH)",
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var events []ProgressEvent
	res := RunNonInteractiveWithAuth(ctx, specs, nil, nil, "", "cleanup-cache", []string{"clean-cache"}, nil, cancel, "", func(ev ProgressEvent) {
		events = append(events, ev)
	})
	joined := strings.Join(res.Lines, "\n")
	if !res.Success || res.ExitCode != 0 || !strings.Contains(joined, "PURGED_TCFLUSH") {
		t.Fatalf("expected AutoConfirmPrompts to survive tcflush(TCIFLUSH) over PTY, got res=%+v\noutput:\n%s", res, joined)
	}
	if strings.HasPrefix(joined, "y\n") {
		t.Fatalf("expected no premature echoed y before prompt output, got:\n%s", joined)
	}
	if !strings.Contains(joined, ":: Do you want to remove ALL files from cache? [y/N]") {
		t.Fatalf("expected confirmation prompt line to stream to UI output, got:\n%s", joined)
	}
	_ = events
}

//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

func openTestPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("cannot open /dev/ptmx: %v", err)
	}
	ptyNum, err := unix.IoctlGetInt(int(ptmx.Fd()), unix.TIOCGPTN)
	if err != nil {
		_ = ptmx.Close()
		t.Fatalf("TIOCGPTN: %v", err)
	}
	if err := unix.IoctlSetPointerInt(int(ptmx.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		_ = ptmx.Close()
		t.Fatalf("TIOCSPTLCK: %v", err)
	}
	pts, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptyNum), os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = ptmx.Close()
		t.Fatalf("open pts: %v", err)
	}
	_ = unix.IoctlSetWinsize(int(pts.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 30, Col: 100})
	return ptmx, pts
}

func TestMainLogsUnexpectedSIGHUPAndSIGTERM(t *testing.T) {
	if !backend.DetectSystem().HasPacman {
		t.Skip("pacman binary not present on host")
	}

	binPath := filepath.Join(t.TempDir(), "pkgmgr-test")
	build := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	for _, tc := range []struct {
		sig     syscall.Signal
		wantSig string
	}{
		{syscall.SIGHUP, "SIGHUP"},
		{syscall.SIGTERM, "SIGTERM"},
	} {
		t.Run(tc.wantSig, func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			env := append(os.Environ(),
				"XDG_CONFIG_HOME="+filepath.Join(root, "config"),
				"XDG_CACHE_HOME="+filepath.Join(root, "cache"),
				"XDG_STATE_HOME="+stateDir,
				"XDG_RUNTIME_DIR="+filepath.Join(root, "run"),
			)

			master, slave := openTestPTY(t)
			defer master.Close()

			cmd := exec.Command(binPath, "--dry-run", "--allow-root")
			cmd.Env = env
			cmd.Stdin = slave
			cmd.Stdout = slave
			cmd.Stderr = slave
			cmd.SysProcAttr = &syscall.SysProcAttr{
				Setsid:  true,
				Setctty: true,
				Ctty:    0,
			}
			if err := cmd.Start(); err != nil {
				_ = slave.Close()
				t.Fatalf("start pkgmgr: %v", err)
			}
			_ = slave.Close()

			// Drain PTY output asynchronously until TUI renders, then send unexpected termination signal.
			rendered := make(chan struct{})
			go func() {
				buf := make([]byte, 4096)
				var acc strings.Builder
				signaled := false
				for {
					n, err := master.Read(buf)
					if n > 0 && !signaled {
						acc.Write(buf[:n])
						if strings.Contains(acc.String(), "Install") {
							signaled = true
							close(rendered)
						}
					}
					if err != nil {
						return
					}
				}
			}()

			select {
			case <-rendered:
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("timed out waiting for TUI initial render")
			}

			time.Sleep(150 * time.Millisecond)
			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatalf("signal %s: %v", tc.wantSig, err)
			}
			_ = cmd.Wait()

			store, err := history.NewStore(filepath.Join(stateDir, "pkgmgr"))
			if err != nil {
				t.Fatalf("history.NewStore: %v", err)
			}
			recs, err := store.ReadRecent(20)
			if err != nil {
				t.Fatalf("ReadRecent: %v", err)
			}
			if len(recs) < 2 {
				t.Fatalf("expected session_start + terminated records after %s, got %+v", tc.wantSig, recs)
			}
			if recs[0].Event != "session_end" || recs[0].Status != "terminated" || recs[0].Signal != tc.wantSig {
				t.Fatalf("expected newest record session_end terminated %s, got %+v", tc.wantSig, recs[0])
			}
			humanBytes, err := os.ReadFile(store.HumanLogPath())
			if err != nil || !strings.Contains(string(humanBytes), tc.wantSig) {
				t.Fatalf("expected operations.log to mention %s; err=%v log=%q", tc.wantSig, err, string(humanBytes))
			}
		})
	}
}

func TestResolveSourceFlagsAndArchChecks(t *testing.T) {
	debCaps := backend.SystemCapabilities{
		OS:     backend.OSRelease{ID: "debian", PrettyName: "Debian GNU/Linux 12"},
		HasApt: true,
	}
	if _, _, err := resolveSourceFlags(debCaps, config.Default(), "/tmp/cfg.toml", "", true, false, false, false, false, false, false, false); err == nil || !strings.Contains(err.Error(), "Arch or Arch-based") {
		t.Fatalf("expected --aur rejection on Debian, got err=%v", err)
	}
	if _, _, err := resolveSourceFlags(debCaps, config.Default(), "/tmp/cfg.toml", "", false, false, true, false, false, false, false, false); err == nil || !strings.Contains(err.Error(), "snap") {
		t.Fatalf("expected --snap rejection when snap binary missing, got err=%v", err)
	}
	if src, _, err := resolveSourceFlags(debCaps, config.Default(), "/tmp/cfg.toml", "", false, false, false, false, true, false, false, false); err != nil || src != "apt" {
		t.Fatalf("expected --apt accepted on Debian, got src=%q err=%v", src, err)
	}

	omarchyNoHelper := backend.SystemCapabilities{
		OS:        backend.OSRelease{ID: "omarchy", IDLike: []string{"arch"}, PrettyName: "Omarchy"},
		HasPacman: true,
	}
	if !omarchyNoHelper.IsArchBased() {
		t.Fatalf("expected Omarchy (id_like=arch) to be recognized as Arch-based")
	}
	src, note, err := resolveSourceFlags(omarchyNoHelper, config.Default(), "/tmp/cfg.toml", "", true, false, false, false, false, false, false, false)
	if err != nil || src != "aur" || !strings.Contains(note, "no yay/paru") {
		t.Fatalf("expected --aur read-only warning on Arch without helper, got src=%q note=%q err=%v", src, note, err)
	}
	cfgOff := config.Default()
	cfgOff.General.AURHelper = config.AUROff
	if _, _, err := resolveSourceFlags(omarchyNoHelper, cfgOff, "/tmp/cfg.toml", "", true, false, false, false, false, false, false, false); err == nil || !strings.Contains(err.Error(), "disabled in config") {
		t.Fatalf("expected --aur error when aur_helper=off, got err=%v", err)
	}
}

func TestCLIHelpAndValidationExitCodes(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "pkgmgr-test")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	helpOut, err := exec.Command(bin, "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\n%s", err, string(helpOut))
	}
	helpStr := string(helpOut)
	if strings.Contains(helpStr, "--source string") || !strings.Contains(helpStr, "<source>") || !strings.Contains(helpStr, "reinstall-all") {
		t.Fatalf("unexpected --help output:\n%s", helpStr)
	}

	if out, err := exec.Command(bin, "--tab", "invalidtab").CombinedOutput(); err == nil || !strings.Contains(string(out), "install, remove, updates, repos") {
		t.Fatalf("expected --tab validation error, got err=%v out=%s", err, string(out))
	}

	for _, sh := range []string{"zsh", "bash", "fish", "nushell", "nu"} {
		out, err := exec.Command(bin, "completion", sh).CombinedOutput()
		if err != nil || len(out) == 0 {
			t.Fatalf("completion %s failed: err=%v out=%s", sh, err, string(out))
		}
	}

	compOut, err := exec.Command(bin, "__complete", "in").CombinedOutput()
	if err != nil {
		t.Fatalf("__complete in failed: %v\n%s", err, string(compOut))
	}
	if !strings.Contains(string(compOut), "install\t") || !strings.Contains(string(compOut), "info\t") {
		t.Fatalf("unexpected __complete in output:\n%s", string(compOut))
	}
}

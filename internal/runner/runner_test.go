package runner

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestBuildExecCmdWithAuthAndAskpass(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs non-root UID to verify sudo wrapper args")
	}

	dir, script, err := createAskpassHelper()
	if err != nil {
		t.Fatalf("createAskpassHelper failed: %v", err)
	}
	defer os.RemoveAll(dir)

	raw, err := os.ReadFile(script)
	if err != nil {
		t.Fatalf("read askpass script: %v", err)
	}
	if strings.Contains(string(raw), "secret-pw") {
		t.Fatalf("askpass script must never persist password text on disk: %s", string(raw))
	}

	out, err := exec.Command(script).Output()
	if err != nil {
		t.Fatalf("execute askpass script without env: %v", err)
	}
	_ = out

	cmd := BuildExecCmdWithAuth(context.Background(), backend.CommandSpec{
		Name:      "pacman",
		Args:      []string{"-S", "--needed", "ripgrep"},
		NeedsRoot: true,
	}, true, script, "secret-pw")
	if len(cmd.Args) < 3 || cmd.Args[1] != "-A" {
		t.Fatalf("expected sudo -A wrapping for root command when askpass is present, got %v", cmd.Args)
	}
	envJoined := strings.Join(cmd.Env, "\n")
	if !strings.Contains(envJoined, "SUDO_ASKPASS="+script) || !strings.Contains(envJoined, "PKGMGR_SUDO_PASS=secret-pw") {
		t.Fatalf("expected SUDO_ASKPASS and PKGMGR_SUDO_PASS in env")
	}

	yayCmd := BuildExecCmdWithAuth(context.Background(), backend.CommandSpec{
		Name:          "yay",
		Args:          []string{"-Syu", "--noconfirm"},
		NeedsSudoAuth: true,
	}, true, script, "secret-pw")
	if len(yayCmd.Args) < 4 || yayCmd.Args[1] != "--sudoflags" || yayCmd.Args[2] != "-A" {
		t.Fatalf("expected yay --sudoflags -A injection, got %v", yayCmd.Args)
	}

	if NeedsSudoPrompt([]backend.CommandSpec{{NeedsRoot: true}}, true) {
		t.Fatalf("expected cached password to suppress redundant prompt")
	}
	if !IsAuthFailure([]string{"[sudo] password for user:", "sudo: a password is required"}) {
		t.Fatalf("expected IsAuthFailure to detect sudo password failure")
	}
}

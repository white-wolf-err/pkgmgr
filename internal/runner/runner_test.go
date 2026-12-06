package runner

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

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

	// Without askpass/password, yay and paru must receive --sudoflags -n so sudo never blocks 5 minutes.
	yayNoPass := BuildExecCmdWithAuth(context.Background(), backend.CommandSpec{
		Name:          "yay",
		Args:          []string{"-Syu", "--noconfirm"},
		NeedsSudoAuth: true,
	}, true, "", "")
	if len(yayNoPass.Args) < 4 || yayNoPass.Args[1] != "--sudoflags" || yayNoPass.Args[2] != "-n" {
		t.Fatalf("expected yay --sudoflags -n injection when no askpass, got %v", yayNoPass.Args)
	}
	paruNoPass := BuildExecCmdWithAuth(context.Background(), backend.CommandSpec{
		Name:          "paru",
		Args:          []string{"-Syu", "--noconfirm"},
		NeedsSudoAuth: true,
	}, true, "", "")
	if len(paruNoPass.Args) < 4 || paruNoPass.Args[1] != "--sudoflags" || paruNoPass.Args[2] != "-n" {
		t.Fatalf("expected paru --sudoflags -n injection when no askpass, got %v", paruNoPass.Args)
	}

	if NeedsSudoPrompt([]backend.CommandSpec{{NeedsRoot: true}}, true) {
		t.Fatalf("expected cached password to suppress redundant prompt")
	}
	if !IsAuthFailure([]string{"[sudo] password for user:", "sudo: a password is required"}) {
		t.Fatalf("expected IsAuthFailure to detect sudo password failure")
	}
	if !IsAuthFailure([]string{"sudo: timed out reading password"}) {
		t.Fatalf("expected IsAuthFailure to detect sudo timeout")
	}
	if !IsAuthFailure([]string{"doas (user@host) password:"}) {
		t.Fatalf("expected IsAuthFailure to detect doas password prompt")
	}
}

func TestRunNonInteractiveFastAuthPromptAbortAndForceStop(t *testing.T) {
	// 1. Live [sudo] password prompt without newline aborts fast (<1s) with IsAuthFailure=true and UserAborted=false.
	authSpecs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "printf '[sudo] password for atomic: '; sleep 20"},
		Description: "Simulated sudo prompt",
	}}
	start := time.Now()
	authRes := RunNonInteractiveWithAuth(context.Background(), authSpecs, nil, nil, "", "install", []string{"install:foo"}, nil, nil, "", nil)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("expected fast abort on sudo password prompt, took %v", elapsed)
	}
	if authRes.Success || authRes.UserAborted || !IsAuthFailure(authRes.Lines) {
		t.Fatalf("expected auth failure (not UserAborted) on sudo prompt, got %+v", authRes)
	}

	// 2. Context cancellation + WithForceStop stops a SIGINT-ignoring child group promptly.
	forceCh := make(chan struct{})
	ctx, cancel := context.WithCancel(WithForceStop(context.Background(), forceCh))
	ignoreSpecs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "trap '' INT; printf 'CHILD_STARTED\\n'; sleep 20"},
		Description: "Ignore SIGINT",
	}}
	start2 := time.Now()
	res := RunNonInteractiveWithAuth(ctx, ignoreSpecs, nil, nil, "", "install", []string{"install:bar"}, nil, cancel, "", func(ev ProgressEvent) {
		if ev.Kind == EventLog && ev.Line == "CHILD_STARTED" {
			cancel()
			close(forceCh)
		}
	})
	if elapsed := time.Since(start2); elapsed > 2*time.Second {
		t.Fatalf("expected WithForceStop to terminate SIGINT-ignoring child promptly, took %v", elapsed)
	}
	if res.Success || !res.UserAborted {
		t.Fatalf("expected UserAborted=true after cancel+forceStop, got %+v", res)
	}
}

func TestSudoAuthWrappersAndPTYPasswordFeed(t *testing.T) {
	if os.Geteuid() != 0 {
		dir, ap, wrap, err := createSudoAuthScripts("pw-123")
		if err != nil {
			t.Fatalf("createSudoAuthScripts(pw): %v", err)
		}
		defer os.RemoveAll(dir)

		yayWithWrap := buildExecCmdWithWrappers(context.Background(), backend.CommandSpec{
			Name:          "yay",
			Args:          []string{"-Syu", "--noconfirm"},
			NeedsSudoAuth: true,
		}, true, ap, wrap, "pw-123")
		joinedArgs := strings.Join(yayWithWrap.Args, " ")
		if !strings.Contains(joinedArgs, "--sudo "+wrap) || !strings.Contains(joinedArgs, "--sudoflags -A") {
			t.Fatalf("expected --sudo wrapper and --sudoflags -A for yay, got %v", yayWithWrap.Args)
		}
		joinedEnv := strings.Join(yayWithWrap.Env, "\n")
		if !strings.Contains(joinedEnv, "PACMAN_AUTH="+wrap) || !strings.Contains(joinedEnv, "SUDO_ASKPASS="+ap) {
			t.Fatalf("expected PACMAN_AUTH and SUDO_ASKPASS in env, got:\n%s", joinedEnv)
		}

		dirNP, _, wrapNP, err := createSudoAuthScripts("")
		if err != nil {
			t.Fatalf("createSudoAuthScripts(empty): %v", err)
		}
		defer os.RemoveAll(dirNP)
		yayFailFast := buildExecCmdWithWrappers(context.Background(), backend.CommandSpec{
			Name:          "yay",
			Args:          []string{"-Syu", "--noconfirm"},
			NeedsSudoAuth: true,
		}, true, "", wrapNP, "")
		joinedNoPass := strings.Join(yayFailFast.Args, " ")
		if !strings.Contains(joinedNoPass, "--sudo "+wrapNP) || !strings.Contains(joinedNoPass, "--sudoflags -n") {
			t.Fatalf("expected fail-fast --sudo wrapper and --sudoflags -n, got %v", yayFailFast.Args)
		}
	}

	// Simulate a prompt (like doas or a non-askpass prompt) when cached sudoPass is provided:
	// RunNonInteractiveWithAuth must feed sudoPass once over PTY and succeed.
	feedSpecs := []backend.CommandSpec{{
		Name: "sh",
		Args: []string{"-c", "printf 'doas (user@host) password: '; IFS= read -r pw; if [ \"$pw\" = 'secret-pass' ]; then printf 'OK\\n'; exit 0; fi; exit 1"},
	}}
	okRes := RunNonInteractiveWithAuth(context.Background(), feedSpecs, nil, nil, "", "install", nil, nil, nil, "secret-pass", nil)
	if !okRes.Success || okRes.ExitCode != 0 {
		t.Fatalf("expected PTY password feed to succeed once, got %+v", okRes)
	}

	// A second password prompt after feeding once indicates wrong password: abort quickly rather than hanging.
	badSpecs := []backend.CommandSpec{{
		Name: "sh",
		Args: []string{"-c", "printf '[sudo] password for atomic: '; IFS= read -r _; printf '[sudo] password for atomic: '; sleep 20"},
	}}
	start := time.Now()
	badRes := RunNonInteractiveWithAuth(context.Background(), badSpecs, nil, nil, "", "install", nil, nil, nil, "wrong-pass", nil)
	if time.Since(start) > 2*time.Second {
		t.Fatalf("expected fast abort on repeated password prompt, took %v", time.Since(start))
	}
	if badRes.Success || badRes.UserAborted || !IsAuthFailure(badRes.Lines) {
		t.Fatalf("expected auth failure on repeated password prompt, got %+v", badRes)
	}
}

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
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
	if !strings.Contains(envJoined, "SUDO_ASKPASS="+script) || !strings.Contains(envJoined, "RIG_SUDO_PASS=secret-pw") {
		t.Fatalf("expected SUDO_ASKPASS and RIG_SUDO_PASS in env")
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

func TestRunNonInteractiveFeedsCommandStdinOverPTY(t *testing.T) {
	specs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "printf 'Confirm 1 [y/N]: '; IFS= read -r a; printf 'Confirm 2 [Y/n]: '; IFS= read -r b; if [ \"$a\" = 'y' ] && [ \"$b\" = 'y' ]; then printf 'PURGED\\n'; exit 0; fi; exit 1"},
		Stdin:       "y\ny\n",
		Description: "Simulated pacman -Scc confirmations",
	}}
	res := RunNonInteractiveWithAuth(context.Background(), specs, nil, nil, "", "cleanup-cache", []string{"clean-cache"}, nil, nil, "", nil)
	if !res.Success || res.ExitCode != 0 || !strings.Contains(strings.Join(res.Lines, "\n"), "PURGED") {
		t.Fatalf("expected CommandSpec.Stdin y/y to satisfy PTY prompts, got %+v", res)
	}
}

func TestOmarchyGuardBypassCommandConstruction(t *testing.T) {
	raw := []backend.CommandSpec{
		{Name: "pacman", Args: []string{"-Syu", "--noconfirm"}, NeedsRoot: true},
		{Name: "yay", Args: []string{"-Syu", "--noconfirm"}, NeedsSudoAuth: true},
		{Name: "flatpak", Args: []string{"update", "-y"}},
	}
	bypassed := backend.WithOmarchyBypass(raw)
	if !bypassed[0].BypassOmarchyGuard || !bypassed[1].BypassOmarchyGuard || bypassed[2].BypassOmarchyGuard {
		t.Fatalf("expected Omarchy bypass only on pacman/AUR specs, got %+v", bypassed)
	}
	if got := bypassed[0].CommandLine(); !strings.Contains(got, "sudo env OMARCHY_ALLOW_DIRECT_PACMAN=1 pacman -Syu") {
		t.Fatalf("unexpected CommandLine for bypassed pacman: %q", got)
	}

	dir, _, wrapPath, err := createSudoAuthScriptsOpts("secret", true, true)
	if err != nil {
		t.Fatalf("createSudoAuthScriptsOpts: %v", err)
	}
	defer os.RemoveAll(dir)
	wrapBytes, err := os.ReadFile(wrapPath)
	if err != nil {
		t.Fatalf("read sudo-wrap.sh: %v", err)
	}
	if !strings.Contains(string(wrapBytes), "env OMARCHY_ALLOW_DIRECT_PACMAN=1") {
		t.Fatalf("expected sudo-wrap.sh to forward OMARCHY_ALLOW_DIRECT_PACMAN=1 past sudo, got:\n%s", string(wrapBytes))
	}

	pacCmd := buildExecCmdWithWrappers(context.Background(), bypassed[0], true, dir+"/askpass.sh", wrapPath, "secret")
	if os.Geteuid() != 0 {
		joinedArgs := strings.Join(pacCmd.Args, " ")
		if !strings.Contains(joinedArgs, "env OMARCHY_ALLOW_DIRECT_PACMAN=1 pacman -Syu") {
			t.Fatalf("expected direct elevated command to invoke env OMARCHY_ALLOW_DIRECT_PACMAN=1, got %v", pacCmd.Args)
		}
	}
	yayCmd := buildExecCmdWithWrappers(context.Background(), bypassed[1], true, dir+"/askpass.sh", wrapPath, "secret")
	if os.Geteuid() != 0 {
		joinedArgs := strings.Join(yayCmd.Args, " ")
		if !strings.Contains(joinedArgs, "--sudo "+wrapPath) {
			t.Fatalf("expected AUR helper to pass --sudo wrapper for Omarchy bypass, got %v", yayCmd.Args)
		}
	}
}

func TestOmarchyBypassWrapperExecutionAndDoasArgs(t *testing.T) {
	// 1. Verify generated sudo-wrap.sh skips sudo flags (-A, -n, -u root, --, -v)
	// before inserting `env OMARCHY_ALLOW_DIRECT_PACMAN=1`, so `env` never rejects -A/-v.
	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "sudo.log")
	fakeSudo := filepath.Join(binDir, "sudo")
	fakeSudoBody := "#!/bin/sh\nprintf 'ARGS:' > \"" + logFile + "\"\nfor a in \"$@\"; do printf ' [%s]' \"$a\" >> \"" + logFile + "\"; done\nprintf '\\n' >> \"" + logFile + "\"\n"
	if err := os.WriteFile(fakeSudo, []byte(fakeSudoBody), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	dir, _, wrapPath, err := createSudoAuthScriptsWithElev("pw", true, true, false)
	if err != nil {
		t.Fatalf("createSudoAuthScriptsWithElev: %v", err)
	}
	defer os.RemoveAll(dir)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "yay sudoflags -A before pacman",
			args: []string{"-A", "pacman", "-Syu", "--noconfirm"},
			want: "ARGS: [-A] [-A] [env] [OMARCHY_ALLOW_DIRECT_PACMAN=1] [pacman] [-Syu] [--noconfirm]",
		},
		{
			name: "sudo -v validate only without env",
			args: []string{"-A", "-v"},
			want: "ARGS: [-A] [-A] [-v]",
		},
		{
			name: "sudo -u root with spaced arg",
			args: []string{"-n", "-u", "root", "pacman", "-S", "hello world"},
			want: "ARGS: [-A] [-n] [-u] [root] [env] [OMARCHY_ALLOW_DIRECT_PACMAN=1] [pacman] [-S] [hello world]",
		},
		{
			name: "double-dash end of flags",
			args: []string{"--", "pacman", "-Syu"},
			want: "ARGS: [-A] [--] [env] [OMARCHY_ALLOW_DIRECT_PACMAN=1] [pacman] [-Syu]",
		},
		{
			name: "PACMAN_AUTH direct command",
			args: []string{"pacman", "-U", "pkg.tar.zst"},
			want: "ARGS: [-A] [env] [OMARCHY_ALLOW_DIRECT_PACMAN=1] [pacman] [-U] [pkg.tar.zst]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if out, err := exec.Command(wrapPath, tc.args...).CombinedOutput(); err != nil {
				t.Fatalf("%s failed: %v\n%s", tc.name, err, string(out))
			}
			gotBytes, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.TrimSpace(string(gotBytes))
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	// Verify real `env` passes OMARCHY_ALLOW_DIRECT_PACMAN=1 when sudo calls env.
	realWrapDir, _, realWrap, err := createSudoAuthScriptsWithElev("", false, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(realWrapDir)
	// Point fake sudo to actually exec "$@" so real `env OMARCHY_ALLOW_DIRECT_PACMAN=1` executes.
	execSudoBody := "#!/bin/sh\nwhile [ $# -gt 0 ]; do case \"$1\" in -A|-n|-v) shift ;; *) break ;; esac; done\n[ $# -gt 0 ] || exit 0\nexec \"$@\"\n"
	if err := os.WriteFile(fakeSudo, []byte(execSudoBody), 0o755); err != nil {
		t.Fatal(err)
	}
	outEnv, err := exec.Command(realWrap, "-A", "sh", "-c", "printf '%s' \"$OMARCHY_ALLOW_DIRECT_PACMAN\"").CombinedOutput()
	if err != nil || string(outEnv) != "1" {
		t.Fatalf("expected OMARCHY_ALLOW_DIRECT_PACMAN=1 exported through wrapper, err=%v out=%q", err, string(outEnv))
	}
	if outVal, err := exec.Command(realWrap, "-A", "-v").CombinedOutput(); err != nil {
		t.Fatalf("expected sudo -A -v without command to succeed, err=%v out=%q", err, string(outVal))
	}

	// 2. Verify doas elevation never injects --sudoflags -A or SUDO_ASKPASS into yay/paru.
	if os.Geteuid() != 0 {
		doasDir, ap, doasWrap, err := createSudoAuthScriptsWithElev("pw", true, false, true)
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(doasDir)
		doasWrapRaw, err := os.ReadFile(doasWrap)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(doasWrapRaw), "doas -A") {
			t.Fatalf("doas wrapper must never pass -A, got %s", string(doasWrapRaw))
		}
		yayDoas := buildExecCmdInternal(context.Background(), backend.CommandSpec{
			Name:          "yay",
			Args:          []string{"-Syu", "--noconfirm"},
			NeedsSudoAuth: true,
		}, true, ap, doasWrap, "pw", true)
		joinedArgs := strings.Join(yayDoas.Args, " ")
		if strings.Contains(joinedArgs, "-A") || strings.Contains(joinedArgs, " -n") {
			t.Fatalf("doas+yay with password must not pass -A or -n sudoflags, got %v", yayDoas.Args)
		}
		if strings.Contains(strings.Join(yayDoas.Env, "\n"), "SUDO_ASKPASS=") {
			t.Fatalf("doas mode must not set SUDO_ASKPASS")
		}
	}

	// 3. Verify doas nopass/persist (no password prompt emitted) still delivers spec.Stdin cleanly.
	if os.Geteuid() != 0 {
		nopassSpecs := []backend.CommandSpec{{
			Name:          "sh",
			Args:          []string{"-c", "printf 'Confirm? [y/N]: '; IFS= read -r a; if [ \"$a\" = 'y' ]; then printf 'DONE_NOPASS\\n'; exit 0; fi; exit 1"},
			Stdin:         "y\n",
			NeedsSudoAuth: true,
		}}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		resNP := runNonInteractiveWithAuthElev(ctx, nopassSpecs, nil, nil, "", "cleanup", nil, nil, cancel, "cached-pw", true, nil)
		if !resNP.Success || !strings.Contains(strings.Join(resNP.Lines, "\n"), "DONE_NOPASS") {
			t.Fatalf("expected doas nopass Stdin delivery to succeed, got %+v", resNP)
		}

		// Also without a [y/N] marker (settle timer fallback).
		plainSpecs := []backend.CommandSpec{{
			Name:          "sh",
			Args:          []string{"-c", "IFS= read -r a; if [ \"$a\" = 'ok' ]; then printf 'DONE_TIMER\\n'; exit 0; fi; exit 1"},
			Stdin:         "ok\n",
			NeedsSudoAuth: true,
		}}
		resTimer := runNonInteractiveWithAuthElev(ctx, plainSpecs, nil, nil, "", "cleanup", nil, nil, cancel, "cached-pw", true, nil)
		if !resTimer.Success || !strings.Contains(strings.Join(resTimer.Lines, "\n"), "DONE_TIMER") {
			t.Fatalf("expected doas nopass settle-timer Stdin delivery to succeed, got %+v", resTimer)
		}
	}
}

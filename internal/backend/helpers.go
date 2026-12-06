package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aymanbagabas/go-udiff"
)

// BackupStore abstracts timestamped configuration snapshot persistence without
// introducing import cycles between backend and history packages.
type BackupStore interface {
	SaveBackupSnapshot(targetPath, summary string, maxBackups int) (string, string, error)
	BackupsDir() string
	ListBackups() ([]BackupEntry, error)
	LoadBackupBytes(backupID string) (BackupEntry, []byte, error)
}

// RunLocaleCmd executes name with LC_ALL=C and LANG=C enforced so external
// package manager output never varies by user locale.
func RunLocaleCmd(ctx context.Context, env []string, name string, args ...string) (stdout, stderr string, exitCode int, err error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	cmd.Env = append(cmd.Env, env...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return outBuf.String(), errBuf.String(), exitCode, err
}

// WithOmarchyBypass returns a copy of specs with OMARCHY_ALLOW_DIRECT_PACMAN=1
// enabled for Arch/AUR commands when the user explicitly opts to bypass the guard.
func WithOmarchyBypass(specs []CommandSpec) []CommandSpec {
	out := make([]CommandSpec, len(specs))
	for i, s := range specs {
		out[i] = s
		if s.Name == "pacman" || s.Name == "yay" || s.Name == "paru" {
			out[i].BypassOmarchyGuard = true
		}
	}
	return out
}

// TransactionUsesArchUpgrade reports whether actions or backend upgrades will
// invoke a pacman/AUR system upgrade (`-Syu`), which triggers Omarchy's hook.
func TransactionUsesArchUpgrade(primaryID string, actions []TxAction, sysUpgrade bool) bool {
	if !strings.EqualFold(primaryID, "pacman") {
		return false
	}
	if sysUpgrade {
		return true
	}
	for _, a := range actions {
		if a.Op == OpSystemUpgrade {
			return true
		}
		if a.Op == OpUpgrade && (strings.EqualFold(a.Pkg.Key.Backend, "pacman") || a.Pkg.Key.Backend == "") {
			return true
		}
	}
	return false
}

// ParseHumanBytes converts human-readable sizes like "86.17 MiB", "1.4 MB",
// "802 KiB", or "512k" (including NBSP separators) into byte counts.
func ParseHumanBytes(s string) int64 {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	fields := strings.Fields(s)
	if len(fields) == 1 {
		// Handle compact suffix like "512k" or "1.5M".
		raw := fields[0]
		idx := len(raw)
		for idx > 0 && ((raw[idx-1] >= 'a' && raw[idx-1] <= 'z') || (raw[idx-1] >= 'A' && raw[idx-1] <= 'Z')) {
			idx--
		}
		if idx > 0 && idx < len(raw) {
			fields = []string{raw[:idx], raw[idx:]}
		} else {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err == nil {
				return v
			}
			return 0
		}
	}
	if len(fields) < 2 {
		return 0
	}
	val, err := strconv.ParseFloat(strings.ReplaceAll(fields[0], ",", ""), 64)
	if err != nil {
		return 0
	}
	unit := strings.ToLower(strings.TrimSuffix(fields[1], "s"))
	mult := 1.0
	switch unit {
	case "b", "byte":
		mult = 1
	case "kib", "k":
		mult = 1024
	case "kb":
		mult = 1000
	case "mib", "m":
		mult = 1024 * 1024
	case "mb":
		mult = 1000 * 1000
	case "gib", "g":
		mult = 1024 * 1024 * 1024
	case "gb":
		mult = 1000 * 1000 * 1000
	}
	return int64(val * mult)
}

// ParseInstalledFileList counts regular files and collects executable binaries
// under standard bin directories from a newline-delimited path listing.
func ParseInstalledFileList(raw string) (int, []string) {
	count := 0
	var bins []string
	seen := make(map[string]struct{})
	for _, line := range strings.Split(raw, "\n") {
		p := strings.TrimSpace(line)
		if p == "" || strings.HasSuffix(p, "/") {
			continue
		}
		count++
		for _, prefix := range []string{"/usr/bin/", "/usr/local/bin/", "/bin/", "/usr/sbin/", "/sbin/"} {
			if strings.HasPrefix(p, prefix) {
				name := strings.TrimPrefix(p, prefix)
				if name != "" && !strings.Contains(name, "/") {
					if _, ok := seen[name]; !ok {
						seen[name] = struct{}{}
						bins = append(bins, name)
					}
				}
			}
		}
	}
	return count, bins
}

// ParseNameLines parses a newline-delimited list of package names into a set.
func ParseNameLines(raw string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			out[fields[0]] = struct{}{}
		}
	}
	return out
}

// BuildUnifiedDiff returns a unified diff preview for config edits.
func BuildUnifiedDiff(path, before, after string) string {
	return udiff.Unified(path+" (current)", path+" (proposed)", before, after)
}

// AtomicWriteFile writes content directly to targetPath using temp file + rename.
func AtomicWriteFile(targetPath string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(targetPath)+"-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// WriteSystemConfig writes content to targetPath, using sudo -n install when
// direct unprivileged writes hit permission denial.
func WriteSystemConfig(ctx context.Context, targetPath string, content []byte, mode os.FileMode) error {
	if os.Geteuid() == 0 {
		return AtomicWriteFile(targetPath, content, mode)
	}
	err := AtomicWriteFile(targetPath, content, mode)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	tmp, err := os.CreateTemp("", "rig-cfg-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	modeStr := fmt.Sprintf("%03o", mode.Perm())
	_, stderr, code, runErr := RunElevatedLocaleCmd(ctx, nil, "install", "-D", "-m", modeStr, tmpName, targetPath)
	if runErr != nil || code != 0 {
		return fmt.Errorf("elevated install %s failed: %s (%w)", targetPath, strings.TrimSpace(stderr), runErr)
	}
	return nil
}

// RunElevatedLocaleCmd executes name as root (directly when euid==0, or via
// sudo -A/-n / doas -n when unprivileged) with LC_ALL=C and LANG=C enforced.
func RunElevatedLocaleCmd(ctx context.Context, env []string, name string, args ...string) (stdout, stderr string, exitCode int, err error) {
	if os.Geteuid() == 0 {
		return RunLocaleCmd(ctx, env, name, args...)
	}
	if pw := sudoPasswordFromCtx(ctx); pw != "" {
		if _, err := exec.LookPath("sudo"); err == nil {
			if askDir, askScript, aErr := createAskpassScript(); aErr == nil {
				defer os.RemoveAll(askDir)
				mergedEnv := append(append([]string(nil), env...), "SUDO_ASKPASS="+askScript, "RIG_SUDO_PASS="+pw)
				return RunLocaleCmd(ctx, mergedEnv, "sudo", append([]string{"-A", name}, args...)...)
			}
		}
		if _, err := exec.LookPath("doas"); err == nil {
			return runDoasWithPTY(ctx, env, pw, name, args...)
		}
	}
	if _, err := exec.LookPath("sudo"); err == nil {
		return RunLocaleCmd(ctx, env, "sudo", append([]string{"-n", name}, args...)...)
	}
	if _, err := exec.LookPath("doas"); err == nil {
		return RunLocaleCmd(ctx, env, "doas", append([]string{"-n", name}, args...)...)
	}
	return RunLocaleCmd(ctx, env, "sudo", append([]string{"-n", name}, args...)...)
}

type sudoPassCtxKey struct{}

// WithSudoPassword attaches a session-scoped sudo password to ctx for
// privileged WriteSystemConfig operations when sudo -n lacks a TTY ticket.
func WithSudoPassword(ctx context.Context, password string) context.Context {
	if password == "" {
		return ctx
	}
	return context.WithValue(ctx, sudoPassCtxKey{}, password)
}

func sudoPasswordFromCtx(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	pw, _ := ctx.Value(sudoPassCtxKey{}).(string)
	return pw
}

func createAskpassScript() (dir, script string, err error) {
	dir, err = os.MkdirTemp("", "rig-cfg-askpass-*")
	if err != nil {
		return "", "", err
	}
	_ = os.Chmod(dir, 0o700)
	script = filepath.Join(dir, "askpass.sh")
	body := "#!/bin/sh\nexec printf '%s\\n' \"$RIG_SUDO_PASS\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return dir, script, nil
}

// RunningKernelRelease returns /proc/sys/kernel/osrelease trimmed, or "".
func RunningKernelRelease() string {
	raw, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

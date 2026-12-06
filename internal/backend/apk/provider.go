package apk

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

// Options configures the Alpine APK backend.
type Options struct {
	ReposPath    string
	WorldPath    string
	HistoryStore backend.BackupStore
	Caps         backend.SystemCapabilities
	MaxBackups   int
	RunCmd       func(ctx context.Context, env []string, name string, args ...string) (string, string, int, error)
}

// Provider implements backend.PackageProvider and backend.RepoManager for Alpine Linux.
type Provider struct {
	opts Options
}

// NewProvider creates an Alpine APK backend with safe defaults.
func NewProvider(opts Options) *Provider {
	if opts.ReposPath == "" {
		opts.ReposPath = "/etc/apk/repositories"
	}
	if opts.WorldPath == "" {
		opts.WorldPath = "/etc/apk/world"
	}
	if opts.MaxBackups <= 0 {
		opts.MaxBackups = 10
	}
	if opts.RunCmd == nil {
		opts.RunCmd = backend.RunLocaleCmd
	}
	return &Provider{opts: opts}
}

func (p *Provider) ID() string          { return "apk" }
func (p *Provider) DisplayName() string { return "APK" }

func (p *Provider) Available(_ context.Context) bool {
	return p.opts.Caps.HasApk
}

// CheckLock reports active APK database lock status.
func (p *Provider) CheckLock(_ context.Context) backend.LockInfo {
	return backend.CheckAdvisoryLockFile("/lib/apk/db/lock")
}

func (p *Provider) readWorldSet() map[string]struct{} {
	raw, err := os.ReadFile(p.opts.WorldPath)
	if err != nil {
		return nil
	}
	return backend.ParseNameLines(string(raw))
}

func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, "apk", "list", "--available")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("apk list --available failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	pkgs := parseApkList(out)

	world := p.readWorldSet()
	ups, _ := p.ListUpdates(ctx)
	updSet := make(map[string]bool, len(ups))
	for _, u := range ups {
		updSet[u.Key.Name] = true
	}

	for i := range pkgs {
		if pkgs[i].Installed {
			if _, ok := world[pkgs[i].Key.Name]; ok {
				pkgs[i].Reason = backend.ReasonExplicit
			} else {
				pkgs[i].Reason = backend.ReasonDependency
			}
			if updSet[pkgs[i].Key.Name] {
				pkgs[i].Upgradable = true
			}
		}
	}
	return pkgs, nil
}

func (p *Provider) ListInstalled(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, "apk", "list", "--installed")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("apk list --installed failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	pkgs := parseApkList(out)
	world := p.readWorldSet()
	prot, _ := p.ProtectedPackages(ctx)

	for i := range pkgs {
		pkgs[i].Installed = true
		if _, ok := world[pkgs[i].Key.Name]; ok {
			pkgs[i].Reason = backend.ReasonExplicit
		} else {
			pkgs[i].Reason = backend.ReasonDependency
		}
		if rsn, isProt := prot[pkgs[i].Key.Name]; isProt {
			pkgs[i].Protected = true
			pkgs[i].ProtectReason = rsn
		}
	}
	return pkgs, nil
}

func (p *Provider) ListUpdates(ctx context.Context) ([]backend.UpdateItem, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, _, code, _ := p.opts.RunCmd(ctx, nil, "apk", "version", "-l", "<")
	if code != 0 && strings.TrimSpace(out) == "" {
		return nil, nil
	}
	return parseApkVersionUpdates(out), nil
}

func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	base := backend.Package{Key: key}
	out, _, code, _ := p.opts.RunCmd(ctx, nil, "apk", "info", "-a", key.Name)
	if strings.TrimSpace(out) == "" || (code != 0 && code != 1) {
		return base, fmt.Errorf("no apk info found for %s", key.Name)
	}
	pkg := parseApkInfo(out, base)
	if !pkg.DetailLoaded {
		return base, fmt.Errorf("no apk info found for %s", key.Name)
	}
	if pkg.Architecture == "" || pkg.Version == "" || len(pkg.Licenses) == 0 {
		if lOut, _, lCode, _ := p.opts.RunCmd(ctx, nil, "apk", "list", key.Name); lCode == 0 && strings.TrimSpace(lOut) != "" {
			for _, lp := range parseApkList(lOut) {
				if lp.Key.Name != key.Name {
					continue
				}
				if pkg.Architecture == "" {
					pkg.Architecture = lp.Architecture
				}
				if pkg.Version == "" {
					pkg.Version = lp.Version
				}
				if len(pkg.Licenses) == 0 {
					pkg.Licenses = lp.Licenses
				}
				if pkg.PackageBase == "" {
					pkg.PackageBase = lp.PackageBase
				}
				break
			}
		}
	}
	if _, _, eCode, _ := p.opts.RunCmd(ctx, nil, "apk", "info", "-e", key.Name); eCode == 0 {
		pkg.Installed = true
		if pkg.InstalledVersion == "" {
			pkg.InstalledVersion = pkg.Version
		}
	}
	return pkg, nil
}

func (p *Provider) DryRun(ctx context.Context, actions []backend.TxAction, _ bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	var addTargets, delTargets []string
	hasUpgrade := false
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall, backend.OpUpgrade:
			addTargets = append(addTargets, a.Pkg.Key.Name)
		case backend.OpRemove:
			delTargets = append(delTargets, a.Pkg.Key.Name)
		case backend.OpSystemUpgrade:
			hasUpgrade = true
		}
	}
	if hasUpgrade {
		out, stderr, code, _ := p.opts.RunCmd(ctx, nil, "apk", "upgrade", "--simulate")
		if code != 0 {
			res.Warnings = append(res.Warnings, strings.TrimSpace(stderr))
		} else {
			res.Items = append(res.Items, parseApkSimulate(out)...)
		}
	}
	if len(addTargets) > 0 {
		args := append([]string{"add", "--simulate"}, addTargets...)
		out, stderr, code, _ := p.opts.RunCmd(ctx, nil, "apk", args...)
		if code != 0 {
			res.BlockingErrors = append(res.BlockingErrors, strings.TrimSpace(stderr))
		} else {
			res.Items = append(res.Items, parseApkSimulate(out)...)
		}
	}
	if len(delTargets) > 0 {
		args := append([]string{"del", "--simulate"}, delTargets...)
		out, stderr, code, _ := p.opts.RunCmd(ctx, nil, "apk", args...)
		if code != 0 {
			res.BlockingErrors = append(res.BlockingErrors, strings.TrimSpace(stderr))
		} else {
			res.Items = append(res.Items, parseApkSimulate(out)...)
		}
	}
	return res, nil
}

func (p *Provider) BuildTx(actions []backend.TxAction, interactive bool, _ bool) ([]backend.CommandSpec, error) {
	var addTargets, upgTargets, delTargets []string
	hasSys := false
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall:
			addTargets = append(addTargets, a.Pkg.Key.Name)
		case backend.OpUpgrade:
			upgTargets = append(upgTargets, a.Pkg.Key.Name)
		case backend.OpRemove:
			delTargets = append(delTargets, a.Pkg.Key.Name)
		case backend.OpSystemUpgrade:
			hasSys = true
		}
	}

	needsRoot := os.Geteuid() != 0
	var cmds []backend.CommandSpec
	if len(delTargets) > 0 {
		args := []string{"del"}
		if !interactive {
			args = append(args, "--no-interactive")
		}
		args = append(args, delTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "apk",
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Remove %d APK package(s)", len(delTargets)),
			AllowCancel: true,
		})
	}
	if hasSys {
		sys, err := p.BuildSystemUpgrade(interactive)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, sys...)
	}
	if len(upgTargets) > 0 {
		args := []string{"upgrade"}
		if !interactive {
			args = append(args, "--no-interactive")
		}
		args = append(args, upgTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "apk",
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Upgrade %d APK package(s)", len(upgTargets)),
			AllowCancel: true,
		})
	}
	if len(addTargets) > 0 {
		args := []string{"add"}
		if !interactive {
			args = append(args, "--no-interactive")
		}
		args = append(args, addTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "apk",
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Install %d APK package(s)", len(addTargets)),
			AllowCancel: true,
		})
	}
	return cmds, nil
}

func (p *Provider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"upgrade", "--available"}
	if !interactive {
		args = append(args, "--no-interactive")
	}
	return []backend.CommandSpec{{
		Name:        "apk",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Full Alpine system upgrade (apk upgrade)",
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupOrphans(_ []string, _ bool) ([]backend.CommandSpec, error) {
	return nil, fmt.Errorf("alpine apk removes unused dependencies automatically on apk del")
}

func (p *Provider) BuildCleanupCache(interactive bool) ([]backend.CommandSpec, error) {
	return p.BuildCleanupCacheMode(backend.CacheCleanSmart, interactive)
}

func (p *Provider) BuildCleanupCacheMode(mode backend.CacheCleanMode, _ bool) ([]backend.CommandSpec, error) {
	sub := "clean"
	desc := "Clean Alpine APK package cache"
	if mode == backend.CacheCleanFull {
		sub = "purge"
		desc = "Purge all Alpine APK cached packages (apk cache purge)"
	}
	return []backend.CommandSpec{{
		Name:        "apk",
		Args:        []string{"cache", sub},
		NeedsRoot:   os.Geteuid() != 0,
		Description: desc,
		AllowCancel: true,
	}}, nil
}

// BuildReinstall produces an Alpine APK reinstallation command (`apk fix --reinstall`).
func (p *Provider) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"fix", "--reinstall"}
	if !interactive {
		args = append(args, "--no-interactive")
	}
	desc := "Reinstall all APK packages"
	if len(pkgs) > 0 {
		args = append(args, pkgs...)
		desc = fmt.Sprintf("Reinstall %d APK package(s)", len(pkgs))
	}
	return []backend.CommandSpec{{
		Name:        "apk",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: desc,
		AllowCancel: true,
	}}, nil
}

func (p *Provider) ProtectedPackages(context.Context) (map[string]string, error) {
	return map[string]string{
		"alpine-baselayout": "Core Alpine base system",
		"apk-tools":         "Alpine package manager",
		"busybox":           "Core shell & utilities",
		"musl":              "C standard library",
	}, nil
}

func (p *Provider) ListRepos(_ context.Context) ([]backend.RepoInfo, error) {
	raw, err := os.ReadFile(p.opts.ReposPath)
	if err != nil {
		return nil, err
	}
	lines := parseRepositories(string(raw))
	out := make([]backend.RepoInfo, 0, len(lines))
	for i, url := range lines {
		out = append(out, backend.RepoInfo{
			ID:       url,
			Backend:  "apk",
			Source:   p.opts.ReposPath,
			Detail:   url,
			Priority: i + 1,
			Enabled:  true,
		})
	}
	return out, nil
}

func (p *Provider) PreviewReorder(_ context.Context, orderedIDs []string) (backend.RepoChangeDiff, error) {
	raw, err := os.ReadFile(p.opts.ReposPath)
	if err != nil {
		return backend.RepoChangeDiff{}, err
	}
	oldOrder := parseRepositories(string(raw))
	updated, err := reorderRepositories(string(raw), orderedIDs)
	if err != nil {
		return backend.RepoChangeDiff{}, err
	}
	diff := backend.RepoChangeDiff{
		TargetPath:  p.opts.ReposPath,
		UnifiedDiff: backend.BuildUnifiedDiff(p.opts.ReposPath, string(raw), updated),
		Validated:   true,
		OldOrder:    oldOrder,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(updated),
	}
	if p.opts.HistoryStore != nil {
		diff.BackupDir = p.opts.HistoryStore.BackupsDir()
	}
	return diff, nil
}

func (p *Provider) ApplyReorder(ctx context.Context, diff backend.RepoChangeDiff) error {
	if len(diff.NewContent) == 0 {
		return fmt.Errorf("empty repository diff")
	}
	if p.opts.HistoryStore != nil {
		summary := fmt.Sprintf("Reorder apk repos: %d entries", len(diff.NewOrder))
		if _, _, err := p.opts.HistoryStore.SaveBackupSnapshot(p.opts.ReposPath, summary, p.opts.MaxBackups); err != nil {
			return fmt.Errorf("backup failed: %w", err)
		}
	}
	return backend.WriteSystemConfig(ctx, p.opts.ReposPath, diff.NewContent, 0o644)
}

func (p *Provider) ListBackups(_ context.Context) ([]backend.BackupEntry, error) {
	if p.opts.HistoryStore == nil {
		return nil, nil
	}
	return p.opts.HistoryStore.ListBackups()
}

func (p *Provider) RollbackBackup(ctx context.Context, backupID string) error {
	if p.opts.HistoryStore == nil {
		return fmt.Errorf("history store not configured")
	}
	_, content, err := p.opts.HistoryStore.LoadBackupBytes(backupID)
	if err != nil {
		return err
	}
	_, _, _ = p.opts.HistoryStore.SaveBackupSnapshot(p.opts.ReposPath, "Pre-rollback safety snapshot", p.opts.MaxBackups)
	return backend.WriteSystemConfig(ctx, p.opts.ReposPath, content, 0o644)
}

package zypper

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/white-wolf-err/rig/internal/backend"
)

// Options configures the openSUSE Zypper provider.
type Options struct {
	Caps   backend.SystemCapabilities
	RunCmd func(ctx context.Context, env []string, name string, args ...string) (string, string, int, error)
}

// Provider implements backend.PackageProvider and backend.RepoManager for Zypper.
type Provider struct {
	opts Options
	mu   sync.Mutex // Serializes zypper CLI calls to avoid libzypp /var/run/zypp.pid lock collisions.
}

// NewProvider initializes a Zypper Provider.
func NewProvider(opts Options) *Provider {
	if opts.RunCmd == nil {
		opts.RunCmd = backend.RunLocaleCmd
	}
	return &Provider{opts: opts}
}

func (p *Provider) ID() string          { return "zypper" }
func (p *Provider) DisplayName() string { return "Zypper" }

func (p *Provider) Available(_ context.Context) bool {
	return p.opts.Caps.HasZypper
}

func (p *Provider) runZypper(ctx context.Context, env []string, args ...string) (string, string, int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opts.RunCmd(ctx, env, "zypper", args...)
}

func (p *Provider) runZypperElevated(ctx context.Context, env []string, args ...string) (string, string, int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return backend.RunElevatedLocaleCmd(ctx, env, "zypper", args...)
}

func zypperErrorDetail(out, stderr string) string {
	if s := strings.TrimSpace(stderr); s != "" {
		return s
	}
	return parseZypperXMLErrors(out)
}

func (p *Provider) CheckLock(_ context.Context) backend.LockInfo {
	return backend.CheckPIDOrAdvisoryLockFile("/var/run/zypp.pid")
}

func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, true)
}

// ListAvailableFast returns repository packages without blocking on a separate
// update query, implementing backend.CatalogFastProvider.
func (p *Provider) ListAvailableFast(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, false)
}

func (p *Provider) listAvailableCore(ctx context.Context, withUpdates bool) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	repos, _ := p.ListRepos(ctx)
	prioMap := make(map[string]int, len(repos))
	for i, r := range repos {
		prioMap[r.ID] = i + 1
	}

	out, stderr, code, err := p.runZypper(ctx, nil, "--non-interactive", "--no-refresh", "--xmlout", "se", "-s", "-t", "package")
	if err != nil && code != 0 && !strings.Contains(out, "<search-result") {
		return nil, fmt.Errorf("zypper search failed: %s (%w)", zypperErrorDetail(out, stderr), err)
	}
	pkgs, parseErr := parseZypperSearch(out, prioMap)
	if parseErr != nil {
		return nil, parseErr
	}

	if withUpdates {
		ups, _ := p.ListUpdates(ctx)
		updSet := make(map[string]bool, len(ups))
		for _, u := range ups {
			updSet[u.Key.Name] = true
		}
		for i := range pkgs {
			if pkgs[i].Installed && updSet[pkgs[i].Key.Name] {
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
	if p.opts.Caps.HasRpm {
		out, stderr, code, err := p.opts.RunCmd(ctx, nil, "rpm", "-qa",
			"--qf", "%{NAME}\t%{EVR}\t%{SIZE}\t%{ARCH}\t%{SUMMARY}\n")
		if err != nil && code != 0 {
			return nil, fmt.Errorf("rpm -qa failed: %s (%w)", strings.TrimSpace(stderr), err)
		}
		prot, _ := p.ProtectedPackages(ctx)
		unneededOut, _, _, _ := p.runZypper(ctx, nil, "--non-interactive", "--no-refresh", "packages", "--unneeded")
		unneededSet := make(map[string]bool)
		for _, line := range strings.Split(unneededOut, "\n") {
			fields := strings.Split(line, "|")
			if len(fields) >= 3 {
				st := strings.TrimSpace(fields[0])
				if st == "i" || st == "i+" {
					unneededSet[strings.TrimSpace(fields[2])] = true
				}
			}
		}

		var pkgs []backend.Package
		for _, line := range strings.Split(out, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 5)
			if len(parts) < 2 {
				continue
			}
			name := strings.TrimSpace(parts[0])
			if name == "" || name == "gpg-pubkey" {
				continue
			}
			ver := strings.TrimSpace(parts[1])
			var sz int64
			var arch, summary string
			if len(parts) > 2 {
				sz, _ = strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
			}
			if len(parts) > 3 {
				arch = strings.TrimSpace(parts[3])
			}
			if len(parts) > 4 {
				summary = strings.TrimSpace(parts[4])
			}
			protReason, isProt := prot[name]
			pkgs = append(pkgs, backend.Package{
				Key:              backend.PkgKey{Backend: "zypper", Repo: "zypper", Scope: "system", Name: name},
				Version:          ver,
				InstalledVersion: ver,
				Description:      summary,
				Architecture:     arch,
				InstalledSize:    sz,
				Installed:        true,
				Orphan:           unneededSet[name],
				Protected:        isProt,
				ProtectReason:    protReason,
				Reason:           backend.ReasonExplicit,
				RepoPriority:     1,
			})
		}
		return pkgs, nil
	}

	out, _, _, _ := p.runZypper(ctx, nil, "--non-interactive", "--no-refresh", "--xmlout", "se", "-i", "-t", "package")
	return parseZypperSearch(out, nil)
}

func (p *Provider) ListUpdates(ctx context.Context) ([]backend.UpdateItem, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, stderr, code, err := p.runZypper(ctx, nil, "--non-interactive", "--no-refresh", "--xmlout", "lu")
	if !strings.Contains(out, "<update-status") {
		if err != nil && code != 0 {
			if detail := zypperErrorDetail(out, stderr); detail != "" {
				return nil, fmt.Errorf("zypper lu failed: %s (%w)", detail, err)
			}
		}
		return nil, nil
	}
	return parseZypperUpdates(out)
}

func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	base := backend.Package{Key: key}
	out, _, code, _ := p.runZypper(ctx, nil, "--non-interactive", "--no-refresh", "info", key.Name)
	if (code == 0 || code == 106) && strings.TrimSpace(out) != "" {
		base = parseZypperInfo(out, base)
	}
	if p.opts.Caps.HasRpm {
		if qOut, _, qCode, _ := p.opts.RunCmd(ctx, nil, "rpm", "-q", "--qf",
			"%{EVR}\t%{SIZE}\t%{ARCH}\t%{LICENSE}\t%{URL}\t%{PACKAGER}\t%{SUMMARY}\n", key.Name); qCode == 0 {
			parts := strings.SplitN(strings.TrimSpace(qOut), "\t", 7)
			if len(parts) >= 2 {
				base.Installed = true
				base.InstalledVersion = strings.TrimSpace(parts[0])
				if base.Version == "" {
					base.Version = base.InstalledVersion
				}
				if sz, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64); err == nil && base.InstalledSize == 0 {
					base.InstalledSize = sz
				}
				if len(parts) > 2 && base.Architecture == "" {
					base.Architecture = strings.TrimSpace(parts[2])
				}
				if len(parts) > 3 && len(base.Licenses) == 0 && strings.TrimSpace(parts[3]) != "" {
					base.Licenses = []string{strings.TrimSpace(parts[3])}
				}
				if len(parts) > 4 && base.URL == "" {
					base.URL = strings.TrimSpace(parts[4])
				}
				if len(parts) > 5 && base.Packager == "" {
					base.Packager = strings.TrimSpace(parts[5])
				}
				if len(parts) > 6 && base.Description == "" {
					base.Description = strings.TrimSpace(parts[6])
				}
				base.DetailLoaded = true
			}
		}
		if lOut, _, lCode, _ := p.opts.RunCmd(ctx, nil, "rpm", "-ql", key.Name); lCode == 0 {
			base.FileCount, base.Binaries = backend.ParseInstalledFileList(lOut)
		}
	}
	if !base.DetailLoaded {
		return base, fmt.Errorf("no Zypper metadata found for %s", key.Name)
	}
	return base, nil
}

func (p *Provider) DryRun(ctx context.Context, actions []backend.TxAction, _ bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall, backend.OpUpgrade:
			full, err := p.Inspect(ctx, a.Pkg.Key)
			if err != nil {
				full = a.Pkg
			}
			res.Items = append(res.Items, backend.DryRunItem{
				Key:       a.Pkg.Key,
				Version:   full.Version,
				SizeBytes: full.DownloadSize,
				Action:    a.Op.String(),
			})
		case backend.OpRemove:
			res.Items = append(res.Items, backend.DryRunItem{
				Key:       a.Pkg.Key,
				Version:   a.Pkg.Version,
				SizeBytes: a.Pkg.InstalledSize,
				Action:    "remove",
			})
			res.NetInstalledDeltaBytes -= a.Pkg.InstalledSize
		case backend.OpSystemUpgrade:
			ups, _ := p.ListUpdates(ctx)
			for _, u := range ups {
				res.Items = append(res.Items, backend.DryRunItem{
					Key:     u.Key,
					Version: u.CurrentVersion + " -> " + u.NewVersion,
					Action:  "upgrade",
				})
			}
		}
	}
	return res, nil
}

func (p *Provider) BuildTx(actions []backend.TxAction, interactive bool, _ bool) ([]backend.CommandSpec, error) {
	var installTargets, upgradeTargets, removeTargets []string
	removeFlags := "-Rs"
	hasSys := false
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall:
			installTargets = append(installTargets, a.Pkg.Key.Name)
		case backend.OpUpgrade:
			upgradeTargets = append(upgradeTargets, a.Pkg.Key.Name)
		case backend.OpRemove:
			removeTargets = append(removeTargets, a.Pkg.Key.Name)
			if a.RemoveFlags != "" {
				removeFlags = a.RemoveFlags
			}
		case backend.OpSystemUpgrade:
			hasSys = true
		}
	}
	needsRoot := os.Geteuid() != 0
	var cmds []backend.CommandSpec
	baseArgs := func(sub string, extra ...string) []string {
		var a []string
		if !interactive {
			a = append(a, "--non-interactive")
		}
		a = append(a, sub)
		if !interactive {
			a = append(a, "-y")
		}
		return append(a, extra...)
	}
	if len(removeTargets) > 0 {
		var extra []string
		if strings.Contains(removeFlags, "s") {
			extra = append(extra, "--clean-deps")
		}
		extra = append(extra, removeTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "zypper",
			Args:        baseArgs("remove", extra...),
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Remove %d Zypper package(s)", len(removeTargets)),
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
	if len(upgradeTargets) > 0 {
		cmds = append(cmds, backend.CommandSpec{
			Name:        "zypper",
			Args:        baseArgs("update", upgradeTargets...),
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Update %d Zypper package(s)", len(upgradeTargets)),
			AllowCancel: true,
		})
	}
	if len(installTargets) > 0 {
		cmds = append(cmds, backend.CommandSpec{
			Name:        "zypper",
			Args:        baseArgs("install", installTargets...),
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Install %d Zypper package(s)", len(installTargets)),
			AllowCancel: true,
		})
	}
	return cmds, nil
}

func (p *Provider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	sub := "up"
	if strings.Contains(strings.ToLower(p.opts.Caps.OS.ID), "tumbleweed") || strings.Contains(strings.ToLower(p.opts.Caps.OS.PrettyName), "tumbleweed") {
		sub = "dup"
	}
	var args []string
	if !interactive {
		args = append(args, "--non-interactive")
	}
	args = append(args, sub)
	if !interactive {
		args = append(args, "-y")
	}
	return []backend.CommandSpec{{
		Name:        "zypper",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Full openSUSE system upgrade (zypper " + sub + ")",
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupOrphans(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	targets := append([]string(nil), pkgs...)
	if len(targets) == 0 {
		out, _, _, _ := p.runZypper(context.Background(), nil, "--non-interactive", "--no-refresh", "packages", "--unneeded")
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Split(line, "|")
			if len(fields) >= 3 {
				st := strings.TrimSpace(fields[0])
				if st == "i" || st == "i+" {
					if name := strings.TrimSpace(fields[2]); name != "" {
						targets = append(targets, name)
					}
				}
			}
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no unneeded Zypper packages found")
	}
	var args []string
	if !interactive {
		args = append(args, "--non-interactive")
	}
	args = append(args, "remove", "--clean-deps")
	if !interactive {
		args = append(args, "-y")
	}
	args = append(args, targets...)
	return []backend.CommandSpec{{
		Name:        "zypper",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: fmt.Sprintf("Remove %d unneeded Zypper package(s)", len(targets)),
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupCache(interactive bool) ([]backend.CommandSpec, error) {
	return p.BuildCleanupCacheMode(backend.CacheCleanSmart, interactive)
}

func (p *Provider) BuildCleanupCacheMode(mode backend.CacheCleanMode, _ bool) ([]backend.CommandSpec, error) {
	args := []string{"--non-interactive", "clean"}
	desc := "Clean Zypper package cache"
	if mode == backend.CacheCleanFull {
		args = append(args, "--all")
		desc = "Purge all Zypper package & metadata caches (zypper clean --all)"
	}
	return []backend.CommandSpec{{
		Name:        "zypper",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: desc,
		AllowCancel: true,
	}}, nil
}

// BuildReinstall produces a forced Zypper reinstallation command for native packages.
func (p *Provider) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no native packages specified to reinstall")
	}
	var args []string
	if !interactive {
		args = append(args, "--non-interactive")
	}
	args = append(args, "install", "--force")
	if !interactive {
		args = append(args, "-y")
	}
	args = append(args, pkgs...)
	return []backend.CommandSpec{{
		Name:        "zypper",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: fmt.Sprintf("Reinstall %d Zypper package(s)", len(pkgs)),
		AllowCancel: true,
	}}, nil
}

func (p *Provider) ProtectedPackages(ctx context.Context) (map[string]string, error) {
	out := map[string]string{
		"zypper":  "openSUSE package manager",
		"rpm":     "RPM package manager",
		"systemd": "Init system",
		"glibc":   "Core C library",
	}
	if p.opts.Caps.HasRpm {
		if k := backend.RunningKernelRelease(); k != "" {
			kOut, _, kCode, _ := p.opts.RunCmd(ctx, nil, "rpm", "-qf", "--qf", "%{NAME}\n", filepath.Join("/usr/lib/modules", k))
			if kCode == 0 {
				for name := range backend.ParseNameLines(kOut) {
					out[name] = "Active running kernel (" + k + ")"
				}
			}
		}
	}
	return out, nil
}

func (p *Provider) ListRepos(ctx context.Context) ([]backend.RepoInfo, error) {
	out, stderr, code, err := p.runZypper(ctx, nil, "--non-interactive", "--xmlout", "lr", "-P")
	if err != nil && code != 0 && !strings.Contains(out, "<repo-list") {
		return nil, fmt.Errorf("zypper lr failed: %s (%w)", zypperErrorDetail(out, stderr), err)
	}
	return parseZypperRepos(out)
}

func (p *Provider) PreviewReorder(ctx context.Context, orderedIDs []string) (backend.RepoChangeDiff, error) {
	repos, err := p.ListRepos(ctx)
	if err != nil {
		return backend.RepoChangeDiff{}, err
	}
	oldOrder := make([]string, len(repos))
	beforeLines := make([]string, len(repos))
	for i, r := range repos {
		oldOrder[i] = r.ID
		beforeLines[i] = fmt.Sprintf("%s: %s", r.ID, r.Detail)
	}
	afterLines := make([]string, len(orderedIDs))
	for i, id := range orderedIDs {
		afterLines[i] = fmt.Sprintf("zypper mr -p %d %s", (i+1)*10, id)
	}
	return backend.RepoChangeDiff{
		TargetPath:  "/etc/zypp/repos.d",
		UnifiedDiff: backend.BuildUnifiedDiff("/etc/zypp/repos.d", strings.Join(beforeLines, "\n")+"\n", strings.Join(afterLines, "\n")+"\n"),
		Validated:   true,
		OldOrder:    oldOrder,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(strings.Join(orderedIDs, "\n")),
	}, nil
}

func (p *Provider) ApplyReorder(ctx context.Context, diff backend.RepoChangeDiff) error {
	for i, id := range diff.NewOrder {
		prio := strconv.Itoa((i + 1) * 10)
		args := []string{"--non-interactive", "mr", "-p", prio, id}
		_, stderr, code, err := p.runZypperElevated(ctx, nil, args...)
		if err != nil || code != 0 {
			return fmt.Errorf("zypper mr %s failed: %s", id, strings.TrimSpace(stderr))
		}
	}
	return nil
}

func (p *Provider) ListBackups(context.Context) ([]backend.BackupEntry, error) {
	return nil, nil
}

func (p *Provider) RollbackBackup(context.Context, string) error {
	return fmt.Errorf("zypper repo priorities are applied via zypper mr -p")
}

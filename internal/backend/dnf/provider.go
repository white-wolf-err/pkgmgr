package dnf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/white-wolf-err/rig/internal/appmeta"
	"github.com/white-wolf-err/rig/internal/backend"
)

// Options configures the Fedora/RHEL DNF provider.
type Options struct {
	ReposDir     string
	ReposDirs    []string
	OverrideDir  string
	HistoryStore backend.BackupStore
	Caps         backend.SystemCapabilities
	MaxBackups   int
	RunCmd       func(ctx context.Context, env []string, name string, args ...string) (string, string, int, error)
}

// Provider implements backend.PackageProvider and backend.RepoManager for DNF systems.
type Provider struct {
	opts Options
}

// NewProvider creates a DNF Provider with safe defaults.
func NewProvider(opts Options) *Provider {
	if opts.MaxBackups <= 0 {
		opts.MaxBackups = 10
	}
	if opts.RunCmd == nil {
		opts.RunCmd = backend.RunLocaleCmd
	}
	return &Provider{opts: opts}
}

func (p *Provider) repoDirs() []string {
	if len(p.opts.ReposDirs) > 0 {
		return p.opts.ReposDirs
	}
	if p.opts.ReposDir != "" {
		return []string{p.opts.ReposDir}
	}
	return []string{"/etc/yum.repos.d", "/etc/distro.repos.d", "/usr/share/dnf5/repos.d"}
}

func (p *Provider) writableRepoDirs() []string {
	if p.opts.ReposDir != "" {
		return []string{p.opts.ReposDir}
	}
	if len(p.opts.ReposDirs) > 0 {
		var out []string
		for _, d := range p.opts.ReposDirs {
			if !strings.HasPrefix(d, "/usr/") && !strings.HasSuffix(d, filepath.Join("dnf5", "repos.d")) {
				out = append(out, d)
			}
		}
		return out
	}
	return []string{"/etc/yum.repos.d", "/etc/distro.repos.d"}
}

func (p *Provider) overrideDir() string {
	if p.opts.OverrideDir != "" {
		return p.opts.OverrideDir
	}
	if len(p.opts.ReposDirs) == 0 && p.opts.ReposDir == "" {
		return "/etc/dnf/repos.override.d"
	}
	return ""
}

func (p *Provider) dnfBin() string {
	if p.opts.Caps.DnfBinary != "" {
		return p.opts.Caps.DnfBinary
	}
	return "dnf"
}

func (p *Provider) ID() string          { return "dnf" }
func (p *Provider) DisplayName() string { return "DNF" }

func (p *Provider) Available(_ context.Context) bool {
	return p.opts.Caps.HasDnf
}

func (p *Provider) CheckLock(_ context.Context) backend.LockInfo {
	for _, path := range []string{"/run/dnf.pid", "/var/cache/dnf/metadata_lock.pid"} {
		if info := backend.CheckPIDOrAdvisoryLockFile(path); info.Locked {
			return info
		}
	}
	if info := backend.CheckLockFile("/var/cache/libdnf5/rpm_lock"); info.Locked {
		return info
	}
	return backend.LockInfo{}
}

func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, p.dnfBin(), "-q", "repoquery", "--available",
		"--qf", "%{repoid}\t%{name}\t%{evr}\t%{downloadsize}\t%{installsize}\t%{arch}\t%{summary}\n")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("%s repoquery failed: %s (%w)", p.dnfBin(), strings.TrimSpace(stderr), err)
	}
	repos, _ := p.ListRepos(ctx)
	prioMap := make(map[string]int, len(repos))
	for i, r := range repos {
		prioMap[r.ID] = i + 1
	}
	pkgs := parseRepoquery(out, prioMap)

	inst, _ := p.ListInstalled(ctx)
	instMap := make(map[string]backend.Package, len(inst))
	for _, ip := range inst {
		instMap[ip.Key.Name] = ip
	}
	ups, _ := p.ListUpdates(ctx)
	updSet := make(map[string]bool, len(ups))
	for _, u := range ups {
		updSet[u.Key.Name] = true
	}

	for i := range pkgs {
		if ip, ok := instMap[pkgs[i].Key.Name]; ok {
			pkgs[i].Installed = true
			pkgs[i].InstalledVersion = ip.Version
			pkgs[i].Reason = ip.Reason
			pkgs[i].Protected = ip.Protected
			pkgs[i].ProtectReason = ip.ProtectReason
			if updSet[pkgs[i].Key.Name] && pkgs[i].Version != pkgs[i].InstalledVersion {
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
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, "rpm", "-qa",
		"--qf", "%{NAME}\t%{EVR}\t%{SIZE}\t%{ARCH}\t%{SUMMARY}\n")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("rpm -qa failed: %s (%w)", strings.TrimSpace(stderr), err)
	}

	userOut, _, _, _ := p.opts.RunCmd(ctx, nil, p.dnfBin(), "-q", "repoquery", "--userinstalled", "--qf", "%{name}\n")
	userSet := backend.ParseNameLines(userOut)
	orphanOut, _, _, _ := p.opts.RunCmd(ctx, nil, p.dnfBin(), "-q", "repoquery", "--unneeded", "--qf", "%{name}\n")
	orphanSet := backend.ParseNameLines(orphanOut)
	prot, _ := p.ProtectedPackages(ctx)

	return parseRpmInstalled(out, userSet, orphanSet, prot), nil
}

func (p *Provider) ListUpdates(ctx context.Context) ([]backend.UpdateItem, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, stderr, code, _ := p.opts.RunCmd(ctx, nil, p.dnfBin(), "-q", "check-update")
	// dnf check-update returns 100 when updates are available, 0 when up-to-date.
	if code == 0 {
		return nil, nil
	}
	if code != 100 && strings.TrimSpace(out) == "" {
		if strings.TrimSpace(stderr) != "" {
			return nil, fmt.Errorf("%s check-update failed: %s", p.dnfBin(), strings.TrimSpace(stderr))
		}
		return nil, nil
	}

	rpmOut, _, _, _ := p.opts.RunCmd(ctx, nil, "rpm", "-qa", "--qf", "%{NAME}\t%{EVR}\n")
	curVer := make(map[string]string)
	for _, line := range strings.Split(rpmOut, "\n") {
		if n, v, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			curVer[n] = v
		}
	}
	return parseCheckUpdate(out, curVer), nil
}

func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	base := backend.Package{Key: key}
	out, _, code, _ := p.opts.RunCmd(ctx, nil, p.dnfBin(), "-q", "info", key.Name)
	if code == 0 && strings.TrimSpace(out) != "" {
		base = parseDnfInfo(out, base)
	}
	if rOut, _, rCode, _ := p.opts.RunCmd(ctx, nil, "rpm", "-q", "--qf",
		"%{EVR}\t%{SIZE}\t%{ARCH}\t%{LICENSE}\t%{URL}\t%{PACKAGER}\t%{SUMMARY}\n", key.Name); rCode == 0 {
		parts := strings.SplitN(strings.TrimSpace(rOut), "\t", 7)
		if len(parts) >= 1 && strings.TrimSpace(parts[0]) != "" {
			base.Installed = true
			base.InstalledVersion = strings.TrimSpace(parts[0])
			if base.Version == "" {
				base.Version = base.InstalledVersion
			}
			if len(parts) > 1 && base.InstalledSize == 0 {
				if sz, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64); err == nil {
					base.InstalledSize = sz
				}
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
		if lOut, _, lCode, _ := p.opts.RunCmd(ctx, nil, "rpm", "-ql", key.Name); lCode == 0 {
			base.FileCount, base.Binaries = backend.ParseInstalledFileList(lOut)
		}
	}
	if !base.DetailLoaded {
		return base, fmt.Errorf("no DNF metadata found for %s", key.Name)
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
			res.NetDownloadBytes += full.DownloadSize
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
	hasSys := false
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall:
			installTargets = append(installTargets, a.Pkg.Key.Name)
		case backend.OpUpgrade:
			upgradeTargets = append(upgradeTargets, a.Pkg.Key.Name)
		case backend.OpRemove:
			removeTargets = append(removeTargets, a.Pkg.Key.Name)
		case backend.OpSystemUpgrade:
			hasSys = true
		}
	}
	needsRoot := os.Geteuid() != 0
	bin := p.dnfBin()
	var cmds []backend.CommandSpec

	if len(removeTargets) > 0 {
		args := []string{"remove"}
		if !interactive {
			args = append(args, "-y")
		}
		args = append(args, removeTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        bin,
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Remove %d DNF package(s)", len(removeTargets)),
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
		args := []string{"upgrade"}
		if !interactive {
			args = append(args, "-y")
		}
		args = append(args, upgradeTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        bin,
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Upgrade %d DNF package(s)", len(upgradeTargets)),
			AllowCancel: true,
		})
	}
	if len(installTargets) > 0 {
		args := []string{"install"}
		if !interactive {
			args = append(args, "-y")
		}
		args = append(args, installTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        bin,
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Install %d DNF package(s)", len(installTargets)),
			AllowCancel: true,
		})
	}
	return cmds, nil
}

func (p *Provider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"upgrade"}
	if !interactive {
		args = append(args, "-y")
	}
	return []backend.CommandSpec{{
		Name:        p.dnfBin(),
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Full DNF system upgrade",
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupOrphans(_ []string, interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"autoremove"}
	if !interactive {
		args = append(args, "-y")
	}
	return []backend.CommandSpec{{
		Name:        p.dnfBin(),
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Remove unused DNF dependencies (autoremove)",
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupCache(interactive bool) ([]backend.CommandSpec, error) {
	return p.BuildCleanupCacheMode(backend.CacheCleanSmart, interactive)
}

func (p *Provider) BuildCleanupCacheMode(mode backend.CacheCleanMode, _ bool) ([]backend.CommandSpec, error) {
	cleanArg := "packages"
	desc := "Clean DNF package cache"
	if mode == backend.CacheCleanFull {
		cleanArg = "all"
		desc = "Purge all DNF package & metadata caches (dnf clean all)"
	}
	return []backend.CommandSpec{{
		Name:        p.dnfBin(),
		Args:        []string{"clean", cleanArg},
		NeedsRoot:   os.Geteuid() != 0,
		Description: desc,
		AllowCancel: true,
	}}, nil
}

// BuildReinstall produces a DNF reinstallation command for native RPM packages.
func (p *Provider) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no native packages specified to reinstall")
	}
	args := []string{"reinstall"}
	if !interactive {
		args = append(args, "-y")
	}
	args = append(args, pkgs...)
	return []backend.CommandSpec{{
		Name:        p.dnfBin(),
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: fmt.Sprintf("Reinstall %d DNF package(s)", len(pkgs)),
		AllowCancel: true,
	}}, nil
}

func (p *Provider) ProtectedPackages(ctx context.Context) (map[string]string, error) {
	out := map[string]string{
		"dnf":     "DNF package manager",
		"dnf5":    "DNF5 package manager",
		"rpm":     "RPM package manager",
		"systemd": "Init system",
		"glibc":   "Core C library",
	}
	if k := backend.RunningKernelRelease(); k != "" {
		kOut, _, kCode, _ := p.opts.RunCmd(ctx, nil, "rpm", "-qf", "--qf", "%{NAME}\n", filepath.Join("/usr/lib/modules", k))
		if kCode == 0 {
			for name := range backend.ParseNameLines(kOut) {
				out[name] = "Active running kernel (" + k + ")"
			}
		}
	}
	return out, nil
}

func (p *Provider) ListRepos(_ context.Context) ([]backend.RepoInfo, error) {
	entries := scanDnfRepoDirs(p.repoDirs(), p.overrideDir())
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Enabled != entries[j].Enabled {
			return entries[i].Enabled
		}
		if entries[i].Priority != entries[j].Priority {
			return entries[i].Priority < entries[j].Priority
		}
		return entries[i].ID < entries[j].ID
	})
	out := make([]backend.RepoInfo, 0, len(entries))
	for i, e := range entries {
		if !e.Enabled {
			continue
		}
		out = append(out, backend.RepoInfo{
			ID:       e.ID,
			Backend:  "dnf",
			Source:   e.Path,
			Detail:   fmt.Sprintf("priority=%d · %s", e.Priority, e.Detail),
			Priority: i + 1,
			Enabled:  true,
		})
	}
	return out, nil
}

type dnfPriorityEdit struct {
	path    string
	before  string
	after   string
	changed bool
}

func (p *Provider) computePriorityEdits(orderedIDs []string) []dnfPriorityEdit {
	prioByID := make(map[string]int, len(orderedIDs))
	for i, id := range orderedIDs {
		prioByID[id] = (i + 1) * 10
	}

	// On DNF5 with an active repos.override.d directory, manage all repo priorities
	// atomically in a single 99-rig.repo override file to avoid multi-file orphan state.
	if ovDir := p.overrideDir(); ovDir != "" && p.dnfBin() == "dnf5" {
		ovPath := filepath.Join(ovDir, "99-"+appmeta.Name+".repo")
		rawBytes, _ := os.ReadFile(ovPath)
		before := string(rawBytes)
		after, changed := setRepoPrioritiesInFile(before, prioByID, orderedIDs...)
		if !changed {
			return nil
		}
		return []dnfPriorityEdit{{
			path:    ovPath,
			before:  before,
			after:   after,
			changed: true,
		}}
	}

	handled := make(map[string]bool)
	var edits []dnfPriorityEdit

	for _, dir := range p.writableRepoDirs() {
		files, _ := filepath.Glob(filepath.Join(dir, "*.repo"))
		sort.Strings(files)
		for _, f := range files {
			rawBytes, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for _, sec := range scanSingleRepoFile(f) {
				handled[sec.ID] = true
			}
			before := string(rawBytes)
			after, changed := setRepoPrioritiesInFile(before, prioByID)
			if changed {
				edits = append(edits, dnfPriorityEdit{
					path:    f,
					before:  before,
					after:   after,
					changed: true,
				})
			}
		}
	}

	var overrideIDs []string
	for _, id := range orderedIDs {
		if !handled[id] {
			overrideIDs = append(overrideIDs, id)
		}
	}
	if len(overrideIDs) > 0 {
		ovDir := p.overrideDir()
		if ovDir == "" {
			ovDir = "/etc/yum.repos.d"
		}
		ovPath := filepath.Join(ovDir, "99-"+appmeta.Name+".repo")
		rawBytes, _ := os.ReadFile(ovPath)
		before := string(rawBytes)
		after, changed := setRepoPrioritiesInFile(before, prioByID, overrideIDs...)
		if changed {
			edits = append(edits, dnfPriorityEdit{
				path:    ovPath,
				before:  before,
				after:   after,
				changed: true,
			})
		}
	}
	return edits
}

func (p *Provider) PreviewReorder(ctx context.Context, orderedIDs []string) (backend.RepoChangeDiff, error) {
	repos, err := p.ListRepos(ctx)
	if err != nil {
		return backend.RepoChangeDiff{}, err
	}
	oldOrder := make([]string, len(repos))
	for i, r := range repos {
		oldOrder[i] = r.ID
	}

	edits := p.computePriorityEdits(orderedIDs)
	diffs := make([]string, 0, len(edits))
	targetPath := "/etc/yum.repos.d"
	if len(p.repoDirs()) > 0 {
		targetPath = p.repoDirs()[0]
	}
	if len(edits) == 1 {
		targetPath = edits[0].path
	}
	for _, ed := range edits {
		diffs = append(diffs, backend.BuildUnifiedDiff(ed.path, ed.before, ed.after))
	}
	if len(diffs) == 0 {
		diffs = append(diffs, "(no priority= changes required)")
	}
	diff := backend.RepoChangeDiff{
		TargetPath:  targetPath,
		UnifiedDiff: strings.Join(diffs, "\n"),
		Validated:   true,
		OldOrder:    oldOrder,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(strings.Join(orderedIDs, "\n")),
	}
	if p.opts.HistoryStore != nil {
		diff.BackupDir = p.opts.HistoryStore.BackupsDir()
	}
	return diff, nil
}

func (p *Provider) ApplyReorder(ctx context.Context, diff backend.RepoChangeDiff) error {
	edits := p.computePriorityEdits(diff.NewOrder)
	overrideName := "99-" + appmeta.Name + ".repo"
	for _, ed := range edits {
		if p.opts.HistoryStore != nil {
			if _, err := os.Stat(ed.path); errors.Is(err, os.ErrNotExist) && filepath.Base(ed.path) == overrideName {
				baseline := []byte("# Managed by rig — safe DNF repository priority overrides\n")
				if wErr := backend.WriteSystemConfig(ctx, ed.path, baseline, 0o644); wErr != nil {
					return fmt.Errorf("baseline override init failed: %w", wErr)
				}
			}
			if _, err := os.Stat(ed.path); err == nil {
				if _, _, err := p.opts.HistoryStore.SaveBackupSnapshot(ed.path, "DNF priority reorder", p.opts.MaxBackups); err != nil {
					return fmt.Errorf("backup failed: %w", err)
				}
			}
		}
		if err := backend.WriteSystemConfig(ctx, ed.path, []byte(ed.after), 0o644); err != nil {
			return err
		}
	}
	return nil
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
	manifest, content, err := p.opts.HistoryStore.LoadBackupBytes(backupID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(manifest.TargetPath); err == nil {
		_, _, _ = p.opts.HistoryStore.SaveBackupSnapshot(manifest.TargetPath, "Pre-rollback safety snapshot", p.opts.MaxBackups)
	}
	return backend.WriteSystemConfig(ctx, manifest.TargetPath, content, 0o644)
}

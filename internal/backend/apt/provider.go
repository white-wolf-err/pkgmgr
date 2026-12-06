package apt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

// Options configures the Debian/Ubuntu APT provider.
type Options struct {
	PrefPath     string
	HistoryStore backend.BackupStore
	Caps         backend.SystemCapabilities
	MaxBackups   int
	RunCmd       func(ctx context.Context, env []string, name string, args ...string) (string, string, int, error)
}

// Provider implements backend.PackageProvider and backend.RepoManager for APT systems.
type Provider struct {
	opts Options
}

// NewProvider initializes an APT Provider with safe defaults.
func NewProvider(opts Options) *Provider {
	if opts.PrefPath == "" {
		opts.PrefPath = "/etc/apt/preferences.d/99-rig.pref"
	}
	if opts.MaxBackups <= 0 {
		opts.MaxBackups = 10
	}
	if opts.RunCmd == nil {
		opts.RunCmd = backend.RunLocaleCmd
	}
	return &Provider{opts: opts}
}

func (p *Provider) ID() string          { return "apt" }
func (p *Provider) DisplayName() string { return "APT" }

func (p *Provider) Available(_ context.Context) bool {
	return p.opts.Caps.HasApt
}

// CheckLock reports active APT / dpkg frontend lock status.
func (p *Provider) CheckLock(_ context.Context) backend.LockInfo {
	for _, path := range []string{"/var/lib/dpkg/lock-frontend", "/var/lib/apt/lists/lock"} {
		if info := backend.CheckAdvisoryLockFile(path); info.Locked {
			return info
		}
	}
	return backend.LockInfo{}
}

func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, "apt-cache", "dumpavail")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("apt-cache dumpavail failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	repos, _ := p.ListRepos(ctx)
	prioMap := map[string]int{
		"main":              1,
		"universe":          2,
		"contrib":           3,
		"restricted":        4,
		"non-free":          5,
		"non-free-firmware": 6,
		"multiverse":        7,
	}
	for i, r := range repos {
		prioMap[strings.ToLower(r.ID)] = i + 1
	}
	pkgs := parseDumpAvail(out, prioMap)

	inst, _ := p.ListInstalled(ctx)
	instByName := make(map[string]backend.Package, len(inst))
	for _, ip := range inst {
		instByName[ip.Key.Name] = ip
	}
	ups, _ := p.ListUpdates(ctx)
	updByName := make(map[string]bool, len(ups))
	for _, u := range ups {
		updByName[u.Key.Name] = true
	}

	for i := range pkgs {
		if ip, ok := instByName[pkgs[i].Key.Name]; ok {
			pkgs[i].Installed = true
			pkgs[i].InstalledVersion = ip.Version
			pkgs[i].Reason = ip.Reason
			pkgs[i].Protected = pkgs[i].Protected || ip.Protected
			if pkgs[i].ProtectReason == "" {
				pkgs[i].ProtectReason = ip.ProtectReason
			}
			if updByName[pkgs[i].Key.Name] {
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
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, "dpkg-query", "-W",
		"-f=${Package}\t${Version}\t${Installed-Size}\t${Architecture}\t${Essential}\t${Status}\t${binary:Summary}\n")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("dpkg-query failed: %s (%w)", strings.TrimSpace(stderr), err)
	}

	var manualSet, autoSet, holdSet map[string]struct{}
	if p.opts.Caps.HasAptMark {
		mOut, _, _, _ := p.opts.RunCmd(ctx, nil, "apt-mark", "showmanual")
		manualSet = backend.ParseNameLines(mOut)
		aOut, _, _, _ := p.opts.RunCmd(ctx, nil, "apt-mark", "showauto")
		autoSet = backend.ParseNameLines(aOut)
		hOut, _, _, _ := p.opts.RunCmd(ctx, nil, "apt-mark", "showhold")
		holdSet = backend.ParseNameLines(hOut)
	}

	pkgs := parseDpkgInstalled(out, manualSet, autoSet, holdSet)
	// Discover auto-installed unused dependencies via read-only simulation so UI/CLI
	// show accurate APT orphan counts and filterable orphan rows.
	autoSimOut, _, _, _ := p.opts.RunCmd(ctx, nil, "apt-get", "-s", "-q", "-o", "Debug::NoLocking=true", "autoremove")
	_, simItems := parseAptSimulate(autoSimOut)
	orphanSet := make(map[string]bool)
	for _, it := range simItems {
		if it.Action == "remove" && it.Key.Name != "" {
			orphanSet[it.Key.Name] = true
			if base, _, hasArch := strings.Cut(it.Key.Name, ":"); hasArch && base != "" {
				orphanSet[base] = true
			}
		}
	}
	prot, _ := p.ProtectedPackages(ctx)
	for i := range pkgs {
		if orphanSet[pkgs[i].Key.Name] {
			pkgs[i].Orphan = true
		}
		if rsn, ok := prot[pkgs[i].Key.Name]; ok {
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
	out, _, code, _ := p.opts.RunCmd(ctx, nil, "apt-get", "-s", "-o", "Debug::NoLocking=true", "upgrade")
	if code != 0 && strings.TrimSpace(out) == "" {
		return nil, nil
	}
	ups, _ := parseAptSimulate(out)
	return ups, nil
}

func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	base := backend.Package{Key: key}
	out, _, code, _ := p.opts.RunCmd(ctx, nil, "apt-cache", "show", key.Name)
	if code == 0 && strings.TrimSpace(out) != "" {
		if parsed := parseDumpAvail(out, nil); len(parsed) > 0 {
			base = parsed[0]
			base.DetailLoaded = true
		}
	}
	if qOut, _, qCode, _ := p.opts.RunCmd(ctx, nil, "dpkg-query", "-s", key.Name); qCode == 0 && strings.TrimSpace(qOut) != "" {
		base.Installed = true
		if parsed := parseDumpAvail(qOut, nil); len(parsed) > 0 {
			dp := parsed[0]
			base.InstalledVersion = dp.Version
			if base.Version == "" {
				base.Version = dp.Version
			}
			if base.Description == "" {
				base.Description = dp.Description
			}
			if base.Architecture == "" {
				base.Architecture = dp.Architecture
			}
			if base.InstalledSize == 0 {
				base.InstalledSize = dp.InstalledSize
			}
			if len(base.DependsOn) == 0 {
				base.DependsOn = dp.DependsOn
			}
			if dp.Protected {
				base.Protected = true
				if base.ProtectReason == "" {
					base.ProtectReason = dp.ProtectReason
				}
			}
			base.DetailLoaded = true
		}
		if lOut, _, lCode, _ := p.opts.RunCmd(ctx, nil, "dpkg-query", "-L", key.Name); lCode == 0 {
			base.FileCount, base.Binaries = backend.ParseInstalledFileList(lOut)
		}
	}
	if !base.DetailLoaded {
		return base, fmt.Errorf("no APT metadata found for %s", key.Name)
	}
	return base, nil
}

func (p *Provider) DryRun(ctx context.Context, actions []backend.TxAction, _ bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	var installTargets, removeTargets []string
	removeFlags := "-Rs"
	hasSys := false
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall, backend.OpUpgrade:
			installTargets = append(installTargets, a.Pkg.Key.Name)
		case backend.OpRemove:
			removeTargets = append(removeTargets, a.Pkg.Key.Name)
			if a.RemoveFlags != "" {
				removeFlags = a.RemoveFlags
			}
		case backend.OpSystemUpgrade:
			hasSys = true
		}
	}
	if hasSys {
		out, stderr, code, _ := p.opts.RunCmd(ctx, nil, "apt-get", "-s", "-o", "Debug::NoLocking=true", "upgrade")
		if code != 0 {
			res.Warnings = append(res.Warnings, strings.TrimSpace(stderr))
		} else {
			_, items := parseAptSimulate(out)
			res.Items = append(res.Items, items...)
		}
	}
	if len(installTargets) > 0 {
		args := append([]string{"-s", "-o", "Debug::NoLocking=true", "install"}, installTargets...)
		out, stderr, code, _ := p.opts.RunCmd(ctx, nil, "apt-get", args...)
		if code != 0 {
			res.BlockingErrors = append(res.BlockingErrors, strings.TrimSpace(stderr))
		} else {
			_, items := parseAptSimulate(out)
			res.Items = append(res.Items, items...)
		}
	}
	if len(removeTargets) > 0 {
		sub := "remove"
		if strings.Contains(removeFlags, "n") {
			sub = "purge"
		}
		args := []string{"-s", "-o", "Debug::NoLocking=true", sub}
		if strings.Contains(removeFlags, "s") {
			args = append(args, "--auto-remove")
		}
		args = append(args, removeTargets...)
		out, stderr, code, _ := p.opts.RunCmd(ctx, nil, "apt-get", args...)
		if code != 0 {
			res.BlockingErrors = append(res.BlockingErrors, strings.TrimSpace(stderr))
		} else {
			_, items := parseAptSimulate(out)
			res.Items = append(res.Items, items...)
		}
	}
	p.populateDryRunSizes(ctx, &res)
	return res, nil
}

func (p *Provider) populateDryRunSizes(ctx context.Context, res *backend.DryRunResult) {
	if len(res.Items) == 0 {
		return
	}
	var availNames, instNames []string
	availSeen := make(map[string]bool)
	instSeen := make(map[string]bool)
	for _, it := range res.Items {
		name := it.Key.Name
		if name == "" {
			continue
		}
		switch it.Action {
		case "install":
			if !availSeen[name] {
				availSeen[name] = true
				availNames = append(availNames, name)
			}
		case "upgrade":
			if !availSeen[name] {
				availSeen[name] = true
				availNames = append(availNames, name)
			}
			if !instSeen[name] {
				instSeen[name] = true
				instNames = append(instNames, name)
			}
		case "remove":
			if !instSeen[name] {
				instSeen[name] = true
				instNames = append(instNames, name)
			}
		}
	}

	availMap := make(map[string]backend.Package, len(availNames))
	if len(availNames) > 0 {
		args := append([]string{"show"}, availNames...)
		if out, _, _, _ := p.opts.RunCmd(ctx, nil, "apt-cache", args...); strings.TrimSpace(out) != "" {
			for _, pk := range parseDumpAvail(out, nil) {
				availMap[pk.Key.Name] = pk
			}
		}
	}

	instSizeMap := make(map[string]int64, len(instNames))
	if len(instNames) > 0 {
		args := append([]string{"-W", "-f=${Package}\t${Installed-Size}\n"}, instNames...)
		if out, _, _, _ := p.opts.RunCmd(ctx, nil, "dpkg-query", args...); strings.TrimSpace(out) != "" {
			for _, line := range strings.Split(out, "\n") {
				n, szStr, ok := strings.Cut(strings.TrimSpace(line), "\t")
				if !ok {
					continue
				}
				if kib, err := strconv.ParseInt(strings.TrimSpace(szStr), 10, 64); err == nil {
					instSizeMap[strings.TrimSpace(n)] = kib * 1024
				}
			}
		}
	}

	for i := range res.Items {
		it := &res.Items[i]
		baseName, _, _ := strings.Cut(it.Key.Name, ":")
		switch it.Action {
		case "install":
			if pk, ok := availMap[it.Key.Name]; ok {
				it.SizeBytes = pk.DownloadSize
				res.NetDownloadBytes += pk.DownloadSize
				res.NetInstalledDeltaBytes += pk.InstalledSize
			}
		case "upgrade":
			oldSz := instSizeMap[it.Key.Name]
			if oldSz == 0 && baseName != "" {
				oldSz = instSizeMap[baseName]
			}
			if pk, ok := availMap[it.Key.Name]; ok {
				it.SizeBytes = pk.DownloadSize
				res.NetDownloadBytes += pk.DownloadSize
				res.NetInstalledDeltaBytes += pk.InstalledSize - oldSz
			}
		case "remove":
			sz := instSizeMap[it.Key.Name]
			if sz == 0 && baseName != "" {
				sz = instSizeMap[baseName]
			}
			it.SizeBytes = sz
			res.NetInstalledDeltaBytes -= sz
		}
	}
}

func (p *Provider) BuildTx(actions []backend.TxAction, interactive bool, _ bool) ([]backend.CommandSpec, error) {
	var installTargets, removeTargets []string
	removeFlags := "-Rs"
	hasSys := false
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall, backend.OpUpgrade:
			installTargets = append(installTargets, a.Pkg.Key.Name)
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
	var env []string
	if !interactive {
		env = []string{"DEBIAN_FRONTEND=noninteractive"}
	}

	var cmds []backend.CommandSpec
	if len(removeTargets) > 0 {
		sub := "remove"
		if strings.Contains(removeFlags, "n") {
			sub = "purge"
		}
		args := []string{sub}
		if strings.Contains(removeFlags, "s") {
			args = append(args, "--auto-remove")
		}
		if !interactive {
			args = append(args, "-y")
		}
		args = append(args, removeTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "apt-get",
			Args:        args,
			NeedsRoot:   needsRoot,
			Env:         env,
			Description: fmt.Sprintf("Remove %d APT package(s)", len(removeTargets)),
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
	if len(installTargets) > 0 {
		args := []string{"install"}
		if !interactive {
			args = append(args, "-y")
		}
		args = append(args, installTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "apt-get",
			Args:        args,
			NeedsRoot:   needsRoot,
			Env:         env,
			Description: fmt.Sprintf("Install %d APT package(s)", len(installTargets)),
			AllowCancel: true,
		})
	}
	return cmds, nil
}

func (p *Provider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	needsRoot := os.Geteuid() != 0
	var env []string
	updArgs := []string{"update"}
	upgArgs := []string{"upgrade"}
	if !interactive {
		env = []string{"DEBIAN_FRONTEND=noninteractive"}
		upgArgs = append(upgArgs, "-y")
	}
	return []backend.CommandSpec{
		{
			Name:        "apt-get",
			Args:        updArgs,
			NeedsRoot:   needsRoot,
			Env:         env,
			Description: "Refresh APT package indices",
			AllowCancel: true,
		},
		{
			Name:        "apt-get",
			Args:        upgArgs,
			NeedsRoot:   needsRoot,
			Env:         env,
			Description: "Upgrade installed APT packages",
			AllowCancel: true,
		},
	}, nil
}

func (p *Provider) BuildCleanupOrphans(_ []string, interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"autoremove"}
	var env []string
	if !interactive {
		args = append(args, "-y")
		env = []string{"DEBIAN_FRONTEND=noninteractive"}
	}
	return []backend.CommandSpec{{
		Name:        "apt-get",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Env:         env,
		Description: "Remove unused APT dependencies (autoremove)",
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupCache(interactive bool) ([]backend.CommandSpec, error) {
	return p.BuildCleanupCacheMode(backend.CacheCleanSmart, interactive)
}

// BuildCleanupCacheMode removes obsolete archives (CacheCleanSmart: apt-get autoclean)
// or purges all downloaded .deb archives (CacheCleanFull: apt-get clean).
func (p *Provider) BuildCleanupCacheMode(mode backend.CacheCleanMode, interactive bool) ([]backend.CommandSpec, error) {
	if mode == backend.CacheCleanFull {
		return []backend.CommandSpec{{
			Name:        "apt-get",
			Args:        []string{"clean"},
			NeedsRoot:   os.Geteuid() != 0,
			Description: "Purge all downloaded APT package archives (apt-get clean)",
			AllowCancel: true,
		}}, nil
	}
	args := []string{"autoclean"}
	var env []string
	if !interactive {
		args = append(args, "-y")
		env = []string{"DEBIAN_FRONTEND=noninteractive"}
	}
	return []backend.CommandSpec{{
		Name:        "apt-get",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Env:         env,
		Description: "Clean obsolete APT package archives (apt-get autoclean)",
		AllowCancel: true,
	}}, nil
}

// BuildReinstall produces an apt-get install --reinstall command for native APT packages.
func (p *Provider) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no native packages specified to reinstall")
	}
	args := []string{"install", "--reinstall"}
	var env []string
	if !interactive {
		args = append(args, "-y")
		env = []string{"DEBIAN_FRONTEND=noninteractive"}
	}
	args = append(args, pkgs...)
	return []backend.CommandSpec{{
		Name:        "apt-get",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Env:         env,
		Description: fmt.Sprintf("Reinstall %d APT package(s)", len(pkgs)),
		AllowCancel: true,
	}}, nil
}

func (p *Provider) ProtectedPackages(ctx context.Context) (map[string]string, error) {
	out := map[string]string{
		"apt":  "APT package manager",
		"dpkg": "Debian package manager",
	}
	if k := backend.RunningKernelRelease(); k != "" {
		out["linux-image-"+k] = "Active running kernel (" + k + ")"
	}
	if p.opts.Caps.HasAptMark {
		hOut, _, _, _ := p.opts.RunCmd(ctx, nil, "apt-mark", "showhold")
		for name := range backend.ParseNameLines(hOut) {
			out[name] = "Held package (apt-mark)"
		}
	}
	return out, nil
}

func (p *Provider) ListRepos(ctx context.Context) ([]backend.RepoInfo, error) {
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, "apt-cache", "policy")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("apt-cache policy failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	return parseAptPolicy(out), nil
}

func (p *Provider) PreviewReorder(ctx context.Context, orderedIDs []string) (backend.RepoChangeDiff, error) {
	out, stderr, code, err := p.opts.RunCmd(ctx, nil, "apt-cache", "policy")
	if err != nil && code != 0 {
		return backend.RepoChangeDiff{}, fmt.Errorf("apt-cache policy failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	entries := parseAptPolicyEntries(out)
	oldOrder := make([]string, len(entries))
	pinByID := make(map[string]string, len(entries))
	for i, e := range entries {
		oldOrder[i] = e.Info.ID
		pinByID[e.Info.ID] = e.PinExpr
	}
	beforeRaw, _ := os.ReadFile(p.opts.PrefPath)
	after := buildAptPreferencesWithPins(orderedIDs, pinByID)
	diff := backend.RepoChangeDiff{
		TargetPath:  p.opts.PrefPath,
		UnifiedDiff: backend.BuildUnifiedDiff(p.opts.PrefPath, string(beforeRaw), after),
		Validated:   true,
		OldOrder:    oldOrder,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(after),
	}
	if p.opts.HistoryStore != nil {
		diff.BackupDir = p.opts.HistoryStore.BackupsDir()
	}
	return diff, nil
}

func (p *Provider) ApplyReorder(ctx context.Context, diff backend.RepoChangeDiff) error {
	if len(diff.NewContent) == 0 {
		return fmt.Errorf("empty APT preferences diff")
	}
	if p.opts.HistoryStore != nil {
		if _, err := os.Stat(p.opts.PrefPath); errors.Is(err, os.ErrNotExist) {
			baseline := []byte("# Managed by rig — safe APT repository pin priorities\n")
			if wErr := backend.WriteSystemConfig(ctx, p.opts.PrefPath, baseline, 0o644); wErr != nil {
				return fmt.Errorf("baseline preferences init failed: %w", wErr)
			}
		}
		summary := fmt.Sprintf("APT Pin-Priority reorder: %s", strings.Join(diff.NewOrder, " > "))
		if _, _, err := p.opts.HistoryStore.SaveBackupSnapshot(p.opts.PrefPath, summary, p.opts.MaxBackups); err != nil {
			return fmt.Errorf("backup failed: %w", err)
		}
	}
	return backend.WriteSystemConfig(ctx, p.opts.PrefPath, diff.NewContent, 0o644)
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
	_, _, _ = p.opts.HistoryStore.SaveBackupSnapshot(p.opts.PrefPath, "Pre-rollback safety snapshot", p.opts.MaxBackups)
	return backend.WriteSystemConfig(ctx, p.opts.PrefPath, content, 0o644)
}

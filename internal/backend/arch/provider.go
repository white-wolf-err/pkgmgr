package arch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/history"
)

// Options configures the Arch/Pacman backend paths and optional tools.
type Options struct {
	ConfPath       string
	CheckupdatesDB string
	HistoryStore   *history.Store
	Caps           backend.SystemCapabilities
	MaxBackups     int
}

// Provider implements backend.PackageProvider and backend.RepoManager for Arch Linux.
type Provider struct {
	opts Options
}

// NewProvider returns an ArchProvider configured with system defaults when fields are omitted.
func NewProvider(opts Options) *Provider {
	if opts.ConfPath == "" {
		opts.ConfPath = "/etc/pacman.conf"
	}
	if opts.MaxBackups <= 0 {
		opts.MaxBackups = 10
	}
	return &Provider{opts: opts}
}

func (p *Provider) ID() string          { return "pacman" }
func (p *Provider) DisplayName() string { return "Pacman" }

func (p *Provider) Available(_ context.Context) bool {
	return p.opts.Caps.HasPacman
}

func (p *Provider) runCmd(ctx context.Context, env []string, name string, args ...string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	cmd.Env = append(cmd.Env, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return stdout.String(), stderr.String(), exitCode, err
}

func (p *Provider) confArgs(args ...string) []string {
	if p.opts.ConfPath != "" && p.opts.ConfPath != "/etc/pacman.conf" {
		return append([]string{"--config", p.opts.ConfPath}, args...)
	}
	return args
}

func (p *Provider) dbPath(ctx context.Context) string {
	if p.opts.Caps.HasPacmanConf {
		out, _, code, _ := p.runCmd(ctx, nil, "pacman-conf", p.confArgs("DBPath")...)
		if code == 0 {
			if trimmed := strings.TrimSpace(out); trimmed != "" {
				return trimmed
			}
		}
	}
	return "/var/lib/pacman/"
}

// CheckLock reports active database lock status on the configured DBPath.
func (p *Provider) CheckLock(ctx context.Context) backend.LockInfo {
	return backend.CheckLockFile(filepath.Join(p.dbPath(ctx), "db.lck"))
}

// repoOrder returns configured repositories in exact priority order.
func (p *Provider) repoOrder(ctx context.Context) []string {
	if p.opts.Caps.HasPacmanConf {
		out, _, code, _ := p.runCmd(ctx, nil, "pacman-conf", p.confArgs("--repo-list")...)
		if code == 0 {
			var order []string
			for _, line := range strings.Split(out, "\n") {
				if t := strings.TrimSpace(line); t != "" {
					order = append(order, t)
				}
			}
			if len(order) > 0 {
				return order
			}
		}
	}
	raw, err := os.ReadFile(p.opts.ConfPath)
	if err != nil {
		return nil
	}
	order, _ := RepoSections(string(raw))
	return order
}

func priorityMap(order []string) map[string]int {
	m := make(map[string]int, len(order))
	for i, r := range order {
		m[r] = i
	}
	return m
}

// ListAvailable fetches all configured repository packages, cross-referenced
// accurately against installed packages and pending updates.
func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, true)
}

// ListAvailableFast fetches configured repository packages and local installed
// state quickly without blocking on checkupdates.
func (p *Provider) ListAvailableFast(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, false)
}

func (p *Provider) listAvailableCore(ctx context.Context, withUpdates bool) ([]backend.Package, error) {
	order := p.repoOrder(ctx)
	prioMap := priorityMap(order)

	var pkgs []backend.Package
	if p.opts.Caps.HasExpac && p.opts.ConfPath == "/etc/pacman.conf" {
		out, _, code, err := p.runCmd(ctx, nil, "expac", "-S", "%r\t%n\t%v\t%k\t%m\t%d")
		if err == nil && code == 0 {
			pkgs = parseExpacS(out, prioMap)
		}
	}
	if len(pkgs) == 0 {
		out, stderr, code, err := p.runCmd(ctx, nil, "pacman", p.confArgs("-Sl")...)
		if err != nil && code != 0 {
			return nil, fmt.Errorf("pacman -Sl failed: %s (%w)", strings.TrimSpace(stderr), err)
		}
		pkgs = parsePacmanSl(out, prioMap)
		if siOut, _, siCode, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Si")...); siCode == 0 && strings.TrimSpace(siOut) != "" {
			siList := parsePacmanInfoBlocks(siOut)
			siMap := make(map[string]backend.Package, len(siList))
			for _, sp := range siList {
				siMap[sp.Key.Repo+"/"+sp.Key.Name] = sp
			}
			for i := range pkgs {
				if sp, ok := siMap[pkgs[i].Key.Repo+"/"+pkgs[i].Key.Name]; ok {
					pkgs[i].Description = sp.Description
					pkgs[i].DownloadSize = sp.DownloadSize
					pkgs[i].InstalledSize = sp.InstalledSize
					pkgs[i].Architecture = sp.Architecture
				}
			}
		}
	}

	instOut, _, _, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Q")...)
	installed := parsePacmanQ(instOut)
	explicitOut, _, _, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qeq")...)
	explicitSet := parseNameSet(explicitOut)
	depOut, _, _, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qdq")...)
	depSet := parseNameSet(depOut)

	var updates []backend.UpdateItem
	if withUpdates {
		updates, _ = p.ListUpdates(ctx)
	}
	reconcileCatalogStatus(pkgs, installed, explicitSet, depSet, updates)
	return pkgs, nil
}

func reconcileCatalogStatus(pkgs []backend.Package, installed map[string]string, explicitSet, depSet map[string]struct{}, updates []backend.UpdateItem) {
	updateByKey := make(map[string]backend.UpdateItem, len(updates))
	updateByName := make(map[string]backend.UpdateItem)
	for _, u := range updates {
		if u.Key.Repo != "" {
			updateByKey[u.Key.String()] = u
		} else {
			updateByName[u.Key.Name] = u
		}
	}

	for i := range pkgs {
		name := pkgs[i].Key.Name
		if instVer, ok := installed[name]; ok {
			pkgs[i].Installed = true
			pkgs[i].InstalledVersion = instVer
			if _, isExp := explicitSet[name]; isExp {
				pkgs[i].Reason = backend.ReasonExplicit
			} else if _, isDep := depSet[name]; isDep {
				pkgs[i].Reason = backend.ReasonDependency
			}
		}
		if pkgs[i].Installed && (len(updateByKey) > 0 || len(updateByName) > 0) {
			u, ok := updateByKey[pkgs[i].Key.String()]
			if !ok {
				u, ok = updateByName[name]
			}
			if ok && pkgs[i].Version != pkgs[i].InstalledVersion && (u.NewVersion == "" || pkgs[i].Version == u.NewVersion) {
				pkgs[i].Upgradable = true
			}
		}
	}
}

// ListInstalled returns all installed packages enriched with reason, foreign/orphan flags,
// protected status, and primary source repo.
func (p *Provider) ListInstalled(ctx context.Context) ([]backend.Package, error) {
	instOut, stderr, code, err := p.runCmd(ctx, nil, "pacman", p.confArgs("-Q")...)
	if err != nil && code != 0 {
		return nil, fmt.Errorf("pacman -Q failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	installed := parsePacmanQ(instOut)

	explicitOut, _, _, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qeq")...)
	explicitSet := parseNameSet(explicitOut)
	depOut, _, _, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qdq")...)
	depSet := parseNameSet(depOut)
	foreignOut, _, _, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qmq")...)
	foreignSet := parseNameSet(foreignOut)
	orphanOut, _, _, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qdtq")...)
	orphanSet := parseNameSet(orphanOut)

	protected, _ := p.ProtectedPackages(ctx)

	// Map each package name to its highest-priority repository if in sync DBs.
	repoByPkg, prioByPkg := p.primaryRepoIndex(ctx)

	metaByPkg := make(map[string]installedMeta, len(installed))
	if p.opts.Caps.HasExpac && p.opts.ConfPath == "/etc/pacman.conf" {
		if qOut, _, qCode, qErr := p.runCmd(ctx, nil, "expac", "-Q", "%n\t%v\t%m\t%d"); qErr == nil && qCode == 0 {
			metaByPkg = parseExpacQ(qOut)
		}
	}
	if len(metaByPkg) == 0 {
		if qiOut, _, qiCode, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qi")...); qiCode == 0 && strings.TrimSpace(qiOut) != "" {
			for _, qp := range parsePacmanInfoBlocks(qiOut) {
				metaByPkg[qp.Key.Name] = installedMeta{
					InstalledSize: qp.InstalledSize,
					Description:   qp.Description,
					Architecture:  qp.Architecture,
					URL:           qp.URL,
				}
			}
		}
	}

	pkgs := make([]backend.Package, 0, len(installed))
	for name, ver := range installed {
		repo := repoByPkg[name]
		prio := prioByPkg[name]
		if _, isForeign := foreignSet[name]; isForeign {
			repo = "foreign"
			prio = 999
		}
		reason := backend.ReasonUnknown
		if _, ok := explicitSet[name]; ok {
			reason = backend.ReasonExplicit
		} else if _, ok := depSet[name]; ok {
			reason = backend.ReasonDependency
		}
		_, isOrphan := orphanSet[name]
		protectReason, isProt := protected[name]
		meta := metaByPkg[name]

		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "pacman",
				Repo:    repo,
				Scope:   "system",
				Name:    name,
			},
			Version:          ver,
			InstalledVersion: ver,
			Description:      meta.Description,
			Architecture:     meta.Architecture,
			URL:              meta.URL,
			InstalledSize:    meta.InstalledSize,
			Installed:        true,
			Foreign:          repo == "foreign",
			Orphan:           isOrphan,
			Protected:        isProt,
			ProtectReason:    protectReason,
			Reason:           reason,
			RepoPriority:     prio,
		})
	}
	sort.Slice(pkgs, func(i, j int) bool {
		return pkgs[i].Key.Name < pkgs[j].Key.Name
	})
	return pkgs, nil
}

func (p *Provider) primaryRepoIndex(ctx context.Context) (map[string]string, map[string]int) {
	order := p.repoOrder(ctx)
	prioMap := priorityMap(order)
	out, _, code, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Sl")...)
	repoByPkg := make(map[string]string)
	prioByPkg := make(map[string]int)
	if code != 0 {
		return repoByPkg, prioByPkg
	}
	for _, pkg := range parsePacmanSl(out, prioMap) {
		prevPrio, exists := prioByPkg[pkg.Key.Name]
		if !exists || pkg.RepoPriority < prevPrio {
			repoByPkg[pkg.Key.Name] = pkg.Key.Repo
			prioByPkg[pkg.Key.Name] = pkg.RepoPriority
		}
	}
	return repoByPkg, prioByPkg
}

// ListUpdates queries pending upgrades safely. Uses checkupdates when present
// (with exit code 2 treated as zero updates), falling back to `pacman -Qu`.
func (p *Provider) ListUpdates(ctx context.Context) ([]backend.UpdateItem, error) {
	repoByPkg, _ := p.primaryRepoIndex(ctx)

	if p.opts.Caps.HasCheckupdates && p.opts.ConfPath == "/etc/pacman.conf" {
		var env []string
		if p.opts.CheckupdatesDB != "" {
			_ = os.MkdirAll(filepath.Dir(p.opts.CheckupdatesDB), 0o700)
			env = append(env, "CHECKUPDATES_DB="+p.opts.CheckupdatesDB)
		}
		out, _, code, _ := p.runCmd(ctx, env, "checkupdates", "--nocolor")
		switch code {
		case 0:
			updates := parseUpdatesOutput(out, repoByPkg)
			sort.Slice(updates, func(i, j int) bool {
				return strings.ToLower(updates[i].Key.Name) < strings.ToLower(updates[j].Key.Name)
			})
			return updates, nil
		case 2:
			return nil, nil
		}
		// Any failure (e.g. missing fakeroot or offline) falls back cleanly to pacman -Qu.
	}

	out, stderr, code, err := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qu")...)
	if code == 1 && strings.TrimSpace(out) == "" && strings.TrimSpace(stderr) == "" {
		return nil, nil
	}
	if err != nil && code != 0 {
		return nil, fmt.Errorf("pacman -Qu failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	updates := parseUpdatesOutput(out, repoByPkg)
	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Key.Name) < strings.ToLower(updates[j].Key.Name)
	})
	return updates, nil
}

// Inspect loads detailed metadata for a package via `pacman -Sii` / `-Qii` / `-Qlq`.
func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	base := backend.Package{Key: key}
	if key.Repo != "foreign" {
		target := key.Target(key.Repo != "")
		out, _, code, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Sii", target)...)
		if code != 0 || strings.TrimSpace(out) == "" {
			out, _, code, _ = p.runCmd(ctx, nil, "pacman", p.confArgs("-Si", target)...)
		}
		if code == 0 && strings.TrimSpace(out) != "" {
			base = parsePacmanInfo(out, base)
		}
	}
	qOut, _, qCode, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qii", key.Name)...)
	if qCode != 0 || strings.TrimSpace(qOut) == "" {
		qOut, _, qCode, _ = p.runCmd(ctx, nil, "pacman", p.confArgs("-Qi", key.Name)...)
	}
	if qCode == 0 && strings.TrimSpace(qOut) != "" {
		base.Installed = true
		qParsed := parsePacmanInfo(qOut, backend.Package{Key: key})
		base = parsePacmanInfo(qOut, base)
		if qParsed.Version != "" {
			base.InstalledVersion = qParsed.Version
		} else {
			base.InstalledVersion = base.Version
		}
		if qlOut, _, qlCode, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qlq", key.Name)...); qlCode == 0 && strings.TrimSpace(qlOut) != "" {
			base.FileCount, base.Binaries = parseInstalledFiles(qlOut)
		}
	}
	if !base.DetailLoaded {
		return base, fmt.Errorf("no package information found for %s", key.Name)
	}
	return base, nil
}

// DryRun simulates installs, removals, and system upgrades using pacman's unprivileged
// `--print-format` flag to preview cascades, sizes, and dependency blockers.
func (p *Provider) DryRun(ctx context.Context, actions []backend.TxAction, explicitPrefix bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	var installTargets, removeTargets []string
	removeFlag := "-Rs"
	hasSysUpgrade := false

	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall, backend.OpUpgrade:
			installTargets = append(installTargets, a.Pkg.Key.Target(explicitPrefix))
		case backend.OpRemove:
			removeTargets = append(removeTargets, a.Pkg.Key.Name)
			if a.RemoveFlags != "" {
				removeFlag = a.RemoveFlags
			}
		case backend.OpSystemUpgrade:
			hasSysUpgrade = true
		}
	}

	if hasSysUpgrade {
		args := p.confArgs("-Su", "--print-format", "%r\t%n\t%v\t%s")
		out, stderr, code, _ := p.runCmd(ctx, nil, "pacman", args...)
		if code != 0 {
			res.Warnings = append(res.Warnings, strings.TrimSpace(stderr))
		} else {
			items := parsePrintFormat(out, "upgrade", true)
			for _, it := range items {
				res.NetDownloadBytes += it.SizeBytes
			}
			res.Items = append(res.Items, items...)
		}
	}

	if len(installTargets) > 0 {
		args := p.confArgs("-S", "--needed", "--print-format", "%r\t%n\t%v\t%s")
		args = append(args, installTargets...)
		out, stderr, code, _ := p.runCmd(ctx, nil, "pacman", args...)
		if code != 0 {
			res.BlockingErrors = append(res.BlockingErrors, cleanPacmanErrors(stderr)...)
		} else {
			items := parsePrintFormat(out, "install", true)
			for _, it := range items {
				res.NetDownloadBytes += it.SizeBytes
			}
			res.Items = append(res.Items, items...)
		}
	}

	if len(removeTargets) > 0 {
		args := p.confArgs(dryRunRemoveFlag(removeFlag), "--print-format", "%n\t%v\t%s")
		args = append(args, removeTargets...)
		out, stderr, code, _ := p.runCmd(ctx, nil, "pacman", args...)
		if code != 0 {
			res.BlockingErrors = append(res.BlockingErrors, cleanPacmanErrors(stderr)...)
		} else {
			items := parsePrintFormat(out, "remove", false)
			for _, it := range items {
				res.NetInstalledDeltaBytes -= it.SizeBytes
			}
			res.Items = append(res.Items, items...)
		}
	}

	return res, nil
}

func dryRunRemoveFlag(flag string) string {
	// pacman rejects --nosave (-n) when combined with --print/--print-format.
	cleaned := strings.ReplaceAll(strings.TrimPrefix(flag, "-"), "n", "")
	if cleaned == "" || !strings.HasPrefix(cleaned, "R") {
		return "-Rs"
	}
	return "-" + cleaned
}

func cleanPacmanErrors(stderr string) []string {
	var errs []string
	for _, line := range strings.Split(stderr, "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			errs = append(errs, t)
		}
	}
	return errs
}

// BuildTx builds ordered, partial-upgrade-safe command specifications for queued actions.
func (p *Provider) BuildTx(actions []backend.TxAction, interactive bool, explicitPrefix bool) ([]backend.CommandSpec, error) {
	var installTargets, upgradeTargets, removeTargets []string
	removeFlag := "-Rs"
	hasSysUpgrade := false

	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall:
			installTargets = append(installTargets, a.Pkg.Key.Target(explicitPrefix))
		case backend.OpUpgrade:
			upgradeTargets = append(upgradeTargets, a.Pkg.Key.Name)
		case backend.OpRemove:
			removeTargets = append(removeTargets, a.Pkg.Key.Name)
			if a.RemoveFlags != "" {
				removeFlag = a.RemoveFlags
			}
		case backend.OpSystemUpgrade:
			hasSysUpgrade = true
		}
	}

	var cmds []backend.CommandSpec
	needsRoot := os.Geteuid() != 0

	// Phase 1: Removals first so conflicting packages are freed cleanly.
	if len(removeTargets) > 0 {
		args := p.confArgs(removeFlag)
		if !interactive {
			args = append(args, "--noconfirm", "--noprogressbar")
		}
		args = append(args, removeTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "pacman",
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Remove %d package(s)", len(removeTargets)),
			AllowCancel: true,
		})
	}

	// Phase 2: System upgrade or repo upgrades always execute a full -Syu so partial
	// upgrades are impossible on Arch-based distros.
	if hasSysUpgrade || len(upgradeTargets) > 0 {
		args := p.confArgs("-Syu", "--needed")
		if !interactive {
			args = append(args, "--noconfirm", "--noprogressbar")
		}
		args = append(args, installTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "pacman",
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: "System upgrade & install",
			AllowCancel: true,
		})
		return cmds, nil
	}

	// Phase 3: Explicit installs without -Sy (prevents partial-upgrade skew).
	if len(installTargets) > 0 {
		args := p.confArgs("-S", "--needed")
		if !interactive {
			args = append(args, "--noconfirm", "--noprogressbar")
		}
		args = append(args, installTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "pacman",
			Args:        args,
			NeedsRoot:   needsRoot,
			Description: fmt.Sprintf("Install %d package(s)", len(installTargets)),
			AllowCancel: true,
		})
	}
	return cmds, nil
}

// BuildSystemUpgrade produces a full atomic `pacman -Syu` command spec.
func (p *Provider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	args := p.confArgs("-Syu")
	if !interactive {
		args = append(args, "--noconfirm", "--noprogressbar")
	}
	return []backend.CommandSpec{{
		Name:        "pacman",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Full System Update (pacman -Syu)",
		AllowCancel: true,
	}}, nil
}

// BuildCleanupOrphans removes unused orphan dependencies cleanly.
func (p *Provider) BuildCleanupOrphans(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no orphan packages to remove")
	}
	args := p.confArgs("-Rns")
	if !interactive {
		args = append(args, "--noconfirm", "--noprogressbar")
	}
	args = append(args, pkgs...)
	return []backend.CommandSpec{{
		Name:        "pacman",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: fmt.Sprintf("Remove %d orphan package(s)", len(pkgs)),
		AllowCancel: true,
	}}, nil
}

// BuildCleanupCache builds a paccache trim command (keeping 2 versions) when available.
func (p *Provider) BuildCleanupCache(interactive bool) ([]backend.CommandSpec, error) {
	return p.BuildCleanupCacheMode(backend.CacheCleanSmart, interactive)
}

func parsePacmanCacheDirs(raw string) []string {
	var dirs []string
	for _, line := range strings.Split(raw, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "CacheDir") {
			continue
		}
		for _, f := range strings.Fields(v) {
			if c := filepath.Clean(f); c != "" && c != "." {
				dirs = append(dirs, c)
			}
		}
	}
	return dirs
}

func (p *Provider) cacheDirs() []string {
	var dirs []string
	if p.opts.Caps.HasPacmanConf {
		out, _, code, _ := p.runCmd(context.Background(), nil, "pacman-conf", p.confArgs("CacheDir")...)
		if code == 0 {
			for _, line := range strings.Split(out, "\n") {
				if d := filepath.Clean(strings.TrimSpace(line)); d != "" && d != "." {
					dirs = append(dirs, d)
				}
			}
		}
	}
	if len(dirs) == 0 && p.opts.ConfPath != "" {
		if raw, err := os.ReadFile(p.opts.ConfPath); err == nil {
			dirs = append(dirs, parsePacmanCacheDirs(string(raw))...)
		}
	}
	if len(dirs) == 0 && (p.opts.ConfPath == "" || p.opts.ConfPath == "/etc/pacman.conf") {
		dirs = append(dirs, "/var/cache/pacman/pkg")
	}
	return dirs
}

func (p *Provider) staleDownloadCacheDirs() []string {
	var dirty []string
	seen := make(map[string]struct{})
	for _, dir := range p.cacheDirs() {
		if _, dup := seen[dir]; dup {
			continue
		}
		seen[dir] = struct{}{}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() && strings.HasPrefix(ent.Name(), "download-") {
				dirty = append(dirty, dir)
				break
			}
		}
	}
	return dirty
}

func (p *Provider) staleDownloadCleanupSpec() (backend.CommandSpec, bool) {
	dirtyDirs := p.staleDownloadCacheDirs()
	if len(dirtyDirs) == 0 {
		return backend.CommandSpec{}, false
	}
	args := append(append([]string(nil), dirtyDirs...),
		"-maxdepth", "1", "-mindepth", "1", "-type", "d", "-name", "download-*",
		"-exec", "rm", "-rf", "--", "{}", "+",
	)
	return backend.CommandSpec{
		Name:        "find",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Remove incomplete pacman download-* directories",
		AllowCancel: true,
	}, true
}

func (p *Provider) hasCustomCacheDirs(dirs []string) bool {
	if len(dirs) == 0 {
		return false
	}
	if p.opts.ConfPath != "" && p.opts.ConfPath != "/etc/pacman.conf" {
		return true
	}
	return len(dirs) != 1 || filepath.Clean(dirs[0]) != "/var/cache/pacman/pkg"
}

// BuildCleanupCacheMode trims (CacheCleanSmart) or purges (CacheCleanFull) the pacman cache.
func (p *Provider) BuildCleanupCacheMode(mode backend.CacheCleanMode, interactive bool) ([]backend.CommandSpec, error) {
	var specs []backend.CommandSpec
	if rmSpec, ok := p.staleDownloadCleanupSpec(); ok {
		specs = append(specs, rmSpec)
	}
	if mode == backend.CacheCleanFull {
		args := p.confArgs("-Scc")
		specs = append(specs, backend.CommandSpec{
			Name:               "pacman",
			Args:               args,
			AutoConfirmPrompts: !interactive,
			NeedsRoot:          os.Geteuid() != 0,
			Description:        "Purge entire pacman package cache (pacman -Scc)",
			AllowCancel:        true,
		})
		return specs, nil
	}
	if p.opts.Caps.HasPaccache {
		args := []string{"-rk2"}
		dirs := p.cacheDirs()
		if p.hasCustomCacheDirs(dirs) {
			for _, d := range dirs {
				args = append(args, "-c", d)
			}
		}
		specs = append(specs, backend.CommandSpec{
			Name:        "paccache",
			Args:        args,
			NeedsRoot:   os.Geteuid() != 0,
			Description: "Clean package cache (keep 2 recent versions)",
			AllowCancel: false,
		})
		return specs, nil
	}
	args := p.confArgs("-Sc")
	if !interactive {
		args = append(args, "--noconfirm")
	}
	specs = append(specs, backend.CommandSpec{
		Name:        "pacman",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Clean uninstalled packages from cache (pacman -Sc)",
		AllowCancel: true,
	})
	return specs, nil
}

// BuildReinstall produces a pacman -S command (without --needed) for native packages.
func (p *Provider) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no native packages specified to reinstall")
	}
	args := p.confArgs("-S")
	if !interactive {
		args = append(args, "--noconfirm", "--noprogressbar")
	}
	args = append(args, pkgs...)
	return []backend.CommandSpec{{
		Name:        "pacman",
		Args:        args,
		NeedsRoot:   os.Geteuid() != 0,
		Description: fmt.Sprintf("Reinstall %d native package(s)", len(pkgs)),
		AllowCancel: true,
	}}, nil
}

// ProtectedPackages gathers HoldPkg entries and the running kernel package name.
func (p *Provider) ProtectedPackages(ctx context.Context) (map[string]string, error) {
	out := make(map[string]string)

	if p.opts.Caps.HasPacmanConf {
		hpOut, _, code, _ := p.runCmd(ctx, nil, "pacman-conf", p.confArgs("HoldPkg")...)
		if code == 0 {
			for _, line := range strings.Split(hpOut, "\n") {
				if pkg := strings.TrimSpace(line); pkg != "" {
					out[pkg] = "HoldPkg in pacman.conf"
				}
			}
		}
	}

	if kverRaw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		kver := strings.TrimSpace(string(kverRaw))
		if kver != "" {
			modDir := filepath.Join("/usr/lib/modules", kver)
			if _, err := os.Stat(modDir); err == nil {
				kOut, _, kCode, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Qoq", modDir)...)
				if kCode == 0 {
					for _, line := range strings.Split(kOut, "\n") {
						if pkg := strings.TrimSpace(line); pkg != "" {
							out[pkg] = "Active running kernel (" + kver + ")"
						}
					}
				}
			}
		}
	}

	return out, nil
}

// ListRepos returns already-configured repositories in priority order.
func (p *Provider) ListRepos(ctx context.Context) ([]backend.RepoInfo, error) {
	raw, err := os.ReadFile(p.opts.ConfPath)
	if err != nil {
		return nil, err
	}
	order, details := RepoSections(string(raw))
	if confOrder := p.repoOrder(ctx); len(confOrder) > 0 {
		order = confOrder
	}

	counts := make(map[string]int)
	if slOut, _, code, _ := p.runCmd(ctx, nil, "pacman", p.confArgs("-Sl")...); code == 0 {
		for _, pkg := range parsePacmanSl(slOut, nil) {
			counts[pkg.Key.Repo]++
		}
	}

	repos := make([]backend.RepoInfo, 0, len(order))
	for i, id := range order {
		repos = append(repos, backend.RepoInfo{
			ID:           id,
			Backend:      "pacman",
			Source:       p.opts.ConfPath,
			Detail:       details[id],
			Priority:     i + 1,
			Enabled:      true,
			PackageCount: counts[id],
		})
	}
	return repos, nil
}

// PreviewReorder builds and validates a candidate pacman.conf reordering without modifying disk.
func (p *Provider) PreviewReorder(ctx context.Context, orderedIDs []string) (backend.RepoChangeDiff, error) {
	raw, err := os.ReadFile(p.opts.ConfPath)
	if err != nil {
		return backend.RepoChangeDiff{}, err
	}
	oldOrder, _ := RepoSections(string(raw))
	updated, err := ReorderPacmanConf(string(raw), orderedIDs)
	if err != nil {
		return backend.RepoChangeDiff{}, err
	}

	validated := false
	if p.opts.Caps.HasPacmanConf {
		tmpPath, err := WriteTempConfig([]byte(updated))
		if err != nil {
			return backend.RepoChangeDiff{}, err
		}
		defer os.Remove(tmpPath)

		out, stderr, code, err := p.runCmd(ctx, nil, "pacman-conf", "--config", tmpPath, "--repo-list")
		if err != nil || code != 0 {
			return backend.RepoChangeDiff{}, fmt.Errorf("pacman-conf validation failed: %s", strings.TrimSpace(stderr))
		}
		var gotOrder []string
		for _, line := range strings.Split(out, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				gotOrder = append(gotOrder, t)
			}
		}
		if strings.Join(gotOrder, ",") != strings.Join(orderedIDs, ",") {
			return backend.RepoChangeDiff{}, fmt.Errorf("validated repo order %v does not match %v", gotOrder, orderedIDs)
		}
		validated = true
	}

	diff := backend.RepoChangeDiff{
		TargetPath:  p.opts.ConfPath,
		UnifiedDiff: BuildUnifiedDiff(p.opts.ConfPath, string(raw), updated),
		Validated:   validated,
		OldOrder:    oldOrder,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(updated),
	}
	if p.opts.HistoryStore != nil {
		diff.BackupDir = p.opts.HistoryStore.BackupsDir()
	}
	return diff, nil
}

// ApplyReorder saves an atomic backup and installs the validated pacman.conf safely.
func (p *Provider) ApplyReorder(ctx context.Context, diff backend.RepoChangeDiff) error {
	if len(diff.NewContent) == 0 {
		return fmt.Errorf("empty repository configuration diff")
	}

	if p.opts.HistoryStore != nil {
		summary := fmt.Sprintf("Reorder repos: %s -> %s", strings.Join(diff.OldOrder, ","), strings.Join(diff.NewOrder, ","))
		if _, _, err := p.opts.HistoryStore.SaveBackup(p.opts.ConfPath, summary, p.opts.MaxBackups); err != nil {
			return fmt.Errorf("backup before edit failed: %w", err)
		}
	}

	return p.writeConfigContent(ctx, diff.NewContent)
}

func (p *Provider) writeConfigContent(ctx context.Context, content []byte) error {
	return backend.WriteSystemConfig(ctx, p.opts.ConfPath, content, 0o644)
}

// ListBackups returns stored configuration backups newest-first.
func (p *Provider) ListBackups(_ context.Context) ([]backend.BackupEntry, error) {
	if p.opts.HistoryStore == nil {
		return nil, nil
	}
	return p.opts.HistoryStore.ListBackups()
}

// RollbackBackup verifies a stored backup's SHA-256 and pacman-conf validity before restoring.
func (p *Provider) RollbackBackup(ctx context.Context, backupID string) error {
	if p.opts.HistoryStore == nil {
		return fmt.Errorf("history store not configured")
	}
	manifest, content, err := p.opts.HistoryStore.LoadBackup(backupID)
	if err != nil {
		return err
	}
	if manifest.TargetPath != "" && filepath.Clean(manifest.TargetPath) != filepath.Clean(p.opts.ConfPath) {
		return fmt.Errorf("backup %s targets %s, expected %s", manifest.ID, manifest.TargetPath, p.opts.ConfPath)
	}
	if p.opts.Caps.HasPacmanConf {
		tmpPath, err := WriteTempConfig(content)
		if err != nil {
			return err
		}
		defer os.Remove(tmpPath)
		if _, stderr, code, err := p.runCmd(ctx, nil, "pacman-conf", "--config", tmpPath, "--repo-list"); err != nil || code != 0 {
			return fmt.Errorf("backup %s failed pacman-conf validation: %s", manifest.ID, strings.TrimSpace(stderr))
		}
	}
	_, _, _ = p.opts.HistoryStore.SaveBackup(p.opts.ConfPath, "Pre-rollback safety snapshot", p.opts.MaxBackups)
	return p.writeConfigContent(ctx, content)
}

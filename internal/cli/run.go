package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/white-wolf-err/rig/internal/appmeta"
	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/backend/arch"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/search"
)

// Env provides runtime dependencies injected by cmd/rig or unit tests.
type Env struct {
	Provider    backend.PackageProvider
	RepoManager backend.RepoManager
	Caps        backend.SystemCapabilities
	Config      config.Config
	ConfigPath  string
	CacheStore  *cache.Store
	History     *history.Store
	Tracker     *history.RunTracker
	In          io.Reader
	Out         io.Writer
	Err         io.Writer
	Hooks       RunnerHooks
}

// ResolvePrimaryNativeSource returns the detected primary native OS backend ID (or "" if none).
func ResolvePrimaryNativeSource(caps backend.SystemCapabilities) string {
	switch {
	case caps.HasPacman:
		return "pacman"
	case caps.HasApt:
		return "apt"
	case caps.HasDnf:
		return "dnf"
	case caps.HasZypper:
		return "zypper"
	case caps.HasApk:
		return "apk"
	default:
		return ""
	}
}

// ResolveOptionsSource validates mutually exclusive source flags (including --installer/--native)
// and returns the normalized source filter plus any non-fatal advisory note.
func ResolveOptionsSource(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	opts Options,
	repos []backend.RepoInfo,
) (source string, statusNote string, err error) {
	return resolveSourceFlagsAll(
		caps, cfg, cfgPath, opts.Source,
		opts.Aur, opts.Flatpak, opts.Snap, opts.Pacman, opts.Apt, opts.Dnf, opts.Zypper, opts.Apk, opts.Installer,
		repos,
	)
}

// ResolveSourceFlags validates mutually exclusive source flags and returns the
// normalized source identifier plus any non-fatal advisory note.
// When repos is non-empty, unknown --source values that are not backends,
// statuses, or configured repository IDs are rejected with an actionable error.
func ResolveSourceFlags(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	sourceFlag string,
	aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag bool,
	repos []backend.RepoInfo,
) (source string, statusNote string, err error) {
	return resolveSourceFlagsAll(
		caps, cfg, cfgPath, sourceFlag,
		aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag, false,
		repos,
	)
}

func resolveSourceFlagsAll(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	sourceFlag string,
	aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag, installerFlag bool,
	repos []backend.RepoInfo,
) (source string, statusNote string, err error) {
	selected := 0
	pick := func(name string) {
		selected++
		source = name
	}
	if strings.TrimSpace(sourceFlag) != "" {
		pick(strings.ToLower(strings.TrimSpace(sourceFlag)))
	}
	if installerFlag {
		native := ResolvePrimaryNativeSource(caps)
		if native == "" {
			return "", "", fmt.Errorf("--installer requested, but no supported native OS package manager was found on %s", caps.OS.PrettyName)
		}
		pick(native)
	}
	if aurFlag {
		pick("aur")
	}
	if flatpakFlag {
		pick("flatpak")
	}
	if snapFlag {
		pick("snap")
	}
	if pacmanFlag {
		pick("pacman")
	}
	if aptFlag {
		pick("apt")
	}
	if dnfFlag {
		pick("dnf")
	}
	if zypperFlag {
		pick("zypper")
	}
	if apkFlag {
		pick("apk")
	}
	if selected > 1 {
		return "", "", fmt.Errorf("specify only one source flag at a time")
	}

	switch source {
	case "aur":
		if !caps.IsArchBased() {
			return "", "", fmt.Errorf("--aur is only supported on Arch or Arch-based distributions (detected: %s)", caps.OS.PrettyName)
		}
		if cfg.General.AURHelper == config.AUROff {
			return "", "", fmt.Errorf("AUR support is disabled in config (%s: aur_helper = \"off\")", cfgPath)
		}
		if !caps.HasYay && !caps.HasParu {
			statusNote = "AUR read-only: no yay/paru installed on PATH"
		}
	case "flatpak":
		if !caps.HasFlatpak {
			return "", "", fmt.Errorf("--flatpak requested, but the 'flatpak' binary was not found on PATH")
		}
	case "snap":
		if !caps.HasSnap {
			return "", "", fmt.Errorf("--snap requested, but the 'snap' binary was not found on PATH")
		}
	case "pacman":
		if !caps.HasPacman {
			return "", "", fmt.Errorf("--pacman requested, but 'pacman' is not available on %s", caps.OS.PrettyName)
		}
	case "apt":
		if !caps.HasApt {
			return "", "", fmt.Errorf("--apt requested, but APT/dpkg is not available on %s", caps.OS.PrettyName)
		}
	case "dnf":
		if !caps.HasDnf {
			return "", "", fmt.Errorf("--dnf requested, but DNF/DNF5 is not available on %s", caps.OS.PrettyName)
		}
	case "zypper":
		if !caps.HasZypper {
			return "", "", fmt.Errorf("--zypper requested, but Zypper is not available on %s", caps.OS.PrettyName)
		}
	case "apk":
		if !caps.HasApk {
			return "", "", fmt.Errorf("--apk requested, but apk-tools is not available on %s", caps.OS.PrettyName)
		}
	case "", "all", "installed", "updates", "not-installed", "notinstalled":
	default:
		if len(repos) > 0 {
			matched := false
			var valid []string
			seen := make(map[string]bool)
			for _, r := range repos {
				id := strings.ToLower(stripRepoScope(r.ID))
				if id != "" && !seen[id] {
					seen[id] = true
					valid = append(valid, id)
				}
				if strings.EqualFold(id, source) || strings.EqualFold(r.ID, source) {
					matched = true
				}
			}
			if !matched {
				for _, b := range availableSourceNames(caps, cfg) {
					if !seen[b] {
						seen[b] = true
						valid = append(valid, b)
					}
				}
				valid = append(valid, "installed", "updates", "not-installed")
				return "", "", fmt.Errorf("unknown source %q on %s (available sources: %s)", sourceFlag, caps.OS.PrettyName, strings.Join(valid, ", "))
			}
		}
	}

	if statusNote == "" && caps.IsArchBased() && caps.HasPacman && !caps.HasYay && !caps.HasParu && cfg.General.AURHelper != config.AUROff {
		statusNote = "AUR browse-only (no yay/paru)"
	}
	return source, statusNote, nil
}

func availableSourceNames(caps backend.SystemCapabilities, cfg config.Config) []string {
	var out []string
	if caps.HasPacman {
		out = append(out, "pacman")
	}
	if caps.HasApt {
		out = append(out, "apt")
	}
	if caps.HasDnf {
		out = append(out, "dnf")
	}
	if caps.HasZypper {
		out = append(out, "zypper")
	}
	if caps.HasApk {
		out = append(out, "apk")
	}
	if caps.IsArchBased() && caps.HasPacman && cfg.General.AURHelper != config.AUROff {
		out = append(out, "aur")
	}
	if caps.HasFlatpak {
		out = append(out, "flatpak")
	}
	if caps.HasSnap {
		out = append(out, "snap")
	}
	return out
}

// Run executes the requested headless CLI subcommand and returns any user-facing error.
func Run(ctx context.Context, opts Options, env Env) error {
	if env.In == nil {
		env.In = os.Stdin
	}
	if env.Out == nil {
		env.Out = os.Stdout
	}
	if env.Err == nil {
		env.Err = os.Stderr
	}
	st := newStyler(env.Out)

	if opts.Command == CmdCompletion {
		return runCompletion(opts, env)
	}
	if opts.Command == CmdComplete {
		return runComplete(ctx, opts, env)
	}

	fastSingleInfo := opts.Command == CmdInfo && len(opts.Args) == 1 && !opts.Fzf && !opts.Sync && !opts.Interactive

	var repos []backend.RepoInfo
	if env.RepoManager != nil && !fastSingleInfo {
		repos, _ = env.RepoManager.ListRepos(ctx)
	}
	sourceFilter, note, err := ResolveOptionsSource(env.Caps, env.Config, env.ConfigPath, opts, repos)
	if err != nil {
		return err
	}
	if note != "" && opts.Command != CmdList {
		fmt.Fprintf(env.Err, "%s: %s\n", appmeta.Name, st.render(st.warn, note))
	}

	switch opts.Command {
	case CmdInstall:
		return runInstall(ctx, opts, env, sourceFilter, repos, st)
	case CmdPick:
		opts.Fzf = true
		return runInstall(ctx, opts, env, sourceFilter, repos, st)
	case CmdRemove:
		return runRemove(ctx, opts, env, sourceFilter, repos, st)
	case CmdUpdate:
		return runUpdate(ctx, opts, env, sourceFilter, st)
	case CmdSearch:
		return runSearch(ctx, opts, env, sourceFilter, repos, st)
	case CmdInfo:
		return runInfo(ctx, opts, env, sourceFilter, repos, st)
	case CmdList:
		return runList(ctx, opts, env, sourceFilter, st)
	case CmdOrphans:
		return runOrphans(ctx, opts, env, sourceFilter, st)
	case CmdCleanCache:
		return runCleanCache(ctx, opts, env, sourceFilter, st)
	case CmdReinstall:
		return runReinstall(ctx, opts, env, repos, st)
	case CmdReinstallAll:
		return runReinstallAll(ctx, opts, env, st)
	case CmdRepos:
		return runRepos(ctx, opts, env, repos, st)
	default:
		return fmt.Errorf("unhandled command %q", opts.Command)
	}
}

func primaryBackendID(p backend.PackageProvider) string {
	if mp, ok := p.(interface{ PrimaryID() string }); ok {
		return mp.PrimaryID()
	}
	if p != nil && p.ID() != "multi" {
		return p.ID()
	}
	return ""
}

func loadCatalog(
	ctx context.Context,
	env Env,
	sourceFilter string,
	repos []backend.RepoInfo,
	forceSync bool,
	needInstalled bool,
) (avail []backend.Package, inst []backend.Package, loadedRepos []backend.RepoInfo, fromCache bool, err error) {
	loadedRepos = repos
	primaryID := primaryBackendID(env.Provider)

	// Fast scoped path when caller pinned a specific single backend (--pacman, --aur, --flatpak, etc.).
	if mp, ok := env.Provider.(*backend.MultiProvider); ok && sourceFilter != "" && isBackendID(sourceFilter) {
		p := mp.ProviderForBackend(ctx, strings.ToLower(sourceFilter))
		if p == nil || !p.Available(ctx) {
			return nil, nil, loadedRepos, false, fmt.Errorf("backend %q is not available on this system", sourceFilter)
		}
		if fast, okFast := p.(backend.CatalogFastProvider); okFast && !forceSync {
			avail, err = fast.ListAvailableFast(ctx)
		} else {
			avail, err = p.ListAvailable(ctx)
		}
		if err != nil {
			return nil, nil, loadedRepos, false, err
		}
		if needInstalled {
			if strings.EqualFold(sourceFilter, "aur") && mp.PrimaryProvider() != nil {
				inst, err = mp.PrimaryProvider().ListInstalled(ctx)
			} else {
				inst, err = p.ListInstalled(ctx)
			}
			if err != nil {
				return nil, nil, loadedRepos, false, err
			}
			if _, okFast := p.(backend.CatalogFastProvider); okFast && !forceSync {
				reconcileInstalledState(avail, inst)
				if !strings.EqualFold(sourceFilter, "aur") {
					if ups, uErr := p.ListUpdates(ctx); uErr == nil {
						reconcileUpdateState(avail, ups)
					}
				}
			} else {
				reconcileInstalledStatus(avail, inst, true)
			}
		}
		avail = applyPreferredPriority(avail, loadedRepos, env.Config.Priorities.PreferredRepo)
		return avail, inst, loadedRepos, false, nil
	}

	if env.CacheStore != nil && !forceSync {
		ttl := time.Duration(env.Config.General.CacheTTLSeconds) * time.Second
		if ttl <= 0 {
			ttl = 6 * time.Hour
		}
		if snap, ok, _ := env.CacheStore.Load(); ok && len(snap.Available) > 0 && snap.IsFresh(ttl, time.Now()) {
			avail = snap.Available
			if len(loadedRepos) == 0 && len(snap.Repos) > 0 {
				loadedRepos = snap.Repos
			}
			inst = snap.Installed
			if needInstalled {
				liveInst, lErr := env.Provider.ListInstalled(ctx)
				if lErr == nil {
					inst = liveInst
				}
				reconcileInstalledState(avail, inst)
				reconcileUpdateState(avail, snap.Updates)
			}
			avail = applyPreferredPriority(avail, loadedRepos, env.Config.Priorities.PreferredRepo)
			return avail, inst, loadedRepos, true, nil
		}
	}

	if mp, ok := env.Provider.(*backend.MultiProvider); ok {
		a, i, u, r, _, sErr := mp.SyncAllFast(ctx, env.RepoManager)
		if sErr != nil {
			return nil, nil, loadedRepos, false, sErr
		}
		avail = a
		inst = i
		reconcileInstalledState(avail, inst)
		reconcileUpdateState(avail, u)
		if len(r) > 0 {
			loadedRepos = r
		}
		if env.CacheStore != nil && len(avail) > 0 {
			repoOrder := make([]string, 0, len(loadedRepos))
			for _, ri := range loadedRepos {
				repoOrder = append(repoOrder, ri.ID)
			}
			_ = env.CacheStore.Save(cache.CatalogSnapshot{
				CreatedAt: time.Now().UTC(),
				DistroID:  env.Caps.OS.ID,
				RepoOrder: repoOrder,
				Available: avail,
				Installed: inst,
				Updates:   u,
				Repos:     loadedRepos,
			})
		}
		avail = applyPreferredPriority(avail, loadedRepos, env.Config.Priorities.PreferredRepo)
		return avail, inst, loadedRepos, false, nil
	}

	_, isFastProv := env.Provider.(backend.CatalogFastProvider)
	if fast, ok := env.Provider.(backend.CatalogFastProvider); ok && !forceSync {
		avail, err = fast.ListAvailableFast(ctx)
	} else {
		avail, err = env.Provider.ListAvailable(ctx)
	}
	if err != nil {
		return nil, nil, loadedRepos, false, err
	}
	if needInstalled {
		inst, err = env.Provider.ListInstalled(ctx)
		if err != nil {
			return nil, nil, loadedRepos, false, err
		}
		if isFastProv && !forceSync {
			reconcileInstalledState(avail, inst)
			if ups, uErr := env.Provider.ListUpdates(ctx); uErr == nil {
				reconcileUpdateState(avail, ups)
			}
		} else {
			reconcileInstalledStatus(avail, inst, true)
		}
	}
	_ = primaryID
	avail = applyPreferredPriority(avail, loadedRepos, env.Config.Priorities.PreferredRepo)
	return avail, inst, loadedRepos, false, nil
}

func reconcileInstalledState(avail []backend.Package, inst []backend.Package) {
	reconcileInstalledStatus(avail, inst, false)
}

func reconcileInstalledStatus(avail []backend.Package, inst []backend.Package, preserveUpgradable bool) {
	byKey := make(map[string]backend.Package, len(inst))
	byBackendName := make(map[string]backend.Package, len(inst))
	foreignByName := make(map[string]backend.Package)
	for _, p := range inst {
		byKey[p.Key.String()] = p
		byBackendName[p.Key.Backend+"|"+p.Key.Name] = p
		if p.Foreign || p.Key.Backend == "aur" {
			foreignByName[p.Key.Name] = p
		}
	}
	apply := func(dst *backend.Package, ip backend.Package) {
		dst.Installed = true
		if ip.InstalledVersion != "" {
			dst.InstalledVersion = ip.InstalledVersion
		} else {
			dst.InstalledVersion = ip.Version
		}
		if ip.Reason != backend.ReasonUnknown {
			dst.Reason = ip.Reason
		}
		dst.Protected = ip.Protected
		dst.ProtectReason = ip.ProtectReason
		dst.Orphan = ip.Orphan
		if preserveUpgradable && dst.Upgradable && dst.Version != "" && dst.InstalledVersion != "" && dst.Version == dst.InstalledVersion {
			dst.Upgradable = false
		}
		if dst.InstalledSize <= 0 && ip.InstalledSize > 0 {
			dst.InstalledSize = ip.InstalledSize
		}
		if dst.DownloadSize <= 0 && ip.DownloadSize > 0 {
			dst.DownloadSize = ip.DownloadSize
		}
	}
	for i := range avail {
		avail[i].Installed = false
		avail[i].InstalledVersion = ""
		if !preserveUpgradable {
			avail[i].Upgradable = false
		}
		avail[i].Orphan = false
		avail[i].Protected = false
		avail[i].ProtectReason = ""
		avail[i].Reason = backend.ReasonUnknown

		if ip, ok := byKey[avail[i].Key.String()]; ok {
			apply(&avail[i], ip)
			continue
		}
		if ip, ok := byBackendName[avail[i].Key.Backend+"|"+avail[i].Key.Name]; ok && avail[i].Key.Repo != "" && ip.Key.Repo != "" {
			if avail[i].Key.Repo == ip.Key.Repo {
				apply(&avail[i], ip)
				continue
			}
		}
		if avail[i].Key.Backend == "aur" {
			if ip, ok := foreignByName[avail[i].Key.Name]; ok {
				apply(&avail[i], ip)
				continue
			}
		}
		avail[i].Upgradable = false
	}
}

func reconcileUpdateState(avail []backend.Package, updates []backend.UpdateItem) {
	if len(updates) == 0 {
		return
	}
	byKey := make(map[string]backend.UpdateItem, len(updates))
	byBackendName := make(map[string]backend.UpdateItem, len(updates))
	for _, u := range updates {
		byKey[u.Key.String()] = u
		if u.Key.Backend != "" && u.Key.Name != "" {
			byBackendName[u.Key.Backend+"|"+u.Key.Name] = u
		}
	}
	for i := range avail {
		if !avail[i].Installed {
			continue
		}
		u, ok := byKey[avail[i].Key.String()]
		if !ok {
			cand, candOK := byBackendName[avail[i].Key.Backend+"|"+avail[i].Key.Name]
			if candOK && (avail[i].Key.Repo == "" || cand.Key.Repo == "" || avail[i].Key.Repo == cand.Key.Repo) {
				u, ok = cand, true
			}
		}
		if !ok {
			continue
		}
		if avail[i].InstalledVersion != "" && u.NewVersion != "" && avail[i].InstalledVersion == u.NewVersion {
			continue
		}
		if avail[i].Key.Backend == "pacman" && avail[i].Version != "" && avail[i].InstalledVersion != "" &&
			avail[i].Version == avail[i].InstalledVersion && u.NewVersion != avail[i].Version {
			continue
		}
		avail[i].Upgradable = true
	}
}

func applyPreferredPriority(pkgs []backend.Package, repos []backend.RepoInfo, preferredRepo string) []backend.Package {
	base := make(map[string]int, len(repos))
	for i, r := range repos {
		base[stripRepoScope(r.ID)] = i + 1
	}
	pref := strings.TrimSpace(preferredRepo)
	out := make([]backend.Package, len(pkgs))
	copy(out, pkgs)
	for i := range out {
		repo := stripRepoScope(out[i].Key.Repo)
		if pref != "" && pref != "auto" && strings.EqualFold(repo, pref) {
			out[i].RepoPriority = 0
		} else if out[i].Key.Backend == "aur" || out[i].Key.Backend == "flatpak" || out[i].Key.Backend == "snap" {
			if out[i].RepoPriority < 900 {
				out[i].RepoPriority = 950
			}
		} else if p, ok := base[repo]; ok {
			out[i].RepoPriority = p
		}
	}
	return out
}

func runInstall(ctx context.Context, opts Options, env Env, sourceFilter string, repos []backend.RepoInfo, st styler) error {
	avail, _, loadedRepos, fromCache, err := loadCatalog(ctx, env, sourceFilter, repos, opts.Sync, true)
	if err != nil {
		return err
	}
	primaryID := primaryBackendID(env.Provider)
	if len(opts.Args) == 0 || opts.Fzf {
		pool := filterBySource(avail, sourceFilter)
		chosenTargets, pErr := pickPackagesInteractive(
			ctx,
			"Select package(s) to install",
			"Install> ",
			strings.Join(opts.Args, " "),
			pool,
			primaryID,
			loadedRepos,
			opts,
			env,
			st,
		)
		if pErr != nil {
			return pErr
		}
		opts.Args = chosenTargets
	}

	explicitPrefix := env.Config.Priorities.ExplicitRepoPrefix
	var actions []backend.TxAction
	var targets []string
	var planned []string
	seen := make(map[string]bool)

	for _, raw := range opts.Args {
		chosen, alts, rErr := resolveInstallCandidates(ctx, raw, avail, sourceFilter, primaryID, loadedRepos, env.Config, opts.Interactive, env.In, env.Out, st)
		if rErr != nil && fromCache && !opts.Sync {
			// Fallback to fresh live catalog once in case cache was stale.
			freshAvail, _, freshRepos, _, fErr := loadCatalog(ctx, env, sourceFilter, loadedRepos, true, true)
			if fErr == nil && len(freshAvail) > 0 {
				avail = freshAvail
				loadedRepos = freshRepos
				fromCache = false
				chosen, alts, rErr = resolveInstallCandidates(ctx, raw, avail, sourceFilter, primaryID, loadedRepos, env.Config, opts.Interactive, env.In, env.Out, st)
			}
		}
		if rErr != nil {
			pt := parseTarget(raw)
			if (sourceFilter == "aur" || pt.BackendHint == "aur") && env.Caps.IsArchBased() {
				if pkg, iErr := env.Provider.Inspect(ctx, backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: pt.Name}); iErr == nil && pkg.Key.Name != "" {
					chosen = pkg
					alts = nil
					rErr = nil
				}
			}
		}
		if rErr != nil {
			return rErr
		}

		statusNote := ""
		if chosen.Installed {
			if chosen.Upgradable {
				statusNote = fmt.Sprintf(" [upgrading %s -> %s]", chosen.InstalledVersion, chosen.Version)
			} else {
				statusNote = fmt.Sprintf(" [already installed: %s]", chosen.Version)
			}
		}
		fmt.Fprintf(env.Out, "%s %s %s%s\n",
			st.render(st.muted, "Selected:"),
			st.render(st.accent, sourceLabel(chosen)),
			chosen.Version,
			st.render(st.warn, statusNote),
		)
		if len(alts) > 0 {
			altNames := make([]string, 0, min(4, len(alts)))
			for _, a := range alts[:min(4, len(alts))] {
				altNames = append(altNames, sourceLabel(a))
			}
			if len(alts) > 4 {
				altNames = append(altNames, fmt.Sprintf("+%d more", len(alts)-4))
			}
			fmt.Fprintf(env.Out, "%s %s\n", st.render(st.muted, "Also in :"), strings.Join(altNames, ", "))
			explicitPrefix = true
		}
		if strings.Contains(raw, "/") || strings.Contains(raw, ":") {
			explicitPrefix = true
		}
		if seen[chosen.Key.String()] {
			continue
		}
		seen[chosen.Key.String()] = true
		op := backend.OpInstall
		if chosen.Installed && chosen.Upgradable {
			op = backend.OpUpgrade
		}
		actions = append(actions, backend.TxAction{Op: op, Pkg: chosen})
		targets = append(targets, "install:"+chosen.Key.Target(true))
		planned = append(planned, chosen.Key.Name)
	}

	dry, dErr := env.Provider.DryRun(ctx, actions, explicitPrefix)
	if dErr == nil {
		for _, w := range dry.Warnings {
			fmt.Fprintf(env.Err, "%s %s\n", st.render(st.warn, "Warning :"), w)
		}
		if len(dry.BlockingErrors) > 0 {
			return fmt.Errorf("%s", strings.Join(dry.BlockingErrors, "; "))
		}
		if dry.NetDownloadBytes > 0 || dry.NetInstalledDeltaBytes != 0 {
			fmt.Fprintf(env.Out, "%s %d item(s) · Download %s · Net Delta %s\n",
				st.render(st.muted, "Plan    :"),
				len(dry.Items),
				arch.FormatBytes(dry.NetDownloadBytes),
				arch.FormatBytes(dry.NetInstalledDeltaBytes),
			)
		}
	}

	specs, err := env.Provider.BuildTx(actions, opts.Interactive, explicitPrefix)
	if err != nil {
		return err
	}
	var stopped bool
	specs, stopped, err = applyOmarchyUpdateGuard(opts, env, specs, st)
	if err != nil {
		return err
	}
	if stopped {
		return nil
	}
	plan := txPlanInfo{
		OpName:    "install",
		Targets:   targets,
		Planned:   planned,
		Actions:   actions,
		DryRun:    dry,
		HasDryRun: dErr == nil,
	}
	if err := executeSpecs(ctx, specs, plan, opts, env, st); err != nil {
		return err
	}
	if !opts.DryRun && env.CacheStore != nil {
		_ = env.CacheStore.Invalidate()
	}
	return nil
}

func runRemove(ctx context.Context, opts Options, env Env, sourceFilter string, repos []backend.RepoInfo, st styler) error {
	inst, err := env.Provider.ListInstalled(ctx)
	if err != nil {
		return err
	}
	primaryID := primaryBackendID(env.Provider)
	if len(opts.Args) == 0 || opts.Fzf {
		pool := filterBySource(inst, sourceFilter)
		chosenTargets, pErr := pickPackagesInteractive(
			ctx,
			"Select installed package(s) to remove",
			"Remove> ",
			strings.Join(opts.Args, " "),
			pool,
			primaryID,
			repos,
			opts,
			env,
			st,
		)
		if pErr != nil {
			return pErr
		}
		opts.Args = chosenTargets
	}
	chosen, err := resolveInstalledTargets(opts.Args, inst, sourceFilter, primaryID, repos, env.Config, opts.Interactive, env.In, env.Out, st)
	if err != nil {
		return err
	}

	var protected []backend.Package
	for _, p := range chosen {
		if p.Protected {
			protected = append(protected, p)
		}
	}
	if len(protected) > 0 {
		var names []string
		for _, p := range protected {
			rsn := p.ProtectReason
			if rsn == "" {
				rsn = "core system package"
			}
			names = append(names, fmt.Sprintf("%s (%s)", sourceLabel(p), rsn))
		}
		if !opts.Interactive && !opts.DryRun {
			return fmt.Errorf("refusing to remove protected package(s): %s; pass -i / --interactive to override", strings.Join(names, ", "))
		}
		fmt.Fprintf(env.Err, "%s Protected core package(s): %s\n", st.render(st.err, "WARNING :"), strings.Join(names, ", "))
		if !opts.DryRun && !confirmExactWord("Type CONFIRM to remove protected package(s): ", "CONFIRM", env.In, env.Out) {
			return fmt.Errorf("cancelled")
		}
	}

	actions := make([]backend.TxAction, 0, len(chosen))
	var targets, planned []string
	for _, p := range chosen {
		fmt.Fprintf(env.Out, "%s %s %s\n", st.render(st.muted, "Remove  :"), st.render(st.warn, sourceLabel(p)), p.Version)
		actions = append(actions, backend.TxAction{
			Op:          backend.OpRemove,
			Pkg:         p,
			RemoveFlags: env.Config.General.RemoveFlags,
		})
		targets = append(targets, "remove:"+p.Key.Target(true))
		planned = append(planned, p.Key.Name)
	}

	dry, dErr := env.Provider.DryRun(ctx, actions, env.Config.Priorities.ExplicitRepoPrefix)
	if dErr == nil {
		for _, w := range dry.Warnings {
			fmt.Fprintf(env.Err, "%s %s\n", st.render(st.warn, "Warning :"), w)
		}
		if len(dry.Items) > len(actions) {
			fmt.Fprintf(env.Out, "%s %d total package(s) will be removed (including dependencies)\n", st.render(st.muted, "Cascade :"), len(dry.Items))
		}
	}

	if opts.Interactive && !opts.DryRun && len(protected) == 0 {
		if !confirmYesNo("Proceed with removal? [y/N]: ", env.In, env.Out) {
			return fmt.Errorf("cancelled")
		}
	}

	specs, err := env.Provider.BuildTx(actions, opts.Interactive, env.Config.Priorities.ExplicitRepoPrefix)
	if err != nil {
		return err
	}
	plan := txPlanInfo{
		OpName:    "remove",
		Targets:   targets,
		Planned:   planned,
		Actions:   actions,
		DryRun:    dry,
		HasDryRun: dErr == nil,
	}
	if err := executeSpecs(ctx, specs, plan, opts, env, st); err != nil {
		return err
	}
	if !opts.DryRun && env.CacheStore != nil {
		_ = env.CacheStore.Invalidate()
	}
	return nil
}

func runUpdate(ctx context.Context, opts Options, env Env, sourceFilter string, st styler) error {
	backendFilter := ""
	if isBackendID(sourceFilter) {
		backendFilter = strings.ToLower(sourceFilter)
	}
	var pendingCount int
	var plannedNames []string
	var plannedDL int64
	ups, err := env.Provider.ListUpdates(ctx)
	if err == nil {
		var filtered []backend.UpdateItem
		for _, u := range ups {
			if backendFilter != "" && !strings.EqualFold(u.Key.Backend, backendFilter) {
				continue
			}
			filtered = append(filtered, u)
			plannedNames = append(plannedNames, u.Key.Name)
			plannedDL += u.DownloadSize
		}
		pendingCount = len(filtered)
		if len(filtered) > 0 {
			fmt.Fprintf(env.Out, "%s (%d package(s)):\n", st.render(st.sec, "Pending Updates"), len(filtered))
			for _, u := range filtered[:min(15, len(filtered))] {
				fmt.Fprintf(env.Out, "  %-30s %-18s -> %s [%s]\n", u.Key.Name, u.CurrentVersion, st.render(st.ok, u.NewVersion), u.Key.Backend)
			}
			if len(filtered) > 15 {
				fmt.Fprintf(env.Out, "  ... and %d more\n", len(filtered)-15)
			}
		}
	}

	var specs []backend.CommandSpec
	if mp, ok := env.Provider.(*backend.MultiProvider); ok && backendFilter != "" {
		specs, err = mp.BuildSystemUpgradeFor(ctx, backendFilter, opts.Interactive)
	} else {
		specs, err = env.Provider.BuildSystemUpgrade(opts.Interactive)
	}
	if err != nil {
		return err
	}
	var stopped bool
	specs, stopped, err = applyOmarchyUpdateGuard(opts, env, specs, st)
	if err != nil {
		return err
	}
	if stopped {
		return nil
	}
	plan := txPlanInfo{
		OpName:             "system-upgrade",
		Targets:            []string{"system-upgrade"},
		Planned:            plannedNames,
		PendingUpdateCount: pendingCount,
		DryRun:             backend.DryRunResult{NetDownloadBytes: plannedDL},
		HasDryRun:          plannedDL > 0,
	}
	if err := executeSpecs(ctx, specs, plan, opts, env, st); err != nil {
		return err
	}
	if !opts.DryRun && env.CacheStore != nil {
		_ = env.CacheStore.Invalidate()
	}
	return nil
}

func applyOmarchyUpdateGuard(opts Options, env Env, specs []backend.CommandSpec, st styler) ([]backend.CommandSpec, bool, error) {
	if !env.Caps.HasOmarchyGuard || !specsTriggerOmarchyGuard(specs) {
		return specs, false, nil
	}
	if !opts.BypassOmarchyHook {
		w := env.Err
		if opts.DryRun || w == nil {
			w = env.Out
		}
		fmt.Fprintln(w, st.render(st.warn, "Omarchy Update Guard Active (00-omarchy-update-guard.hook)"))
		fmt.Fprintln(w, "  Direct pacman/yay -Syu upgrades abort during pre-transaction hooks on Omarchy.")
		fmt.Fprintln(w, "  Use `omarchy update` so snapshots, keyrings, migrations, plugins, and mise run together.")
		fmt.Fprintf(w, "  To bypass the hook intentionally: rig update --bypass-omarchy-hook\n")
		if opts.DryRun {
			return specs, true, nil
		}
		return specs, true, &ExitError{Code: 1, Err: fmt.Errorf("system update stopped by Omarchy update hook (run 'omarchy update' or pass --bypass-omarchy-hook)")}
	}
	return backend.WithOmarchyBypass(specs), false, nil
}

func specsTriggerOmarchyGuard(specs []backend.CommandSpec) bool {
	for _, s := range specs {
		if s.Name != "pacman" && s.Name != "yay" && s.Name != "paru" {
			continue
		}
		hasSync := false
		hasSysupgrade := false
		for _, a := range s.Args {
			switch {
			case a == "--sync":
				hasSync = true
			case a == "--sysupgrade":
				hasSysupgrade = true
			case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--"):
				if strings.ContainsRune(a, 'S') {
					hasSync = true
				}
				if strings.ContainsRune(a, 'u') {
					hasSysupgrade = true
				}
			}
		}
		if hasSync && hasSysupgrade {
			return true
		}
	}
	return false
}

func runSearch(ctx context.Context, opts Options, env Env, sourceFilter string, repos []backend.RepoInfo, st styler) error {
	avail, _, _, _, err := loadCatalog(ctx, env, sourceFilter, repos, opts.Sync, true)
	if err != nil {
		return err
	}
	query := strings.Join(opts.Args, " ")
	filterOpts := searchFilterFromCLI(opts, sourceFilter, env.Config.Priorities.PreferredRepo)
	idx := search.NewIndex(avail)
	matches := idx.Search(ctx, query, filterOpts)
	if len(matches) == 0 {
		fmt.Fprintln(env.Out, st.render(st.muted, "No matching packages found."))
		return nil
	}

	tw := tabwriter.NewWriter(env.Out, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
		st.render(st.muted, "REPO"),
		st.render(st.muted, "S"),
		st.render(st.muted, "PACKAGE"),
		st.render(st.muted, "VERSION"),
		st.render(st.muted, "DESCRIPTION"),
	)
	limit := min(200, len(matches))
	for _, m := range matches[:limit] {
		p := avail[m.Index]
		repoTag := p.Key.Repo
		if repoTag == "" {
			repoTag = p.Key.Backend
		}
		fmt.Fprintf(tw, "[%s]\t%s\t%s\t%s\t%s\n",
			repoTag,
			statusIcon(st, p),
			p.Key.Name,
			truncateCell(p.Version, 22),
			truncateCell(p.Description, 64),
		)
	}
	_ = tw.Flush()
	if len(matches) > limit {
		fmt.Fprintf(env.Out, "\nShowing %d of %d matches (narrow query or filter by --source).\n", limit, len(matches))
	} else {
		fmt.Fprintf(env.Out, "\nFound %d match(es).\n", len(matches))
	}
	return nil
}

func runInfo(ctx context.Context, opts Options, env Env, sourceFilter string, repos []backend.RepoInfo, st styler) error {
	if opts.OnlyInstalled && sourceFilter == "" {
		sourceFilter = "installed"
	}
	if len(opts.Args) == 1 && !opts.Fzf && !opts.Sync && !opts.Interactive {
		if tryFastInfo(ctx, opts.Args[0], env, sourceFilter, st) {
			return nil
		}
	}

	avail, _, loadedRepos, fromCache, err := loadCatalog(ctx, env, sourceFilter, repos, opts.Sync, true)
	if err != nil {
		return err
	}
	primaryID := primaryBackendID(env.Provider)
	if len(opts.Args) == 0 || opts.Fzf {
		pool := filterBySource(avail, sourceFilter)
		chosenTargets, pErr := pickPackagesInteractive(
			ctx,
			"Select package(s) to inspect",
			"Info> ",
			strings.Join(opts.Args, " "),
			pool,
			primaryID,
			loadedRepos,
			opts,
			env,
			st,
		)
		if pErr != nil {
			return pErr
		}
		opts.Args = chosenTargets
	}
	for idx, raw := range opts.Args {
		if idx > 0 {
			fmt.Fprintln(env.Out, strings.Repeat("─", 56))
		}
		chosen, alts, rErr := resolveInstallCandidates(ctx, raw, avail, sourceFilter, primaryID, loadedRepos, env.Config, opts.Interactive, env.In, env.Out, st)
		if rErr != nil && fromCache && !opts.Sync {
			freshAvail, _, freshRepos, _, fErr := loadCatalog(ctx, env, sourceFilter, loadedRepos, true, true)
			if fErr == nil && len(freshAvail) > 0 {
				avail = freshAvail
				loadedRepos = freshRepos
				fromCache = false
				chosen, alts, rErr = resolveInstallCandidates(ctx, raw, avail, sourceFilter, primaryID, loadedRepos, env.Config, opts.Interactive, env.In, env.Out, st)
			}
		}
		if rErr != nil {
			pt := parseTarget(raw)
			if (sourceFilter == "aur" || pt.BackendHint == "aur") && env.Caps.IsArchBased() {
				if pkg, iErr := env.Provider.Inspect(ctx, backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: pt.Name}); iErr == nil && pkg.Key.Name != "" {
					chosen = pkg
					alts = nil
					rErr = nil
				}
			}
		}
		if rErr != nil {
			return rErr
		}
		full, iErr := env.Provider.Inspect(ctx, chosen.Key)
		if iErr == nil && full.Key.Name != "" {
			chosen = full
		}
		printPackageInfo(env.Out, st, chosen, alts)
	}
	return nil
}

func tryFastInfo(ctx context.Context, raw string, env Env, sourceFilter string, st styler) bool {
	if env.Provider == nil {
		return false
	}
	pt := parseTarget(raw)
	if strings.TrimSpace(pt.Name) == "" {
		return false
	}

	targetBackend := pt.BackendHint
	if targetBackend == "" && isBackendID(sourceFilter) {
		targetBackend = sourceFilter
	}
	primaryID := primaryBackendID(env.Provider)

	// Fast path 1: direct backend Inspect when backend or repo is known (avoids loading 140k GOB).
	if targetBackend != "" {
		prov := env.Provider
		if mp, ok := env.Provider.(*backend.MultiProvider); ok {
			prov = mp.ProviderForBackend(ctx, targetBackend)
		}
		if prov != nil && (prov.ID() == targetBackend || targetBackend != "") {
			pkg, err := prov.Inspect(ctx, backend.PkgKey{
				Backend: targetBackend,
				Repo:    pt.RepoHint,
				Scope:   pt.ScopeHint,
				Name:    pt.Name,
			})
			if err == nil && pkg.Key.Name != "" && (pkg.DetailLoaded || pkg.Version != "") {
				printPackageInfo(env.Out, st, pkg, nil)
				return true
			}
		}
	}

	// Fast path 2: read cached catalog metadata without spawning ListInstalled subprocesses.
	if env.CacheStore != nil {
		if snap, ok, _ := env.CacheStore.Load(); ok && (len(snap.Available) > 0 || len(snap.Installed) > 0) {
			if sourceFilter == "installed" && len(snap.Installed) > 0 {
				if chosenInst, altsInst, iErr := resolveInstallCandidates(ctx, raw, snap.Installed, "", primaryID, snap.Repos, env.Config, false, env.In, env.Out, st); iErr == nil {
					if full, err := env.Provider.Inspect(ctx, chosenInst.Key); err == nil && full.Key.Name != "" {
						chosenInst = full
					}
					printPackageInfo(env.Out, st, chosenInst, altsInst)
					return true
				}
			}
			pool := snap.Available
			chosen, alts, rErr := resolveInstallCandidates(ctx, raw, pool, sourceFilter, primaryID, snap.Repos, env.Config, false, env.In, env.Out, st)
			if rErr == nil {
				if full, iErr := env.Provider.Inspect(ctx, chosen.Key); iErr == nil && full.Key.Name != "" {
					chosen = full
				}
				printPackageInfo(env.Out, st, chosen, alts)
				return true
			}
			// Also check cached installed packages (useful for `remove` or foreign AUR packages).
			if len(snap.Installed) > 0 {
				if chosenInst, altsInst, iErr := resolveInstallCandidates(ctx, raw, snap.Installed, sourceFilter, primaryID, snap.Repos, env.Config, false, env.In, env.Out, st); iErr == nil {
					if full, err := env.Provider.Inspect(ctx, chosenInst.Key); err == nil && full.Key.Name != "" {
						chosenInst = full
					}
					printPackageInfo(env.Out, st, chosenInst, altsInst)
					return true
				}
			}
		}
	}

	// Fast path 3: fallback to direct native primary backend Inspect when no cache exists yet.
	if sourceFilter == "" && primaryID != "" && pt.BackendHint == "" {
		if prov := providerByID(ctx, env.Provider, primaryID); prov != nil {
			if pkg, err := prov.Inspect(ctx, backend.PkgKey{Backend: primaryID, Repo: pt.RepoHint, Name: pt.Name}); err == nil && pkg.Key.Name != "" && (pkg.DetailLoaded || pkg.Version != "") {
				printPackageInfo(env.Out, st, pkg, nil)
				return true
			}
		}
	}

	return false
}

func providerByID(ctx context.Context, p backend.PackageProvider, id string) backend.PackageProvider {
	if p == nil || id == "" {
		return nil
	}
	if mp, ok := p.(*backend.MultiProvider); ok {
		return mp.ProviderForBackend(ctx, id)
	}
	if p.ID() == id {
		return p
	}
	return nil
}

func printPackageInfo(w io.Writer, st styler, p backend.Package, alts []backend.Package) {
	fmt.Fprintf(w, "%s\n", st.render(st.sec, sourceLabel(p)))
	writeKV := func(k, v string) {
		if strings.TrimSpace(v) == "" {
			return
		}
		fmt.Fprintf(w, "  %-14s %s\n", st.render(st.muted, k+":"), v)
	}
	writeKV("Version", p.Version)
	status := "Not installed"
	if p.Installed {
		status = "Installed"
		if p.InstalledVersion != "" && p.InstalledVersion != p.Version {
			status = fmt.Sprintf("Installed (%s -> %s available)", p.InstalledVersion, p.Version)
		}
		if p.Orphan {
			status += " [orphan]"
		}
		if p.Protected {
			status += " [protected]"
		}
	}
	writeKV("Status", status)
	writeKV("Backend", p.Key.Backend)
	writeKV("Repository", p.Key.Repo)
	writeKV("Scope", p.Key.Scope)
	writeKV("Arch", p.Architecture)
	if p.DownloadSize > 0 {
		writeKV("Download Size", arch.FormatBytes(p.DownloadSize))
	}
	if p.InstalledSize > 0 {
		writeKV("Installed Size", arch.FormatBytes(p.InstalledSize))
	}
	writeKV("Description", p.Description)
	writeKV("URL", p.URL)
	writeKV("License", strings.Join(p.Licenses, ", "))
	writeKV("Maintainer", p.Maintainer)
	writeKV("Packager", p.Packager)
	if len(p.DependsOn) > 0 {
		writeKV("Depends On", strings.Join(p.DependsOn, ", "))
	}
	if len(p.RequiredBy) > 0 {
		writeKV("Required By", strings.Join(p.RequiredBy, ", "))
	}
	if p.FileCount > 0 {
		writeKV("Files", fmt.Sprintf("%d installed file(s)", p.FileCount))
	}
	if len(alts) > 0 {
		var altNames []string
		for _, a := range alts {
			altNames = append(altNames, sourceLabel(a)+" ("+a.Version+")")
		}
		writeKV("Also In", strings.Join(altNames, ", "))
	}
}

func runList(ctx context.Context, opts Options, env Env, sourceFilter string, st styler) error {
	if opts.OnlyUpdates {
		ups, err := env.Provider.ListUpdates(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(env.Out, 0, 2, 2, ' ', 0)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", "PACKAGE", "REPO", "BACKEND", "CURRENT", "NEW")
		count := 0
		srcLower := strings.ToLower(strings.TrimSpace(sourceFilter))
		for _, u := range ups {
			if srcLower != "" && srcLower != "all" && srcLower != "updates" && srcLower != "installed" &&
				!strings.EqualFold(u.Key.Backend, srcLower) && !strings.EqualFold(stripRepoScope(u.Key.Repo), srcLower) {
				continue
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", u.Key.Name, u.Key.Repo, u.Key.Backend, u.CurrentVersion, st.render(st.ok, u.NewVersion))
			count++
		}
		_ = tw.Flush()
		if count == 0 {
			fmt.Fprintln(env.Out, st.render(st.muted, "System is up to date (0 pending updates)."))
		} else {
			fmt.Fprintf(env.Out, "\n%d pending update(s).\n", count)
		}
		return nil
	}

	inst, err := env.Provider.ListInstalled(ctx)
	if err != nil {
		return err
	}
	var filtered []backend.Package
	for _, p := range inst {
		if !matchesSourceFilter(p, sourceFilter) {
			continue
		}
		if opts.OnlyOrphans && !p.Orphan {
			continue
		}
		if opts.OnlyExplicit && p.Reason != backend.ReasonExplicit {
			continue
		}
		if opts.OnlyForeign && !p.Foreign {
			continue
		}
		filtered = append(filtered, p)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Key.Name != filtered[j].Key.Name {
			return filtered[i].Key.Name < filtered[j].Key.Name
		}
		return filtered[i].Key.Backend < filtered[j].Key.Backend
	})
	if len(filtered) == 0 {
		fmt.Fprintln(env.Out, st.render(st.muted, "No matching packages found."))
		return nil
	}

	tw := tabwriter.NewWriter(env.Out, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", "REPO", "PACKAGE", "VERSION", "REASON")
	for _, p := range filtered {
		rsn := string(p.Reason)
		if p.Orphan {
			rsn += " (orphan)"
		}
		if p.Protected {
			rsn += " [protected]"
		}
		fmt.Fprintf(tw, "[%s]\t%s\t%s\t%s\n", p.Key.Repo, p.Key.Name, p.Version, strings.TrimSpace(rsn))
	}
	_ = tw.Flush()
	fmt.Fprintf(env.Out, "\n%d package(s).\n", len(filtered))
	return nil
}

func isBenignNoCleanupError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no unused") ||
		strings.Contains(msg, "no unneeded") ||
		strings.Contains(msg, "no orphan") ||
		strings.Contains(msg, "no installed flatpak") ||
		strings.Contains(msg, "no disabled snap") ||
		strings.Contains(msg, "alpine apk removes unused")
}

func runOrphans(ctx context.Context, opts Options, env Env, sourceFilter string, st styler) error {
	inst, err := env.Provider.ListInstalled(ctx)
	if err != nil {
		return err
	}
	var orphans []string
	for _, p := range inst {
		if p.Orphan && !p.Protected {
			if sourceFilter != "" && !matchesSourceFilter(p, sourceFilter) {
				continue
			}
			orphans = append(orphans, p.Key.Name)
		}
	}
	if len(orphans) > 0 {
		fmt.Fprintf(env.Out, "%s (%d): %s\n", st.render(st.sec, "Orphan Packages"), len(orphans), strings.Join(orphans, ", "))
		if opts.Interactive && !opts.DryRun && !confirmYesNo("Remove unused orphan packages? [y/N]: ", env.In, env.Out) {
			return fmt.Errorf("cancelled")
		}
	}

	cleanupSource := sourceFilter
	if cleanupSource != "" && !strings.EqualFold(cleanupSource, "all") && !isBackendID(cleanupSource) {
		cleanupSource = primaryBackendID(env.Provider)
	}
	if strings.EqualFold(cleanupSource, "snap") {
		return fmt.Errorf("snap handles dependencies internally via base snaps (use '%s clean-cache --snap' to remove disabled revisions)", appmeta.Name)
	}

	var specs []backend.CommandSpec
	if mp, ok := env.Provider.(*backend.MultiProvider); ok {
		specs, err = mp.BuildCleanupOrphansForSource(ctx, cleanupSource, orphans, opts.Interactive)
	} else {
		specs, err = env.Provider.BuildCleanupOrphans(orphans, opts.Interactive)
	}
	if err != nil {
		if len(orphans) == 0 && isBenignNoCleanupError(err) {
			fmt.Fprintln(env.Out, st.render(st.muted, "No unused orphan packages or runtimes found."))
			return nil
		}
		return err
	}
	targets := orphans
	if len(targets) == 0 {
		targets = []string{"clean-orphans"}
	}
	if err := executeSpecs(ctx, specs, txPlanInfo{
		OpName:  "cleanup-orphans",
		Targets: targets,
		Planned: orphans,
	}, opts, env, st); err != nil {
		return err
	}
	if !opts.DryRun && env.CacheStore != nil {
		_ = env.CacheStore.Invalidate()
	}
	return nil
}

func runCleanCache(ctx context.Context, opts Options, env Env, sourceFilter string, st styler) error {
	cleanupSource := sourceFilter
	if cleanupSource != "" && !strings.EqualFold(cleanupSource, "all") && !isBackendID(cleanupSource) {
		cleanupSource = primaryBackendID(env.Provider)
	}
	mode := backend.CacheCleanSmart
	if opts.FullClean {
		mode = backend.CacheCleanFull
	}
	var (
		specs []backend.CommandSpec
		err   error
	)
	if mp, ok := env.Provider.(*backend.MultiProvider); ok {
		specs, err = mp.BuildCleanupCacheForSource(ctx, cleanupSource, mode, opts.Interactive)
	} else if dc, ok := env.Provider.(backend.DeepCacheCleaner); ok {
		specs, err = dc.BuildCleanupCacheMode(mode, opts.Interactive)
	} else {
		specs, err = env.Provider.BuildCleanupCache(opts.Interactive)
	}
	if err != nil {
		if isBenignNoCleanupError(err) {
			fmt.Fprintln(env.Out, st.render(st.muted, err.Error()+"."))
			return nil
		}
		return err
	}
	if err := executeSpecs(ctx, specs, txPlanInfo{
		OpName:  "cleanup-cache",
		Targets: []string{"clean-cache"},
	}, opts, env, st); err != nil {
		return err
	}
	if mode == backend.CacheCleanFull && !opts.DryRun && env.CacheStore != nil {
		_ = env.CacheStore.Invalidate()
	}
	return nil
}

func runReinstall(ctx context.Context, opts Options, env Env, repos []backend.RepoInfo, st styler) error {
	rp, ok := env.Provider.(backend.ReinstallProvider)
	if !ok {
		return fmt.Errorf("native package reinstallation is not supported on %s", env.Caps.OS.PrettyName)
	}
	inst, err := env.Provider.ListInstalled(ctx)
	if err != nil {
		return err
	}
	primaryID := primaryBackendID(env.Provider)
	var nativePool []backend.Package
	for _, p := range inst {
		if !p.Foreign && (primaryID == "" || p.Key.Backend == primaryID) {
			nativePool = append(nativePool, p)
		}
	}
	if len(opts.Args) == 0 || opts.Fzf {
		chosenTargets, pErr := pickPackagesInteractive(
			ctx,
			"Select native package(s) to reinstall",
			"Reinstall> ",
			strings.Join(opts.Args, " "),
			nativePool,
			primaryID,
			repos,
			opts,
			env,
			st,
		)
		if pErr != nil {
			return pErr
		}
		opts.Args = chosenTargets
	}
	chosen, err := resolveInstalledTargets(opts.Args, nativePool, "", primaryID, repos, env.Config, opts.Interactive, env.In, env.Out, st)
	if err != nil {
		// Provide an actionable source message if target exists in a non-native backend/AUR.
		if nonNative, nErr := resolveInstalledTargets(opts.Args, inst, "", primaryID, repos, env.Config, false, env.In, env.Out, st); nErr == nil {
			for _, p := range nonNative {
				if p.Foreign || (primaryID != "" && p.Key.Backend != primaryID) {
					return fmt.Errorf("package %q belongs to %s (%s); reinstall only applies to native OS packages",
						p.Key.Name, p.Key.Backend, p.Key.Repo)
				}
			}
		}
		return err
	}
	names := make([]string, 0, len(chosen))
	for _, p := range chosen {
		if p.Foreign || (primaryID != "" && p.Key.Backend != primaryID) {
			return fmt.Errorf("package %q belongs to %s (%s); reinstall only applies to native OS packages",
				p.Key.Name, p.Key.Backend, p.Key.Repo)
		}
		names = append(names, p.Key.Name)
	}
	specs, err := rp.BuildReinstall(names, opts.Interactive)
	if err != nil {
		return err
	}
	if opts.Interactive && !opts.DryRun && !confirmYesNo(fmt.Sprintf("Reinstall %d native package(s)? [y/N]: ", len(names)), env.In, env.Out) {
		return fmt.Errorf("cancelled")
	}
	return executeSpecs(ctx, specs, txPlanInfo{
		OpName:  "reinstall",
		Targets: names,
		Planned: names,
	}, opts, env, st)
}

func runReinstallAll(ctx context.Context, opts Options, env Env, st styler) error {
	var specs []backend.CommandSpec
	var names []string
	var err error
	if mp, ok := env.Provider.(*backend.MultiProvider); ok {
		specs, names, err = mp.BuildReinstallAll(ctx, nil, opts.Interactive)
	} else if rp, ok := env.Provider.(backend.ReinstallProvider); ok {
		inst, iErr := env.Provider.ListInstalled(ctx)
		if iErr != nil {
			return iErr
		}
		names = backend.NativeInstalledNames(primaryBackendID(env.Provider), inst)
		if len(names) == 0 && env.Provider.ID() != "apk" {
			return fmt.Errorf("no native installed packages found to reinstall")
		}
		specs, err = rp.BuildReinstall(names, opts.Interactive)
	} else {
		return fmt.Errorf("native package reinstallation is not supported on %s", env.Caps.OS.PrettyName)
	}
	if err != nil {
		return err
	}
	if len(names) > 0 {
		fmt.Fprintf(env.Out, "%s %d native package(s) prepared for reinstallation.\n", st.render(st.sec, "Reinstall All:"), len(names))
	}
	if opts.Interactive && !opts.DryRun && !confirmYesNo("Reinstall ALL native packages? [y/N]: ", env.In, env.Out) {
		return fmt.Errorf("cancelled")
	}
	return executeSpecs(ctx, specs, txPlanInfo{
		OpName:  "reinstall-all",
		Targets: []string{"reinstall-all"},
		Planned: names,
	}, opts, env, st)
}

func filterBySource(pkgs []backend.Package, sourceFilter string) []backend.Package {
	if sourceFilter == "" || strings.EqualFold(sourceFilter, "all") {
		return pkgs
	}
	var out []backend.Package
	for _, p := range pkgs {
		if matchesSourceFilter(p, sourceFilter) {
			out = append(out, p)
		}
	}
	return out
}

func runRepos(ctx context.Context, opts Options, env Env, repos []backend.RepoInfo, st styler) error {
	if env.RepoManager == nil {
		return fmt.Errorf("no repository manager available on %s", env.Caps.OS.PrettyName)
	}
	sub := "list"
	if len(opts.Args) > 0 {
		sub = strings.ToLower(opts.Args[0])
	}
	switch sub {
	case "list":
		if len(repos) == 0 {
			var err error
			repos, err = env.RepoManager.ListRepos(ctx)
			if err != nil {
				return err
			}
		}
		if len(repos) == 0 {
			fmt.Fprintln(env.Out, st.render(st.muted, "No configured repositories found."))
			return nil
		}
		tw := tabwriter.NewWriter(env.Out, 0, 2, 2, ' ', 0)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", "#", "REPOSITORY", "BACKEND", "PKGS", "SOURCE")
		for i, r := range repos {
			dir := r.Source
			if r.Detail != "" {
				dir = r.Detail
			}
			fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\n", i+1, r.ID, r.Backend, r.PackageCount, truncateCell(dir, 52))
		}
		_ = tw.Flush()
		if pref := env.Config.Priorities.PreferredRepo; pref != "" {
			fmt.Fprintf(env.Out, "\nPreferred Repo setting: %s\n", pref)
		}
		return nil
	case "backups":
		backups, err := env.RepoManager.ListBackups(ctx)
		if err != nil {
			return err
		}
		if len(backups) == 0 {
			fmt.Fprintln(env.Out, st.render(st.muted, "No repository config backups recorded yet."))
			return nil
		}
		tw := tabwriter.NewWriter(env.Out, 0, 2, 2, ' ', 0)
		fmt.Fprintf(tw, "%s\t%s\t%s\n", "ID", "TIMESTAMP", "SUMMARY")
		for _, bk := range backups {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", bk.ID, bk.Timestamp, bk.Summary)
		}
		_ = tw.Flush()
		return nil
	case "rollback":
		id := opts.Args[1]
		if opts.DryRun {
			fmt.Fprintf(env.Out, "%s Restore repository backup %q\n", st.render(st.warn, "[DRY-RUN]"), id)
			return nil
		}
		rbCtx := ctx
		err := env.RepoManager.RollbackBackup(rbCtx, id)
		if err != nil && os.Geteuid() != 0 && isElevationAuthErr(err) {
			hooks := resolveRunnerHooks(env.Hooks)
			if pw, pErr := promptSudoPasswordIfNeeded(ctx, hooks, []backend.CommandSpec{{NeedsRoot: true}}, env.Err, st); pErr == nil && pw != "" {
				rbCtx = backend.WithSudoPassword(ctx, pw)
				err = env.RepoManager.RollbackBackup(rbCtx, id)
			}
		}
		if env.Tracker != nil {
			status := "success"
			errMsg := ""
			if err != nil {
				status = "failed"
				errMsg = err.Error()
			}
			env.Tracker.RecordInstant("repo_rollback", "repo_rollback", "cli", status, appmeta.Name+" repos rollback "+id, []string{id}, nil, err == nil, errMsg)
		}
		if err != nil {
			if os.IsPermission(err) || isElevationAuthErr(err) {
				return fmt.Errorf("permission denied restoring %s (run with sudo %s --allow-root repos rollback %s or use the TUI): %w", id, appmeta.Name, id, err)
			}
			return err
		}
		fmt.Fprintf(env.Out, "%s Restored repository backup %q.\n", st.render(st.ok, "Success:"), id)
		if env.CacheStore != nil {
			_ = env.CacheStore.Invalidate()
		}
		return nil
	default:
		return fmt.Errorf("unknown repos subcommand %q", sub)
	}
}

func isElevationAuthErr(err error) bool {
	if err == nil {
		return false
	}
	lo := strings.ToLower(err.Error())
	return os.IsPermission(err) ||
		strings.Contains(lo, "permission denied") ||
		strings.Contains(lo, "a password is required") ||
		strings.Contains(lo, "elevated install") ||
		strings.Contains(lo, "authentication failure")
}

func searchFilterFromCLI(opts Options, sourceFilter, preferredRepo string) search.FilterOptions {
	var fo search.FilterOptions
	fo.OnlyInstalled = opts.OnlyInstalled
	fo.OnlyUpgradable = opts.OnlyUpdates
	fo.OnlyOrphan = opts.OnlyOrphans
	fo.OnlyExplicit = opts.OnlyExplicit
	fo.OnlyForeign = opts.OnlyForeign
	pref := strings.TrimSpace(preferredRepo)
	fo.PrioritizeZeroPrio = pref != "" && pref != "auto"
	switch strings.ToLower(strings.TrimSpace(sourceFilter)) {
	case "", "all":
	case "installed":
		fo.OnlyInstalled = true
	case "updates":
		fo.OnlyUpgradable = true
	case "not-installed", "notinstalled":
		fo.OnlyNotInst = true
	default:
		if isBackendID(sourceFilter) {
			fo.Backend = strings.ToLower(sourceFilter)
		} else {
			fo.Repo = strings.ToLower(stripRepoScope(sourceFilter))
		}
	}
	return fo
}

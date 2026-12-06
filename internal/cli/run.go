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

	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/cache"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/search"
)

// Env provides runtime dependencies injected by cmd/pkgmgr or unit tests.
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
	selected := 0
	pick := func(name string) {
		selected++
		source = name
	}
	if strings.TrimSpace(sourceFlag) != "" {
		pick(strings.ToLower(strings.TrimSpace(sourceFlag)))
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

	var repos []backend.RepoInfo
	if env.RepoManager != nil {
		repos, _ = env.RepoManager.ListRepos(ctx)
	}
	sourceFilter, note, err := ResolveSourceFlags(
		env.Caps, env.Config, env.ConfigPath, opts.Source,
		opts.Aur, opts.Flatpak, opts.Snap, opts.Pacman, opts.Apt, opts.Dnf, opts.Zypper, opts.Apk,
		repos,
	)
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
		return runOrphans(ctx, opts, env, st)
	case CmdCleanCache:
		return runCleanCache(ctx, opts, env, st)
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
			reconcileInstalledState(avail, inst)
		}
		avail = applyPreferredPriority(avail, loadedRepos, env.Config.Priorities.PreferredRepo)
		return avail, inst, loadedRepos, false, nil
	}

	if env.CacheStore != nil && !forceSync {
		if snap, ok, _ := env.CacheStore.Load(); ok && len(snap.Available) > 0 && snap.IsFresh(6*time.Hour, time.Now()) {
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
		reconcileInstalledState(avail, inst)
	}
	_ = primaryID
	avail = applyPreferredPriority(avail, loadedRepos, env.Config.Priorities.PreferredRepo)
	return avail, inst, loadedRepos, false, nil
}

func reconcileInstalledState(avail []backend.Package, inst []backend.Package) {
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
		dst.Protected = dst.Protected || ip.Protected
		dst.Orphan = dst.Orphan || ip.Orphan
		if dst.InstalledSize <= 0 && ip.InstalledSize > 0 {
			dst.InstalledSize = ip.InstalledSize
		}
		if dst.DownloadSize <= 0 && ip.DownloadSize > 0 {
			dst.DownloadSize = ip.DownloadSize
		}
	}
	for i := range avail {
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
			}
		}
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
		for _, u := range ups {
			if sourceFilter != "" && !strings.EqualFold(u.Key.Backend, sourceFilter) && !strings.EqualFold(stripRepoScope(u.Key.Repo), sourceFilter) {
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

func runOrphans(ctx context.Context, opts Options, env Env, st styler) error {
	inst, err := env.Provider.ListInstalled(ctx)
	if err != nil {
		return err
	}
	var orphans []string
	for _, p := range inst {
		if p.Orphan && !p.Protected {
			orphans = append(orphans, p.Key.Name)
		}
	}
	primaryID := primaryBackendID(env.Provider)
	if len(orphans) == 0 && (primaryID == "pacman" || primaryID == "") {
		fmt.Fprintln(env.Out, st.render(st.muted, "No unused orphan packages found."))
		return nil
	}
	if len(orphans) > 0 {
		fmt.Fprintf(env.Out, "%s (%d): %s\n", st.render(st.sec, "Orphan Packages"), len(orphans), strings.Join(orphans, ", "))
		if opts.Interactive && !opts.DryRun && !confirmYesNo("Remove unused orphan packages? [y/N]: ", env.In, env.Out) {
			return fmt.Errorf("cancelled")
		}
	}
	specs, err := env.Provider.BuildCleanupOrphans(orphans, opts.Interactive)
	if err != nil {
		return err
	}
	return executeSpecs(ctx, specs, txPlanInfo{
		OpName:  "cleanup-orphans",
		Targets: orphans,
		Planned: orphans,
	}, opts, env, st)
}

func runCleanCache(ctx context.Context, opts Options, env Env, st styler) error {
	specs, err := env.Provider.BuildCleanupCache(opts.Interactive)
	if err != nil {
		return err
	}
	return executeSpecs(ctx, specs, txPlanInfo{
		OpName:  "cleanup-cache",
		Targets: []string{"clean-cache"},
	}, opts, env, st)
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
	if len(opts.Args) == 0 || opts.Fzf {
		var nativePool []backend.Package
		for _, p := range inst {
			if !p.Foreign && (primaryID == "" || p.Key.Backend == primaryID) {
				nativePool = append(nativePool, p)
			}
		}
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
	chosen, err := resolveInstalledTargets(opts.Args, inst, "", primaryID, repos, env.Config, opts.Interactive, env.In, env.Out, st)
	if err != nil {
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
		if err := env.RepoManager.RollbackBackup(ctx, id); err != nil {
			if os.IsPermission(err) {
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

func searchFilterFromCLI(opts Options, sourceFilter, preferredRepo string) search.FilterOptions {
	var fo search.FilterOptions
	fo.OnlyInstalled = opts.OnlyInstalled
	fo.OnlyUpgradable = opts.OnlyUpdates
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

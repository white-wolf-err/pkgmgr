package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/cache"
)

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

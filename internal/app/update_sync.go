package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/search"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/views"
)

func (m Model) loadInitialCmd() tea.Cmd {
	return func() tea.Msg {
		if m.cacheStore == nil {
			return cacheLoadedMsg{ok: false}
		}
		snap, ok, _ := m.cacheStore.Load()
		return cacheLoadedMsg{snap: snap, ok: ok}
	}
}

func (m *Model) startPrimarySyncCmd() tea.Cmd {
	if m.syncing {
		return nil
	}
	return m.runPrimaryOrFullSync(false)
}

func (m *Model) forceSyncAfterMutationCmd() tea.Cmd {
	m.detailCache = make(map[string]backend.Package)
	if m.cacheStore != nil {
		_ = m.cacheStore.Invalidate()
	}
	return m.runPrimaryOrFullSync(true)
}

func (m *Model) runPrimaryOrFullSync(force bool) tea.Cmd {
	if force {
		m.syncGen++
	}
	gen := m.syncGen
	m.syncing = true
	if mp, ok := m.provider.(*backend.MultiProvider); ok {
		return tea.Batch(m.syncSpinner.Tick, func() tea.Msg {
			ctx := context.Background()
			avail, inst, repos, err := mp.ListPrimaryCatalog(ctx, m.repoManager)
			return primarySyncedMsg{
				gen:       gen,
				available: avail,
				installed: inst,
				repos:     repos,
				err:       err,
			}
		})
	}
	return tea.Batch(m.syncSpinner.Tick, m.execFullSyncCmd(gen))
}

func (m *Model) startSyncCmd() tea.Cmd {
	if m.syncing {
		return nil
	}
	m.syncing = true
	return tea.Batch(m.syncSpinner.Tick, m.execFullSyncCmd(m.syncGen))
}

func (m *Model) execFullSyncCmd(gen uint64) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		var (
			avail   []backend.Package
			inst    []backend.Package
			updates []backend.UpdateItem
			repos   []backend.RepoInfo
			backups []backend.BackupEntry
			err     error
		)
		if mp, ok := m.provider.(*backend.MultiProvider); ok {
			avail, inst, updates, repos, backups, err = mp.SyncAllFast(ctx, m.repoManager)
		} else {
			avail, err = m.provider.ListAvailable(ctx)
			if err == nil {
				inst, err = m.provider.ListInstalled(ctx)
			}
			if err == nil {
				updates, _ = m.provider.ListUpdates(ctx)
				repos, _ = m.repoManager.ListRepos(ctx)
				backups, _ = m.repoManager.ListBackups(ctx)
			}
		}
		if err != nil {
			return catalogSyncedMsg{gen: gen, err: err}
		}

		if m.cacheStore != nil {
			repoOrder := make([]string, len(repos))
			for i, r := range repos {
				repoOrder[i] = r.ID
			}
			_ = m.cacheStore.Save(cache.CatalogSnapshot{
				CreatedAt: time.Now().UTC(),
				DistroID:  m.caps.OS.ID,
				RepoOrder: repoOrder,
				Repos:     repos,
				Available: avail,
				Installed: inst,
				Updates:   updates,
			})
		}

		return catalogSyncedMsg{
			gen:       gen,
			available: avail,
			installed: inst,
			updates:   updates,
			repos:     repos,
			backups:   backups,
		}
	}
}

func (m *Model) applySnapshot(avail, inst []backend.Package, updates []backend.UpdateItem) {
	var prevAvailKey, prevInstKey, prevUpdKey backend.PkgKey
	if (m.installCursor > 0 || m.installOffset > 0) && m.installCursor < len(m.availMatches) {
		idx := m.availMatches[m.installCursor].Index
		if idx >= 0 && idx < len(m.available) {
			prevAvailKey = m.available[idx].Key
		}
	}
	if (m.removeCursor > 0 || m.removeOffset > 0) && m.removeCursor < len(m.instMatches) {
		idx := m.instMatches[m.removeCursor].Index
		if idx >= 0 && idx < len(m.installed) {
			prevInstKey = m.installed[idx].Key
		}
	}
	if (m.updatesCursor > 0 || m.updatesOffset > 0) && m.updatesCursor < len(m.updates) {
		prevUpdKey = m.updates[m.updatesCursor].Key
	}

	m.available = avail
	m.installed = inst
	m.applyPreferredRepoPriority()

	byName := make(map[string][]backend.Package, len(m.available))
	availMeta := make(map[string]backend.Package, len(m.available))
	for _, p := range m.available {
		byName[p.Key.Name] = append(byName[p.Key.Name], p)
		if p.Key.Repo != "" {
			availMeta[p.Key.Repo+"/"+p.Key.Name] = p
		}
		if _, exists := availMeta[p.Key.Name]; !exists {
			availMeta[p.Key.Name] = p
		}
	}
	m.byPkgName = byName

	enriched := make([]backend.UpdateItem, len(updates))
	copy(enriched, updates)
	for i := range enriched {
		u := &enriched[i]
		var match backend.Package
		var ok bool
		if u.Key.Repo != "" {
			match, ok = availMeta[u.Key.Repo+"/"+u.Key.Name]
		}
		if !ok {
			match, ok = availMeta[u.Key.Name]
		}
		if ok {
			if u.Description == "" {
				u.Description = match.Description
			}
			if u.DownloadSize <= 0 {
				u.DownloadSize = match.DownloadSize
			}
		}
	}
	m.updates = enriched

	instByKey := make(map[string]backend.Package, len(m.installed))
	instNativeByName := make(map[string]backend.Package, len(m.installed))
	instByBackendName := make(map[string]backend.Package, len(m.installed))
	updateByKey := make(map[string]backend.UpdateItem, len(m.updates))
	updateByName := make(map[string]backend.UpdateItem, len(m.updates))
	for _, u := range m.updates {
		updateByKey[u.Key.String()] = u
		if _, exists := updateByName[u.Key.Name]; !exists {
			updateByName[u.Key.Name] = u
		}
	}

	for i := range m.installed {
		ip := &m.installed[i]
		if _, ok := updateByKey[ip.Key.String()]; ok {
			ip.Upgradable = true
		} else if u, ok := updateByName[ip.Key.Name]; ok && (u.Key.Backend == "" || u.Key.Backend == ip.Key.Backend) {
			ip.Upgradable = true
		}
		instByKey[ip.Key.String()] = *ip
		if !ip.Foreign && ip.Key.Backend != "aur" && ip.Key.Backend != "flatpak" && ip.Key.Backend != "snap" {
			instNativeByName[ip.Key.Name] = *ip
		}
		if ip.Key.Backend != "" {
			instByBackendName[ip.Key.Backend+"\x00"+ip.Key.Name] = *ip
		}
	}

	// Reconcile Installed & Upgradable status onto m.available so both fresh
	// syncs and cached snapshots always show accurate status badges in Install.
	for i := range m.available {
		ap := &m.available[i]
		ap.Installed = false
		ap.InstalledVersion = ""
		ap.Upgradable = false
		var instPkg backend.Package
		var foundInst bool
		if ip, ok := instByKey[ap.Key.String()]; ok {
			instPkg, foundInst = ip, true
		} else if ap.Key.Backend == "aur" {
			if ip, ok := instByBackendName["aur\x00"+ap.Key.Name]; ok {
				instPkg, foundInst = ip, true
			}
		} else if ap.Key.Backend == "flatpak" || ap.Key.Backend == "snap" {
			if ip, ok := instByBackendName[ap.Key.Backend+"\x00"+ap.Key.Name]; ok && (ap.Key.Repo == "" || ip.Key.Repo == "" || ap.Key.Repo == ip.Key.Repo) {
				instPkg, foundInst = ip, true
			}
		} else if ip, ok := instNativeByName[ap.Key.Name]; ok {
			instPkg, foundInst = ip, true
		}

		if foundInst {
			ap.Installed = true
			if instPkg.InstalledVersion != "" {
				ap.InstalledVersion = instPkg.InstalledVersion
			} else if ap.InstalledVersion == "" {
				ap.InstalledVersion = instPkg.Version
			}
			if ap.Reason == backend.ReasonUnknown && instPkg.Reason != backend.ReasonUnknown {
				ap.Reason = instPkg.Reason
			}
			ap.Protected = ap.Protected || instPkg.Protected
			if ap.ProtectReason == "" {
				ap.ProtectReason = instPkg.ProtectReason
			}
			ap.Orphan = ap.Orphan || instPkg.Orphan
			if ap.InstalledSize <= 0 && instPkg.InstalledSize > 0 {
				ap.InstalledSize = instPkg.InstalledSize
			}
			if instPkg.Upgradable {
				if ap.Key.Backend == "pacman" && ap.Version != "" && ap.InstalledVersion != "" && ap.Version == ap.InstalledVersion {
					ap.Upgradable = false
				} else {
					ap.Upgradable = true
				}
			}
		}
		if ap.Installed {
			if u, ok := updateByKey[ap.Key.String()]; ok {
				if ap.Key.Backend != "pacman" || ap.Version == "" || ap.InstalledVersion == "" || ap.Version != ap.InstalledVersion {
					ap.Upgradable = true
				} else if u.NewVersion == ap.Version {
					ap.Upgradable = true
				}
			}
		}
	}

	m.refreshCatalogIndexesAndMatches()
	m.pruneStaleQueue()

	if prevAvailKey.Name != "" {
		m.installCursor = restoreMatchCursor(m.available, m.availMatches, prevAvailKey)
	} else {
		m.installCursor, m.installOffset = 0, 0
	}
	if prevInstKey.Name != "" {
		m.removeCursor = restoreMatchCursor(m.installed, m.instMatches, prevInstKey)
	} else {
		m.removeCursor, m.removeOffset = 0, 0
	}
	if prevUpdKey.Name != "" {
		restored := false
		for i, u := range m.updates {
			if u.Key == prevUpdKey || u.Key.Name == prevUpdKey.Name {
				m.updatesCursor = i
				restored = true
				break
			}
		}
		if !restored {
			m.updatesCursor, m.updatesOffset = 0, 0
		}
	} else {
		m.updatesCursor, m.updatesOffset = 0, 0
	}
	m.updateListLengthsAndClamp()
}

func (m *Model) refreshCatalogIndexesAndMatches() {
	if m.installCancel != nil {
		m.installCancel()
		m.installCancel = nil
	}
	if m.removeCancel != nil {
		m.removeCancel()
		m.removeCancel = nil
	}
	m.installGen++
	m.removeGen++
	m.availIdx = search.NewIndex(m.available)
	m.instIdx = search.NewIndex(m.installed)
	m.availMatches = m.availIdx.Search(context.Background(), m.installInput.Value(), m.syncInstallOpts())
	m.instMatches = m.filterRemoveMatches(context.Background(), m.removeInput.Value())
}

func (m *Model) pruneStaleQueue() {
	if len(m.queue) == 0 {
		return
	}
	instByKey := make(map[string]backend.Package, len(m.installed))
	instByBackendName := make(map[string]backend.Package, len(m.installed))
	for _, ip := range m.installed {
		instByKey[ip.Key.String()] = ip
		instByBackendName[ip.Key.Backend+"\x00"+ip.Key.Name] = ip
	}
	availByKey := make(map[string]backend.Package, len(m.available))
	for _, ap := range m.available {
		availByKey[ap.Key.String()] = ap
	}
	for k, a := range m.queue {
		switch a.Op {
		case backend.OpRemove:
			if _, ok := instByKey[a.Pkg.Key.String()]; ok {
				continue
			}
			if _, ok := instByBackendName[a.Pkg.Key.Backend+"\x00"+a.Pkg.Key.Name]; ok {
				continue
			}
			delete(m.queue, k)
		case backend.OpInstall:
			if ap, ok := availByKey[a.Pkg.Key.String()]; ok && ap.Installed && !ap.Upgradable {
				delete(m.queue, k)
			}
		}
	}
}

func filterUpdatesByInstalled(updates []backend.UpdateItem, inst []backend.Package) []backend.UpdateItem {
	if len(updates) == 0 {
		return nil
	}
	instNames := make(map[string]bool, len(inst))
	for _, p := range inst {
		instNames[p.Key.Name] = true
	}
	out := make([]backend.UpdateItem, 0, len(updates))
	for _, u := range updates {
		if instNames[u.Key.Name] {
			out = append(out, u)
		}
	}
	return out
}

func restoreMatchCursor(pkgs []backend.Package, matches []search.Match, prev backend.PkgKey) int {
	nameIdx := -1
	for i, mt := range matches {
		k := pkgs[mt.Index].Key
		if k == prev {
			return i
		}
		if nameIdx < 0 && k.Name == prev.Name {
			nameIdx = i
		}
	}
	if nameIdx >= 0 {
		return nameIdx
	}
	return 0
}

func (m *Model) runInstallSearchCmd() tea.Cmd {
	if m.availIdx == nil {
		return nil
	}
	if m.installCancel != nil {
		m.installCancel()
	}
	m.installGen++
	gen := m.installGen
	ctx, cancel := context.WithCancel(context.Background())
	m.installCancel = cancel
	q := m.installInput.Value()
	opts := m.syncInstallOpts()
	idx := m.availIdx
	return func() tea.Msg {
		matches := idx.Search(ctx, q, opts)
		return searchResultMsg{tab: components.TabInstall, gen: gen, matches: matches}
	}
}

func (m *Model) runRemoveSearchCmd() tea.Cmd {
	if m.instIdx == nil {
		return nil
	}
	if m.removeCancel != nil {
		m.removeCancel()
	}
	m.removeGen++
	gen := m.removeGen
	ctx, cancel := context.WithCancel(context.Background())
	m.removeCancel = cancel
	q := m.removeInput.Value()
	return func() tea.Msg {
		matches := m.filterRemoveMatches(ctx, q)
		return searchResultMsg{tab: components.TabRemove, gen: gen, matches: matches}
	}
}

func (m *Model) filterRemoveMatches(ctx context.Context, q string) []search.Match {
	opts := m.syncRemoveOpts()
	raw := m.instIdx.Search(ctx, q, opts)
	if views.RemoveFilterKind(m.removeFilter) != views.RemoveFilterOrphans {
		return raw
	}
	out := make([]search.Match, 0, len(raw))
	for _, match := range raw {
		if m.installed[match.Index].Orphan {
			out = append(out, match)
		}
	}
	return out
}

func (m *Model) inspectSelectedCmd() tea.Cmd {
	var pkg *backend.Package
	switch m.activeTab {
	case components.TabInstall:
		pkg = m.selectedInstallPkg()
	case components.TabRemove:
		pkg = m.selectedRemovePkg()
	case components.TabUpdates:
		pkg = m.selectedUpdatePkg()
	}
	if pkg == nil || pkg.DetailLoaded || m.provider == nil {
		return nil
	}
	if _, ok := m.detailCache[pkg.Key.String()]; ok {
		return nil
	}
	m.detailLoading = true
	key := pkg.Key
	return func() tea.Msg {
		full, err := m.provider.Inspect(context.Background(), key)
		return inspectLoadedMsg{pkg: full, err: err}
	}
}

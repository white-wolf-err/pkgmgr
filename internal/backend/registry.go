package backend

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// MultiProvider composes a primary OS package provider (pacman, apt, dnf, zypper, apk)
// with zero or more secondary source providers (AUR, Flatpak, Snap) behind PackageProvider.
type MultiProvider struct {
	primary PackageProvider
	extras  []PackageProvider
}

// NewMultiProvider constructs a unified PackageProvider delegating to primary and extras.
func NewMultiProvider(primary PackageProvider, extras ...PackageProvider) *MultiProvider {
	var cleanExtras []PackageProvider
	for _, ex := range extras {
		if ex != nil {
			cleanExtras = append(cleanExtras, ex)
		}
	}
	if primary == nil && len(cleanExtras) > 0 {
		primary = cleanExtras[0]
		cleanExtras = cleanExtras[1:]
	}
	return &MultiProvider{
		primary: primary,
		extras:  cleanExtras,
	}
}

func (m *MultiProvider) activeExtras(ctx context.Context) []PackageProvider {
	var out []PackageProvider
	for _, ex := range m.extras {
		if ex != nil && ex.Available(ctx) {
			out = append(out, ex)
		}
	}
	return out
}

func (m *MultiProvider) providerByID(id string) PackageProvider {
	if m.primary != nil && m.primary.ID() == id {
		return m.primary
	}
	for _, ex := range m.extras {
		if ex != nil && ex.ID() == id {
			return ex
		}
	}
	return m.primary
}

func (m *MultiProvider) ID() string {
	ctx := context.Background()
	if len(m.activeExtras(ctx)) == 0 && m.primary != nil {
		return m.primary.ID()
	}
	return "multi"
}

func (m *MultiProvider) DisplayName() string {
	ctx := context.Background()
	var names []string
	if m.primary != nil && m.primary.Available(ctx) {
		names = append(names, m.primary.DisplayName())
	}
	for _, ex := range m.activeExtras(ctx) {
		names = append(names, ex.DisplayName())
	}
	if len(names) == 0 {
		return "Package Manager"
	}
	return strings.Join(names, " + ")
}

func (m *MultiProvider) Available(ctx context.Context) bool {
	if m.primary != nil && m.primary.Available(ctx) {
		return true
	}
	return len(m.activeExtras(ctx)) > 0
}

// CheckLock forwards database lockfile checks to primary and active providers.
func (m *MultiProvider) CheckLock(ctx context.Context) LockInfo {
	if checker, ok := m.primary.(interface {
		CheckLock(context.Context) LockInfo
	}); ok {
		if info := checker.CheckLock(ctx); info.Locked {
			return info
		}
	}
	for _, ex := range m.activeExtras(ctx) {
		if checker, ok := ex.(interface {
			CheckLock(context.Context) LockInfo
		}); ok {
			if info := checker.CheckLock(ctx); info.Locked {
				return info
			}
		}
	}
	return LockInfo{}
}

// SetAURHelper updates the runtime AUR helper preference on any registered AUR provider.
func (m *MultiProvider) SetAURHelper(pref string) {
	for _, ex := range m.extras {
		if ex != nil && ex.ID() == "aur" {
			if setter, ok := ex.(interface{ SetHelperPref(string) }); ok {
				setter.SetHelperPref(pref)
			}
		}
	}
}

func (m *MultiProvider) ListAvailable(ctx context.Context) ([]Package, error) {
	extras := m.activeExtras(ctx)
	type result struct {
		pkgs []Package
		err  error
	}

	var wg sync.WaitGroup
	primaryRes := result{}
	if m.primary != nil && m.primary.Available(ctx) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			primaryRes.pkgs, primaryRes.err = m.primary.ListAvailable(ctx)
		}()
	}

	extraRes := make([]result, len(extras))
	for i, ex := range extras {
		wg.Add(1)
		go func(idx int, p PackageProvider) {
			defer wg.Done()
			extraRes[idx].pkgs, extraRes[idx].err = p.ListAvailable(ctx)
		}(i, ex)
	}
	wg.Wait()

	if primaryRes.err != nil && len(extras) == 0 {
		return nil, primaryRes.err
	}

	total := len(primaryRes.pkgs)
	for _, r := range extraRes {
		if r.err == nil {
			total += len(r.pkgs)
		}
	}
	out := make([]Package, 0, total)
	out = append(out, primaryRes.pkgs...)
	for _, r := range extraRes {
		if r.err == nil {
			out = append(out, r.pkgs...)
		}
	}
	return out, nil
}

func (m *MultiProvider) ListInstalled(ctx context.Context) ([]Package, error) {
	extras := m.activeExtras(ctx)
	type result struct {
		id   string
		pkgs []Package
		err  error
	}

	var wg sync.WaitGroup
	var primaryRes result
	if m.primary != nil && m.primary.Available(ctx) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			primaryRes.id = m.primary.ID()
			primaryRes.pkgs, primaryRes.err = m.primary.ListInstalled(ctx)
		}()
	}

	// Non-AUR extras (e.g. flatpak, snap) maintain their own installed package DBs.
	var ownExtras []PackageProvider
	var aurProv PackageProvider
	for _, ex := range extras {
		if ex.ID() == "aur" {
			aurProv = ex
		} else {
			ownExtras = append(ownExtras, ex)
		}
	}

	extraRes := make([]result, len(ownExtras))
	for i, ex := range ownExtras {
		wg.Add(1)
		go func(idx int, p PackageProvider) {
			defer wg.Done()
			extraRes[idx].id = p.ID()
			extraRes[idx].pkgs, extraRes[idx].err = p.ListInstalled(ctx)
		}(i, ex)
	}
	wg.Wait()

	if primaryRes.err != nil && len(ownExtras) == 0 {
		return nil, primaryRes.err
	}

	pkgs := make([]Package, 0, len(primaryRes.pkgs)+16)
	pkgs = append(pkgs, primaryRes.pkgs...)
	if aurProv != nil {
		if checker, ok := aurProv.(interface{ HasPackage(string) bool }); ok {
			for i := range pkgs {
				if pkgs[i].Foreign && checker.HasPackage(pkgs[i].Key.Name) {
					pkgs[i].Key.Backend = aurProv.ID()
					pkgs[i].Key.Repo = aurProv.ID()
				}
			}
		}
	}
	for _, r := range extraRes {
		if r.err == nil {
			pkgs = append(pkgs, r.pkgs...)
		}
	}
	return pkgs, nil
}

func (m *MultiProvider) ListUpdates(ctx context.Context) ([]UpdateItem, error) {
	extras := m.activeExtras(ctx)
	type result struct {
		id    string
		items []UpdateItem
		err   error
	}

	var wg sync.WaitGroup
	var primaryRes result
	if m.primary != nil && m.primary.Available(ctx) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			primaryRes.id = m.primary.ID()
			primaryRes.items, primaryRes.err = m.primary.ListUpdates(ctx)
		}()
	}

	extraRes := make([]result, len(extras))
	for i, ex := range extras {
		wg.Add(1)
		go func(idx int, p PackageProvider) {
			defer wg.Done()
			extraRes[idx].id = p.ID()
			extraRes[idx].items, extraRes[idx].err = p.ListUpdates(ctx)
		}(i, ex)
	}
	wg.Wait()

	if primaryRes.err != nil && len(extras) == 0 {
		return nil, primaryRes.err
	}

	primaryNames := make(map[string]struct{}, len(primaryRes.items))
	var out []UpdateItem
	for _, it := range primaryRes.items {
		primaryNames[it.Key.Name] = struct{}{}
		out = append(out, it)
	}
	for _, r := range extraRes {
		if r.err != nil {
			continue
		}
		for _, it := range r.items {
			if r.id == "aur" {
				if _, dup := primaryNames[it.Key.Name]; dup {
					continue
				}
				primaryNames[it.Key.Name] = struct{}{}
			}
			out = append(out, it)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Key.Name) < strings.ToLower(out[j].Key.Name)
	})
	return out, nil
}

func (m *MultiProvider) Inspect(ctx context.Context, key PkgKey) (Package, error) {
	target := m.providerByID(key.Backend)
	if target == nil {
		target = m.primary
	}
	pkg, err := target.Inspect(ctx, key)
	if err != nil && key.Backend == "aur" && m.primary != nil {
		return m.primary.Inspect(ctx, PkgKey{Backend: m.primary.ID(), Name: key.Name})
	}
	if err == nil && key.Backend == "aur" && m.primary != nil {
		if localPkg, lErr := m.primary.Inspect(ctx, PkgKey{Backend: m.primary.ID(), Name: key.Name}); lErr == nil && localPkg.Installed {
			pkg.Installed = true
			pkg.InstalledVersion = localPkg.InstalledVersion
			if pkg.InstalledVersion == "" {
				pkg.InstalledVersion = localPkg.Version
			}
			if localPkg.Reason != ReasonUnknown {
				pkg.Reason = localPkg.Reason
			}
			pkg.InstallDate = localPkg.InstallDate
			pkg.InstallScript = localPkg.InstallScript
			pkg.BackupFiles = localPkg.BackupFiles
			pkg.FileCount = localPkg.FileCount
			pkg.Binaries = localPkg.Binaries
			pkg.RequiredBy = localPkg.RequiredBy
			pkg.OptionalFor = localPkg.OptionalFor
			pkg.ValidatedBy = localPkg.ValidatedBy
			pkg.ExtendedData = localPkg.ExtendedData
		}
	}
	return pkg, err
}

func (m *MultiProvider) routeActions(actions []TxAction) (primaryActs []TxAction, byExtra map[string][]TxAction, hasSysUpgrade bool) {
	byExtra = make(map[string][]TxAction)
	primaryID := ""
	if m.primary != nil {
		primaryID = m.primary.ID()
	}
	for _, a := range actions {
		switch {
		case a.Op == OpSystemUpgrade:
			hasSysUpgrade = true
		case a.Op == OpRemove && (a.Pkg.Key.Backend == "" || a.Pkg.Key.Backend == primaryID || a.Pkg.Key.Backend == "aur"):
			primaryActs = append(primaryActs, a)
		case a.Pkg.Key.Backend != "" && a.Pkg.Key.Backend != primaryID:
			byExtra[a.Pkg.Key.Backend] = append(byExtra[a.Pkg.Key.Backend], a)
		default:
			primaryActs = append(primaryActs, a)
		}
	}
	return primaryActs, byExtra, hasSysUpgrade
}

func (m *MultiProvider) DryRun(ctx context.Context, actions []TxAction, explicitPrefix bool) (DryRunResult, error) {
	primaryActs, byExtra, hasSysUpgrade := m.routeActions(actions)
	if hasSysUpgrade {
		primaryActs = append(primaryActs, TxAction{Op: OpSystemUpgrade})
	}

	var merged DryRunResult
	mergeRes := func(r DryRunResult) {
		merged.Items = append(merged.Items, r.Items...)
		merged.NetDownloadBytes += r.NetDownloadBytes
		merged.NetInstalledDeltaBytes += r.NetInstalledDeltaBytes
		merged.Warnings = append(merged.Warnings, r.Warnings...)
		merged.BlockingErrors = append(merged.BlockingErrors, r.BlockingErrors...)
	}

	if len(primaryActs) > 0 && m.primary != nil && m.primary.Available(ctx) {
		r, err := m.primary.DryRun(ctx, primaryActs, explicitPrefix)
		if err != nil {
			return merged, err
		}
		mergeRes(r)
	}

	for _, ex := range m.activeExtras(ctx) {
		acts := append([]TxAction(nil), byExtra[ex.ID()]...)
		if hasSysUpgrade {
			if ex.ID() == "aur" {
				acts = append(acts, TxAction{Op: OpSystemUpgrade})
			} else if ups, uErr := ex.ListUpdates(ctx); uErr == nil && len(ups) > 0 {
				acts = append(acts, TxAction{Op: OpSystemUpgrade})
			}
		}
		if len(acts) == 0 {
			continue
		}
		r, err := ex.DryRun(ctx, acts, explicitPrefix)
		if err != nil {
			return merged, err
		}
		mergeRes(r)
	}

	return merged, nil
}

func (m *MultiProvider) BuildTx(actions []TxAction, interactive bool, explicitPrefix bool) ([]CommandSpec, error) {
	var removePrimary, primaryActs []TxAction
	byExtra := make(map[string][]TxAction)
	hasSysUpgrade := false
	primaryID := ""
	if m.primary != nil {
		primaryID = m.primary.ID()
	}

	for _, a := range actions {
		switch {
		case a.Op == OpSystemUpgrade:
			hasSysUpgrade = true
		case a.Op == OpRemove && (a.Pkg.Key.Backend == "" || a.Pkg.Key.Backend == primaryID || a.Pkg.Key.Backend == "aur"):
			removePrimary = append(removePrimary, a)
		case a.Pkg.Key.Backend != "" && a.Pkg.Key.Backend != primaryID:
			byExtra[a.Pkg.Key.Backend] = append(byExtra[a.Pkg.Key.Backend], a)
		default:
			primaryActs = append(primaryActs, a)
		}
	}

	ctx := context.Background()
	extras := m.activeExtras(ctx)
	var aurProv PackageProvider
	for _, ex := range extras {
		if ex.ID() == "aur" {
			hasHelper := true
			if hc, ok := ex.(interface{ HelperBinary() string }); ok {
				hasHelper = hc.HelperBinary() != ""
			}
			if hasHelper {
				aurProv = ex
			}
			break
		}
	}

	var cmds []CommandSpec
	// 1. Removals first on primary OS provider.
	if len(removePrimary) > 0 && m.primary != nil {
		specs, err := m.primary.BuildTx(removePrimary, interactive, explicitPrefix)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, specs...)
	}

	// 2. System upgrade + primary installs/upgrades.
	if hasSysUpgrade {
		if aurProv != nil {
			specs, err := aurProv.BuildSystemUpgrade(interactive)
			if err != nil {
				return nil, err
			}
			cmds = append(cmds, specs...)
			if len(primaryActs) > 0 && m.primary != nil {
				specs, err := m.primary.BuildTx(primaryActs, interactive, explicitPrefix)
				if err != nil {
					return nil, err
				}
				cmds = append(cmds, specs...)
			}
		} else if m.primary != nil {
			repoActs := append([]TxAction{{Op: OpSystemUpgrade}}, primaryActs...)
			specs, err := m.primary.BuildTx(repoActs, interactive, explicitPrefix)
			if err != nil {
				return nil, err
			}
			cmds = append(cmds, specs...)
		}
		for _, ex := range extras {
			if ex.ID() == "aur" {
				continue
			}
			if ups, uErr := ex.ListUpdates(ctx); uErr == nil && len(ups) > 0 {
				if specs, sErr := ex.BuildSystemUpgrade(interactive); sErr == nil {
					cmds = append(cmds, specs...)
				}
			}
		}
	} else if len(primaryActs) > 0 && m.primary != nil {
		specs, err := m.primary.BuildTx(primaryActs, interactive, explicitPrefix)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, specs...)
	}

	// 3. Extra backend actions (AUR, Flatpak, Snap) in deterministic order.
	handled := make(map[string]bool)
	for _, ex := range extras {
		id := ex.ID()
		if len(byExtra[id]) == 0 {
			continue
		}
		handled[id] = true
		specs, err := ex.BuildTx(byExtra[id], interactive, explicitPrefix)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, specs...)
	}
	for id, acts := range byExtra {
		if handled[id] || len(acts) == 0 {
			continue
		}
		targetProv := m.providerByID(id)
		specs, err := targetProv.BuildTx(acts, interactive, explicitPrefix)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, specs...)
	}
	return cmds, nil
}

func (m *MultiProvider) BuildSystemUpgrade(interactive bool) ([]CommandSpec, error) {
	ctx := context.Background()
	extras := m.activeExtras(ctx)
	var cmds []CommandSpec
	usedAUR := false
	for _, ex := range extras {
		if ex.ID() == "aur" {
			hasHelper := true
			if hc, ok := ex.(interface{ HelperBinary() string }); ok {
				hasHelper = hc.HelperBinary() != ""
			}
			if !hasHelper {
				break
			}
			specs, err := ex.BuildSystemUpgrade(interactive)
			if err != nil {
				return nil, err
			}
			cmds = append(cmds, specs...)
			usedAUR = true
			break
		}
	}
	if !usedAUR && m.primary != nil {
		specs, err := m.primary.BuildSystemUpgrade(interactive)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, specs...)
	}
	for _, ex := range extras {
		if ex.ID() == "aur" {
			continue
		}
		if ups, err := ex.ListUpdates(ctx); err == nil && len(ups) > 0 {
			if specs, sErr := ex.BuildSystemUpgrade(interactive); sErr == nil {
				cmds = append(cmds, specs...)
			}
		}
	}
	return cmds, nil
}

// PrimaryID returns the primary native OS backend identifier (e.g. "pacman", "apt").
func (m *MultiProvider) PrimaryID() string {
	if m.primary == nil {
		return ""
	}
	return m.primary.ID()
}

// PrimaryProvider returns the primary native OS PackageProvider (may be nil).
func (m *MultiProvider) PrimaryProvider() PackageProvider {
	return m.primary
}

// ProviderForBackend returns an available primary or extra provider by backend ID.
func (m *MultiProvider) ProviderForBackend(ctx context.Context, id string) PackageProvider {
	if m.primary != nil && m.primary.ID() == id && m.primary.Available(ctx) {
		return m.primary
	}
	return m.providerByID(id)
}

// BuildSystemUpgradeFor builds an upgrade for one backend ID (or all backends when empty).
func (m *MultiProvider) BuildSystemUpgradeFor(ctx context.Context, backendID string, interactive bool) ([]CommandSpec, error) {
	if backendID == "" {
		return m.BuildSystemUpgrade(interactive)
	}
	p := m.ProviderForBackend(ctx, backendID)
	if p == nil || !p.Available(ctx) {
		return nil, fmt.Errorf("backend %q is not available on this system", backendID)
	}
	return p.BuildSystemUpgrade(interactive)
}

// BuildReinstall delegates native package reinstallation to the primary backend.
func (m *MultiProvider) BuildReinstall(pkgs []string, interactive bool) ([]CommandSpec, error) {
	if m.primary == nil {
		return nil, fmt.Errorf("no primary backend configured")
	}
	rp, ok := m.primary.(ReinstallProvider)
	if !ok {
		return nil, fmt.Errorf("reinstall is not supported on %s", m.primary.DisplayName())
	}
	return rp.BuildReinstall(pkgs, interactive)
}

// BuildReinstallAll builds reinstall commands for all non-foreign native packages.
// When installed is empty, it queries the primary backend directly.
func (m *MultiProvider) BuildReinstallAll(ctx context.Context, installed []Package, interactive bool) ([]CommandSpec, []string, error) {
	if m.primary == nil {
		return nil, nil, fmt.Errorf("no primary backend configured")
	}
	rp, ok := m.primary.(ReinstallProvider)
	if !ok {
		return nil, nil, fmt.Errorf("reinstall is not supported on %s", m.primary.DisplayName())
	}
	if len(installed) == 0 {
		var err error
		installed, err = m.primary.ListInstalled(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	names := NativeInstalledNames(m.primary.ID(), installed)
	if len(names) == 0 && m.primary.ID() != "apk" {
		return nil, nil, fmt.Errorf("no native installed packages found to reinstall")
	}
	specs, err := rp.BuildReinstall(names, interactive)
	return specs, names, err
}

// NativeInstalledNames returns sorted deduplicated names of non-foreign installed packages
// belonging to primaryID (or all non-foreign packages if primaryID is empty).
func NativeInstalledNames(primaryID string, pkgs []Package) []string {
	seen := make(map[string]struct{}, len(pkgs))
	out := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		if p.Foreign || p.Key.Name == "" {
			continue
		}
		if primaryID != "" && p.Key.Backend != primaryID {
			continue
		}
		if _, dup := seen[p.Key.Name]; dup {
			continue
		}
		seen[p.Key.Name] = struct{}{}
		out = append(out, p.Key.Name)
	}
	sort.Strings(out)
	return out
}

func (m *MultiProvider) BuildCleanupOrphans(pkgs []string, interactive bool) ([]CommandSpec, error) {
	return m.primary.BuildCleanupOrphans(pkgs, interactive)
}

func (m *MultiProvider) BuildCleanupCache(interactive bool) ([]CommandSpec, error) {
	return m.primary.BuildCleanupCache(interactive)
}

func (m *MultiProvider) ProtectedPackages(ctx context.Context) (map[string]string, error) {
	out := make(map[string]string)
	if m.primary != nil && m.primary.Available(ctx) {
		if pm, err := m.primary.ProtectedPackages(ctx); err == nil {
			for k, v := range pm {
				out[k] = v
			}
		}
	}
	for _, ex := range m.activeExtras(ctx) {
		if pm, err := ex.ProtectedPackages(ctx); err == nil {
			for k, v := range pm {
				out[k] = v
			}
		}
	}
	return out, nil
}

// MultiRepoManager composes multiple RepoManagers (e.g. pacman/apt/dnf/zypper/apk + flatpak remotes).
type MultiRepoManager struct {
	managers []RepoManager
}

// NewMultiRepoManager constructs a composite RepoManager ignoring nil entries.
func NewMultiRepoManager(rms ...RepoManager) *MultiRepoManager {
	var clean []RepoManager
	for _, rm := range rms {
		if rm != nil {
			clean = append(clean, rm)
		}
	}
	return &MultiRepoManager{managers: clean}
}

func (m *MultiRepoManager) ListRepos(ctx context.Context) ([]RepoInfo, error) {
	var all []RepoInfo
	for _, rm := range m.managers {
		repos, err := rm.ListRepos(ctx)
		if err != nil && len(m.managers) == 1 {
			return nil, err
		}
		all = append(all, repos...)
	}
	for i := range all {
		all[i].Priority = i + 1
	}
	return all, nil
}

func (m *MultiRepoManager) primaryForOrder(ctx context.Context, orderedIDs []string) (RepoManager, error) {
	if len(m.managers) == 0 {
		return nil, fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0], nil
	}
	for _, rm := range m.managers {
		repos, err := rm.ListRepos(ctx)
		if err != nil {
			continue
		}
		if len(repos) == len(orderedIDs) {
			return rm, nil
		}
	}
	return m.managers[0], nil
}

func (m *MultiRepoManager) PreviewReorder(ctx context.Context, orderedIDs []string) (RepoChangeDiff, error) {
	if len(m.managers) == 0 {
		return RepoChangeDiff{}, fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0].PreviewReorder(ctx, orderedIDs)
	}
	// Partition orderedIDs per RepoManager while maintaining exact per-manager slice.
	byIdx := make([][]string, len(m.managers))
	ownerOf := make(map[string]int)
	for i, rm := range m.managers {
		repos, _ := rm.ListRepos(ctx)
		for _, r := range repos {
			ownerOf[r.ID] = i
		}
	}
	for _, id := range orderedIDs {
		if idx, ok := ownerOf[id]; ok {
			byIdx[idx] = append(byIdx[idx], id)
		}
	}
	var diffs []string
	var activeTarget string
	var backupDir string
	for i, rm := range m.managers {
		if len(byIdx[i]) == 0 {
			continue
		}
		d, err := rm.PreviewReorder(ctx, byIdx[i])
		if err != nil {
			return RepoChangeDiff{}, err
		}
		if activeTarget == "" {
			activeTarget = d.TargetPath
			backupDir = d.BackupDir
		}
		diffs = append(diffs, d.UnifiedDiff)
	}
	return RepoChangeDiff{
		TargetPath:  activeTarget,
		UnifiedDiff: strings.Join(diffs, "\n"),
		BackupDir:   backupDir,
		Validated:   true,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(strings.Join(orderedIDs, "\n")),
	}, nil
}

func (m *MultiRepoManager) ApplyReorder(ctx context.Context, diff RepoChangeDiff) error {
	if len(m.managers) == 1 {
		return m.managers[0].ApplyReorder(ctx, diff)
	}
	byIdx := make([][]string, len(m.managers))
	ownerOf := make(map[string]int)
	for i, rm := range m.managers {
		repos, _ := rm.ListRepos(ctx)
		for _, r := range repos {
			ownerOf[r.ID] = i
		}
	}
	for _, id := range diff.NewOrder {
		if idx, ok := ownerOf[id]; ok {
			byIdx[idx] = append(byIdx[idx], id)
		}
	}
	for i, rm := range m.managers {
		if len(byIdx[i]) == 0 {
			continue
		}
		d, err := rm.PreviewReorder(ctx, byIdx[i])
		if err != nil {
			return err
		}
		if d.UnifiedDiff != "" {
			if err := rm.ApplyReorder(ctx, d); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *MultiRepoManager) ListBackups(ctx context.Context) ([]BackupEntry, error) {
	if len(m.managers) == 0 {
		return nil, nil
	}
	return m.managers[0].ListBackups(ctx)
}

func (m *MultiRepoManager) RollbackBackup(ctx context.Context, backupID string) error {
	if len(m.managers) == 0 {
		return fmt.Errorf("no repo manager configured")
	}
	return m.managers[0].RollbackBackup(ctx, backupID)
}

// ListPrimaryCatalog loads only the primary OS backend's available catalog,
// installed packages, and configured repositories quickly (without remote/AUR/updates)
// so cold-start UI renders immediately while extras & updates load asynchronously.
func (m *MultiProvider) ListPrimaryCatalog(ctx context.Context, rm RepoManager) (avail []Package, inst []Package, repos []RepoInfo, err error) {
	if m.primary == nil || !m.primary.Available(ctx) {
		return nil, nil, nil, nil
	}
	var wg sync.WaitGroup
	var availErr, instErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		if fast, ok := m.primary.(CatalogFastProvider); ok {
			avail, availErr = fast.ListAvailableFast(ctx)
		} else {
			avail, availErr = m.primary.ListAvailable(ctx)
		}
	}()
	go func() {
		defer wg.Done()
		inst, instErr = m.primary.ListInstalled(ctx)
	}()
	if mrm, ok := rm.(*MultiRepoManager); ok && len(mrm.managers) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			repos, _ = mrm.managers[0].ListRepos(ctx)
		}()
	} else if rm != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			repos, _ = rm.ListRepos(ctx)
		}()
	}
	wg.Wait()
	if availErr != nil {
		return nil, nil, nil, availErr
	}
	if instErr != nil {
		return nil, nil, nil, instErr
	}
	return avail, inst, repos, nil
}

// SyncAllFast synchronizes all primary + extra backends concurrently, fetching
// updates only once in parallel across backends instead of redundantly inside
// each ListAvailable call.
func (m *MultiProvider) SyncAllFast(
	ctx context.Context,
	rm RepoManager,
) (avail []Package, inst []Package, updates []UpdateItem, repos []RepoInfo, backups []BackupEntry, err error) {
	listFast := func(p PackageProvider) ([]Package, error) {
		if fast, ok := p.(CatalogFastProvider); ok {
			return fast.ListAvailableFast(ctx)
		}
		return p.ListAvailable(ctx)
	}

	extras := m.activeExtras(ctx)
	var wg sync.WaitGroup
	var primaryAvail, primaryInst []Package
	var primaryAvailErr, primaryInstErr error

	if m.primary != nil && m.primary.Available(ctx) {
		wg.Add(2)
		go func() {
			defer wg.Done()
			primaryAvail, primaryAvailErr = listFast(m.primary)
		}()
		go func() {
			defer wg.Done()
			primaryInst, primaryInstErr = m.primary.ListInstalled(ctx)
		}()
	}

	extraAvail := make([][]Package, len(extras))
	extraInst := make([][]Package, len(extras))
	for i, ex := range extras {
		wg.Add(1)
		go func(idx int, p PackageProvider) {
			defer wg.Done()
			extraAvail[idx], _ = listFast(p)
		}(i, ex)
		if ex.ID() != "aur" {
			wg.Add(1)
			go func(idx int, p PackageProvider) {
				defer wg.Done()
				extraInst[idx], _ = p.ListInstalled(ctx)
			}(i, ex)
		}
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		updates, _ = m.ListUpdates(ctx)
	}()

	if rm != nil {
		wg.Add(2)
		go func() {
			defer wg.Done()
			repos, _ = rm.ListRepos(ctx)
		}()
		go func() {
			defer wg.Done()
			backups, _ = rm.ListBackups(ctx)
		}()
	}
	wg.Wait()

	if primaryAvailErr != nil && len(extras) == 0 {
		return nil, nil, nil, nil, nil, primaryAvailErr
	}
	if primaryInstErr != nil && len(extras) == 0 {
		return nil, nil, nil, nil, nil, primaryInstErr
	}

	avail = append(avail, primaryAvail...)
	for _, ea := range extraAvail {
		avail = append(avail, ea...)
	}

	inst = append(inst, primaryInst...)
	for _, ex := range extras {
		if ex.ID() == "aur" {
			if checker, ok := ex.(interface{ HasPackage(string) bool }); ok {
				for i := range inst {
					if inst[i].Foreign && checker.HasPackage(inst[i].Key.Name) {
						inst[i].Key.Backend = ex.ID()
						inst[i].Key.Repo = ex.ID()
					}
				}
			}
		}
	}
	for _, ei := range extraInst {
		inst = append(inst, ei...)
	}
	return avail, inst, updates, repos, backups, nil
}

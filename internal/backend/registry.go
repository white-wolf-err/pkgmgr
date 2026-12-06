package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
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

	if primaryRes.err != nil {
		return nil, primaryRes.err
	}
	if (m.primary == nil || !m.primary.Available(ctx)) && len(extras) > 0 {
		var firstErr error
		anyOK := false
		for _, r := range extraRes {
			if r.err == nil {
				anyOK = true
				break
			}
			if firstErr == nil {
				firstErr = r.err
			}
		}
		if !anyOK && firstErr != nil {
			return nil, firstErr
		}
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

	if primaryRes.err != nil {
		return nil, primaryRes.err
	}
	if (m.primary == nil || !m.primary.Available(ctx)) && len(ownExtras) > 0 {
		var firstErr error
		anyOK := false
		for _, r := range extraRes {
			if r.err == nil {
				anyOK = true
				break
			}
			if firstErr == nil {
				firstErr = r.err
			}
		}
		if !anyOK && firstErr != nil {
			return nil, firstErr
		}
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

	if primaryRes.err != nil {
		return nil, primaryRes.err
	}
	if (m.primary == nil || !m.primary.Available(ctx)) && len(extras) > 0 {
		var firstErr error
		anyOK := false
		for _, r := range extraRes {
			if r.err == nil {
				anyOK = true
				break
			}
			if firstErr == nil {
				firstErr = r.err
			}
		}
		if !anyOK && firstErr != nil {
			return nil, firstErr
		}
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
			if pkg.Architecture == "" {
				pkg.Architecture = localPkg.Architecture
			}
			if pkg.BuildDate == "" {
				pkg.BuildDate = localPkg.BuildDate
			}
			if pkg.InstalledSize <= 0 {
				pkg.InstalledSize = localPkg.InstalledSize
			}
			if pkg.Packager == "" {
				pkg.Packager = localPkg.Packager
			}
			if pkg.SHA256Sum == "" {
				pkg.SHA256Sum = localPkg.SHA256Sum
			}
			if pkg.Signatures == "" {
				pkg.Signatures = localPkg.Signatures
			}
			if pkg.Description == "" {
				pkg.Description = localPkg.Description
			}
			if pkg.URL == "" {
				pkg.URL = localPkg.URL
			}
			if len(pkg.Licenses) == 0 {
				pkg.Licenses = localPkg.Licenses
			}
			pkg.Foreign = pkg.Foreign || localPkg.Foreign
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

func aurUpgradeProvider(extras []PackageProvider) PackageProvider {
	if os.Geteuid() == 0 {
		// AUR helpers (yay/paru) refuse to run -Syu as root; fall back to primary pacman -Syu.
		return nil
	}
	for _, ex := range extras {
		if ex.ID() == "aur" {
			hasHelper := true
			if hc, ok := ex.(interface{ HelperBinary() string }); ok {
				hasHelper = hc.HelperBinary() != ""
			}
			if hasHelper {
				return ex
			}
			break
		}
	}
	return nil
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

	extras := m.activeExtras(ctx)
	useAURUpgrade := aurUpgradeProvider(extras) != nil
	for _, ex := range extras {
		acts := append([]TxAction(nil), byExtra[ex.ID()]...)
		if hasSysUpgrade {
			if ex.ID() == "aur" {
				if useAURUpgrade {
					acts = append(acts, TxAction{Op: OpSystemUpgrade})
				}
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
	aurProv := aurUpgradeProvider(extras)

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
	if aurProv := aurUpgradeProvider(extras); aurProv != nil {
		specs, err := aurProv.BuildSystemUpgrade(interactive)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, specs...)
		usedAUR = true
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

// CleanupSources returns ["all", primaryID, ...] for all active cleanup sources.
func (m *MultiProvider) CleanupSources(ctx context.Context) []string {
	out := []string{"all"}
	if m.primary != nil && m.primary.Available(ctx) {
		out = append(out, m.primary.ID())
	}
	for _, ex := range m.activeExtras(ctx) {
		out = append(out, ex.ID())
	}
	return out
}

func (m *MultiProvider) BuildCleanupOrphans(pkgs []string, interactive bool) ([]CommandSpec, error) {
	return m.BuildCleanupOrphansForSource(context.Background(), "all", pkgs, interactive)
}

// BuildCleanupOrphansForSource builds orphan removal commands for a single backend
// ("pacman", "aur", "flatpak", "apt", "dnf", "zypper", "apk") or all active layers.
func (m *MultiProvider) BuildCleanupOrphansForSource(ctx context.Context, source string, pkgs []string, interactive bool) ([]CommandSpec, error) {
	src := strings.ToLower(strings.TrimSpace(source))
	if src != "" && src != "all" {
		p := m.providerBySource(ctx, src)
		if p == nil {
			return nil, fmt.Errorf("source %q is not active on this system", source)
		}
		return p.BuildCleanupOrphans(pkgs, interactive)
	}

	var specs []CommandSpec
	var notes []string
	if m.primary != nil && m.primary.Available(ctx) && len(pkgs) > 0 {
		pSpecs, err := m.primary.BuildCleanupOrphans(pkgs, interactive)
		if err == nil {
			specs = append(specs, pSpecs...)
		} else {
			notes = append(notes, err.Error())
		}
	}
	for _, ex := range m.activeExtras(ctx) {
		if ex.ID() == "snap" {
			continue
		}
		if ex.ID() == "aur" && m.primary != nil && m.primary.ID() == "pacman" {
			// On Arch, pacman -Rns already removes Qdtq orphans (including AUR ones) when pkgs
			// is non-empty; when pkgs is empty, avoid prompting sudo for a no-op yay -Yc/paru -c.
			continue
		}
		eSpecs, err := ex.BuildCleanupOrphans(nil, interactive)
		if err == nil {
			specs = append(specs, eSpecs...)
		} else {
			notes = append(notes, ex.ID()+": "+err.Error())
		}
	}
	if len(specs) == 0 {
		if m.primary != nil && m.primary.ID() == "apk" {
			return nil, fmt.Errorf("alpine apk removes unused dependencies automatically on apk del")
		}
		if len(notes) > 0 && len(pkgs) > 0 {
			return nil, fmt.Errorf("%s", strings.Join(notes, "; "))
		}
		return nil, fmt.Errorf("no unused orphan packages or runtimes to remove")
	}
	return specs, nil
}

func (m *MultiProvider) BuildCleanupCache(interactive bool) ([]CommandSpec, error) {
	return m.BuildCleanupCacheForSource(context.Background(), "all", CacheCleanSmart, interactive)
}

func (m *MultiProvider) BuildCleanupCacheMode(mode CacheCleanMode, interactive bool) ([]CommandSpec, error) {
	return m.BuildCleanupCacheForSource(context.Background(), "all", mode, interactive)
}

// BuildCleanupCacheForSource builds cache/revision cleanup commands across all
// active layers or a specific backend, in smart-retention or full-purge mode.
func (m *MultiProvider) BuildCleanupCacheForSource(ctx context.Context, source string, mode CacheCleanMode, interactive bool) ([]CommandSpec, error) {
	buildOne := func(p PackageProvider) ([]CommandSpec, error) {
		if dc, ok := p.(DeepCacheCleaner); ok {
			return dc.BuildCleanupCacheMode(mode, interactive)
		}
		return p.BuildCleanupCache(interactive)
	}

	src := strings.ToLower(strings.TrimSpace(source))
	if src != "" && src != "all" {
		p := m.providerBySource(ctx, src)
		if p == nil {
			return nil, fmt.Errorf("source %q is not active on this system", source)
		}
		return buildOne(p)
	}

	var specs []CommandSpec
	var notes []string
	if m.primary != nil && m.primary.Available(ctx) {
		pSpecs, err := buildOne(m.primary)
		if err == nil {
			specs = append(specs, pSpecs...)
		} else {
			notes = append(notes, err.Error())
		}
	}
	for _, ex := range m.activeExtras(ctx) {
		eSpecs, err := buildOne(ex)
		if err == nil {
			specs = append(specs, eSpecs...)
		} else {
			notes = append(notes, ex.ID()+": "+err.Error())
		}
	}
	if len(specs) == 0 {
		if len(notes) > 0 {
			return nil, fmt.Errorf("%s", strings.Join(notes, "; "))
		}
		return nil, fmt.Errorf("no package caches available to clean")
	}
	return specs, nil
}

func (m *MultiProvider) providerBySource(ctx context.Context, id string) PackageProvider {
	if m.primary != nil && m.primary.Available(ctx) && strings.EqualFold(m.primary.ID(), id) {
		return m.primary
	}
	for _, ex := range m.activeExtras(ctx) {
		if strings.EqualFold(ex.ID(), id) {
			return ex
		}
	}
	return nil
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
	for i, rm := range m.managers {
		repos, err := rm.ListRepos(ctx)
		if err != nil && i == 0 {
			return nil, err
		}
		all = append(all, repos...)
	}
	for i := range all {
		all[i].Priority = i + 1
	}
	return all, nil
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (m *MultiRepoManager) partitionOrders(ctx context.Context, orderedIDs, oldIDs []string) (newByIdx, oldByIdx, curByIdx [][]string, fullCur []string) {
	newByIdx = make([][]string, len(m.managers))
	oldByIdx = make([][]string, len(m.managers))
	curByIdx = make([][]string, len(m.managers))
	ownerOf := make(map[string]int)
	for i, rm := range m.managers {
		repos, _ := rm.ListRepos(ctx)
		for _, r := range repos {
			ownerOf[r.ID] = i
			curByIdx[i] = append(curByIdx[i], r.ID)
			fullCur = append(fullCur, r.ID)
		}
	}
	for _, id := range orderedIDs {
		if idx, ok := ownerOf[id]; ok {
			newByIdx[idx] = append(newByIdx[idx], id)
		}
	}
	for _, id := range oldIDs {
		if idx, ok := ownerOf[id]; ok {
			oldByIdx[idx] = append(oldByIdx[idx], id)
		}
	}
	return newByIdx, oldByIdx, curByIdx, fullCur
}

func (m *MultiRepoManager) PreviewReorder(ctx context.Context, orderedIDs []string) (RepoChangeDiff, error) {
	if len(m.managers) == 0 {
		return RepoChangeDiff{}, fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0].PreviewReorder(ctx, orderedIDs)
	}
	newByIdx, _, curByIdx, fullCur := m.partitionOrders(ctx, orderedIDs, nil)
	var diffs []string
	var targets []string
	var backupDir string
	for i, rm := range m.managers {
		if len(newByIdx[i]) == 0 || sameStringSlice(newByIdx[i], curByIdx[i]) {
			continue
		}
		d, err := rm.PreviewReorder(ctx, newByIdx[i])
		if err != nil {
			return RepoChangeDiff{}, err
		}
		if d.UnifiedDiff == "" {
			continue
		}
		if d.TargetPath != "" {
			targets = append(targets, d.TargetPath)
		}
		if backupDir == "" {
			backupDir = d.BackupDir
		}
		diffs = append(diffs, d.UnifiedDiff)
	}
	return RepoChangeDiff{
		TargetPath:  strings.Join(targets, ", "),
		UnifiedDiff: strings.Join(diffs, "\n"),
		BackupDir:   backupDir,
		Validated:   true,
		OldOrder:    fullCur,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(strings.Join(orderedIDs, "\n")),
	}, nil
}

func (m *MultiRepoManager) ApplyReorder(ctx context.Context, diff RepoChangeDiff) error {
	if len(m.managers) == 0 {
		return fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0].ApplyReorder(ctx, diff)
	}
	newByIdx, oldByIdx, curByIdx, _ := m.partitionOrders(ctx, diff.NewOrder, diff.OldOrder)
	for i, rm := range m.managers {
		if len(newByIdx[i]) == 0 {
			continue
		}
		baseline := curByIdx[i]
		if len(diff.OldOrder) > 0 {
			baseline = oldByIdx[i]
		}
		if sameStringSlice(newByIdx[i], baseline) {
			continue
		}
		d, err := rm.PreviewReorder(ctx, newByIdx[i])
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
	if len(m.managers) == 1 {
		return m.managers[0].ListBackups(ctx)
	}
	var all []BackupEntry
	seen := make(map[string]bool)
	for i, rm := range m.managers {
		entries, err := rm.ListBackups(ctx)
		if err != nil && i == 0 {
			return nil, err
		}
		for _, e := range entries {
			if !seen[e.ID] {
				seen[e.ID] = true
				all = append(all, e)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].ID > all[j].ID
	})
	return all, nil
}

func (m *MultiRepoManager) RollbackBackup(ctx context.Context, backupID string) error {
	if len(m.managers) == 0 {
		return fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0].RollbackBackup(ctx, backupID)
	}
	var firstErr error
	for _, rm := range m.managers {
		entries, err := rm.ListBackups(ctx)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.ID == backupID {
				return rm.RollbackBackup(ctx, backupID)
			}
		}
	}
	for _, rm := range m.managers {
		err := rm.RollbackBackup(ctx, backupID)
		if err == nil {
			return nil
		}
		if firstErr == nil && !errors.Is(err, os.ErrNotExist) {
			firstErr = err
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return fmt.Errorf("backup %q not found", backupID)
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

	if primaryAvailErr != nil {
		return nil, nil, nil, nil, nil, primaryAvailErr
	}
	if primaryInstErr != nil {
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

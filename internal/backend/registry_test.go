package backend

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

type stubProvider struct {
	id             string
	name           string
	available      bool
	availErr       error
	instErr        error
	updErr         error
	avail          []Package
	installed      []Package
	updates        []UpdateItem
	inspectPkg     Package
	dryRes         DryRunResult
	buildSpecs     []CommandSpec
	sysSpecs       []CommandSpec
	reinstallSpecs []CommandSpec
	orphanSpecs    []CommandSpec
	orphanErr      error
	cacheSmart     []CommandSpec
	cacheFull      []CommandSpec
	cacheErr       error
	hasPkgs        map[string]bool
	helperPref     string
}

func (s *stubProvider) ID() string          { return s.id }
func (s *stubProvider) DisplayName() string { return s.name }
func (s *stubProvider) Available(context.Context) bool {
	return s.available
}
func (s *stubProvider) ListAvailable(context.Context) ([]Package, error) {
	if s.availErr != nil {
		return nil, s.availErr
	}
	return s.avail, nil
}
func (s *stubProvider) ListInstalled(context.Context) ([]Package, error) {
	if s.instErr != nil {
		return nil, s.instErr
	}
	return s.installed, nil
}
func (s *stubProvider) ListUpdates(context.Context) ([]UpdateItem, error) {
	if s.updErr != nil {
		return nil, s.updErr
	}
	return s.updates, nil
}
func (s *stubProvider) Inspect(_ context.Context, _ PkgKey) (Package, error) {
	return s.inspectPkg, nil
}
func (s *stubProvider) DryRun(context.Context, []TxAction, bool) (DryRunResult, error) {
	return s.dryRes, nil
}
func (s *stubProvider) BuildTx([]TxAction, bool, bool) ([]CommandSpec, error) {
	return s.buildSpecs, nil
}
func (s *stubProvider) BuildSystemUpgrade(bool) ([]CommandSpec, error) {
	return s.sysSpecs, nil
}
func (s *stubProvider) BuildCleanupOrphans(pkgs []string, _ bool) ([]CommandSpec, error) {
	if s.orphanErr != nil {
		return nil, s.orphanErr
	}
	if len(s.orphanSpecs) > 0 {
		return s.orphanSpecs, nil
	}
	if len(pkgs) == 0 {
		return nil, nil
	}
	return []CommandSpec{{Name: s.id, Args: append([]string{"orphans"}, pkgs...)}}, nil
}
func (s *stubProvider) BuildCleanupCache(interactive bool) ([]CommandSpec, error) {
	return s.BuildCleanupCacheMode(CacheCleanSmart, interactive)
}
func (s *stubProvider) BuildCleanupCacheMode(mode CacheCleanMode, _ bool) ([]CommandSpec, error) {
	if s.cacheErr != nil {
		return nil, s.cacheErr
	}
	if mode == CacheCleanFull && len(s.cacheFull) > 0 {
		return s.cacheFull, nil
	}
	return s.cacheSmart, nil
}
func (s *stubProvider) BuildReinstall(pkgs []string, _ bool) ([]CommandSpec, error) {
	if len(s.reinstallSpecs) > 0 {
		return s.reinstallSpecs, nil
	}
	return []CommandSpec{{Name: s.id, Args: append([]string{"reinstall"}, pkgs...)}}, nil
}
func (s *stubProvider) ProtectedPackages(context.Context) (map[string]string, error) {
	return map[string]string{"pacman": "HoldPkg"}, nil
}
func (s *stubProvider) HasPackage(name string) bool {
	return s.hasPkgs[name]
}
func (s *stubProvider) SetHelperPref(pref string) {
	s.helperPref = pref
}

func TestMultiProviderMergesPacmanAndAUR(t *testing.T) {
	ctx := context.Background()
	pac := &stubProvider{
		id:        "pacman",
		name:      "Pacman",
		available: true,
		avail: []Package{
			{Key: PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.8.2-1"},
		},
		installed: []Package{
			{Key: PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.8.2-1", Installed: true},
			{Key: PkgKey{Backend: "pacman", Repo: "foreign", Scope: "system", Name: "yay-bin"}, Version: "13.0-1", Installed: true, Foreign: true},
			{Key: PkgKey{Backend: "pacman", Repo: "foreign", Scope: "system", Name: "local-pkg"}, Version: "1.0-1", Installed: true, Foreign: true},
		},
		updates: []UpdateItem{
			{Key: PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, CurrentVersion: "1.8.1-1", NewVersion: "1.8.2-1"},
		},
		inspectPkg: Package{
			Key:         PkgKey{Backend: "pacman", Scope: "system", Name: "yay-bin"},
			Installed:   true,
			FileCount:   12,
			InstallDate: "2026-12-01",
			Reason:      ReasonExplicit,
		},
		dryRes:     DryRunResult{Items: []DryRunItem{{Key: PkgKey{Backend: "pacman", Repo: "extra", Name: "jq"}, Action: "install"}}},
		buildSpecs: []CommandSpec{{Name: "pacman", Args: []string{"-S", "--needed", "extra/jq"}, NeedsRoot: true}},
		sysSpecs:   []CommandSpec{{Name: "pacman", Args: []string{"-Syu"}, NeedsRoot: true}},
	}
	aur := &stubProvider{
		id:        "aur",
		name:      "AUR",
		available: true,
		avail: []Package{
			{Key: PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}, Version: "13.1.0-1", Votes: 372},
		},
		updates: []UpdateItem{
			{Key: PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "jq"}, CurrentVersion: "1.8.1-1", NewVersion: "1.9.0-1"}, // deduped in favor of official repo
			{Key: PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}, CurrentVersion: "13.0-1", NewVersion: "13.1.0-1"},
		},
		inspectPkg: Package{
			Key:          PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"},
			Version:      "13.1.0-1",
			Maintainer:   "jguer",
			Votes:        372,
			DetailLoaded: true,
		},
		dryRes:     DryRunResult{Items: []DryRunItem{{Key: PkgKey{Backend: "aur", Repo: "aur", Name: "yay-bin"}, Action: "install"}}},
		buildSpecs: []CommandSpec{{Name: "yay", Args: []string{"-S", "--needed", "--aur", "aur/yay-bin"}, NeedsSudoAuth: true}},
		sysSpecs:   []CommandSpec{{Name: "yay", Args: []string{"-Syu"}, NeedsSudoAuth: true}},
		hasPkgs:    map[string]bool{"yay-bin": true},
	}

	mp := NewMultiProvider(pac, aur)
	if mp.DisplayName() != "Pacman + AUR" {
		t.Fatalf("unexpected display name: %q", mp.DisplayName())
	}

	avail, err := mp.ListAvailable(ctx)
	if err != nil || len(avail) != 2 {
		t.Fatalf("ListAvailable failed: len=%d err=%v", len(avail), err)
	}

	inst, err := mp.ListInstalled(ctx)
	if err != nil || len(inst) != 3 {
		t.Fatalf("ListInstalled failed: len=%d err=%v", len(inst), err)
	}
	if inst[1].Key.Repo != "aur" || inst[1].Key.Backend != "aur" || inst[2].Key.Repo != "foreign" {
		t.Fatalf("expected foreign AUR package tagged [aur] and local kept [foreign]: %+v", inst)
	}

	ups, err := mp.ListUpdates(ctx)
	if err != nil || len(ups) != 2 {
		t.Fatalf("expected 2 deduplicated updates, got %+v err=%v", ups, err)
	}
	if ups[0].Key.Name != "jq" || ups[0].Key.Backend != "pacman" {
		t.Fatalf("expected official repo update to win dedup for jq: %+v", ups[0])
	}

	inspected, err := mp.Inspect(ctx, PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"})
	if err != nil || inspected.Maintainer != "jguer" || inspected.FileCount != 12 || !inspected.Installed {
		t.Fatalf("expected merged AUR + local DB inspection: %+v err=%v", inspected, err)
	}

	// Mixed DryRun + BuildTx routes pacman and AUR actions cleanly.
	actions := []TxAction{
		{Op: OpInstall, Pkg: avail[0]},
		{Op: OpInstall, Pkg: avail[1]},
	}
	dry, err := mp.DryRun(ctx, actions, true)
	if err != nil || len(dry.Items) != 2 {
		t.Fatalf("mixed DryRun failed: %+v err=%v", dry, err)
	}
	specs, err := mp.BuildTx(actions, false, true)
	if err != nil || len(specs) != 2 {
		t.Fatalf("mixed BuildTx failed: %+v err=%v", specs, err)
	}
	if specs[0].Name != "pacman" || specs[1].Name != "yay" {
		t.Fatalf("unexpected mixed BuildTx order: %+v", specs)
	}

	sysSpecs, err := mp.BuildSystemUpgrade(false)
	if err != nil || len(sysSpecs) != 1 || !strings.Contains(sysSpecs[0].CommandLine(), "yay -Syu") {
		t.Fatalf("expected AUR-aware system upgrade spec, got %+v err=%v", sysSpecs, err)
	}

	mp.SetAURHelper("paru")
	if aur.helperPref != "paru" {
		t.Fatalf("expected SetAURHelper to propagate, got %q", aur.helperPref)
	}
}

func TestMultiProviderRoutesFlatpakRemoveAndSysUpgrade(t *testing.T) {
	ctx := context.Background()
	pac := &stubProvider{
		id:        "pacman",
		name:      "Pacman",
		available: true,
		sysSpecs:  []CommandSpec{{Name: "pacman", Args: []string{"-Syu"}, NeedsRoot: true}},
	}
	fp := &stubProvider{
		id:        "flatpak",
		name:      "Flatpak",
		available: true,
		installed: []Package{{Key: PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "com.github.tchx84.Flatseal"}, Installed: true}},
		updates:   []UpdateItem{{Key: PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "org.mozilla.firefox"}}},
		buildSpecs: []CommandSpec{{
			Name: "flatpak",
			Args: []string{"uninstall", "--user", "--noninteractive", "-y", "com.github.tchx84.Flatseal"},
		}},
		sysSpecs: []CommandSpec{{
			Name: "flatpak",
			Args: []string{"update", "--noninteractive", "-y"},
		}},
	}
	mp := NewMultiProvider(pac, fp)
	inst, err := mp.ListInstalled(ctx)
	if err != nil || len(inst) != 1 || inst[0].Key.Backend != "flatpak" {
		t.Fatalf("expected flatpak installed item merged, got %+v err=%v", inst, err)
	}
	specs, err := mp.BuildTx([]TxAction{
		{Op: OpRemove, Pkg: inst[0]},
	}, false, true)
	if err != nil || len(specs) != 1 || specs[0].Name != "flatpak" {
		t.Fatalf("expected OpRemove for flatpak to route to flatpak provider, got %+v err=%v", specs, err)
	}
	sysSpecs, err := mp.BuildSystemUpgrade(false)
	if err != nil || len(sysSpecs) != 2 || sysSpecs[0].Name != "pacman" || sysSpecs[1].Name != "flatpak" {
		t.Fatalf("expected BuildSystemUpgrade to include pacman + flatpak when flatpak has updates, got %+v err=%v", sysSpecs, err)
	}

	// Fast primary catalog loads primary before extras & updates.
	availPrimary, _, _, err := mp.ListPrimaryCatalog(ctx, nil)
	if err != nil {
		t.Fatalf("ListPrimaryCatalog failed: %v", err)
	}
	_ = availPrimary
}

func TestMultiProviderBuildReinstallAllSkipsForeignAndExtras(t *testing.T) {
	ctx := context.Background()
	pac := &stubProvider{
		id:        "pacman",
		name:      "Pacman",
		available: true,
		installed: []Package{
			{Key: PkgKey{Backend: "pacman", Repo: "core", Name: "bash"}, Installed: true},
			{Key: PkgKey{Backend: "pacman", Repo: "extra", Name: "jq"}, Installed: true},
			{Key: PkgKey{Backend: "pacman", Repo: "foreign", Name: "yay-bin"}, Installed: true, Foreign: true},
		},
	}
	fp := &stubProvider{
		id:        "flatpak",
		name:      "Flatpak",
		available: true,
		installed: []Package{
			{Key: PkgKey{Backend: "flatpak", Repo: "flathub", Name: "org.mozilla.firefox"}, Installed: true},
		},
	}
	mp := NewMultiProvider(pac, fp)
	specs, names, err := mp.BuildReinstallAll(ctx, nil, false)
	if err != nil {
		t.Fatalf("BuildReinstallAll failed: %v", err)
	}
	if len(names) != 2 || names[0] != "bash" || names[1] != "jq" {
		t.Fatalf("expected only non-foreign pacman packages [bash jq], got %v", names)
	}
	if len(specs) != 1 || specs[0].CommandLine() != "pacman reinstall bash jq" {
		t.Fatalf("unexpected reinstall specs: %+v", specs)
	}
}

func TestMultiProviderCleanupSourcesModesAndOrphans(t *testing.T) {
	ctx := context.Background()
	pac := &stubProvider{
		id:          "pacman",
		name:        "Pacman",
		available:   true,
		orphanSpecs: []CommandSpec{{Name: "pacman", Args: []string{"-Rns", "--noconfirm", "libunused"}}},
		cacheSmart:  []CommandSpec{{Name: "paccache", Args: []string{"-rk2"}}},
		cacheFull:   []CommandSpec{{Name: "pacman", Args: []string{"-Scc"}, AutoConfirmPrompts: true}},
	}
	aur := &stubProvider{
		id:          "aur",
		name:        "AUR",
		available:   true,
		orphanSpecs: []CommandSpec{{Name: "yay", Args: []string{"-Yc", "--noconfirm"}}},
		cacheSmart:  []CommandSpec{{Name: "yay", Args: []string{"-Sc", "--aur", "--noconfirm"}}},
		cacheFull:   []CommandSpec{{Name: "yay", Args: []string{"-Scc", "--aur", "--noconfirm"}}},
	}
	fp := &stubProvider{
		id:          "flatpak",
		name:        "Flatpak",
		available:   true,
		orphanSpecs: []CommandSpec{{Name: "flatpak", Args: []string{"uninstall", "--unused", "--user", "--noninteractive", "-y"}}},
		cacheSmart:  []CommandSpec{{Name: "flatpak", Args: []string{"uninstall", "--unused", "--user", "--noninteractive", "-y"}}},
		cacheFull:   []CommandSpec{{Name: "flatpak", Args: []string{"uninstall", "--unused", "--user", "--noninteractive", "-y"}}},
	}
	sn := &stubProvider{
		id:         "snap",
		name:       "Snap",
		available:  true,
		orphanErr:  context.DeadlineExceeded,
		cacheSmart: []CommandSpec{{Name: "snap", Args: []string{"remove", "firefox", "--revision=5134"}}},
		cacheFull:  []CommandSpec{{Name: "snap", Args: []string{"remove", "firefox", "--revision=5134"}}},
	}

	mp := NewMultiProvider(pac, aur, fp, sn)
	sources := mp.CleanupSources(ctx)
	if len(sources) != 5 || sources[0] != "all" || sources[1] != "pacman" || sources[2] != "aur" || sources[3] != "flatpak" || sources[4] != "snap" {
		t.Fatalf("unexpected CleanupSources: %v", sources)
	}

	// 1. All sources cache smart & full aggregate across pacman, aur, flatpak, and snap.
	smartAll, err := mp.BuildCleanupCacheForSource(ctx, "all", CacheCleanSmart, false)
	if err != nil || len(smartAll) != 4 {
		t.Fatalf("expected 4 smart cache commands across backends, got %+v err=%v", smartAll, err)
	}
	fullAll, err := mp.BuildCleanupCacheForSource(ctx, "all", CacheCleanFull, false)
	if err != nil || len(fullAll) != 4 || fullAll[0].Name != "pacman" || !fullAll[0].AutoConfirmPrompts {
		t.Fatalf("expected 4 full cache commands across backends, got %+v err=%v", fullAll, err)
	}

	// 2. Single-source cache cleanup targets only AUR or Snap.
	aurFull, err := mp.BuildCleanupCacheForSource(ctx, "aur", CacheCleanFull, false)
	if err != nil || len(aurFull) != 1 || aurFull[0].Name != "yay" {
		t.Fatalf("expected AUR-only cache clean, got %+v err=%v", aurFull, err)
	}

	// 3. Orphans "all" with empty native orphans runs Flatpak only (skips pacman & yay sudo prompt).
	orphEmptyNative, err := mp.BuildCleanupOrphansForSource(ctx, "all", nil, false)
	if err != nil || len(orphEmptyNative) != 1 || orphEmptyNative[0].Name != "flatpak" {
		t.Fatalf("expected only flatpak unused runtimes when native orphans empty, got %+v err=%v", orphEmptyNative, err)
	}

	// 4. Orphans "all" with native orphans runs pacman + flatpak (skipping duplicate yay -Yc & snap).
	orphBoth, err := mp.BuildCleanupOrphansForSource(ctx, "all", []string{"libunused"}, false)
	if err != nil || len(orphBoth) != 2 || orphBoth[0].Name != "pacman" || orphBoth[1].Name != "flatpak" {
		t.Fatalf("expected pacman + flatpak orphan specs, got %+v err=%v", orphBoth, err)
	}

	// 5. Orphans scoped to "aur" explicitly runs yay -Yc.
	orphAUR, err := mp.BuildCleanupOrphansForSource(ctx, "aur", nil, false)
	if err != nil || len(orphAUR) != 1 || orphAUR[0].Name != "yay" {
		t.Fatalf("expected AUR orphan command when scoped to aur, got %+v err=%v", orphAUR, err)
	}
}

type stubRepoManager struct {
	repos      []RepoInfo
	listErr    error
	applied    [][]string
	backups    []BackupEntry
	rolledBack string
}

func (s *stubRepoManager) ListRepos(context.Context) ([]RepoInfo, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.repos, nil
}

func (s *stubRepoManager) PreviewReorder(_ context.Context, orderedIDs []string) (RepoChangeDiff, error) {
	old := make([]string, len(s.repos))
	for i, r := range s.repos {
		old[i] = r.ID
	}
	return RepoChangeDiff{
		TargetPath:  "/etc/" + s.repos[0].Backend + ".conf",
		UnifiedDiff: "diff " + strings.Join(orderedIDs, ","),
		Validated:   true,
		OldOrder:    old,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(strings.Join(orderedIDs, "\n")),
	}, nil
}

func (s *stubRepoManager) ApplyReorder(_ context.Context, diff RepoChangeDiff) error {
	s.applied = append(s.applied, append([]string(nil), diff.NewOrder...))
	return nil
}

func (s *stubRepoManager) ListBackups(context.Context) ([]BackupEntry, error) {
	return s.backups, nil
}

func (s *stubRepoManager) RollbackBackup(_ context.Context, id string) error {
	for _, b := range s.backups {
		if b.ID == id {
			s.rolledBack = id
			return nil
		}
	}
	return os.ErrNotExist
}

func TestMultiProviderSurfacesPrimaryErrorsAndMergesAURInspect(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("primary db locked")
	pacErr := &stubProvider{id: "pacman", name: "Pacman", available: true, availErr: boom, instErr: boom, updErr: boom}
	fp := &stubProvider{id: "flatpak", name: "Flatpak", available: true, avail: []Package{{Key: PkgKey{Backend: "flatpak", Name: "app"}}}}
	mpErr := NewMultiProvider(pacErr, fp)

	if _, err := mpErr.ListAvailable(ctx); !errors.Is(err, boom) {
		t.Fatalf("expected primary ListAvailable error surfaced even with extras, got %v", err)
	}
	if _, err := mpErr.ListInstalled(ctx); !errors.Is(err, boom) {
		t.Fatalf("expected primary ListInstalled error surfaced even with extras, got %v", err)
	}
	if _, err := mpErr.ListUpdates(ctx); !errors.Is(err, boom) {
		t.Fatalf("expected primary ListUpdates error surfaced even with extras, got %v", err)
	}
	if _, _, _, _, _, err := mpErr.SyncAllFast(ctx, nil); !errors.Is(err, boom) {
		t.Fatalf("expected primary SyncAllFast error surfaced even with extras, got %v", err)
	}

	pacInspect := &stubProvider{
		id:        "pacman",
		name:      "Pacman",
		available: true,
		inspectPkg: Package{
			Key:           PkgKey{Backend: "pacman", Scope: "system", Name: "yay-bin"},
			Installed:     true,
			Architecture:  "x86_64",
			BuildDate:     "2026-12-01",
			InstalledSize: 123456,
			Packager:      "Local Builder",
			SHA256Sum:     "deadbeef",
			Signatures:    "None",
			Foreign:       true,
			FileCount:     8,
		},
	}
	aurInspect := &stubProvider{
		id:        "aur",
		name:      "AUR",
		available: true,
		inspectPkg: Package{
			Key:          PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"},
			Version:      "13.1.0-1",
			Maintainer:   "jguer",
			DetailLoaded: true,
		},
	}
	mp := NewMultiProvider(pacInspect, aurInspect)
	merged, err := mp.Inspect(ctx, PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"})
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if merged.Architecture != "x86_64" || merged.BuildDate != "2026-12-01" || merged.InstalledSize != 123456 ||
		merged.Packager != "Local Builder" || merged.SHA256Sum != "deadbeef" || merged.Signatures != "None" || !merged.Foreign {
		t.Fatalf("Inspect did not preserve all local pacman fields: %+v", merged)
	}
}

func TestMultiRepoManagerSkipsUnchangedManagersAndAggregatesBackups(t *testing.T) {
	ctx := context.Background()
	rmPrimary := &stubRepoManager{
		repos: []RepoInfo{
			{ID: "core", Backend: "pacman"},
			{ID: "extra", Backend: "pacman"},
		},
		backups: []BackupEntry{{ID: "bk-pac-1", TargetPath: "/etc/pacman.conf"}},
	}
	rmFlatpak := &stubRepoManager{
		repos: []RepoInfo{
			{ID: "flathub (user)", Backend: "flatpak"},
			{ID: "fedora (system)", Backend: "flatpak"},
		},
		backups: []BackupEntry{{ID: "bk-fp-1", TargetPath: "flatpak-remotes"}},
	}

	mrm := NewMultiRepoManager(rmPrimary, rmFlatpak)
	// Only reorder pacman repos; flatpak stays [flathub (user), fedora (system)].
	diff, err := mrm.PreviewReorder(ctx, []string{"extra", "core", "flathub (user)", "fedora (system)"})
	if err != nil {
		t.Fatalf("PreviewReorder failed: %v", err)
	}
	if diff.TargetPath != "/etc/pacman.conf" || strings.Contains(diff.UnifiedDiff, "flathub") {
		t.Fatalf("expected only pacman diff when flatpak unchanged, got %+v", diff)
	}
	if err := mrm.ApplyReorder(ctx, diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}
	if len(rmPrimary.applied) != 1 || len(rmFlatpak.applied) != 0 {
		t.Fatalf("expected only pacman applied; got pacman=%v flatpak=%v", rmPrimary.applied, rmFlatpak.applied)
	}

	// Only reorder flatpak repos; pacman stays [core, extra].
	diffFP, err := mrm.PreviewReorder(ctx, []string{"core", "extra", "fedora (system)", "flathub (user)"})
	if err != nil {
		t.Fatalf("PreviewReorder flatpak failed: %v", err)
	}
	if diffFP.TargetPath != "/etc/flatpak.conf" || strings.Contains(diffFP.UnifiedDiff, "extra,core") {
		t.Fatalf("expected only flatpak TargetPath/diff when pacman unchanged, got %+v", diffFP)
	}
	if err := mrm.ApplyReorder(ctx, diffFP); err != nil {
		t.Fatalf("ApplyReorder flatpak failed: %v", err)
	}
	if len(rmPrimary.applied) != 1 || len(rmFlatpak.applied) != 1 {
		t.Fatalf("expected flatpak applied once; got pacman=%v flatpak=%v", rmPrimary.applied, rmFlatpak.applied)
	}

	bks, err := mrm.ListBackups(ctx)
	if err != nil || len(bks) != 2 {
		t.Fatalf("expected aggregated backups, got %+v err=%v", bks, err)
	}
	if err := mrm.RollbackBackup(ctx, "bk-fp-1"); err != nil || rmFlatpak.rolledBack != "bk-fp-1" {
		t.Fatalf("expected RollbackBackup routed to flatpak manager, err=%v", err)
	}

	rmErr := &stubRepoManager{listErr: errors.New("repo list failed")}
	mrmErr := NewMultiRepoManager(rmErr, rmFlatpak)
	if _, err := mrmErr.ListRepos(ctx); err == nil {
		t.Fatalf("expected primary RepoManager ListRepos error surfaced even when second manager exists")
	}
}

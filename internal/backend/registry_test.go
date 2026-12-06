package backend

import (
	"context"
	"strings"
	"testing"
)

type stubProvider struct {
	id             string
	name           string
	available      bool
	avail          []Package
	installed      []Package
	updates        []UpdateItem
	inspectPkg     Package
	dryRes         DryRunResult
	buildSpecs     []CommandSpec
	sysSpecs       []CommandSpec
	reinstallSpecs []CommandSpec
	hasPkgs        map[string]bool
	helperPref     string
}

func (s *stubProvider) ID() string          { return s.id }
func (s *stubProvider) DisplayName() string { return s.name }
func (s *stubProvider) Available(context.Context) bool {
	return s.available
}
func (s *stubProvider) ListAvailable(context.Context) ([]Package, error) {
	return s.avail, nil
}
func (s *stubProvider) ListInstalled(context.Context) ([]Package, error) {
	return s.installed, nil
}
func (s *stubProvider) ListUpdates(context.Context) ([]UpdateItem, error) {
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
func (s *stubProvider) BuildCleanupOrphans([]string, bool) ([]CommandSpec, error) {
	return nil, nil
}
func (s *stubProvider) BuildCleanupCache(bool) ([]CommandSpec, error) {
	return nil, nil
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

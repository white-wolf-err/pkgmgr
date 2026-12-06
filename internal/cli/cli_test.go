package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/backend/apk"
	"github.com/white-wolf-err/rig/internal/backend/apt"
	"github.com/white-wolf-err/rig/internal/backend/dnf"
	"github.com/white-wolf-err/rig/internal/backend/zypper"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/runner"
)

type fakeProvider struct {
	id         string
	name       string
	avail      []backend.Package
	installed  []backend.Package
	updates    []backend.UpdateItem
	repos      []backend.RepoInfo
	backups    []backend.BackupEntry
	rolledBack string
	rollbackFn func(context.Context, string) error
	reinstPkgs []string
}

func (f *fakeProvider) ID() string                     { return f.id }
func (f *fakeProvider) DisplayName() string            { return f.name }
func (f *fakeProvider) Available(context.Context) bool { return true }
func (f *fakeProvider) ListAvailable(context.Context) ([]backend.Package, error) {
	return f.avail, nil
}
func (f *fakeProvider) ListInstalled(context.Context) ([]backend.Package, error) {
	return f.installed, nil
}
func (f *fakeProvider) ListUpdates(context.Context) ([]backend.UpdateItem, error) {
	return f.updates, nil
}
func (f *fakeProvider) Inspect(_ context.Context, key backend.PkgKey) (backend.Package, error) {
	for _, p := range f.avail {
		if p.Key.String() == key.String() {
			p.DetailLoaded = true
			return p, nil
		}
	}
	return backend.Package{Key: key, DetailLoaded: true}, nil
}
func (f *fakeProvider) DryRun(_ context.Context, actions []backend.TxAction, _ bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	for _, a := range actions {
		res.Items = append(res.Items, backend.DryRunItem{
			Key:       a.Pkg.Key,
			Version:   a.Pkg.Version,
			SizeBytes: a.Pkg.DownloadSize,
			Action:    a.Op.String(),
		})
		res.NetDownloadBytes += a.Pkg.DownloadSize
	}
	return res, nil
}
func (f *fakeProvider) BuildTx(actions []backend.TxAction, interactive bool, explicitPrefix bool) ([]backend.CommandSpec, error) {
	var specs []backend.CommandSpec
	for _, a := range actions {
		var args []string
		switch a.Op {
		case backend.OpRemove:
			args = []string{"-Rs", a.Pkg.Key.Target(explicitPrefix)}
		case backend.OpUpgrade:
			args = []string{"-Syu", "--needed", a.Pkg.Key.Target(explicitPrefix)}
		default:
			args = []string{"-S", "--needed", a.Pkg.Key.Target(explicitPrefix)}
		}
		if !interactive {
			args = append([]string{args[0], "--noconfirm"}, args[1:]...)
		}
		specs = append(specs, backend.CommandSpec{Name: f.id, Args: args, NeedsRoot: true})
	}
	return specs, nil
}
func (f *fakeProvider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"-Syu"}
	if !interactive {
		args = append(args, "--noconfirm")
	}
	return []backend.CommandSpec{{Name: f.id, Args: args, NeedsRoot: true}}, nil
}
func (f *fakeProvider) BuildCleanupOrphans(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	args := append([]string{"-Rns"}, pkgs...)
	if !interactive {
		args = append(args, "--noconfirm")
	}
	return []backend.CommandSpec{{Name: f.id, Args: args, NeedsRoot: true}}, nil
}
func (f *fakeProvider) BuildCleanupCache(bool) ([]backend.CommandSpec, error) {
	return []backend.CommandSpec{{Name: f.id, Args: []string{"-Sc", "--noconfirm"}, NeedsRoot: true}}, nil
}
func (f *fakeProvider) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	f.reinstPkgs = append([]string(nil), pkgs...)
	args := append([]string{"-S"}, pkgs...)
	if !interactive {
		args = append(args, "--noconfirm")
	}
	return []backend.CommandSpec{{Name: f.id, Args: args, NeedsRoot: true}}, nil
}
func (f *fakeProvider) ProtectedPackages(context.Context) (map[string]string, error) {
	return map[string]string{"pacman": "HoldPkg"}, nil
}
func (f *fakeProvider) ListRepos(context.Context) ([]backend.RepoInfo, error) {
	return f.repos, nil
}
func (f *fakeProvider) PreviewReorder(context.Context, []string) (backend.RepoChangeDiff, error) {
	return backend.RepoChangeDiff{}, nil
}
func (f *fakeProvider) ApplyReorder(context.Context, backend.RepoChangeDiff) error { return nil }
func (f *fakeProvider) ListBackups(context.Context) ([]backend.BackupEntry, error) {
	return f.backups, nil
}
func (f *fakeProvider) RollbackBackup(ctx context.Context, id string) error {
	f.rolledBack = id
	if f.rollbackFn != nil {
		return f.rollbackFn(ctx, id)
	}
	return nil
}

func TestParseArgsAndValidation(t *testing.T) {
	opts, err := ParseArgs([]string{"install", "--aur", "-n", "yay-bin", "paru-bin"})
	if err != nil {
		t.Fatalf("ParseArgs failed: %v", err)
	}
	if opts.Command != CmdInstall || !opts.Aur || !opts.DryRun || len(opts.Args) != 2 {
		t.Fatalf("unexpected opts: %+v", opts)
	}

	opts2, err := ParseArgs([]string{"--flatpak", "install", "-i", "firefox"})
	if err != nil {
		t.Fatalf("ParseArgs prefix flags failed: %v", err)
	}
	if opts2.Command != CmdInstall || !opts2.Flatpak || !opts2.Interactive || opts2.Args[0] != "firefox" {
		t.Fatalf("unexpected opts2: %+v", opts2)
	}

	if _, err := ParseArgs([]string{"install", "-i", "-y", "firefox"}); err == nil {
		t.Fatalf("expected error combining -i and -y")
	}
	if _, err := ParseArgs([]string{"--tab", "bogus"}); err == nil || !strings.Contains(err.Error(), "install, remove, updates, repos") {
		t.Fatalf("expected helpful invalid --tab error, got %v", err)
	}
	if _, err := ParseArgs([]string{"--variant", "bad"}); err == nil || !strings.Contains(err.Error(), "modern, minimal, workbench, compact") {
		t.Fatalf("expected helpful invalid --variant error, got %v", err)
	}
	if _, err := ParseArgs([]string{"--install", "firefox"}); err == nil || !strings.Contains(err.Error(), `rig install`) {
		t.Fatalf("expected hint for --install typo, got %v", err)
	}
	if _, err := ParseArgs([]string{"install"}); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("expected usage error when install has no target, got %v", err)
	}
}

func TestFormatHelpNoGoStringPlaceholder(t *testing.T) {
	var buf bytes.Buffer
	help := FormatHelp(&buf)
	if strings.Contains(help, " source string") || strings.Contains(help, "--tab string") {
		t.Fatalf("help output must not contain Go 'string' placeholder:\n%s", help)
	}
	for _, want := range []string{"<source>", "<query>", "<tab>", "install <pkg...>", "reinstall-all", "clean-cache", "orphans"} {
		if !strings.Contains(help, want) {
			t.Fatalf("expected %q in help output:\n%s", want, help)
		}
	}
}

func TestResolveSourceFlagsRejectsBogusString(t *testing.T) {
	caps := backend.SystemCapabilities{OS: backend.OSRelease{ID: "omarchy", PrettyName: "Omarchy"}, HasPacman: true}
	repos := []backend.RepoInfo{{ID: "omarchy"}, {ID: "core"}, {ID: "extra"}}
	_, _, err := ResolveSourceFlags(caps, config.Default(), "/tmp/cfg.toml", "string", false, false, false, false, false, false, false, false, repos)
	if err == nil || !strings.Contains(err.Error(), "unknown source \"string\"") {
		t.Fatalf("expected unknown source error for 'string', got %v", err)
	}
	src, _, err := ResolveSourceFlags(caps, config.Default(), "/tmp/cfg.toml", "omarchy", false, false, false, false, false, false, false, false, repos)
	if err != nil || src != "omarchy" {
		t.Fatalf("expected valid repo source 'omarchy', got src=%q err=%v", src, err)
	}
}

func TestMultiSourceCLIInstallRemoveMaintenanceAndRepos(t *testing.T) {
	ctx := context.Background()
	pac := &fakeProvider{
		id:   "pacman",
		name: "Pacman",
		avail: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0-1", RepoPriority: 2, DownloadSize: 80 << 20, Description: "Web browser"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0-1", RepoPriority: 1, DownloadSize: 86 << 20, Description: "Omarchy Firefox"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", RepoPriority: 1, Installed: true},
		},
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", Installed: true, Protected: true, ProtectReason: "HoldPkg", Reason: backend.ReasonExplicit},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0-1", Installed: true, Reason: backend.ReasonExplicit},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "unused-lib"}, Version: "1.0-1", Installed: true, Orphan: true, Reason: backend.ReasonDependency},
		},
		updates: []backend.UpdateItem{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, CurrentVersion: "160.0", NewVersion: "161.0-1"},
		},
		repos: []backend.RepoInfo{
			{ID: "omarchy", Backend: "pacman", PackageCount: 400, Source: "/etc/pacman.conf"},
			{ID: "core", Backend: "pacman", PackageCount: 300, Source: "/etc/pacman.conf"},
			{ID: "extra", Backend: "pacman", PackageCount: 15000, Source: "/etc/pacman.conf"},
		},
		backups: []backend.BackupEntry{
			{ID: "20261206-120000", Timestamp: "2026-12-06 12:00:00", Summary: "pacman.conf backup"},
		},
	}
	aur := &fakeProvider{
		id:   "aur",
		name: "AUR",
		avail: []backend.Package{
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "firefox"}, Version: "161.0-1", RepoPriority: 1000, Description: "AUR browser"},
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}, Version: "12.5-1", RepoPriority: 1000, Description: "Yet another Yogurt"},
		},
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}, Version: "12.5-1", Installed: true, Foreign: true},
		},
	}
	fp := &fakeProvider{
		id:   "flatpak",
		name: "Flatpak",
		avail: []backend.Package{
			{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "org.mozilla.firefox"}, Version: "161.0", RepoPriority: 950, Description: "Mozilla Firefox"},
		},
		updates: []backend.UpdateItem{
			{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "org.mozilla.firefox"}, CurrentVersion: "160.0", NewVersion: "161.0"},
		},
	}
	mp := backend.NewMultiProvider(pac, aur, fp)
	cacheStore, _ := cache.NewStore(t.TempDir())
	histStore, _ := history.NewStore(t.TempDir())

	var out bytes.Buffer
	var ranNonInteractive []backend.CommandSpec
	var ranInteractive []backend.CommandSpec
	sudoValidated := ""
	env := Env{
		Provider:    mp,
		RepoManager: pac,
		Caps:        backend.SystemCapabilities{OS: backend.OSRelease{ID: "omarchy", IDLike: []string{"arch"}, PrettyName: "Omarchy"}, HasPacman: true, HasYay: true, HasFlatpak: true},
		Config:      config.Default(),
		CacheStore:  cacheStore,
		History:     histStore,
		Tracker:     history.NewTracker(histStore),
		Out:         &out,
		Err:         &out,
		Hooks: RunnerHooks{
			NeedsSudo:    func([]backend.CommandSpec) bool { return true },
			ReadPassword: func(string) (string, error) { return "secretpw", nil },
			ValidateSudo: func(_ context.Context, pw string) error { sudoValidated = pw; return nil },
			RunNonInteractive: func(_ context.Context, specs []backend.CommandSpec, _ *history.Store, _ *history.RunTracker, _ string, _ []string, _ []string, _ string, _ func(runner.ProgressEvent)) runner.TxResult {
				ranNonInteractive = specs
				return runner.TxResult{Success: true}
			},
			RunInteractive: func(_ context.Context, specs []backend.CommandSpec, _ io.Reader, _, _ io.Writer) error {
				ranInteractive = specs
				return nil
			},
		},
	}

	// 1. Non-interactive install prefers native #1 repo (omarchy/firefox) and prompts sudo cleanly.
	opts, _ := ParseArgs([]string{"install", "firefox"})
	if err := Run(ctx, opts, env); err != nil {
		t.Fatalf("install firefox failed: %v\n%s", err, out.String())
	}
	if sudoValidated != "secretpw" || len(ranNonInteractive) != 1 || !strings.Contains(ranNonInteractive[0].CommandLine(), "omarchy/firefox") {
		t.Fatalf("unexpected non-interactive install: pw=%q specs=%+v", sudoValidated, ranNonInteractive)
	}
	if !strings.Contains(out.String(), "Selected: pacman:omarchy/firefox") || !strings.Contains(out.String(), "Also in :") {
		t.Fatalf("missing summary lines in install output:\n%s", out.String())
	}

	// 2. Interactive -i allows selecting AUR (#3: omarchy #1, extra #2, aur #3, flatpak #4).
	out.Reset()
	env.In = strings.NewReader("3\n")
	optsInt, _ := ParseArgs([]string{"install", "-i", "firefox"})
	if err := Run(ctx, optsInt, env); err != nil {
		t.Fatalf("interactive install failed: %v\n%s", err, out.String())
	}
	if len(ranInteractive) != 1 || ranInteractive[0].Name != "aur" {
		t.Fatalf("expected interactive selection #3 to pick AUR, got %+v\n%s", ranInteractive, out.String())
	}

	// 3. Explicit --flatpak matches org.mozilla.firefox cleanly.
	out.Reset()
	ranNonInteractive = nil
	optsFP, _ := ParseArgs([]string{"install", "--flatpak", "firefox"})
	if err := Run(ctx, optsFP, env); err != nil {
		t.Fatalf("flatpak install failed: %v", err)
	}
	if len(ranNonInteractive) != 1 || !strings.Contains(ranNonInteractive[0].CommandLine(), "org.mozilla.firefox") {
		t.Fatalf("expected flatpak org.mozilla.firefox, got %+v", ranNonInteractive)
	}

	// 4. Protected package removal is blocked in non-interactive mode.
	optsProt, _ := ParseArgs([]string{"remove", "pacman"})
	if err := Run(ctx, optsProt, env); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatalf("expected non-interactive removal of pacman to fail, got %v", err)
	}

	// 5. Reinstall-all skips foreign/AUR (yay-bin) and reinstalls native core/omarchy/extra packages only.
	out.Reset()
	optsReall, _ := ParseArgs([]string{"reinstall-all"})
	if err := Run(ctx, optsReall, env); err != nil {
		t.Fatalf("reinstall-all failed: %v\n%s", err, out.String())
	}
	if len(pac.reinstPkgs) != 3 || strings.Contains(strings.Join(pac.reinstPkgs, ","), "yay-bin") {
		t.Fatalf("expected 3 native packages without foreign yay-bin, got %v", pac.reinstPkgs)
	}

	// 6. Update scoped to --flatpak only triggers flatpak upgrade.
	out.Reset()
	optsUpdFP, _ := ParseArgs([]string{"update", "--flatpak"})
	if err := Run(ctx, optsUpdFP, env); err != nil {
		t.Fatalf("update --flatpak failed: %v", err)
	}
	if len(ranNonInteractive) != 1 || ranNonInteractive[0].Name != "flatpak" {
		t.Fatalf("expected flatpak-only upgrade, got %+v", ranNonInteractive)
	}

	// 7. Orphans & clean-cache & search & info & list & repos.
	for _, cmdArgs := range [][]string{
		{"search", "firefox"},
		{"info", "yay-bin"},
		{"list", "--orphans"},
		{"list", "--updates"},
		{"orphans"},
		{"clean-cache"},
		{"repos"},
		{"repos", "backups"},
		{"repos", "rollback", "20261206-120000"},
	} {
		out.Reset()
		o, pErr := ParseArgs(cmdArgs)
		if pErr != nil {
			t.Fatalf("ParseArgs %v failed: %v", cmdArgs, pErr)
		}
		if rErr := Run(ctx, o, env); rErr != nil {
			t.Fatalf("Run %v failed: %v\n%s", cmdArgs, rErr, out.String())
		}
	}
	if pac.rolledBack != "20261206-120000" {
		t.Fatalf("expected rollback id recorded, got %q", pac.rolledBack)
	}
}

func TestCrossDistroHeadlessDryRunReinstallAndCache(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		caps     backend.SystemCapabilities
		prov     backend.PackageProvider
		wantLine string
		wantFull string
	}{
		{
			name:     "apt",
			caps:     backend.SystemCapabilities{OS: backend.OSRelease{ID: "debian", PrettyName: "Debian"}, HasApt: true},
			prov:     apt.NewProvider(apt.Options{Caps: backend.SystemCapabilities{HasApt: true}}),
			wantLine: "apt-get autoclean -y",
			wantFull: "apt-get clean",
		},
		{
			name:     "dnf",
			caps:     backend.SystemCapabilities{OS: backend.OSRelease{ID: "fedora", PrettyName: "Fedora"}, HasDnf: true, DnfBinary: "dnf5"},
			prov:     dnf.NewProvider(dnf.Options{Caps: backend.SystemCapabilities{HasDnf: true, DnfBinary: "dnf5"}}),
			wantLine: "dnf5 clean packages",
			wantFull: "dnf5 clean all",
		},
		{
			name:     "zypper",
			caps:     backend.SystemCapabilities{OS: backend.OSRelease{ID: "opensuse-tumbleweed", PrettyName: "openSUSE Tumbleweed"}, HasZypper: true},
			prov:     zypper.NewProvider(zypper.Options{Caps: backend.SystemCapabilities{OS: backend.OSRelease{ID: "opensuse-tumbleweed"}, HasZypper: true}}),
			wantLine: "zypper --non-interactive clean",
			wantFull: "zypper --non-interactive clean --all",
		},
		{
			name:     "apk",
			caps:     backend.SystemCapabilities{OS: backend.OSRelease{ID: "alpine", PrettyName: "Alpine Linux"}, HasApk: true},
			prov:     apk.NewProvider(apk.Options{Caps: backend.SystemCapabilities{HasApk: true}}),
			wantLine: "apk cache clean",
			wantFull: "apk cache purge",
		},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		o, err := ParseArgs([]string{"clean-cache", "--dry-run"})
		if err != nil {
			t.Fatal(err)
		}
		if err := Run(ctx, o, Env{
			Provider: tc.prov,
			Caps:     tc.caps,
			Config:   config.Default(),
			Out:      &out,
			Err:      &out,
		}); err != nil {
			t.Fatalf("%s clean-cache dry-run failed: %v", tc.name, err)
		}
		if !strings.Contains(out.String(), tc.wantLine) {
			t.Fatalf("%s expected %q in output:\n%s", tc.name, tc.wantLine, out.String())
		}

		out.Reset()
		oFull, err := ParseArgs([]string{"clean-cache", "--full", "--dry-run"})
		if err != nil {
			t.Fatal(err)
		}
		if err := Run(ctx, oFull, Env{
			Provider: tc.prov,
			Caps:     tc.caps,
			Config:   config.Default(),
			Out:      &out,
			Err:      &out,
		}); err != nil {
			t.Fatalf("%s clean-cache --full dry-run failed: %v", tc.name, err)
		}
		if !strings.Contains(out.String(), tc.wantFull) {
			t.Fatalf("%s --full expected %q in output:\n%s", tc.name, tc.wantFull, out.String())
		}
	}
}

func TestScopedCleanupCLIAurFlatpakSnap(t *testing.T) {
	ctx := context.Background()
	pac := &fakeProvider{
		id:   "pacman",
		name: "Pacman",
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "unused-native"}, Orphan: true, Installed: true},
		},
	}
	aur := &fakeProvider{
		id:   "aur",
		name: "AUR",
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "unused-aur"}, Orphan: true, Foreign: true, Installed: true},
		},
	}
	fp := &fakeProvider{id: "flatpak", name: "Flatpak"}
	sn := &fakeProvider{id: "snap", name: "Snap"}
	mp := backend.NewMultiProvider(pac, aur, fp, sn)

	var out bytes.Buffer
	env := Env{
		Provider: mp,
		Caps:     backend.SystemCapabilities{OS: backend.OSRelease{ID: "arch", PrettyName: "Arch Linux"}, HasPacman: true, HasYay: true, HasFlatpak: true, HasSnap: true},
		Config:   config.Default(),
		Out:      &out,
		Err:      &out,
	}

	// 1. --pacman orphans only removes native orphan, not aur.
	oPac, _ := ParseArgs([]string{"orphans", "--pacman", "--dry-run"})
	if err := Run(ctx, oPac, env); err != nil {
		t.Fatalf("orphans --pacman failed: %v", err)
	}
	if !strings.Contains(out.String(), "unused-native") || strings.Contains(out.String(), "unused-aur") {
		t.Fatalf("expected only native orphan for --pacman, got:\n%s", out.String())
	}

	// 2. --flatpak orphans targets flatpak provider cleanly even with 0 native orphans.
	out.Reset()
	oFP, _ := ParseArgs([]string{"orphans", "--flatpak", "--dry-run"})
	if err := Run(ctx, oFP, env); err != nil {
		t.Fatalf("orphans --flatpak failed: %v", err)
	}
	if !strings.Contains(out.String(), "flatpak -Rns") && !strings.Contains(out.String(), "flatpak") {
		t.Fatalf("expected flatpak command for orphans --flatpak, got:\n%s", out.String())
	}

	// 3. --snap orphans gives actionable error pointing to clean-cache --snap.
	oSnap, _ := ParseArgs([]string{"orphans", "--snap"})
	if err := Run(ctx, oSnap, env); err == nil || !strings.Contains(err.Error(), "clean-cache --snap") {
		t.Fatalf("expected actionable error for orphans --snap, got err=%v", err)
	}

	// 4. clean-cache --full --dry-run executes across all 4 active backends.
	out.Reset()
	oFull, _ := ParseArgs([]string{"clean-cache", "--full", "--dry-run"})
	if err := Run(ctx, oFull, env); err != nil {
		t.Fatalf("clean-cache --full failed: %v", err)
	}
	for _, want := range []string{"pacman -Sc", "aur -Sc", "flatpak -Sc", "snap -Sc"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("expected %q in all-source clean-cache dry-run:\n%s", want, out.String())
		}
	}
}

func TestOmarchyUpdateGuardCLIBlockAndExplicitBypass(t *testing.T) {
	ctx := context.Background()
	pac := &fakeProvider{
		id:   "pacman",
		name: "Pacman",
		updates: []backend.UpdateItem{{
			Key:            backend.PkgKey{Backend: "pacman", Repo: "core", Name: "bash"},
			CurrentVersion: "5.2-1",
			NewVersion:     "5.2-2",
		}},
	}
	fp := &fakeProvider{
		id:   "flatpak",
		name: "Flatpak",
	}
	mp := backend.NewMultiProvider(pac, fp)
	caps := backend.SystemCapabilities{
		OS:              backend.OSRelease{ID: "omarchy", PrettyName: "Omarchy"},
		HasPacman:       true,
		HasFlatpak:      true,
		HasOmarchyGuard: true,
	}

	var calledNonInteractive bool
	var capturedSpecs []backend.CommandSpec
	var outBuf, errBuf bytes.Buffer
	env := Env{
		Provider: mp,
		Caps:     caps,
		Config:   config.Default(),
		Out:      &outBuf,
		Err:      &errBuf,
		Hooks: RunnerHooks{
			NeedsSudo: func([]backend.CommandSpec) bool { return false },
			RunNonInteractive: func(_ context.Context, specs []backend.CommandSpec, _ *history.Store, _ *history.RunTracker, _ string, _ []string, _ []string, _ string, _ func(runner.ProgressEvent)) runner.TxResult {
				calledNonInteractive = true
				capturedSpecs = specs
				return runner.TxResult{Success: true, ExitCode: 0}
			},
		},
	}

	// 1. Default `rig update` on Omarchy blocks safely, explains hook + `omarchy update`, never runs pacman.
	oDef, err := ParseArgs([]string{"update"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, oDef, env); err == nil {
		t.Fatalf("expected default `rig update` on Omarchy to refuse direct pacman -Syu without --bypass-omarchy-hook")
	}
	if calledNonInteractive {
		t.Fatalf("must not invoke RunNonInteractive when stopped by Omarchy guard")
	}
	combined := outBuf.String() + errBuf.String()
	if !strings.Contains(combined, "omarchy update") || !strings.Contains(combined, "--bypass-omarchy-hook") {
		t.Fatalf("expected explanation naming `omarchy update` and `--bypass-omarchy-hook`, got:\n%s", combined)
	}

	// 2. Explicit `--flatpak` update on Omarchy runs cleanly without triggering pacman guard.
	outBuf.Reset()
	errBuf.Reset()
	oFP, _ := ParseArgs([]string{"update", "--flatpak"})
	if err := Run(ctx, oFP, env); err != nil {
		t.Fatalf("expected flatpak-only update on Omarchy to succeed, got %v", err)
	}
	if !calledNonInteractive || len(capturedSpecs) != 1 || capturedSpecs[0].Name != "flatpak" {
		t.Fatalf("expected flatpak update executed cleanly, got %+v", capturedSpecs)
	}

	// 3. Explicit `--bypass-omarchy-hook` enables OMARCHY_ALLOW_DIRECT_PACMAN=1 and runs upgrade.
	calledNonInteractive = false
	capturedSpecs = nil
	outBuf.Reset()
	errBuf.Reset()
	oBypass, _ := ParseArgs([]string{"update", "--bypass-omarchy-hook"})
	if err := Run(ctx, oBypass, env); err != nil {
		t.Fatalf("expected update --bypass-omarchy-hook to succeed, got %v", err)
	}
	if !calledNonInteractive || len(capturedSpecs) == 0 || !capturedSpecs[0].BypassOmarchyGuard {
		t.Fatalf("expected BypassOmarchyGuard enabled on pacman spec, got %+v", capturedSpecs)
	}

	// 4. `rig install <upgradable-native-pkg>` emitting `pacman -Syu` also enforces Omarchy guard unless --bypass-omarchy-hook.
	calledNonInteractive = false
	capturedSpecs = nil
	outBuf.Reset()
	errBuf.Reset()
	pac.avail = []backend.Package{{
		Key:              backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "bash"},
		Version:          "5.2-2",
		Installed:        true,
		InstalledVersion: "5.2-1",
		Upgradable:       true,
	}}
	pac.installed = []backend.Package{{
		Key:              backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "bash"},
		Version:          "5.2-1",
		Installed:        true,
		InstalledVersion: "5.2-1",
	}}
	oInstUp, _ := ParseArgs([]string{"install", "bash"})
	if err := Run(ctx, oInstUp, env); err == nil {
		t.Fatalf("expected `rig install bash` (when upgradable -> -Syu) to stop on Omarchy guard")
	}
	if calledNonInteractive {
		t.Fatalf("must not execute pacman -Syu on install upgrade without --bypass-omarchy-hook")
	}
	oInstBypass, _ := ParseArgs([]string{"install", "--bypass-omarchy-hook", "bash"})
	if err := Run(ctx, oInstBypass, env); err != nil {
		t.Fatalf("expected `rig install --bypass-omarchy-hook bash` to succeed, got %v", err)
	}
	if !calledNonInteractive || len(capturedSpecs) == 0 || !capturedSpecs[0].BypassOmarchyGuard {
		t.Fatalf("expected BypassOmarchyGuard set on install upgrade spec, got %+v", capturedSpecs)
	}
}

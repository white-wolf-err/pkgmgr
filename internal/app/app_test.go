package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

type fakeBackend struct {
	id        string
	name      string
	available []backend.Package
	installed []backend.Package
	updates   []backend.UpdateItem
	repos     []backend.RepoInfo
	backups   []backend.BackupEntry
}

func (f *fakeBackend) ID() string {
	if f.id != "" {
		return f.id
	}
	return "pacman"
}
func (f *fakeBackend) DisplayName() string {
	if f.name != "" {
		return f.name
	}
	return "Pacman"
}
func (f *fakeBackend) Available(context.Context) bool { return true }

func (f *fakeBackend) ListAvailable(context.Context) ([]backend.Package, error) {
	return append([]backend.Package(nil), f.available...), nil
}

func (f *fakeBackend) ListInstalled(context.Context) ([]backend.Package, error) {
	return append([]backend.Package(nil), f.installed...), nil
}

func (f *fakeBackend) ListUpdates(context.Context) ([]backend.UpdateItem, error) {
	return append([]backend.UpdateItem(nil), f.updates...), nil
}

func (f *fakeBackend) Inspect(_ context.Context, key backend.PkgKey) (backend.Package, error) {
	return backend.Package{
		Key:          key,
		Version:      "1.2.3-1",
		Description:  "Mocked package details for " + key.Name,
		URL:          "https://example.org/" + key.Name,
		DependsOn:    []string{"alsa-lib", "cairo", "gcc-libs", "gdk-pixbuf2", "glib2", "glibc", "gtk3", "webkit2gtk-4.1"},
		DetailLoaded: true,
	}, nil
}

func (f *fakeBackend) DryRun(_ context.Context, actions []backend.TxAction, _ bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	for _, a := range actions {
		res.Items = append(res.Items, backend.DryRunItem{
			Key:       a.Pkg.Key,
			Version:   a.Pkg.Version,
			SizeBytes: 1024 * 1024,
			Action:    a.Op.String(),
		})
		res.NetDownloadBytes += 1024 * 1024
	}
	return res, nil
}

func (f *fakeBackend) BuildTx(actions []backend.TxAction, interactive bool, explicitPrefix bool) ([]backend.CommandSpec, error) {
	var targets []string
	for _, a := range actions {
		if a.Op == backend.OpSystemUpgrade {
			args := []string{"-Syu"}
			if !interactive {
				args = append(args, "--noconfirm", "--noprogressbar")
			}
			return []backend.CommandSpec{{Name: "pacman", Args: args}}, nil
		}
		targets = append(targets, a.Pkg.Key.Target(explicitPrefix))
	}
	args := []string{"-S", "--needed"}
	if !interactive {
		args = append(args, "--noconfirm", "--noprogressbar")
	}
	args = append(args, targets...)
	return []backend.CommandSpec{{Name: "pacman", Args: args}}, nil
}

func (f *fakeBackend) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"-Syu"}
	if !interactive {
		args = append(args, "--noconfirm", "--noprogressbar")
	}
	return []backend.CommandSpec{{Name: "pacman", Args: args}}, nil
}

func (f *fakeBackend) BuildCleanupOrphans(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"-Rns"}
	if !interactive {
		args = append(args, "--noconfirm", "--noprogressbar")
	}
	args = append(args, pkgs...)
	return []backend.CommandSpec{{Name: "pacman", Args: args}}, nil
}

func (f *fakeBackend) BuildCleanupCache(interactive bool) ([]backend.CommandSpec, error) {
	return f.BuildCleanupCacheMode(backend.CacheCleanSmart, interactive)
}

func (f *fakeBackend) BuildCleanupCacheMode(mode backend.CacheCleanMode, interactive bool) ([]backend.CommandSpec, error) {
	if mode == backend.CacheCleanFull {
		return []backend.CommandSpec{{Name: "pacman", Args: []string{"-Scc"}, AutoConfirmPrompts: !interactive}}, nil
	}
	if !interactive {
		return []backend.CommandSpec{{Name: "paccache", Args: []string{"-rk2", "-y"}}}, nil
	}
	return []backend.CommandSpec{{Name: "paccache", Args: []string{"-rk2"}}}, nil
}

func (f *fakeBackend) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"-S"}
	if !interactive {
		args = append(args, "--noconfirm", "--noprogressbar")
	}
	args = append(args, pkgs...)
	return []backend.CommandSpec{{Name: "pacman", Args: args}}, nil
}

func (f *fakeBackend) ProtectedPackages(context.Context) (map[string]string, error) {
	return map[string]string{"pacman": "HoldPkg"}, nil
}

func (f *fakeBackend) ListRepos(context.Context) ([]backend.RepoInfo, error) {
	return append([]backend.RepoInfo(nil), f.repos...), nil
}

func (f *fakeBackend) PreviewReorder(_ context.Context, orderedIDs []string) (backend.RepoChangeDiff, error) {
	return backend.RepoChangeDiff{
		TargetPath:  "/etc/pacman.conf",
		UnifiedDiff: "--- /etc/pacman.conf\n+++ /etc/pacman.conf\n-omarchy\n+extra\n",
		Validated:   true,
		OldOrder:    []string{"omarchy", "core", "extra"},
		NewOrder:    orderedIDs,
		NewContent:  []byte("[extra]\n"),
	}, nil
}

func (f *fakeBackend) ApplyReorder(context.Context, backend.RepoChangeDiff) error { return nil }
func (f *fakeBackend) ListBackups(context.Context) ([]backend.BackupEntry, error) {
	return f.backups, nil
}
func (f *fakeBackend) RollbackBackup(context.Context, string) error { return nil }

type fakeNetProber struct {
	target backend.NetProbeTarget
	res    backend.ProbeResult
}

func (f fakeNetProber) Target() backend.NetProbeTarget { return f.target }
func (f fakeNetProber) Probe(context.Context) backend.ProbeResult {
	return f.res
}

func newTestModel(t *testing.T, dryRun bool) Model {
	t.Helper()
	fb := &fakeBackend{
		available: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0.1-1", RepoPriority: 1, Installed: true, InstalledVersion: "161.0.1-1"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0.1-1", RepoPriority: 3},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.7.1-2", RepoPriority: 3, Description: "CLI JSON processor"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "neovim"}, Version: "0.11.0-1", RepoPriority: 3},
		},
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", Installed: true, Protected: true, ProtectReason: "HoldPkg", Reason: backend.ReasonExplicit},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "ripgrep"}, Version: "14.1.1-1", Installed: true, Reason: backend.ReasonExplicit},
		},
		updates: []backend.UpdateItem{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "chromium"}, CurrentVersion: "158.0-1", NewVersion: "158.1-1"},
		},
		repos: []backend.RepoInfo{
			{ID: "omarchy", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 1, PackageCount: 399},
			{ID: "core", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 2, PackageCount: 250},
			{ID: "extra", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 3, PackageCount: 14000},
		},
	}

	cacheStore, err := cache.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("cache store: %v", err)
	}
	histStore, err := history.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("history store: %v", err)
	}

	netTarget := backend.NetProbeTarget{
		Address:     "pkgs.omarchy.org:443",
		Host:        "pkgs.omarchy.org",
		Port:        "443",
		DisplayHost: "PKGS.OMARCHY.ORG",
		Source:      "test",
	}
	return NewModel(Options{
		Provider:    fb,
		RepoManager: fb,
		Caps:        backend.SystemCapabilities{OS: backend.OSRelease{ID: "omarchy", PrettyName: "Omarchy"}, HasPacman: true},
		Config:      config.Default(),
		ConfigPath:  t.TempDir() + "/config.toml",
		CacheStore:  cacheStore,
		History:     histStore,
		InitialTab:  components.TabInstall,
		DryRun:      dryRun,
		NetProber: fakeNetProber{
			target: netTarget,
			res: backend.ProbeResult{
				CheckedAt: time.Now(),
				Target:    netTarget,
				Latency:   18 * time.Millisecond,
			},
		},
	})
}

func waitOutputContains(t *testing.T, tm *teatest.TestModel, substr string) {
	t.Helper()
	waitOutputContainsAll(t, tm, substr)
}

func waitOutputContainsAll(t *testing.T, tm *teatest.TestModel, substrs ...string) {
	t.Helper()
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		plain := ansi.Strip(string(bts))
		for _, sub := range substrs {
			if !bytes.Contains(bts, []byte(sub)) && !strings.Contains(plain, sub) {
				return false
			}
		}
		return true
	}, teatest.WithDuration(4*time.Second), teatest.WithCheckInterval(25*time.Millisecond))
}

func TestTUIQuitAndResponsiveLayouts(t *testing.T) {
	for _, sz := range [][2]int{{140, 40}, {95, 30}, {72, 24}} {
		m := newTestModel(t, true)
		tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(sz[0], sz[1]))
		waitOutputContainsAll(t, tm, "1 Install", "neovim")
		// Esc at root must NOT quit; only 'q' quits.
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
		tm.Type("q")
		tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	}
}

func TestVimNavigationTabCycleUnselectAndDryRun(t *testing.T) {
	m := newTestModel(t, true)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 36))

	waitOutputContains(t, tm, "neovim")

	// Space selects current item; x unselects all.
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	waitOutputContains(t, tm, "+1 install")
	tm.Type("x")
	waitOutputContains(t, tm, "Unselected 1")

	// Search with '/' (beam cursor), type 'jq', Esc exits search, Space selects.
	tm.Type("/")
	tm.Type("jq")
	waitOutputContains(t, tm, "Mocked package details for jq")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})

	// Tab cycles Install -> Remove -> Updates.
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	waitOutputContains(t, tm, "ripgrep")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	waitOutputContains(t, tm, "chromium")

	// System Update 'U' -> Enter executes dry-run cleanly.
	tm.Type("U")
	waitOutputContains(t, tm, "Confirm Transaction")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitOutputContains(t, tm, "Dry-Run Simulation Complete")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

func TestPreferredRepoSettingAndDetailHangingIndent(t *testing.T) {
	// Test DetailCard hanging indent and bright "Not installed" styling.
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	card := components.RenderDetailCard(th, &backend.Package{
		Key:       backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "buzz"},
		Version:   "0.5.30-1",
		DependsOn: []string{"alsa-lib", "cairo", "gcc-libs", "gdk-pixbuf2", "glib2", "glibc", "gtk3", "webkit2gtk-4.1"},
	}, false, 60, 24, false)
	if !strings.Contains(card, "Not installed") {
		t.Fatalf("expected Not installed status in detail card")
	}
	for _, line := range strings.Split(card, "\n") {
		if strings.Contains(line, "webkit2gtk-4.1") && !strings.HasPrefix(line, "              ") {
			t.Fatalf("wrapped Depends On line missing 14-space hanging indent: %q", line)
		}
	}

	m := newTestModel(t, true)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 36))
	waitOutputContains(t, tm, "1 Install")

	// Open Settings, navigate to row 6 (Preferred Repo), cycle to 'extra' via 'l'.
	tm.Type("s")
	waitOutputContains(t, tm, "Preferred Repo")
	tm.Type("jjjjjj")
	tm.Type("l") // auto -> omarchy
	tm.Type("l") // omarchy -> core
	tm.Type("l") // core -> extra
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})

	tm.Type("q")
	finalModel := tm.FinalModel(t, teatest.WithFinalTimeout(3*time.Second)).(Model)
	if finalModel.cfg.Priorities.PreferredRepo != "extra" {
		t.Fatalf("expected preferred_repo 'extra', got %q", finalModel.cfg.Priorities.PreferredRepo)
	}
	// First firefox entry in sorted list should now be extra/firefox!
	if finalModel.available[finalModel.availMatches[0].Index].Key.Repo != "extra" {
		t.Fatalf("expected extra/firefox sorted first, got %s", finalModel.available[finalModel.availMatches[0].Index].Key.String())
	}
}

func TestUIVariationsRenderAndCycle(t *testing.T) {
	m := newTestModel(t, true)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(136, 36))
	waitOutputContains(t, tm, "1 Install")

	// modern -> minimal
	tm.Type("v")
	waitOutputContains(t, tm, "[minimal]")
	// minimal -> workbench (3-pane cockpit with Sources & Basket)
	tm.Type("v")
	waitOutputContains(t, tm, "Basket")
	// workbench -> compact (inline descriptions)
	tm.Type("v")
	waitOutputContains(t, tm, "CLI JSON processor")
	// compact -> modern
	tm.Type("v")
	waitOutputContains(t, tm, "[modern]")

	tm.Type("q")
	finalModel := tm.FinalModel(t, teatest.WithFinalTimeout(3*time.Second)).(Model)
	if finalModel.cfg.General.UIVariant != config.VariantModern {
		t.Fatalf("expected full cycle back to modern, got %q", finalModel.cfg.General.UIVariant)
	}
}

func TestLayoutDimensionsInvariant(t *testing.T) {
	fb := &fakeBackend{
		available: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "aether"}, Version: "4.33.0-1", RepoPriority: 1, Installed: true, InstalledVersion: "4.33.0-1", DownloadSize: 13 * 1024 * 1024, Description: "Theme manager for Omarchy desktop"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "buzz"}, Version: "0.5.30-1", RepoPriority: 1, DownloadSize: 97 * 1024 * 1024, Description: "Workspace where humans and AI agents build together"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "chromium"}, Version: "158.0.8127.107-2", RepoPriority: 1, Installed: true, InstalledVersion: "158.0.8127.88-3", Upgradable: true, DownloadSize: 112 * 1024 * 1024, Description: "Chromium browser built for Omarchy"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0.1-1", RepoPriority: 1, Installed: true, InstalledVersion: "161.0.1-1", DownloadSize: 86 * 1024 * 1024, Description: "Omarchy customized Firefox browser"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0.1-1", RepoPriority: 3, DownloadSize: 84 * 1024 * 1024, Description: "Fast, Private & Safe Web Browser"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.8.2-1", RepoPriority: 3, DownloadSize: 420 * 1024, Description: "Command-line JSON processor"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "neovim"}, Version: "0.11.0-1", RepoPriority: 3, Installed: true, InstalledVersion: "0.11.0-1", DownloadSize: 8 * 1024 * 1024, Description: "Fork of Vim aiming to improve user experience"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", RepoPriority: 2, Installed: true, InstalledVersion: "7.1.0-1", Protected: true, ProtectReason: "HoldPkg", DownloadSize: 1100 * 1024, Description: "A library-based package manager with dependency support"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "ripgrep"}, Version: "14.1.1-1", RepoPriority: 3, Installed: true, InstalledVersion: "14.1.1-1", DownloadSize: 1800 * 1024, Description: "Search tool combining usability of ag with speed of ack"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "vi"}, Version: "1:070224-9", RepoPriority: 1, Installed: true, InstalledVersion: "1:070224-9", DownloadSize: 310 * 1024, Description: "The original ex/vi text editor"},
		},
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", Installed: true, Protected: true, ProtectReason: "HoldPkg", Reason: backend.ReasonExplicit},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "ripgrep"}, Version: "14.1.1-1", Installed: true, Reason: backend.ReasonExplicit},
		},
		updates: []backend.UpdateItem{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "chromium"}, CurrentVersion: "158.0-1", NewVersion: "158.1-1"},
		},
		repos: []backend.RepoInfo{
			{ID: "omarchy", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 1, PackageCount: 399},
			{ID: "core", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 2, PackageCount: 272},
			{ID: "extra", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 3, PackageCount: 14953},
			{ID: "multilib", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 4, PackageCount: 296},
		},
	}

	dumpDir := os.Getenv("RIG_DUMP_DIR")
	for _, variant := range config.UIVariants {
		for _, sz := range [][2]int{{160, 44}, {130, 30}, {100, 40}, {96, 26}, {48, 48}, {48, 18}} {
			cfg := config.Default()
			cfg.General.UIVariant = variant
			m := NewModel(Options{
				Provider:    fb,
				RepoManager: fb,
				Caps:        backend.SystemCapabilities{OS: backend.OSRelease{ID: "omarchy", PrettyName: "Omarchy"}, HasPacman: true},
				Config:      cfg,
				ConfigPath:  filepath.Join(t.TempDir(), "config.toml"),
				InitialTab:  components.TabInstall,
			})
			m.width = sz[0]
			m.height = sz[1]
			inW := m.searchInputWidth(sz[0])
			m.installInput.SetWidth(inW)
			m.removeInput.SetWidth(inW)
			m.repos = fb.repos
			m.rebuildInstallChips(fb.repos)
			m.applySnapshot(fb.available, fb.installed, fb.updates)
			m.installCursor = 1 // buzz
			m.detailCache[fb.available[1].Key.String()] = backend.Package{
				Key:          fb.available[1].Key,
				Version:      "0.5.30-1",
				Architecture: "x86_64",
				Description:  "Workspace where humans and AI agents build together, on a Nostr relay you own",
				URL:          "https://github.com/block/buzz",
				Licenses:     []string{"Apache-2.0"},
				DependsOn:    []string{"alsa-lib", "cairo", "gcc-libs", "gdk-pixbuf2", "glib2", "glibc", "gst-plugins-good", "gtk3", "hicolor-icon-theme", "opus", "webkit2gtk-4.1"},
				Conflicts:    []string{"buzz-appimage", "buzz-bin"},
				DownloadSize: 97 * 1024 * 1024,
				DetailLoaded: true,
			}
			m.queue[fb.available[5].Key.String()] = backend.TxAction{Op: backend.OpInstall, Pkg: fb.available[5]}
			m.queue[fb.available[8].Key.String()] = backend.TxAction{Op: backend.OpRemove, Pkg: fb.available[8], RemoveFlags: "-Rs"}

			view := m.View().Content
			lines := strings.Split(view, "\n")
			if len(lines) > sz[1] {
				t.Fatalf("variant %s (%dx%d): rendered %d lines exceeding height %d", variant, sz[0], sz[1], len(lines), sz[1])
			}
			for idx, ln := range lines {
				if w := lipgloss.Width(ln); w > sz[0] {
					t.Fatalf("variant %s (%dx%d) line %d exceeded width %d (got %d): %q", variant, sz[0], sz[1], idx, sz[0], w, ln)
				}
			}

			if dumpDir != "" {
				_ = os.MkdirAll(dumpDir, 0o755)
				_ = os.WriteFile(filepath.Join(dumpDir, fmt.Sprintf("%s_%dx%d.txt", variant, sz[0], sz[1])), []byte(ansi.Strip(view)), 0o644)
			}
		}
	}
}

func TestModernResponsiveTiledModesSearchAndHistory(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	m := newTestModel(t, true)
	m.repos = []backend.RepoInfo{
		{ID: "omarchy", PackageCount: 399},
		{ID: "core", PackageCount: 250},
		{ID: "extra", PackageCount: 14000},
	}
	m.rebuildInstallChips(m.repos)
	m.applySnapshot([]backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "0ad"}, Version: "0.28.0-3", DownloadSize: 18 * 1024 * 1024, Description: "Cross-platform RTS game"},
	}, nil, nil)

	// 1. Wide horizontal tile -> side-by-side (Packages and Package Info on same row).
	m.width, m.height = 120, 36
	m.installInput.SetWidth(m.searchInputWidth(m.width))
	wideView := ansi.Strip(m.View().Content)
	if !strings.Contains(wideView, "Search [/]") || !strings.Contains(wideView, "Package Info") {
		t.Fatalf("expected TUI Search [/] box and Package Info in wide mode:\n%s", wideView)
	}
	if !strings.Contains(wideView, "▸") || !strings.Contains(wideView, "18.0M") {
		t.Fatalf("expected polished pointer cursor and size column in wide mode:\n%s", wideView)
	}
	if strings.Contains(wideView, "\n| ") {
		t.Fatalf("unexpected raw pipe selection rail on package row:\n%s", wideView)
	}

	// 2. Narrow tall tile (e.g. 4-column tile 48x48) -> horizontal split (Packages on top, Package Info below).
	m.width, m.height = 48, 48
	m.installInput.SetWidth(m.searchInputWidth(m.width))
	stackedView := ansi.Strip(m.View().Content)
	pkgIdx := strings.Index(stackedView, "Packages")
	infoIdx := strings.Index(stackedView, "Package Info")
	if pkgIdx < 0 || infoIdx < 0 || infoIdx <= pkgIdx {
		t.Fatalf("expected Package Info stacked below Packages in 48x48 tiled mode:\n%s", stackedView)
	}

	// 3. Narrow short tile (48x18) -> no horizontal or vertical space -> hide Package Info.
	m.width, m.height = 48, 18
	m.installInput.SetWidth(m.searchInputWidth(m.width))
	tinyView := ansi.Strip(m.View().Content)
	if strings.Contains(tinyView, "Package Info") {
		t.Fatalf("expected Package Info hidden when neither side nor bottom space exists (48x18):\n%s", tinyView)
	}

	// 4. Verify search focus + beam cursor lands cleanly inside the TUI Search box input line.
	m.width, m.height = 120, 36
	m.installInput.SetWidth(m.searchInputWidth(m.width))
	updated, _ := m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	m = updated.(Model)
	v := m.View()
	if v.Cursor == nil {
		t.Fatalf("expected non-nil beam cursor while search active")
	}
	lines := strings.Split(ansi.Strip(v.Content), "\n")
	if v.Cursor.Position.Y <= 0 || v.Cursor.Position.Y >= len(lines) {
		t.Fatalf("invalid cursor Y=%d", v.Cursor.Position.Y)
	}
	if !strings.Contains(lines[v.Cursor.Position.Y-1], "Search [INSERT]") {
		t.Fatalf("expected cursor Y=%d to sit right inside Search [INSERT] box; row above was %q", v.Cursor.Position.Y, lines[v.Cursor.Position.Y-1])
	}
	x0 := v.Cursor.Position.X
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	m = updated.(Model)
	if c2 := m.View().Cursor; c2 == nil || c2.Position.X != x0+1 {
		t.Fatalf("expected cursor X to advance by 1 from %d, got %+v", x0, c2)
	}

	// 5. Dry-run transaction logs to history and opens cleanly via 'o' Operation History modal.
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = updated.(Model)
	m.opts.DryRun = true
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	m = updated.(Model)
	histView := ansi.Strip(m.View().Content)
	if !strings.Contains(histView, "Operation & Install History Log") || !strings.Contains(histView, "DRY_RUN") {
		t.Fatalf("expected Operation History modal with logged DRY_RUN entry:\n%s", histView)
	}
	// Cycle filter All -> Transactions inside Operation History modal.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	txHist := ansi.Strip(m.View().Content)
	if !strings.Contains(txHist, "DRY_RUN") || !strings.Contains(txHist, "Cmd:") {
		t.Fatalf("expected Transactions filter and Cmd inspector inside Operation History modal:\n%s", txHist)
	}
}

func TestInAppInteractiveModalFlowInTUI(t *testing.T) {
	m := newTestModel(t, false)
	m.width, m.height = 120, 34

	specs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "printf 'Proceed? [Y/n] '; IFS= read -r ans; printf 'INAPP:%s\\n' \"$ans\""},
		Description: "In-app interactive test",
	}}
	next, cmd := m.launchInteractive(specs, []string{"install:jq"})
	m = next.(Model)
	if m.modal != ModalInteractivePTY || m.interactiveSess == nil {
		t.Fatalf("expected ModalInteractivePTY active, got modal=%v err=%q", m.modal, m.statusMsg)
	}
	if cmd == nil {
		t.Fatalf("expected non-nil command watching interactive PTY")
	}

	// Wait until prompt renders right inside the TUI View().
	deadline := time.Now().Add(5 * time.Second)
	promptShown := false
	for time.Now().Before(deadline) {
		v := m.View()
		plain := ansi.Strip(v.Content)
		if strings.Contains(plain, "Interactive PTY") && strings.Contains(plain, "Proceed? [Y/n]") {
			if v.Cursor == nil {
				t.Fatalf("expected visible terminal cursor inside ModalInteractivePTY while running")
			}
			promptShown = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !promptShown {
		t.Fatalf("timed out waiting for in-app interactive prompt in View():\n%s", ansi.Strip(m.View().Content))
	}

	// Send 'Y' and Enter directly through Model.Update!
	next, _ = m.Update(tea.KeyPressMsg{Code: 'Y', Text: "Y"})
	m = next.(Model)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)

	select {
	case <-m.interactiveSess.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for interactive PTY session to complete")
	}

	res, _ := m.interactiveSess.Result()
	next, _ = m.Update(ptyFinishedMsg{res: res})
	m = next.(Model)

	finishedView := ansi.Strip(m.View().Content)
	if !strings.Contains(finishedView, "INAPP:Y") || !strings.Contains(finishedView, "Complete") {
		t.Fatalf("expected INAPP:Y and Complete status in finished modal:\n%s", finishedView)
	}

	// Pressing Enter closes the finished modal cleanly.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if m.modal != ModalNone || m.interactiveSess != nil {
		t.Fatalf("expected modal closed and session cleared, got modal=%v", m.modal)
	}
}

func TestPersistentSearchSelectionAndDoubleEsc(t *testing.T) {
	m := newTestModel(t, true)
	m.width, m.height = 140, 38
	m.applySnapshot([]backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0.1-1", RepoPriority: 1},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0.1-1", RepoPriority: 3},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.7.1-2", RepoPriority: 3},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "neovim"}, Version: "0.11.0-1", RepoPriority: 3},
	}, nil, nil)

	// Enter search, type "firefox", move down to extra/firefox, press Space -> selects while keeping results persistent.
	next, _ := m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	m = next.(Model)
	for _, ch := range "firefox" {
		next, _ = m.Update(tea.KeyPressMsg{Code: ch, Text: string(ch)})
		m = next.(Model)
	}
	m.availMatches = m.availIdx.Search(context.Background(), m.installInput.Value(), m.syncInstallOpts())
	if len(m.availMatches) != 2 {
		t.Fatalf("expected 2 firefox matches, got %d", len(m.availMatches))
	}

	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(Model)
	if m.installCursor != 1 {
		t.Fatalf("expected cursor on row 1 after Down, got %d", m.installCursor)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = next.(Model)
	if m.installInput.Value() != "firefox" || len(m.availMatches) != 2 {
		t.Fatalf("expected search query & results persistent after Space, got q=%q len=%d", m.installInput.Value(), len(m.availMatches))
	}
	if _, ok := m.queue["pacman:extra:system:firefox"]; !ok {
		t.Fatalf("expected extra/firefox selected in queue, got %+v", m.queue)
	}

	// Background catalog sync arriving mid-search must preserve query AND cursor.
	m.applySnapshot(m.available, m.installed, m.updates)
	if m.installInput.Value() != "firefox" || len(m.availMatches) != 2 || m.installCursor != 1 {
		t.Fatalf("expected applySnapshot to preserve query/matches/cursor, got q=%q len=%d cur=%d", m.installInput.Value(), len(m.availMatches), m.installCursor)
	}

	// Press Enter in search mode -> locks results in Normal mode without launching confirm prematurely.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if m.installSearch || m.modal != ModalNone || m.installInput.Value() != "firefox" {
		t.Fatalf("expected Enter to lock persistent results in Normal mode, got search=%v modal=%v q=%q", m.installSearch, m.modal, m.installInput.Value())
	}

	// Press Esc in Normal mode -> clears search and returns to full normal list while keeping queued selection.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(Model)
	m.availMatches = m.availIdx.Search(context.Background(), m.installInput.Value(), m.syncInstallOpts())
	if m.installInput.Value() != "" || len(m.availMatches) != 4 {
		t.Fatalf("expected Esc in Normal mode to clear filter back to 4 pkgs, got q=%q len=%d", m.installInput.Value(), len(m.availMatches))
	}
	if _, ok := m.queue["pacman:extra:system:firefox"]; !ok {
		t.Fatalf("expected queued selection preserved after clearing search")
	}
}

func TestLongPackageNamesTiledDescriptionHiddenAndRichDetails(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	m := newTestModel(t, true)
	pkgs := []backend.Package{
		{
			Key:          backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "aarch64-linux-gnu-binutils"},
			Version:      "2.47-1",
			Description:  "A set of programs to assemble and manipulate binary and object files for the ARM64 target",
			DownloadSize: 2800 * 1024,
			RepoPriority: 3,
		},
		{
			Key:          backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"},
			Version:      "1.8.2-1",
			Description:  "Command-line JSON processor",
			DownloadSize: 420 * 1024,
			RepoPriority: 3,
		},
		{
			Key:          backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "chromium"},
			Version:      "158.1-1",
			Description:  "Chromium web browser",
			DownloadSize: 112 * 1024 * 1024,
			RepoPriority: 1,
		},
	}
	inst := []backend.Package{
		{
			Key:         backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "aarch64-linux-gnu-binutils"},
			Version:     "2.47-1",
			Description: "ARM64 binutils installed",
			Installed:   true,
			Reason:      backend.ReasonExplicit,
		},
		{
			Key:              backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "chromium"},
			Version:          "158.0-1",
			InstalledVersion: "158.0-1",
			Description:      "Chromium web browser",
			Installed:        true,
			Reason:           backend.ReasonExplicit,
		},
	}
	ups := []backend.UpdateItem{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "chromium"}, CurrentVersion: "158.0-1", NewVersion: "158.1-1"},
	}
	m.applySnapshot(pkgs, inst, ups)
	m.queue[pkgs[1].Key.String()] = backend.TxAction{Op: backend.OpInstall, Pkg: pkgs[1]}

	// 1. Wide full-screen modern layout (200x44): full package name AND description before version AND Selected Packages box.
	m.width, m.height = 200, 44
	wideView := ansi.Strip(m.View().Content)
	if !strings.Contains(wideView, "aarch64-linux-gnu-binutils") {
		t.Fatalf("expected full package name without truncation in wide mode:\n%s", wideView)
	}
	if !strings.Contains(wideView, "DESCRIPTION") || !strings.Contains(wideView, "Selected Packages") {
		t.Fatalf("expected DESCRIPTION column and Selected Packages panel in wide mode:\n%s", wideView)
	}

	// 2. Tiled low-real-estate modes (stacked 88x36 and compact 96x26): description column removed, full package name preserved.
	m.width, m.height = 88, 36
	tiledView := ansi.Strip(m.View().Content)
	if strings.Contains(tiledView, "DESCRIPTION") {
		t.Fatalf("expected DESCRIPTION removed in tiled stacked mode:\n%s", tiledView)
	}
	if !strings.Contains(tiledView, "aarch64-linux-gnu-binutils") {
		t.Fatalf("expected full package name in tiled stacked mode:\n%s", tiledView)
	}

	m.cfg.General.UIVariant = config.VariantCompact
	m.width, m.height = 96, 26
	compactTiled := ansi.Strip(m.View().Content)
	if strings.Contains(compactTiled, "DESCRIPTION") {
		t.Fatalf("expected DESCRIPTION removed in narrow tiled compact mode:\n%s", compactTiled)
	}
	if !strings.Contains(compactTiled, "aarch64-linux-gnu-binutils") {
		t.Fatalf("expected full package name in narrow tiled compact mode:\n%s", compactTiled)
	}

	// 3. Remove tab wide mode shows REPO instead of REASON/VERSION, plus S status indicators (dot/arrow).
	m.cfg.General.UIVariant = config.VariantModern
	m.activeTab = components.TabRemove
	m.width, m.height = 200, 44
	remView := ansi.Strip(m.View().Content)
	if strings.Contains(remView, "REASON") || strings.Contains(remView, "VERSION") {
		t.Fatalf("expected REASON and VERSION columns removed from Remove tab:\n%s", remView)
	}
	if !strings.Contains(remView, "REPO") || !strings.Contains(remView, "[extra]") || !strings.Contains(remView, "●") || !strings.Contains(remView, "↑") {
		t.Fatalf("expected REPO column and installed/update status icons on Remove tab:\n%s", remView)
	}

	// 3b. Install tab shows prominent S status column as the LAST column,
	// including Updates chip filtering and reconciled Installed/Upgradable badges.
	m.activeTab = components.TabInstall
	instView := ansi.Strip(m.View().Content)
	if !strings.Contains(instView, "REPO") || !strings.Contains(instView, " S") || !strings.Contains(instView, "●") || !strings.Contains(instView, "↑") {
		t.Fatalf("expected prominent S column with ● and ↑ badges on Install tab:\n%s", instView)
	}
	for _, line := range strings.Split(instView, "\n") {
		if strings.Contains(line, "REPO") && strings.Contains(line, "PACKAGE") && strings.Contains(line, "VERSION") {
			verIdx := strings.Index(line, "VERSION")
			sIdx := strings.LastIndex(line, " S")
			if sIdx <= verIdx {
				t.Fatalf("expected status column S after VERSION in last column, got header: %q", line)
			}
			break
		}
	}
	// Updates chip (index 2) filters cleanly to chromium only.
	m.installChipIdx = 2
	m.availMatches = m.availIdx.Search(context.Background(), "", m.syncInstallOpts())
	if len(m.availMatches) != 1 || m.available[m.availMatches[0].Index].Key.Name != "chromium" {
		t.Fatalf("expected Updates chip to filter to chromium only, got %+v", m.availMatches)
	}
	m.installChipIdx = 0
	m.availMatches = m.availIdx.Search(context.Background(), "", m.syncInstallOpts())

	// 4. Rich Package Info card metadata, explicit Description row & scrolling.
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	richPkg := &backend.Package{
		Key:           backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"},
		Description:   "A library-based package manager with dependency support",
		Version:       "7.1.0-1",
		Installed:     true,
		Reason:        backend.ReasonDependency,
		InstallScript: "No",
		SHA256Sum:     "eff2eca0ee72838bf97a262ae923567ac29f6f2588d137bf78d59596cde9c716",
		Signatures:    "632C3CC0D1C9CAF6",
		ExtendedData:  "pkgtype=pkg",
		FileCount:     426,
		Binaries:      []string{"pacman", "makepkg", "vercmp"},
		BackupFiles:   []string{"/etc/pacman.conf [modified]"},
		AlsoInRepos:   []string{"extra (7.1.0-1)"},
		DependsOn:     []string{"bash", "curl", "glibc"},
	}
	card, maxScroll := components.RenderDetailCardView(th, richPkg, components.DetailCardOpts{
		Width:    60,
		Height:   12,
		IsQueued: true,
		QueuedOp: backend.OpRemove,
	})
	if !strings.Contains(card, "[- Queued]") || !strings.Contains(card, "Description:") || !strings.Contains(card, "Also In:") {
		t.Fatalf("expected queued badge, Description row, and Also In repos in detail card:\n%s", card)
	}
	if maxScroll <= 0 {
		t.Fatalf("expected scrollable overflow for rich detail card at height 12")
	}
	scrolledCard, _ := components.RenderDetailCardView(th, richPkg, components.DetailCardOpts{
		Width:        60,
		Height:       12,
		ScrollOffset: maxScroll,
		IsQueued:     true,
		QueuedOp:     backend.OpRemove,
	})
	if !strings.Contains(scrolledCard, "426 installed file(s)") || !strings.Contains(scrolledCard, "/etc/pacman.conf [modified]") {
		t.Fatalf("expected installed file count, binaries, and modified backup files after scrolling:\n%s", scrolledCard)
	}

	// 5. Progressive sync primarySyncedMsg displays native packages before full catalog finishes,
	// and InitialSource chip identity stays locked across new repo additions (e.g. flathub inserted before aur).
	mSync := NewModel(Options{
		Provider:      m.provider,
		InitialSource: "aur",
		Caps:          backend.SystemCapabilities{OS: backend.OSRelease{ID: "arch"}, HasPacman: true, HasYay: true},
	})
	ns1, _ := mSync.Update(primarySyncedMsg{
		repos:     []backend.RepoInfo{{ID: "core"}, {ID: "extra"}},
		available: []backend.Package{{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Name: "bash"}, Description: "GNU Bourne Again shell", Version: "5.2-1"}},
	})
	mSync1 := ns1.(Model)
	if len(mSync1.availMatches) != 0 {
		t.Fatalf("expected aur filter active on primarySyncedMsg before aur arrives, got %+v", mSync1.availMatches)
	}
	ns2, _ := mSync1.Update(catalogSyncedMsg{
		repos: []backend.RepoInfo{{ID: "core"}, {ID: "extra"}, {ID: "flathub (user)", Backend: "flatpak"}},
		available: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Name: "bash"}, Description: "GNU Bourne Again shell", Version: "5.2-1"},
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Name: "yay-bin"}, Description: "AUR helper", Version: "13.1.0-1", RepoPriority: 1000},
		},
	})
	mSync2 := ns2.(Model)
	if mSync2.installChips[mSync2.installChipIdx].Label != "aur" || len(mSync2.availMatches) != 1 || mSync2.available[mSync2.availMatches[0].Index].Key.Name != "yay-bin" {
		t.Fatalf("expected active chip to remain 'aur' and show yay-bin after flathub insertion, got chip=%+v matches=%+v", mSync2.installChips[mSync2.installChipIdx], mSync2.availMatches)
	}
}

func TestLivePreferredRepoResortAcrossPackagesAndChips(t *testing.T) {
	fb := &fakeBackend{
		available: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "0ad"}, Version: "0.28.0-3", RepoPriority: 1},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "acl"}, Version: "2.3.2-1", RepoPriority: 2},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "1password"}, Version: "8.12.48-1", RepoPriority: 3},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "aether"}, Version: "4.33.0-1", RepoPriority: 3},
		},
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "0ad"}, Installed: true, RepoPriority: 1},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "1password"}, Installed: true, RepoPriority: 3},
		},
		repos: []backend.RepoInfo{
			{ID: "extra", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 1},
			{ID: "core", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 2},
			{ID: "omarchy", Backend: "pacman", Source: "/etc/pacman.conf", Priority: 3},
		},
	}
	cacheStore, err := cache.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("cache store: %v", err)
	}
	histStore, err := history.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("history store: %v", err)
	}
	m := NewModel(Options{
		Provider:    fb,
		RepoManager: fb,
		Caps:        backend.SystemCapabilities{OS: backend.OSRelease{ID: "omarchy"}, HasPacman: true},
		Config:      config.Default(),
		ConfigPath:  filepath.Join(t.TempDir(), "config.toml"),
		CacheStore:  cacheStore,
		History:     histStore,
		InitialTab:  components.TabInstall,
		DryRun:      true,
	})
	ns, _ := m.Update(primarySyncedMsg{
		repos:     fb.repos,
		available: fb.available,
		installed: fb.installed,
	})
	m1 := ns.(Model)
	// In auto mode, extra/0ad sorts first alphabetically before omarchy/1password.
	if m1.available[m1.availMatches[0].Index].Key.Name != "0ad" {
		t.Fatalf("expected extra/0ad first in auto mode, got %s", m1.available[m1.availMatches[0].Index].Key.String())
	}

	// Open Settings -> row 6 (Preferred Repo) -> cycle to omarchy -> closes Esc.
	// Sorting and filter chips must update immediately in-place.
	ns, _ = m1.Update(tea.KeyPressMsg{Text: "s", Code: 's'})
	m2 := ns.(Model)
	m2.settingsCur = 6
	ns, _ = m2.Update(tea.KeyPressMsg{Text: "h", Code: 'h'}) // auto -> omarchy (wraps from 0 to last)
	m3 := ns.(Model)
	if m3.cfg.Priorities.PreferredRepo != "omarchy" {
		t.Fatalf("expected PreferredRepo=omarchy, got %q", m3.cfg.Priorities.PreferredRepo)
	}
	if len(m3.availMatches) == 0 || m3.available[m3.availMatches[0].Index].Key.Repo != "omarchy" {
		t.Fatalf("expected omarchy package immediately sorted first after changing setting, got %+v", m3.available[m3.availMatches[0].Index].Key)
	}
	if m3.installChips[4].Label != "omarchy" {
		t.Fatalf("expected 'omarchy' moved to first repo chip, got chips=%+v", m3.installChips)
	}
	// Reset back to auto -> extra/0ad returns to top.
	ns, _ = m3.Update(tea.KeyPressMsg{Text: "l", Code: 'l'}) // omarchy -> auto
	m4 := ns.(Model)
	if m4.cfg.Priorities.PreferredRepo != "auto" || m4.available[m4.availMatches[0].Index].Key.Name != "0ad" {
		t.Fatalf("expected reset to auto to restore extra/0ad first, got pref=%q top=%s", m4.cfg.Priorities.PreferredRepo, m4.available[m4.availMatches[0].Index].Key.String())
	}
}

func TestCleanupModalIncludesReinstallAll(t *testing.T) {
	m := newTestModel(t, true)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 36))
	waitOutputContains(t, tm, "1 Install")

	// Switch to Remove tab (2 Remove), open System Cleanup with 'c'.
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	waitOutputContains(t, tm, "ripgrep")
	tm.Type("c")
	waitOutputContainsAll(t, tm, "System Cleanup", "Reinstall All Native Packages")

	// Move down three times to option 3 (Reinstall All Native Packages) and press Enter (in DryRun mode).
	tm.Type("jjj")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitOutputContainsAll(t, tm, "[DRY-RUN]", "pacman -S")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

type retrySpyProvider struct {
	fakeBackend
	lastInteractive []bool
}

func (r *retrySpyProvider) BuildTx(actions []backend.TxAction, interactive bool, explicitPrefix bool) ([]backend.CommandSpec, error) {
	r.lastInteractive = append(r.lastInteractive, interactive)
	if interactive {
		return []backend.CommandSpec{{
			Name:        "sh",
			Args:        []string{"-c", "printf 'Proceed interactively? [Y/n] '; IFS= read -r a"},
			Description: "Interactive retry",
		}}, nil
	}
	return []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "echo conflict", "--noconfirm", "--noprogressbar", "-y"},
		Description: "Non-interactive attempt",
	}}, nil
}

func (r *retrySpyProvider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	r.lastInteractive = append(r.lastInteractive, interactive)
	if interactive {
		return []backend.CommandSpec{{
			Name:        "sh",
			Args:        []string{"-c", "printf 'Upgrade? [Y/n] '; IFS= read -r a"},
			Description: "Interactive system upgrade",
		}}, nil
	}
	return []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "echo upgrade", "--noconfirm", "--noprogressbar", "-y"},
		Description: "Non-interactive upgrade",
	}}, nil
}

func (r *retrySpyProvider) BuildCleanupOrphans(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	r.lastInteractive = append(r.lastInteractive, interactive)
	if interactive {
		return []backend.CommandSpec{{
			Name:        "sh",
			Args:        []string{"-c", "printf 'Remove orphans? [Y/n] '; IFS= read -r a"},
			Description: "Interactive cleanup",
		}}, nil
	}
	return []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "echo cleanup", "--noconfirm", "--noprogressbar"},
		Description: "Non-interactive cleanup",
	}}, nil
}

func (r *retrySpyProvider) BuildReinstall(pkgs []string, interactive bool) ([]backend.CommandSpec, error) {
	r.lastInteractive = append(r.lastInteractive, interactive)
	if interactive {
		return []backend.CommandSpec{{
			Name:        "sh",
			Args:        []string{"-c", "printf 'Reinstall? [Y/n] '; IFS= read -r a"},
			Description: "Interactive reinstall",
		}}, nil
	}
	return []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "echo reinstall", "--noconfirm", "--noprogressbar"},
		Description: "Non-interactive reinstall",
	}}, nil
}

func assertNoNonInteractiveFlags(t *testing.T, specs []backend.CommandSpec) {
	t.Helper()
	for _, s := range specs {
		for _, a := range s.Args {
			if a == "--noconfirm" || a == "--noprogressbar" || a == "-y" || a == "--yes" || a == "--non-interactive" {
				t.Fatalf("expected interactive specs without %q, got %+v", a, specs)
			}
		}
	}
}

func TestInteractiveRetryRebuildsSpecsWithoutNoConfirm(t *testing.T) {
	spy := &retrySpyProvider{
		fakeBackend: fakeBackend{
			available: []backend.Package{
				{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.7.1-2"},
			},
			installed: []backend.Package{
				{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "orphan-pkg"}, Version: "1.0-1", Installed: true, Orphan: true},
			},
		},
	}
	cacheStore, err := cache.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("cache store: %v", err)
	}
	histStore, err := history.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("history store: %v", err)
	}
	m := NewModel(Options{
		Provider:    spy,
		RepoManager: spy,
		Caps:        backend.SystemCapabilities{OS: backend.OSRelease{ID: "arch"}, HasPacman: true},
		Config:      config.Default(),
		ConfigPath:  filepath.Join(t.TempDir(), "config.toml"),
		CacheStore:  cacheStore,
		History:     histStore,
		InitialTab:  components.TabInstall,
	})
	m.width, m.height = 120, 34
	m.applySnapshot(spy.available, spy.installed, nil)

	// 1. Initiate from ModalConfirm -> fail with RetryInteractive -> press 'r'.
	m.queue[spy.available[0].Key.String()] = backend.TxAction{Op: backend.OpInstall, Pkg: spy.available[0]}
	next, _ := m.openConfirmFromQueue()
	m = next.(Model)
	// Confirm dialog built non-interactive specs containing --noconfirm / --noprogressbar / -y.
	if len(m.confirm.Commands) == 0 || !strings.Contains(m.confirm.Commands[0].CommandLine(), "--noconfirm") {
		t.Fatalf("expected non-interactive initial command, got %+v", m.confirm.Commands)
	}

	// Simulate Enter starting non-interactive run (sets m.pendingRetry + m.pendingSpecs).
	m.modal = ModalNone
	m.pendingRetry = txRetryOrigin{
		kind:           txSourceConfirm,
		actions:        append([]backend.TxAction(nil), m.confirm.Actions...),
		explicitPrefix: m.cfg.Priorities.ExplicitRepoPrefix,
	}
	m.pendingSpecs = m.confirm.Commands
	m.pendingTarget = []string{"install:jq"}
	m.modal = ModalProgress
	next, _ = m.Update(txFinishedMsg{res: runner.TxResult{
		Success:          false,
		RetryInteractive: true,
		ExitCode:         1,
		Lines:            []string{":: jq and other are in conflict. Remove other? [y/N]"},
		ErrorSummary:     "error: failed to prepare transaction",
	}})
	m = next.(Model)

	progView := ansi.Strip(m.View().Content)
	if !strings.Contains(progView, "[r] Retry interactively (Y/n prompts)") {
		t.Fatalf("expected retry hint in ModalProgress:\n%s", progView)
	}

	// Press 'r' -> must rebuild specs with interactive=true (NO --noconfirm / --noprogressbar / -y) and launch ModalInteractivePTY.
	next, _ = m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	m = next.(Model)
	if m.modal != ModalInteractivePTY || m.interactiveSess == nil {
		t.Fatalf("expected ModalInteractivePTY after pressing 'r', got modal=%v status=%q", m.modal, m.statusMsg)
	}
	assertNoNonInteractiveFlags(t, m.pendingSpecs)
	m.interactiveSess.Close()
	m.interactiveSess = nil
	m.modal = ModalNone

	// 2. SystemUpgrade origin -> rebuilds via BuildSystemUpgrade(true).
	m.pendingRetry = txRetryOrigin{kind: txSourceSystemUpgrade, sysUpgrade: true}
	sysSpecs, err := m.buildInteractiveRetrySpecs()
	if err != nil {
		t.Fatalf("buildInteractiveRetrySpecs SystemUpgrade failed: %v", err)
	}
	assertNoNonInteractiveFlags(t, sysSpecs)

	// 3. Cleanup orphans & ReinstallAll origins -> rebuild via BuildCleanupOrphans / BuildReinstall(..., true).
	m.pendingRetry = txRetryOrigin{kind: txSourceCleanupOrphans, cleanupPkgs: []string{"orphan-pkg"}}
	orphanSpecs, err := m.buildInteractiveRetrySpecs()
	if err != nil {
		t.Fatalf("buildInteractiveRetrySpecs CleanupOrphans failed: %v", err)
	}
	assertNoNonInteractiveFlags(t, orphanSpecs)

	m.pendingRetry = txRetryOrigin{kind: txSourceReinstallAll, cleanupPkgs: []string{"bash"}}
	reinstallSpecs, err := m.buildInteractiveRetrySpecs()
	if err != nil {
		t.Fatalf("buildInteractiveRetrySpecs ReinstallAll failed: %v", err)
	}
	assertNoNonInteractiveFlags(t, reinstallSpecs)

	m.pendingRetry = txRetryOrigin{
		kind:         txSourceCleanupCache,
		cleanupScope: "all",
		cleanupMode:  backend.CacheCleanFull,
	}
	fullCacheRetry, err := m.buildInteractiveRetrySpecs()
	if err != nil || len(fullCacheRetry) != 1 || !strings.Contains(fullCacheRetry[0].CommandLine(), "pacman -Scc") {
		t.Fatalf("expected buildInteractiveRetrySpecs CleanupCache to preserve CacheCleanFull, got %+v err=%v", fullCacheRetry, err)
	}
}

func TestCleanupModalScopeSwitchingAndFullClean(t *testing.T) {
	pac := &fakeBackend{
		id:   "pacman",
		name: "Pacman",
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "unused-lib"}, Installed: true, Orphan: true},
		},
	}
	aur := &fakeBackend{
		id:   "aur",
		name: "AUR",
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "unused-aur"}, Installed: true, Orphan: true, Foreign: true},
		},
	}
	fp := &fakeBackend{id: "flatpak", name: "Flatpak"}
	mp := backend.NewMultiProvider(pac, aur, fp)

	cacheStore, _ := cache.NewStore(t.TempDir())
	histStore, _ := history.NewStore(t.TempDir())
	m := NewModel(Options{
		Provider:   mp,
		Caps:       backend.SystemCapabilities{OS: backend.OSRelease{ID: "arch", PrettyName: "Arch Linux"}, HasPacman: true, HasYay: true, HasFlatpak: true},
		Config:     config.Default(),
		ConfigPath: filepath.Join(t.TempDir(), "config.toml"),
		CacheStore: cacheStore,
		History:    histStore,
		DryRun:     true,
	})
	m.width, m.height = 120, 34
	m.applySnapshot(nil, append(append([]backend.Package(nil), pac.installed...), aur.installed...), nil)

	// Open Cleanup modal with 'c' on Install tab -> defaults to Scope: All Sources.
	next, _ := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = next.(Model)
	if m.modal != ModalCleanup || m.activeCleanupScope() != "all" {
		t.Fatalf("expected ModalCleanup with scope all, got modal=%v scope=%q", m.modal, m.activeCleanupScope())
	}
	vAll := ansi.Strip(m.View().Content)
	if !strings.Contains(vAll, "All Sources") || !strings.Contains(vAll, "Purge All Caches (Full Clean)") {
		t.Fatalf("expected scope and full clean option in ModalCleanup:\n%s", vAll)
	}

	// Press 'l' twice -> cycles "all" -> "pacman" -> "aur".
	next, _ = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = next.(Model)
	if m.activeCleanupScope() != "pacman" {
		t.Fatalf("expected scope pacman after 1st 'l', got %q", m.activeCleanupScope())
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = next.(Model)
	if m.activeCleanupScope() != "aur" {
		t.Fatalf("expected scope aur after 2nd 'l', got %q", m.activeCleanupScope())
	}
	vAUR := ansi.Strip(m.View().Content)
	if !strings.Contains(vAUR, "< aur >") || !strings.Contains(vAUR, "Clean AUR Build Cache") {
		t.Fatalf("expected AUR-scoped labels in ModalCleanup:\n%s", vAUR)
	}

	// Move down to Full Clean (cursor 2) and press Enter in DryRun mode.
	next, _ = m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m = next.(Model)
	next, _ = m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m = next.(Model)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if m.modal != ModalProgress || m.pendingRetry.cleanupScope != "aur" || m.pendingRetry.cleanupMode != backend.CacheCleanFull {
		t.Fatalf("expected ModalProgress with aur + CacheCleanFull retry origin, got modal=%v retry=%+v", m.modal, m.pendingRetry)
	}
}

func TestAutoOpenSudoPromptOnAuthFailureAndCtrlCEscalation(t *testing.T) {
	m := newTestModel(t, false)
	m.width, m.height = 120, 34
	m.pendingSpecs = []backend.CommandSpec{{Name: "yay", Args: []string{"-Syu"}, NeedsSudoAuth: true}}
	m.pendingTarget = []string{"system-upgrade"}
	m.pendingAction = "tx"
	m.sudoPass = ""

	// 1. Live auth failure with empty m.sudoPass opens ModalSudoPrompt automatically while preserving pending specs.
	canceled := false
	forceStopped := false
	m.modal = ModalProgress
	m.progress.Running = true
	m.txCancel = func() { canceled = true }
	m.txForceStop = func() { forceStopped = true }

	// First Ctrl+C interrupts, second Ctrl+C force-stops without quitting app.
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m = next.(Model)
	if cmd != nil || !canceled || !m.txAborting || m.modal != ModalProgress {
		t.Fatalf("expected 1st Ctrl+C to cancel tx without quitting, canceled=%v aborting=%v modal=%v", canceled, m.txAborting, m.modal)
	}
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m = next.(Model)
	if cmd != nil || !forceStopped || !m.txForceStopping || m.modal != ModalProgress {
		t.Fatalf("expected 2nd Ctrl+C to force-stop tx without quitting, forceStopped=%v modal=%v", forceStopped, m.modal)
	}

	// Simulate auth failure completion -> opens ModalSudoPrompt.
	next, _ = m.Update(txFinishedMsg{res: runner.TxResult{
		Success:      false,
		UserAborted:  false,
		ExitCode:     1,
		Lines:        []string{"[sudo] password for atomic:", "sudo: timed out reading password"},
		ErrorSummary: "sudo: timed out reading password",
	}})
	m = next.(Model)
	if m.modal != ModalSudoPrompt {
		t.Fatalf("expected ModalSudoPrompt opened automatically on auth failure, got modal=%v", m.modal)
	}
	if len(m.pendingSpecs) != 1 || m.pendingAction != "tx" {
		t.Fatalf("expected pendingSpecs and pendingAction preserved, got specs=%+v action=%q", m.pendingSpecs, m.pendingAction)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Administrator Authentication") {
		t.Fatalf("expected Administrator Authentication dialog rendered")
	}

	// UserAborted=true must NOT open ModalSudoPrompt.
	m.modal = ModalProgress
	next, _ = m.Update(txFinishedMsg{res: runner.TxResult{
		Success:      false,
		UserAborted:  true,
		ExitCode:     130,
		Lines:        []string{"[sudo] password for atomic:"},
		ErrorSummary: "Transaction interrupted by user (SIGINT)",
	}})
	m = next.(Model)
	if m.modal != ModalProgress {
		t.Fatalf("expected UserAborted run to stay on ModalProgress instead of ModalSudoPrompt, got %v", m.modal)
	}
}

func TestTabSwitchResetsSelectionToTopAndIgnoresUntouchedSyncShift(t *testing.T) {
	var avail []backend.Package
	for i := 0; i < 650; i++ {
		avail = append(avail, backend.Package{
			Key:          backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: fmt.Sprintf("pkg-%04d", i)},
			Version:      "1.0-1",
			RepoPriority: 3,
		})
	}
	var inst []backend.Package
	for i := 0; i < 120; i++ {
		inst = append(inst, backend.Package{
			Key:       backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: fmt.Sprintf("inst-%04d", i)},
			Version:   "1.0-1",
			Installed: true,
		})
	}
	var ups []backend.UpdateItem
	for i := 0; i < 30; i++ {
		ups = append(ups, backend.UpdateItem{
			Key:            backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: fmt.Sprintf("upd-%04d", i)},
			CurrentVersion: "1.0-1",
			NewVersion:     "2.0-1",
		})
	}

	m := newTestModel(t, true)
	m.width, m.height = 120, 34
	m.applySnapshot(avail, inst, ups)

	// Navigate deep into Install list (past row 550).
	for i := 0; i < 555; i++ {
		m.moveCursor(1)
	}
	if m.installCursor != 555 || m.installOffset == 0 {
		t.Fatalf("expected deep Install position (>550), got cursor=%d offset=%d", m.installCursor, m.installOffset)
	}

	// Simulate pre-existing cursor/offset on Remove/Updates before switching tabs, as well as background sync.
	m.removeCursor, m.removeOffset = 80, 65
	m.updatesCursor, m.updatesOffset = 18, 10

	// Switch Install -> Remove: must start cleanly at row 0, offset 0, showing inst-0000 and 1/120.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(Model)
	if m.activeTab != components.TabRemove || m.removeCursor != 0 || m.removeOffset != 0 {
		t.Fatalf("expected Remove tab at (0,0), got tab=%v cursor=%d offset=%d", m.activeTab, m.removeCursor, m.removeOffset)
	}
	remView := ansi.Strip(m.View().Content)
	if !strings.Contains(remView, "1/120") || !strings.Contains(remView, "inst-0000") {
		t.Fatalf("expected Remove tab top item inst-0000 and 1/120:\n%s", remView)
	}

	// Switch Remove -> Updates: must start cleanly at row 0, offset 0, showing upd-0000 and 1/30.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(Model)
	if m.activeTab != components.TabUpdates || m.updatesCursor != 0 || m.updatesOffset != 0 {
		t.Fatalf("expected Updates tab at (0,0), got tab=%v cursor=%d offset=%d", m.activeTab, m.updatesCursor, m.updatesOffset)
	}
	updView := ansi.Strip(m.View().Content)
	if !strings.Contains(updView, "1/30") || !strings.Contains(updView, "upd-0000") {
		t.Fatalf("expected Updates tab top item upd-0000 and 1/30:\n%s", updView)
	}

	// Switch Updates -> Repos -> Install: Install must start cleanly at row 0, offset 0, showing pkg-0000 and 1/650.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(Model)
	if m.activeTab != components.TabRepos || m.reposCursor != 0 || m.reposOffset != 0 {
		t.Fatalf("expected Repos tab at (0,0), got tab=%v cursor=%d offset=%d", m.activeTab, m.reposCursor, m.reposOffset)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(Model)
	if m.activeTab != components.TabInstall || m.installCursor != 0 || m.installOffset != 0 {
		t.Fatalf("expected Install tab reset to (0,0) upon switch, got tab=%v cursor=%d offset=%d", m.activeTab, m.installCursor, m.installOffset)
	}
	instView := ansi.Strip(m.View().Content)
	if !strings.Contains(instView, "1/650") || !strings.Contains(instView, "pkg-0000") {
		t.Fatalf("expected Install tab top item pkg-0000 and 1/650:\n%s", instView)
	}

	// Background sync prepending a new package to installed while removeCursor==0 must keep removeCursor==0.
	prepended := append([]backend.Package{{
		Key:       backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "aaa-first"},
		Version:   "1.0-1",
		Installed: true,
	}}, inst...)
	m.applySnapshot(avail, prepended, ups)
	if m.removeCursor != 0 || m.removeOffset != 0 {
		t.Fatalf("expected untouched Remove cursor to remain at (0,0) after sync, got (%d,%d)", m.removeCursor, m.removeOffset)
	}
}

func TestApplySnapshotClearsRemovedAndUpgradableStatus(t *testing.T) {
	m := newTestModel(t, true)
	avail := []backend.Package{
		{
			Key:              backend.PkgKey{Backend: "apt", Repo: "main", Scope: "system", Name: "removed-pkg"},
			Version:          "2.0",
			Installed:        true,
			InstalledVersion: "1.0",
			Upgradable:       true,
		},
		{
			Key:              backend.PkgKey{Backend: "apt", Repo: "main", Scope: "system", Name: "installed-pkg"},
			Version:          "2.0",
			Installed:        false,
			InstalledVersion: "",
			Upgradable:       false,
		},
	}
	m.applySnapshot(avail, []backend.Package{{
		Key:              backend.PkgKey{Backend: "apt", Repo: "main", Scope: "system", Name: "installed-pkg"},
		Version:          "2.0",
		Installed:        true,
		InstalledVersion: "2.0",
	}}, nil)

	if m.available[0].Installed || m.available[0].Upgradable || m.available[0].InstalledVersion != "" {
		t.Fatalf("removed package retained stale installed state: %+v", m.available[0])
	}
	if !m.available[1].Installed || m.available[1].InstalledVersion != "2.0" || m.available[1].Upgradable {
		t.Fatalf("installed package was not reconciled: %+v", m.available[1])
	}

	m.queue[m.available[0].Key.String()] = backend.TxAction{
		Op:  backend.OpInstall,
		Pkg: m.available[0],
	}
	m.pruneStaleQueue()
	if len(m.queue) != 1 {
		t.Fatalf("not-installed package queue should remain eligible, got %d", len(m.queue))
	}
	m.queue[m.available[1].Key.String()] = backend.TxAction{
		Op:  backend.OpInstall,
		Pkg: m.available[1],
	}
	m.pruneStaleQueue()
	if _, ok := m.queue[m.available[1].Key.String()]; ok {
		t.Fatalf("already-installed package remained in queue")
	}
}

func TestEstimateDryRunSizesIncludesResolvedPackagesAndReplacements(t *testing.T) {
	available := []backend.Package{
		{Key: backend.PkgKey{Backend: "apt", Repo: "bookworm", Scope: "system", Name: "app"}, Version: "1.0", InstalledSize: 100},
		{Key: backend.PkgKey{Backend: "apt", Repo: "bookworm", Scope: "system", Name: "dependency"}, Version: "2.0", InstalledSize: 200},
		{Key: backend.PkgKey{Backend: "apt", Repo: "bookworm", Scope: "system", Name: "updated"}, Version: "2.0", InstalledSize: 500},
	}
	installed := []backend.Package{
		{Key: backend.PkgKey{Backend: "apt", Repo: "bookworm", Scope: "system", Name: "updated"}, Version: "1.0", InstalledSize: 400},
		{Key: backend.PkgKey{Backend: "apt", Repo: "bookworm", Scope: "system", Name: "removed"}, Version: "1.0", InstalledSize: 300},
	}
	actions := []backend.TxAction{
		{Op: backend.OpInstall, Pkg: available[0]},
		{Op: backend.OpRemove, Pkg: installed[1]},
	}
	result := backend.DryRunResult{Items: []backend.DryRunItem{
		{Key: available[0].Key, Version: "1.0", Action: "install"},
		{Key: available[1].Key, Version: "2.0", Action: "install"},
		{Key: available[2].Key, Version: "2.0", Action: "upgrade"},
		{Key: installed[1].Key, Version: "1.0", Action: "remove"},
	}}

	got := estimateDryRunSizes(result, actions, available, installed)
	if !got.Available || !got.InstallComplete || !got.RemoveComplete {
		t.Fatalf("expected complete size estimate, got %+v", got)
	}
	if got.InstallBytes != 800 || got.RemoveBytes != 700 {
		t.Fatalf("unexpected install/remove totals: %+v", got)
	}
}

func TestApplySnapshotReconcilesAURInstalledSize(t *testing.T) {
	m := newTestModel(t, true)
	avail := []backend.Package{
		{
			Key:         backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "antigravity-manager-bin"},
			Version:     "1.0.0-1",
			Description: "AUR package with 0 remote size",
		},
		{
			Key:         backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "small-aur-bin"},
			Version:     "1.0.0-1",
			Description: "Small AUR package",
		},
	}
	inst := []backend.Package{
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "antigravity-manager-bin"},
			Version:       "1.0.0-1",
			Installed:     true,
			Foreign:       true,
			InstalledSize: 520 * 1024 * 1024,
		},
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "small-aur-bin"},
			Version:       "1.0.0-1",
			Installed:     true,
			Foreign:       true,
			InstalledSize: 12 * 1024 * 1024,
		},
	}
	m.applySnapshot(avail, inst, nil)
	if m.available[0].InstalledSize != 520*1024*1024 {
		t.Fatalf("expected reconciled InstalledSize 520MiB on AUR available pkg, got %d", m.available[0].InstalledSize)
	}

	// Verify SIZE column renders reconciled size on Install tab and matches size-filtered queries.
	m.availMatches = m.availIdx.Search(context.Background(), "", m.syncInstallOpts())
	if len(m.availMatches) != 2 {
		t.Fatalf("expected 2 AUR matches, got %d", len(m.availMatches))
	}
	instView := ansi.Strip(m.View().Content)
	if !strings.Contains(instView, "520.0M") {
		t.Fatalf("expected reconciled 520.0M size rendered on Install tab:\n%s", instView)
	}
}

func TestPostDeleteAndInstallLiveReloadClearsQueueAndIgnoresStaleSync(t *testing.T) {
	m := newTestModel(t, false)
	alpha := backend.Package{
		Key:         backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "alpha"},
		Version:     "1.0",
		Description: "Alpha package",
	}
	beta := backend.Package{
		Key:              backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "beta"},
		Version:          "2.0",
		Installed:        true,
		InstalledVersion: "2.0",
		Description:      "Beta package",
	}
	m.applySnapshot([]backend.Package{alpha, beta}, []backend.Package{beta}, nil)

	// Simulate an in-flight startup catalog sync running at old gen, plus queued removal of beta.
	m.syncing = true
	staleGen := m.syncGen
	betaAct := backend.TxAction{Op: backend.OpRemove, Pkg: beta, RemoveFlags: "-Rns"}
	m.queue[beta.Key.String()] = betaAct
	m.pendingRetry = txRetryOrigin{kind: txSourceConfirm, actions: []backend.TxAction{betaAct}}
	m.modal = ModalProgress

	next, cmd := m.Update(txFinishedMsg{res: runner.TxResult{
		Success:         true,
		ExitCode:        0,
		AppliedPackages: []string{"-beta"},
	}})
	if cmd == nil {
		t.Fatalf("expected forced post-mutation sync command even when previous sync was in flight")
	}
	m = next.(Model)
	if m.syncGen == staleGen {
		t.Fatalf("expected syncGen incremented after txFinishedMsg, still %d", m.syncGen)
	}
	if len(m.queue) != 0 {
		t.Fatalf("expected queue cleared immediately after successful remove, got %+v", m.queue)
	}
	if len(m.installed) != 0 || len(m.instMatches) != 0 {
		t.Fatalf("expected beta removed immediately from Remove list, got inst=%d matches=%d", len(m.installed), len(m.instMatches))
	}
	if m.available[1].Installed {
		t.Fatalf("expected beta marked not installed in Install catalog")
	}

	// Now deliver the stale in-flight sync result carrying pre-delete beta -> must be discarded.
	next, _ = m.Update(catalogSyncedMsg{
		gen:       staleGen,
		available: []backend.Package{alpha, beta},
		installed: []backend.Package{beta},
	})
	m = next.(Model)
	if len(m.installed) != 0 {
		t.Fatalf("expected stale catalogSyncedMsg discarded, got %d installed", len(m.installed))
	}
}

func TestFailedDeletePrunesMissingTargetsAcrossDistros(t *testing.T) {
	m := newTestModel(t, false)
	names := []string{"amp-cli", "cliamp", "missing-deb", "missing-rpm", "missing-suse", "missing-apk"}
	var inst []backend.Package
	for _, n := range names {
		pkg := backend.Package{
			Key:       backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: n},
			Version:   "1.0",
			Installed: true,
		}
		inst = append(inst, pkg)
		m.queue[pkg.Key.String()] = backend.TxAction{Op: backend.OpRemove, Pkg: pkg, RemoveFlags: "-Rns"}
	}
	m.applySnapshot(inst, inst, nil)

	next, _ := m.Update(txFinishedMsg{res: runner.TxResult{
		Success:  false,
		ExitCode: 1,
		Lines: []string{
			"error: target not found: amp-cli",
			"Package 'cliamp' is not installed, so not removed",
			"E: Unable to locate package missing-deb",
			"No match for argument: missing-rpm",
			"Package 'missing-suse' not found.",
			"ERROR: No such package: missing-apk",
		},
	}})
	m = next.(Model)
	if len(m.installed) != 0 || len(m.queue) != 0 {
		t.Fatalf("expected all missing targets pruned from installed & queue, got inst=%d queue=%d", len(m.installed), len(m.queue))
	}
}

func TestSettingsPreferredRepoScopedMatchAndRePromptAuthFailure(t *testing.T) {
	m := newTestModel(t, true)
	m.repos = []backend.RepoInfo{
		{ID: "extra", Priority: 1},
		{ID: "flathub (user)", Priority: 2},
	}
	m.available = []backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "0ad"}, Version: "1.0", RepoPriority: 1},
		{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "org.gimp.GIMP"}, Version: "2.10", RepoPriority: 950},
	}
	m.cfg.Priorities.PreferredRepo = "flathub (user)"
	m.applyPreferredRepoPriority()
	m.refreshCatalogIndexesAndMatches()
	if m.available[1].RepoPriority != 0 {
		t.Fatalf("expected scoped repo flathub (user) to get RepoPriority=0, got %d", m.available[1].RepoPriority)
	}
	if m.available[m.availMatches[0].Index].Key.Name != "org.gimp.GIMP" {
		t.Fatalf("expected preferred flatpak item sorted first, got %s", m.available[m.availMatches[0].Index].Key.String())
	}

	// Test auth re-prompt once on stale/cached sudo failure and ignore stale sudoAuthMsg after Esc.
	m.sudoPass = "stale-pw"
	m.pendingSpecs = []backend.CommandSpec{{Name: "pacman", Args: []string{"-Syu"}, NeedsRoot: true}}
	m.pendingAction = "tx"
	next, _ := m.Update(txFinishedMsg{res: runner.TxResult{
		Success:  false,
		ExitCode: 1,
		Lines:    []string{"sudo: incorrect password attempt"},
	}})
	m = next.(Model)
	if m.modal != ModalSudoPrompt || m.sudoPass != "" || m.sudoRetryCount != 1 {
		t.Fatalf("expected ModalSudoPrompt re-opened once on cached auth failure, modal=%v retry=%d", m.modal, m.sudoRetryCount)
	}

	// Cancel ModalSudoPrompt with Esc -> stale sudoAuthMsg must be ignored.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(Model)
	next, _ = m.Update(sudoAuthMsg{pw: "new-pw", err: nil})
	m = next.(Model)
	if m.sudoPass != "" || m.modal != ModalNone {
		t.Fatalf("expected stale sudoAuthMsg ignored after Esc, modal=%v hasPass=%v", m.modal, m.sudoPass != "")
	}
}

func TestOmarchyGuardConfirmDefaultBlockAndBypassAndProgressCounters(t *testing.T) {
	m := newTestModel(t, false)
	m.caps.HasOmarchyGuard = true
	if m.progress.HistoryPath != m.history.HumanLogPath() {
		t.Fatalf("expected progress HistoryPath to point to HumanLogPath %q, got %q", m.history.HumanLogPath(), m.progress.HistoryPath)
	}
	fb := m.provider.(*fakeBackend)
	m.applySnapshot(fb.available, fb.installed, fb.updates)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 110, Height: 34})
	m = updated.(Model)

	// Pressing U opens ModalConfirm with OmarchyGuard active and BypassOmarchyGuard disabled by default.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	m = updated.(Model)
	if m.modal != ModalConfirm || !m.confirm.OmarchyGuard || m.confirm.BypassOmarchyGuard {
		t.Fatalf("expected ModalConfirm with OmarchyGuard=true and BypassOmarchyGuard=false, got modal=%v guard=%v bypass=%v",
			m.modal, m.confirm.OmarchyGuard, m.confirm.BypassOmarchyGuard)
	}
	vBlocked := ansi.Strip(m.View().Content)
	if !strings.Contains(vBlocked, "omarchy update") || !strings.Contains(vBlocked, "bypass") {
		t.Fatalf("expected Omarchy guard explanation in Confirm modal:\n%s", vBlocked)
	}

	// Default Enter cancels cleanly WITHOUT launching execution or bypassing guard.
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if m.modal != ModalNone || !strings.Contains(m.statusMsg, "omarchy update") {
		t.Fatalf("expected default Enter on guarded update to cancel cleanly without running, got modal=%v status=%q", m.modal, m.statusMsg)
	}

	// Open U again, press 'b' to explicitly opt into bypassing Omarchy guard, verify dry-run preview shows env bypass.
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	m = updated.(Model)
	if !m.confirm.BypassOmarchyGuard || len(m.confirm.Commands) == 0 || !m.confirm.Commands[0].BypassOmarchyGuard {
		t.Fatalf("expected [b] to opt into BypassOmarchyGuard on Confirm commands, got %+v", m.confirm.Commands)
	}

	// Non-package cleanup launch must NOT show synthetic Processed: 0/1; system-upgrade must show Updating: 398 & Downloaded: 17/398.
	cln, _ := m.launchNonInteractive([]backend.CommandSpec{{Name: "true"}}, []string{"clean-cache"})
	clnM := cln.(Model)
	t.Cleanup(func() {
		if clnM.txCancel != nil {
			clnM.txCancel()
		}
		if clnM.progressCh != nil {
			for range clnM.progressCh {
			}
		}
	})
	if clnM.progress.TotalPackages != 0 {
		t.Fatalf("expected TotalPackages=0 for synthetic clean-cache target, got %d", clnM.progress.TotalPackages)
	}
	clnM.applyProgressEvent(runner.ProgressEvent{Kind: runner.EventPackageTotal, Total: 398})
	clnM.applyProgressEvent(runner.ProgressEvent{Kind: runner.EventDownload, Current: 17, Total: 398})
	if clnM.progress.TotalPackages != 398 || clnM.progress.Downloaded != 17 || clnM.progress.Processed != 0 {
		t.Fatalf("unexpected download tracking: total=%d dl=%d proc=%d", clnM.progress.TotalPackages, clnM.progress.Downloaded, clnM.progress.Processed)
	}
}

func TestThemeANSI16InputsContrastAndIconWidths(t *testing.T) {
	re256orTC := regexp.MustCompile(`\x1b\[[0-9;]*(38|48);(5|2);`)
	for _, tc := range []struct {
		name  string
		mode  config.ThemeMode
		dark  bool
		noCol string
	}{
		{"terminal-dark", config.ThemeTerminal, true, ""},
		{"terminal-light", config.ThemeTerminal, false, ""},
		{"hc-dark", config.ThemeHighContrast, true, ""},
		{"hc-light", config.ThemeHighContrast, false, ""},
		{"mono-dark", config.ThemeMono, true, ""},
		{"no-color", config.ThemeTerminal, true, "1"},
	} {
		t.Setenv("NO_COLOR", tc.noCol)
		cfg := config.Default()
		cfg.General.ThemeMode = tc.mode
		m := NewModel(Options{Config: cfg})
		m.isDark = tc.dark
		m.rebuildTheme()

		if tc.mode == config.ThemeHighContrast && !tc.dark && m.theme.AccentColor == lipgloss.BrightCyan {
			t.Fatalf("ThemeHighContrast on light bg must not use BrightCyan with BrightWhite pillFg")
		}
		if !tc.dark && tc.mode == config.ThemeTerminal && tc.noCol == "" {
			if m.theme.Muted.GetForeground() == m.theme.Subtitle.GetForeground() {
				t.Fatalf("expected Muted and Subtitle to remain distinct on light terminal")
			}
		}

		m.installInput.SetValue("firefox")
		m.confirm.ProtectedInput.SetValue("CONF")
		m.sudoInput.SetValue("pw")
		for _, v := range []string{
			m.installInput.View(),
			m.removeInput.View(),
			m.confirm.ProtectedInput.View(),
			m.sudoInput.View(),
		} {
			if re256orTC.MatchString(v) {
				t.Fatalf("%s input emitted non-ANSI-16 escape: %q", tc.name, v)
			}
			if (tc.mode == config.ThemeMono || tc.noCol != "") && strings.Contains(v, "\x1b[38;") {
				t.Fatalf("%s input emitted foreground color under mono/NO_COLOR: %q", tc.name, v)
			}
		}
		m.installInput.Focus()
		if v := m.installInput.View(); re256orTC.MatchString(v) {
			t.Fatalf("%s focused input emitted non-ANSI-16 escape: %q", tc.name, v)
		}
	}
}

func TestResponsiveViewportsVariantsSearchCursorAndStateEdges(t *testing.T) {
	viewports := [][2]int{{40, 14}, {50, 22}, {80, 24}, {100, 26}, {120, 34}, {80, 14}, {120, 14}}
	tabs := []components.TabID{components.TabInstall, components.TabRemove, components.TabUpdates, components.TabRepos}

	for _, variant := range config.UIVariants {
		for _, tab := range tabs {
			for _, sz := range viewports {
				w, h := sz[0], sz[1]
				m := newTestModel(t, true)
				m.cfg.General.UIVariant = variant
				m.activeTab = tab
				updated, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				m = updated.(Model)
				fb := m.provider.(*fakeBackend)
				m.repos = fb.repos
				m.rebuildInstallChips(fb.repos)
				m.applySnapshot(fb.available, fb.installed, fb.updates)
				m.statusMsg = "Layout: " + string(variant)

				view := m.View().Content
				lines := strings.Split(view, "\n")
				if len(lines) > h {
					t.Fatalf("variant=%s tab=%d size=%dx%d overflowed height: %d > %d", variant, tab, w, h, len(lines), h)
				}
				for i, ln := range lines {
					if lw := lipgloss.Width(ln); lw > w {
						t.Fatalf("variant=%s tab=%d size=%dx%d line=%d overflowed width: %d > %d: %q", variant, tab, w, h, i, lw, w, ansi.Strip(ln))
					}
				}
			}
		}

		// Search cursor stays inside viewport bounds across all variants/viewports even with long queries.
		for _, sz := range viewports {
			w, h := sz[0], sz[1]
			m := newTestModel(t, true)
			m.cfg.General.UIVariant = variant
			updated, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			m = updated.(Model)
			fb := m.provider.(*fakeBackend)
			m.repos = fb.repos
			m.rebuildInstallChips(fb.repos)
			m.applySnapshot(fb.available, fb.installed, fb.updates)
			updated, _ = m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
			m = updated.(Model)
			for _, ch := range "chromium-very-long-query-text-bounds-check" {
				updated, _ = m.Update(tea.KeyPressMsg{Code: ch, Text: string(ch)})
				m = updated.(Model)
			}
			v := m.View()
			if v.Cursor == nil || v.Cursor.Position.X < 0 || v.Cursor.Position.X >= w || v.Cursor.Position.Y < 0 || v.Cursor.Position.Y >= h {
				t.Fatalf("variant=%s size=%dx%d invalid search beam cursor: %+v", variant, w, h, v.Cursor)
			}
		}
	}

	// 1. ModalSudoPrompt Esc and CheckLock abort clear quickQueueKey / quickSysUpgrade.
	m := newTestModel(t, false)
	fb := m.provider.(*fakeBackend)
	m.applySnapshot(fb.available, fb.installed, fb.updates)
	m.quickQueueKey = fb.available[0].Key.String()
	m.queue[m.quickQueueKey] = backend.TxAction{Op: backend.OpInstall, Pkg: fb.available[0]}
	m.modal = ModalSudoPrompt
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(Model)
	if len(m.queue) != 0 || m.quickQueueKey != "" {
		t.Fatalf("expected ModalSudoPrompt Esc to clear quick-queue item, got queue=%+v quick=%q", m.queue, m.quickQueueKey)
	}

	// 2. applyRepoDiffCmd -> repoAppliedMsg updates m.cfg.Priorities.PacmanRepoOrder so subsequent 'v' save preserves it.
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	m2 := newTestModel(t, false)
	m2.configPath = cfgPath
	m2.pendingDiff = backend.RepoChangeDiff{OldOrder: []string{"omarchy", "core", "extra"}, NewOrder: []string{"extra", "core", "omarchy"}}
	next, _ = m2.Update(m2.applyRepoDiffCmd()())
	m2 = next.(Model)
	next, _ = m2.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	m2 = next.(Model)
	loaded, _, err := config.Load(cfgPath)
	if err != nil || len(loaded.Priorities.PacmanRepoOrder) != 3 || loaded.Priorities.PacmanRepoOrder[0] != "extra" {
		t.Fatalf("expected PacmanRepoOrder preserved across repoAppliedMsg + v save, got %+v err=%v", loaded.Priorities.PacmanRepoOrder, err)
	}

	// 3. 'g' followed by Esc cancels pendingG without clearing active search filter.
	m3 := newTestModel(t, true)
	m3.applySnapshot(fb.available, nil, nil)
	m3.installInput.SetValue("firefox")
	next, _ = m3.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	m3 = next.(Model)
	next, _ = m3.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m3 = next.(Model)
	if m3.installInput.Value() != "firefox" || m3.pendingG {
		t.Fatalf("expected g+Esc to cancel pendingG without clearing query, got q=%q pendingG=%v", m3.installInput.Value(), m3.pendingG)
	}

	// 4. countOrphansForScope excludes Protected orphans just like orphansForScope.
	if got := countOrphansForScope([]backend.Package{{Key: backend.PkgKey{Backend: "pacman", Name: "prot"}, Orphan: true, Protected: true}}, "all"); got != 0 {
		t.Fatalf("expected protected orphan excluded from countOrphansForScope, got %d", got)
	}

	// 5. HasProtected + OmarchyGuard simultaneously allows 'b' bypass and Tab focus toggle for 'i'.
	m4 := newTestModel(t, false)
	m4.caps.HasOmarchyGuard = true
	m4.applySnapshot(fb.available, fb.installed, fb.updates)
	m4.queue[fb.installed[0].Key.String()] = backend.TxAction{Op: backend.OpRemove, Pkg: fb.installed[0], RemoveFlags: "-Rs"}
	m4.sysUpgrade = true
	next, _ = m4.openConfirmFromQueue()
	m4 = next.(Model)
	if !m4.confirm.HasProtected || !m4.confirm.OmarchyGuard {
		t.Fatalf("expected both HasProtected and OmarchyGuard active")
	}
	next, _ = m4.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	m4 = next.(Model)
	if !m4.confirm.BypassOmarchyGuard {
		t.Fatalf("expected [b] to toggle BypassOmarchyGuard even when HasProtected input is focused")
	}
	next, _ = m4.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m4 = next.(Model)
	next, _ = m4.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	m4 = next.(Model)
	if !m4.confirm.Interactive {
		t.Fatalf("expected Tab + [i] to toggle Interactive PTY mode when HasProtected is active")
	}

	// 6. ModalHelp scrolling on 40x14 stays inside bounds and scrolls via j/k.
	m5 := newTestModel(t, true)
	next, _ = m5.Update(tea.WindowSizeMsg{Width: 40, Height: 14})
	m5 = next.(Model)
	next, _ = m5.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	m5 = next.(Model)
	next, _ = m5.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m5 = next.(Model)
	if m5.helpScroll != 1 {
		t.Fatalf("expected helpScroll=1 after j in ModalHelp, got %d", m5.helpScroll)
	}
	helpLines := strings.Split(m5.View().Content, "\n")
	if len(helpLines) > 14 {
		t.Fatalf("expected ModalHelp to fit inside 40x14, got %d lines", len(helpLines))
	}
}

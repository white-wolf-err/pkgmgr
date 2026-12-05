package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/cache"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

type fakeBackend struct {
	available []backend.Package
	installed []backend.Package
	updates   []backend.UpdateItem
	repos     []backend.RepoInfo
	backups   []backend.BackupEntry
}

func (f *fakeBackend) ID() string                    { return "pacman" }
func (f *fakeBackend) DisplayName() string           { return "Pacman" }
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
			return []backend.CommandSpec{{Name: "pacman", Args: []string{"-Syu", "--noconfirm", "--noprogressbar"}}}, nil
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

func (f *fakeBackend) BuildSystemUpgrade(bool) ([]backend.CommandSpec, error) {
	return []backend.CommandSpec{{Name: "pacman", Args: []string{"-Syu", "--noconfirm", "--noprogressbar"}}}, nil
}

func (f *fakeBackend) BuildCleanupOrphans(pkgs []string, _ bool) ([]backend.CommandSpec, error) {
	return []backend.CommandSpec{{Name: "pacman", Args: append([]string{"-Rns", "--noconfirm", "--noprogressbar"}, pkgs...)}}, nil
}

func (f *fakeBackend) BuildCleanupCache(bool) ([]backend.CommandSpec, error) {
	return []backend.CommandSpec{{Name: "paccache", Args: []string{"-rk2"}}}, nil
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
	})
}

func waitOutputContains(t *testing.T, tm *teatest.TestModel, substr string) {
	t.Helper()
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte(substr))
	}, teatest.WithDuration(4*time.Second), teatest.WithCheckInterval(25*time.Millisecond))
}

func TestTUIQuitAndResponsiveLayouts(t *testing.T) {
	for _, sz := range [][2]int{{140, 40}, {95, 30}, {72, 24}} {
		m := newTestModel(t, true)
		tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(sz[0], sz[1]))
		waitOutputContains(t, tm, "1 Install")
		waitOutputContains(t, tm, "neovim")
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

	// Open Settings, navigate to row 5 (Preferred Repo), cycle to 'extra' via 'l'.
	tm.Type("s")
	waitOutputContains(t, tm, "Preferred Repo")
	tm.Type("jjjjj")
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
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "aether"}, Version: "4.33.0-1", RepoPriority: 1, Installed: true, InstalledVersion: "4.33.0-1", Description: "Theme manager for Omarchy desktop"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "buzz"}, Version: "0.5.30-1", RepoPriority: 1, Description: "Workspace where humans and AI agents build together"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "chromium"}, Version: "158.0.8127.107-2", RepoPriority: 1, Installed: true, InstalledVersion: "158.0.8127.88-3", Upgradable: true, Description: "Chromium browser built for Omarchy"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0.1-1", RepoPriority: 1, Installed: true, InstalledVersion: "161.0.1-1", Description: "Omarchy customized Firefox browser"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0.1-1", RepoPriority: 3, Description: "Fast, Private & Safe Web Browser"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.8.2-1", RepoPriority: 3, Description: "Command-line JSON processor"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "neovim"}, Version: "0.11.0-1", RepoPriority: 3, Installed: true, InstalledVersion: "0.11.0-1", Description: "Fork of Vim aiming to improve user experience"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", RepoPriority: 2, Installed: true, InstalledVersion: "7.1.0-1", Protected: true, ProtectReason: "HoldPkg", Description: "A library-based package manager with dependency support"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "ripgrep"}, Version: "14.1.1-1", RepoPriority: 3, Installed: true, InstalledVersion: "14.1.1-1", Description: "Search tool combining usability of ag with speed of ack"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "vi"}, Version: "1:070224-9", RepoPriority: 1, Installed: true, InstalledVersion: "1:070224-9", Description: "The original ex/vi text editor"},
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

	dumpDir := os.Getenv("PKGMGR_DUMP_DIR")
	for _, variant := range config.UIVariants {
		for _, sz := range [][2]int{{130, 30}, {96, 26}} {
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
			m.repos = fb.repos
			m.rebuildInstallChips(fb.repos)
			m.applySnapshot(fb.available, fb.installed, fb.updates)
			m.installCursor = 1 // buzz
			m.detailCache[fb.available[1].Key.String()] = backend.Package{
				Key:          fb.available[1].Key,
				Version:      "0.5.30-1",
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

			if dumpDir != "" && sz[0] == 130 {
				_ = os.MkdirAll(dumpDir, 0o755)
				_ = os.WriteFile(filepath.Join(dumpDir, string(variant)+".ansi"), []byte(view), 0o644)
			}
		}
	}
}

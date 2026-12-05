package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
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
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	card := components.RenderDetailCard(th, &backend.Package{
		Key:       backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "buzz"},
		Version:   "0.5.30-1",
		DependsOn: []string{"alsa-lib", "cairo", "gcc-libs", "gdk-pixbuf2", "glib2", "glibc", "gtk3", "webkit2gtk-4.1"},
	}, false, 60, 24)
	for _, line := range strings.Split(card, "\n") {
		if strings.Contains(line, "webkit2gtk-4.1") && !strings.HasPrefix(line, "              ") {
			t.Fatalf("wrapped Depends On line missing 14-space hanging indent: %q", line)
		}
	}

	m := newTestModel(t, true)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 36))
	waitOutputContains(t, tm, "1 Install")

	// Open Settings, navigate to row 4 (Preferred Repo), cycle to 'extra' via 'l'.
	tm.Type("s")
	waitOutputContains(t, tm, "Preferred Repo")
	tm.Type("jjjj")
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

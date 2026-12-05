package app

import (
	"bytes"
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/cache"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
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
		DependsOn:    []string{"glibc"},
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
			return []backend.CommandSpec{{Name: "pacman", Args: []string{"-Syu", "--noconfirm"}}}, nil
		}
		targets = append(targets, a.Pkg.Key.Target(explicitPrefix))
	}
	args := []string{"-S", "--needed"}
	if !interactive {
		args = append(args, "--noconfirm")
	}
	args = append(args, targets...)
	return []backend.CommandSpec{{Name: "pacman", Args: args}}, nil
}

func (f *fakeBackend) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	return []backend.CommandSpec{{Name: "pacman", Args: []string{"-Syu", "--noconfirm"}}}, nil
}

func (f *fakeBackend) BuildCleanupOrphans(pkgs []string, _ bool) ([]backend.CommandSpec, error) {
	return []backend.CommandSpec{{Name: "pacman", Args: append([]string{"-Rns", "--noconfirm"}, pkgs...)}}, nil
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
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0.1-1", RepoPriority: 0, Installed: true, InstalledVersion: "161.0.1-1"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0.1-1", RepoPriority: 2},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.7.1-2", RepoPriority: 2, Description: "CLI JSON processor"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "neovim"}, Version: "0.11.0-1", RepoPriority: 2},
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
		tm.Type("q")
		tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
	}
}

func TestVimNavigationMultiSelectAndDryRun(t *testing.T) {
	m := newTestModel(t, true)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 36))

	waitOutputContains(t, tm, "neovim")

	// Move down with Vim 'j' and select with space, then search with '/'.
	tm.Type("j")
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	tm.Type("/")
	tm.Type("jq")
	waitOutputContains(t, tm, "Mocked package details for jq")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})

	// Switch to Updates tab via '3', queue system update via 'U', confirm with Enter.
	tm.Type("3")
	waitOutputContains(t, tm, "chromium")
	tm.Type("U")
	waitOutputContains(t, tm, "Confirm Transaction")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitOutputContains(t, tm, "Dry-Run Simulation Complete")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

func TestReposReorderAndSettingsOverlays(t *testing.T) {
	m := newTestModel(t, true)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 36))

	waitOutputContains(t, tm, "1 Install")

	// Open Settings via 's', toggle Execution Mode, close with Esc.
	tm.Type("s")
	waitOutputContains(t, tm, "Settings")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})

	// Jump to Repos tab via '4', reorder with J, preview diff with Enter.
	tm.Type("4")
	waitOutputContains(t, tm, "[omarchy]")
	tm.Type("J")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitOutputContains(t, tm, "Apply Repository Priority Order")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})

	// Open Help with '?' and verify Vim shortcut table renders.
	tm.Type("?")
	waitOutputContains(t, tm, "Keyboard Shortcuts")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})

	tm.Type("q")
	finalModel := tm.FinalModel(t, teatest.WithFinalTimeout(3*time.Second)).(Model)
	if finalModel.cfg.General.ExecutionMode != config.ExecInteractive {
		t.Fatalf("expected execution mode toggled to interactive, got %q", finalModel.cfg.General.ExecutionMode)
	}
}

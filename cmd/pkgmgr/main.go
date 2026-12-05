// Command pkgmgr launches the unified cross-distro package manager TUI.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/pkgmgr/internal/app"
	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/cache"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

func main() {
	tabFlag := flag.String("tab", "install", "Initial tab: install, remove, updates, or repos")
	variantFlag := flag.String("variant", "", "UI layout variation: modern, minimal, workbench, or compact")
	updateFlag := flag.Bool("update", false, "Open Updates tab ready for system update")
	interactiveFlag := flag.Bool("interactive", false, "Use Interactive PTY mode by default for this session")
	dryRunFlag := flag.Bool("dry-run", false, "Preview actions without modifying the system")
	syncFlag := flag.Bool("sync", false, "Force catalog refresh on startup")
	configFlag := flag.String("config", "", "Path to config.toml")
	allowRootFlag := flag.Bool("allow-root", false, "Allow running as root (containers/CI)")
	versionFlag := flag.Bool("version", false, "Print version information and exit")
	flag.Parse()

	if *versionFlag {
		fmt.Println(appmeta.FullVersion())
		return
	}

	if os.Geteuid() == 0 && !*allowRootFlag {
		fmt.Fprintf(os.Stderr, "%s: do not run directly as root; sudo elevation is requested automatically when needed (pass --allow-root inside containers).\n", appmeta.Name)
		os.Exit(1)
	}

	releaseLock, err := acquireAppLock()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, err)
		os.Exit(1)
	}
	defer releaseLock()

	cfg, cfgPath, err := config.Load(*configFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: config warning (%s): %v (using defaults)\n", appmeta.Name, cfgPath, err)
	}

	cacheStore, err := cache.NewStore("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: failed to open cache dir: %v\n", appmeta.Name, err)
		os.Exit(1)
	}
	historyStore, err := history.NewStore("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: failed to open state dir: %v\n", appmeta.Name, err)
		os.Exit(1)
	}

	caps := backend.DetectSystem()
	if !caps.HasPacman {
		fmt.Fprintf(os.Stderr, "%s: Phase 1 currently requires pacman (detected OS: %s). Phase 2 will add apt/dnf/zypper/apk/snap/flatpak.\n", appmeta.Name, caps.OS.PrettyName)
		os.Exit(1)
	}

	archProvider := arch.NewProvider(arch.Options{
		CheckupdatesDB: cacheStore.CheckupdatesDBDir(),
		HistoryStore:   historyStore,
		Caps:           caps,
	})
	if !archProvider.Available(context.Background()) {
		fmt.Fprintf(os.Stderr, "%s: pacman backend unavailable\n", appmeta.Name)
		os.Exit(1)
	}

	m := app.NewModel(app.Options{
		Provider:    archProvider,
		RepoManager: archProvider,
		Caps:        caps,
		Config:      cfg,
		ConfigPath:  cfgPath,
		CacheStore:  cacheStore,
		History:     historyStore,
		InitialTab:  app.TabFromString(*tabFlag),
		Variant:     config.UIVariant(*variantFlag),
		DryRun:      *dryRunFlag,
		ForceSync:   *syncFlag,
		Interactive: *interactiveFlag,
		UpdateFocus: *updateFlag,
	})

	prog := tea.NewProgram(m)
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, err)
		os.Exit(1)
	}
}

func acquireAppLock() (func(), error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		var err error
		dir, err = history.DefaultDir()
		if err != nil {
			return func() {}, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return func() {}, nil
	}
	lockPath := filepath.Join(dir, appmeta.Name+".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another %s instance is already running", appmeta.Name)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
		_ = os.Remove(lockPath)
	}, nil
}

// Command pkgmgr launches the unified cross-distro package manager TUI.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/pkgmgr/internal/app"
	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/apk"
	"github.com/white-wolf-err/pkgmgr/internal/backend/apt"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/backend/aur"
	"github.com/white-wolf-err/pkgmgr/internal/backend/dnf"
	"github.com/white-wolf-err/pkgmgr/internal/backend/flatpak"
	"github.com/white-wolf-err/pkgmgr/internal/backend/snap"
	"github.com/white-wolf-err/pkgmgr/internal/backend/zypper"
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

	caps := backend.DetectSystem()
	cacheStore, err := cache.NewStoreForDistro("", caps.OS.ID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: failed to open cache dir: %v\n", appmeta.Name, err)
		os.Exit(1)
	}
	historyStore, err := history.NewStore("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: failed to open state dir: %v\n", appmeta.Name, err)
		os.Exit(1)
	}
	_ = historyStore.ReconcileStaleRuns()

	provider, repoMgr, ok := buildProviders(caps, cfg, cacheStore, historyStore)
	if !ok {
		fmt.Fprintf(os.Stderr, "%s: no supported package manager found (OS: %s). Supported: pacman/AUR, apt, dnf, zypper, apk, flatpak, snap.\n", appmeta.Name, caps.OS.PrettyName)
		os.Exit(1)
	}

	tracker := history.NewTracker(historyStore)
	execMode := string(cfg.General.ExecutionMode)
	if *interactiveFlag {
		execMode = string(config.ExecInteractive)
	}
	if *dryRunFlag {
		execMode += "+dry-run"
	}
	tracker.BeginSession(execMode, strings.Join(os.Args[1:], " "))

	m := app.NewModel(app.Options{
		Provider:    provider,
		RepoManager: repoMgr,
		Caps:        caps,
		Config:      cfg,
		ConfigPath:  cfgPath,
		CacheStore:  cacheStore,
		History:     historyStore,
		Tracker:     tracker,
		InitialTab:  app.TabFromString(*tabFlag),
		Variant:     config.UIVariant(*variantFlag),
		DryRun:      *dryRunFlag,
		ForceSync:   *syncFlag,
		Interactive: *interactiveFlag,
		UpdateFocus: *updateFlag,
	})

	prog := tea.NewProgram(m)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGQUIT)
	stopSig := make(chan struct{})
	sigDone := make(chan struct{})
	go func() {
		defer close(sigDone)
		select {
		case <-stopSig:
			return
		case sig := <-sigCh:
			sigName := strings.ToUpper(sig.String())
			exitCode := 128 + 15
			switch sig {
			case syscall.SIGHUP:
				sigName = "SIGHUP"
				exitCode = 129
			case syscall.SIGTERM:
				sigName = "SIGTERM"
				exitCode = 143
			case syscall.SIGQUIT:
				sigName = "SIGQUIT"
				exitCode = 131
			}
			tracker.EndSession("terminated", sigName, "unexpected termination ("+sigName+": terminal closed or signal received)")
			prog.Kill()
			time.Sleep(150 * time.Millisecond)
			releaseLock()
			os.Exit(exitCode)
		}
	}()

	var runErr error
	func() {
		defer func() {
			signal.Stop(sigCh)
			close(stopSig)
			<-sigDone
			if r := recover(); r != nil {
				tracker.EndSession("crashed", "PANIC", fmt.Sprintf("panic: %v", r))
				panic(r)
			}
		}()
		_, runErr = prog.Run()
	}()

	if runErr != nil {
		tracker.EndSession("failed", "", runErr.Error())
		fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, runErr)
		releaseLock()
		os.Exit(1)
	}
	tracker.EndSession("closed", "", "")
}

func buildProviders(caps backend.SystemCapabilities, cfg config.Config, cacheStore *cache.Store, historyStore *history.Store) (backend.PackageProvider, backend.RepoManager, bool) {
	ctx := context.Background()
	var primary backend.PackageProvider
	var repoManagers []backend.RepoManager

	switch {
	case caps.HasPacman:
		p := arch.NewProvider(arch.Options{
			CheckupdatesDB: cacheStore.CheckupdatesDBDir(),
			HistoryStore:   historyStore,
			Caps:           caps,
		})
		if p.Available(ctx) {
			primary = p
			repoManagers = append(repoManagers, p)
		}
	case caps.HasApt:
		p := apt.NewProvider(apt.Options{HistoryStore: historyStore, Caps: caps})
		if p.Available(ctx) {
			primary = p
			repoManagers = append(repoManagers, p)
		}
	case caps.HasDnf:
		p := dnf.NewProvider(dnf.Options{HistoryStore: historyStore, Caps: caps})
		if p.Available(ctx) {
			primary = p
			repoManagers = append(repoManagers, p)
		}
	case caps.HasZypper:
		p := zypper.NewProvider(zypper.Options{Caps: caps})
		if p.Available(ctx) {
			primary = p
			repoManagers = append(repoManagers, p)
		}
	case caps.HasApk:
		p := apk.NewProvider(apk.Options{HistoryStore: historyStore, Caps: caps})
		if p.Available(ctx) {
			primary = p
			repoManagers = append(repoManagers, p)
		}
	}

	var extras []backend.PackageProvider
	if caps.HasPacman {
		aurP := aur.NewProvider(aur.Options{
			CacheDir:   cacheStore.Dir(),
			Caps:       caps,
			HelperPref: string(cfg.General.AURHelper),
		})
		extras = append(extras, aurP)
	}
	if caps.HasFlatpak {
		fp := flatpak.NewProvider(flatpak.Options{Caps: caps})
		if fp.Available(ctx) {
			extras = append(extras, fp)
			repoManagers = append(repoManagers, fp)
		}
	}
	if caps.HasSnap {
		sp := snap.NewProvider(snap.Options{Caps: caps})
		if sp.Available(ctx) {
			extras = append(extras, sp)
		}
	}

	mp := backend.NewMultiProvider(primary, extras...)
	if !mp.Available(ctx) {
		return nil, nil, false
	}
	return mp, backend.NewMultiRepoManager(repoManagers...), true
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

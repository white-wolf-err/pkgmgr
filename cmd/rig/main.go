// Command rig launches the unified cross-distro package manager TUI.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/white-wolf-err/rig/internal/app"
	"github.com/white-wolf-err/rig/internal/appmeta"
	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/backend/apk"
	"github.com/white-wolf-err/rig/internal/backend/apt"
	"github.com/white-wolf-err/rig/internal/backend/arch"
	"github.com/white-wolf-err/rig/internal/backend/aur"
	"github.com/white-wolf-err/rig/internal/backend/dnf"
	"github.com/white-wolf-err/rig/internal/backend/flatpak"
	"github.com/white-wolf-err/rig/internal/backend/snap"
	"github.com/white-wolf-err/rig/internal/backend/zypper"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/cli"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
)

func main() {
	opts, err := cli.ParseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, err)
		os.Exit(1)
	}

	if opts.Help {
		fmt.Fprint(os.Stdout, cli.FormatHelp(os.Stdout))
		return
	}
	if opts.Version {
		fmt.Println(appmeta.FullVersion())
		return
	}
	if opts.Command == cli.CmdCompletion {
		if err := cli.Run(context.Background(), opts, cli.Env{
			Out: os.Stdout,
			Err: os.Stderr,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, err)
			os.Exit(1)
		}
		return
	}

	cfg, cfgPath, err := config.Load(opts.ConfigPath)
	if err != nil {
		if opts.Command != cli.CmdComplete {
			fmt.Fprintf(os.Stderr, "%s: config warning (%s): %v (using defaults)\n", appmeta.Name, cfgPath, err)
		}
	}
	caps := backend.DetectSystem()

	if opts.Backends {
		fmt.Fprint(os.Stdout, cli.FormatBackends(os.Stdout, caps, cfg, cfgPath))
		return
	}

	if opts.Command == cli.CmdComplete {
		cacheStore, _ := cache.NewStoreForDistro("", caps.OS.ID)
		historyStore, _ := history.NewStore("")
		provider, repoMgr, ok := buildProviders(caps, cfg, cacheStore, historyStore)
		if !ok {
			return
		}
		_ = cli.Run(context.Background(), opts, cli.Env{
			Provider:    provider,
			RepoManager: repoMgr,
			Caps:        caps,
			Config:      cfg,
			ConfigPath:  cfgPath,
			CacheStore:  cacheStore,
			History:     historyStore,
			In:          os.Stdin,
			Out:         os.Stdout,
			Err:         os.Stderr,
		})
		return
	}

	if os.Geteuid() == 0 && !opts.AllowRoot {
		fmt.Fprintf(os.Stderr, "%s: do not run directly as root; sudo elevation is requested automatically when needed (pass --allow-root inside containers).\n", appmeta.Name)
		os.Exit(1)
	}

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

	if opts.Command != cli.CmdTUI {
		mutating := !opts.DryRun && isMutatingCommand(opts)
		releaseLock := func() {}
		if mutating {
			var lockErr error
			releaseLock, lockErr = acquireAppLock()
			if lockErr != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, lockErr)
				os.Exit(1)
			}
			defer releaseLock()
		}

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()

		runErr := cli.Run(ctx, opts, cli.Env{
			Provider:    provider,
			RepoManager: repoMgr,
			Caps:        caps,
			Config:      cfg,
			ConfigPath:  cfgPath,
			CacheStore:  cacheStore,
			History:     historyStore,
			Tracker:     tracker,
			In:          os.Stdin,
			Out:         os.Stdout,
			Err:         os.Stderr,
		})
		if runErr != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, runErr)
			exitCode := 1
			var coded interface{ ExitCode() int }
			if errors.As(runErr, &coded) && coded.ExitCode() > 0 {
				exitCode = coded.ExitCode()
			}
			releaseLock()
			os.Exit(exitCode)
		}
		return
	}

	var repos []backend.RepoInfo
	if repoMgr != nil {
		repos, _ = repoMgr.ListRepos(context.Background())
	}
	initialSource, initialStatus, err := cli.ResolveSourceFlags(
		caps, cfg, cfgPath, opts.Source,
		opts.Aur, opts.Flatpak, opts.Snap, opts.Pacman, opts.Apt, opts.Dnf, opts.Zypper, opts.Apk,
		repos,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, err)
		os.Exit(1)
	}

	releaseLock := func() {}
	if !opts.DryRun {
		var lockErr error
		releaseLock, lockErr = acquireAppLock()
		if lockErr != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, lockErr)
			os.Exit(1)
		}
		defer releaseLock()
	}

	execMode := string(cfg.General.ExecutionMode)
	if opts.Interactive {
		execMode = string(config.ExecInteractive)
	}
	if opts.DryRun {
		execMode += "+dry-run"
		tracker.SetSkipActiveRun(true)
	}
	tracker.BeginSession(execMode, strings.Join(os.Args[1:], " "))

	m := app.NewModel(app.Options{
		Provider:      provider,
		RepoManager:   repoMgr,
		Caps:          caps,
		Config:        cfg,
		ConfigPath:    cfgPath,
		CacheStore:    cacheStore,
		History:       historyStore,
		Tracker:       tracker,
		InitialTab:    app.TabFromString(opts.Tab),
		InitialSource: initialSource,
		InitialQuery:  opts.Search,
		InitialStatus: initialStatus,
		Variant:       config.UIVariant(opts.Variant),
		DryRun:        opts.DryRun,
		ForceSync:     opts.Sync,
		Interactive:   opts.Interactive,
		UpdateFocus:   opts.UpdateTab,
		TermProfile:   colorprofile.Detect(os.Stdout, os.Environ()),
		LiveTerminal:  true,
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
	if caps.IsArchBased() && caps.HasPacman && cfg.General.AURHelper != config.AUROff {
		aurP := aur.NewProvider(aur.Options{
			CacheDir:           cacheStore.Dir(),
			Caps:               caps,
			HelperPref:         string(cfg.General.AURHelper),
			AllowWithoutHelper: true,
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

func isMutatingCommand(opts cli.Options) bool {
	switch opts.Command {
	case cli.CmdInstall, cli.CmdPick, cli.CmdRemove, cli.CmdUpdate, cli.CmdOrphans, cli.CmdCleanCache, cli.CmdReinstall, cli.CmdReinstallAll:
		return true
	case cli.CmdRepos:
		return len(opts.Args) > 0 && strings.EqualFold(opts.Args[0], "rollback")
	default:
		return false
	}
}

func resolveSourceFlags(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	sourceFlag string,
	aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag bool,
) (source string, statusNote string, err error) {
	return cli.ResolveSourceFlags(
		caps, cfg, cfgPath, sourceFlag,
		aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag,
		nil,
	)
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

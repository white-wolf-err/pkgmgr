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
	sourceFlag := flag.String("source", "", "Initial source/filter: aur, flatpak, snap, pacman, apt, dnf, zypper, apk, installed, updates, or repo name")
	searchFlag := flag.String("search", "", "Initial package search query")
	aurFlag := flag.Bool("aur", false, "Start filtered to AUR packages (requires Arch/Arch-based distro)")
	flatpakFlag := flag.Bool("flatpak", false, "Start filtered to Flatpak packages (requires flatpak)")
	snapFlag := flag.Bool("snap", false, "Start filtered to Snap packages (requires snapd)")
	pacmanFlag := flag.Bool("pacman", false, "Start filtered to native Pacman repositories (requires pacman)")
	aptFlag := flag.Bool("apt", false, "Start filtered to APT repositories (requires apt)")
	dnfFlag := flag.Bool("dnf", false, "Start filtered to DNF repositories (requires dnf/dnf5)")
	zypperFlag := flag.Bool("zypper", false, "Start filtered to Zypper repositories (requires zypper)")
	apkFlag := flag.Bool("apk", false, "Start filtered to Alpine APK repositories (requires apk)")
	updateFlag := flag.Bool("update", false, "Open Updates tab ready for system update")
	interactiveFlag := flag.Bool("interactive", false, "Use Interactive PTY mode by default for this session")
	dryRunFlag := flag.Bool("dry-run", false, "Preview actions without modifying the system")
	syncFlag := flag.Bool("sync", false, "Force catalog refresh on startup")
	configFlag := flag.String("config", "", "Path to config.toml")
	allowRootFlag := flag.Bool("allow-root", false, "Allow running as root (containers/CI)")
	backendsFlag := flag.Bool("backends", false, "Show detected OS, available backends, AUR helper status, and exit")
	versionFlag := flag.Bool("version", false, "Print version information and exit")

	flag.Usage = func() {
		bin := os.Args[0]
		fmt.Fprintf(os.Stderr, "%s — Unified Cross-Distro Terminal Package Manager\n\nUsage:\n  %s [flags]\n\nSource Filters:\n  --aur              Filter to AUR packages (Arch/Arch-based only)\n  --flatpak          Filter to Flatpak packages\n  --snap             Filter to Snap packages\n  --pacman           Filter to Pacman repositories\n  --apt              Filter to Debian/Ubuntu APT packages\n  --dnf              Filter to Fedora/RHEL DNF packages\n  --zypper           Filter to openSUSE Zypper packages\n  --apk              Filter to Alpine APK packages\n  --source string    Initial filter chip or backend (e.g. aur, flatpak, extra, updates)\n\nNavigation & Display:\n  --tab string       Initial tab: install, remove, updates, or repos (default \"install\")\n  --search string    Pre-fill package search filter on startup\n  --variant string   UI layout: modern, minimal, workbench, or compact\n  --update           Open Updates tab ready for system update\n\nExecution & Config:\n  --interactive      Default to embedded Interactive PTY mode\n  --dry-run          Simulate actions without modifying the system\n  --sync             Force catalog refresh on startup\n  --config string    Path to config.toml\n  --allow-root       Allow running as UID 0 (containers/CI)\n\nDiagnostics:\n  --backends         Print detected OS, backends, and XDG paths and exit\n  --version          Print version information and exit\n  -h, --help         Show this help message\n", appmeta.Name, bin)
	}
	flag.Parse()

	if *versionFlag {
		fmt.Println(appmeta.FullVersion())
		return
	}

	cfg, cfgPath, err := config.Load(*configFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: config warning (%s): %v (using defaults)\n", appmeta.Name, cfgPath, err)
	}
	caps := backend.DetectSystem()

	if *backendsFlag {
		printBackendStatus(caps, cfg, cfgPath)
		return
	}

	if os.Geteuid() == 0 && !*allowRootFlag {
		fmt.Fprintf(os.Stderr, "%s: do not run directly as root; sudo elevation is requested automatically when needed (pass --allow-root inside containers).\n", appmeta.Name)
		os.Exit(1)
	}

	initialSource, initialStatus, err := resolveSourceFlags(caps, cfg, cfgPath, *sourceFlag, *aurFlag, *flatpakFlag, *snapFlag, *pacmanFlag, *aptFlag, *dnfFlag, *zypperFlag, *apkFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, err)
		os.Exit(1)
	}

	releaseLock, err := acquireAppLock()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", appmeta.Name, err)
		os.Exit(1)
	}
	defer releaseLock()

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
		Provider:      provider,
		RepoManager:   repoMgr,
		Caps:          caps,
		Config:        cfg,
		ConfigPath:    cfgPath,
		CacheStore:    cacheStore,
		History:       historyStore,
		Tracker:       tracker,
		InitialTab:    app.TabFromString(*tabFlag),
		InitialSource: initialSource,
		InitialQuery:  *searchFlag,
		InitialStatus: initialStatus,
		Variant:       config.UIVariant(*variantFlag),
		DryRun:        *dryRunFlag,
		ForceSync:     *syncFlag,
		Interactive:   *interactiveFlag,
		UpdateFocus:   *updateFlag,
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

func resolveSourceFlags(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	sourceFlag string,
	aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag bool,
) (source string, statusNote string, err error) {
	selected := 0
	pick := func(name string) {
		selected++
		source = name
	}
	if strings.TrimSpace(sourceFlag) != "" {
		pick(strings.ToLower(strings.TrimSpace(sourceFlag)))
	}
	if aurFlag {
		pick("aur")
	}
	if flatpakFlag {
		pick("flatpak")
	}
	if snapFlag {
		pick("snap")
	}
	if pacmanFlag {
		pick("pacman")
	}
	if aptFlag {
		pick("apt")
	}
	if dnfFlag {
		pick("dnf")
	}
	if zypperFlag {
		pick("zypper")
	}
	if apkFlag {
		pick("apk")
	}
	if selected > 1 {
		return "", "", fmt.Errorf("specify only one source flag at a time")
	}

	switch source {
	case "aur":
		if !caps.IsArchBased() {
			return "", "", fmt.Errorf("--aur is only supported on Arch or Arch-based distributions (detected: %s)", caps.OS.PrettyName)
		}
		if cfg.General.AURHelper == config.AUROff {
			return "", "", fmt.Errorf("AUR support is disabled in config (%s: aur_helper = \"off\")", cfgPath)
		}
		if !caps.HasYay && !caps.HasParu {
			statusNote = "AUR read-only: no yay/paru installed on PATH"
		}
	case "flatpak":
		if !caps.HasFlatpak {
			return "", "", fmt.Errorf("--flatpak requested, but the 'flatpak' binary was not found on PATH")
		}
	case "snap":
		if !caps.HasSnap {
			return "", "", fmt.Errorf("--snap requested, but the 'snap' binary was not found on PATH")
		}
	case "pacman":
		if !caps.HasPacman {
			return "", "", fmt.Errorf("--pacman requested, but 'pacman' is not available on %s", caps.OS.PrettyName)
		}
	case "apt":
		if !caps.HasApt {
			return "", "", fmt.Errorf("--apt requested, but APT/dpkg is not available on %s", caps.OS.PrettyName)
		}
	case "dnf":
		if !caps.HasDnf {
			return "", "", fmt.Errorf("--dnf requested, but DNF/DNF5 is not available on %s", caps.OS.PrettyName)
		}
	case "zypper":
		if !caps.HasZypper {
			return "", "", fmt.Errorf("--zypper requested, but Zypper is not available on %s", caps.OS.PrettyName)
		}
	case "apk":
		if !caps.HasApk {
			return "", "", fmt.Errorf("--apk requested, but apk-tools is not available on %s", caps.OS.PrettyName)
		}
	}

	if statusNote == "" && caps.IsArchBased() && caps.HasPacman && !caps.HasYay && !caps.HasParu && cfg.General.AURHelper != config.AUROff {
		statusNote = "AUR browse-only (no yay/paru)"
	}
	return source, statusNote, nil
}

func printBackendStatus(caps backend.SystemCapabilities, cfg config.Config, cfgPath string) {
	fmt.Printf("%s\n", appmeta.FullVersion())
	fmt.Printf("OS        : %s (id=%s arch-based=%v)\n", caps.OS.PrettyName, caps.OS.ID, caps.IsArchBased())
	aurHelper := "none found (read-only AUR browse/search/RPC active)"
	switch {
	case !caps.IsArchBased():
		aurHelper = "unavailable (non-Arch distro)"
	case cfg.General.AURHelper == config.AUROff:
		aurHelper = "disabled in config (off)"
	case caps.HasYay && caps.HasParu:
		aurHelper = "yay, paru (pref=" + string(cfg.General.AURHelper) + ")"
	case caps.HasYay:
		aurHelper = "yay"
	case caps.HasParu:
		aurHelper = "paru"
	}
	fmt.Printf("AUR       : %s\n", aurHelper)
	fmt.Printf("Backends  : pacman=%v apt=%v dnf=%v(%s) zypper=%v apk=%v flatpak=%v snap=%v\n",
		caps.HasPacman, caps.HasApt, caps.HasDnf, caps.DnfBinary, caps.HasZypper, caps.HasApk, caps.HasFlatpak, caps.HasSnap)
	fmt.Printf("Config    : %s\n", cfgPath)
	if cacheDir, err := cache.DefaultDir(); err == nil {
		fmt.Printf("Cache Dir : %s\n", cacheDir)
	}
	if stateDir, err := history.DefaultDir(); err == nil {
		fmt.Printf("State Dir : %s\n", stateDir)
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

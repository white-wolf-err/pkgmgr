package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/search"
)

// ResolvePrimaryNativeSource returns the detected primary native OS backend ID (or "" if none).
func ResolvePrimaryNativeSource(caps backend.SystemCapabilities) string {
	switch {
	case caps.HasPacman:
		return "pacman"
	case caps.HasApt:
		return "apt"
	case caps.HasDnf:
		return "dnf"
	case caps.HasZypper:
		return "zypper"
	case caps.HasApk:
		return "apk"
	default:
		return ""
	}
}

// ResolveOptionsSource validates mutually exclusive source flags (including --installer/--native)
// and returns the normalized source filter plus any non-fatal advisory note.
func ResolveOptionsSource(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	opts Options,
	repos []backend.RepoInfo,
) (source string, statusNote string, err error) {
	return resolveSourceFlagsAll(
		caps, cfg, cfgPath, opts.Source,
		opts.Aur, opts.Flatpak, opts.Snap, opts.Pacman, opts.Apt, opts.Dnf, opts.Zypper, opts.Apk, opts.Installer,
		repos,
	)
}

// ResolveSourceFlags validates mutually exclusive source flags and returns the
// normalized source identifier plus any non-fatal advisory note.
// When repos is non-empty, unknown --source values that are not backends,
// statuses, or configured repository IDs are rejected with an actionable error.
func ResolveSourceFlags(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	sourceFlag string,
	aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag bool,
	repos []backend.RepoInfo,
) (source string, statusNote string, err error) {
	return resolveSourceFlagsAll(
		caps, cfg, cfgPath, sourceFlag,
		aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag, false,
		repos,
	)
}

func resolveSourceFlagsAll(
	caps backend.SystemCapabilities,
	cfg config.Config,
	cfgPath string,
	sourceFlag string,
	aurFlag, flatpakFlag, snapFlag, pacmanFlag, aptFlag, dnfFlag, zypperFlag, apkFlag, installerFlag bool,
	repos []backend.RepoInfo,
) (source string, statusNote string, err error) {
	selected := 0
	pick := func(name string) {
		selected++
		source = name
	}
	if strings.TrimSpace(sourceFlag) != "" {
		pick(strings.ToLower(strings.TrimSpace(sourceFlag)))
	}
	if installerFlag {
		native := ResolvePrimaryNativeSource(caps)
		if native == "" {
			return "", "", fmt.Errorf("--installer requested, but no supported native OS package manager was found on %s", caps.OS.PrettyName)
		}
		pick(native)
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
	case "", "all", "installed", "updates", "not-installed", "notinstalled":
	default:
		if len(repos) > 0 {
			matched := false
			var valid []string
			seen := make(map[string]bool)
			for _, r := range repos {
				id := strings.ToLower(stripRepoScope(r.ID))
				if id != "" && !seen[id] {
					seen[id] = true
					valid = append(valid, id)
				}
				if strings.EqualFold(id, source) || strings.EqualFold(r.ID, source) {
					matched = true
				}
			}
			if !matched {
				for _, b := range availableSourceNames(caps, cfg) {
					if !seen[b] {
						seen[b] = true
						valid = append(valid, b)
					}
				}
				valid = append(valid, "installed", "updates", "not-installed")
				return "", "", fmt.Errorf("unknown source %q on %s (available sources: %s)", sourceFlag, caps.OS.PrettyName, strings.Join(valid, ", "))
			}
		}
	}

	if statusNote == "" && caps.IsArchBased() && caps.HasPacman && !caps.HasYay && !caps.HasParu && cfg.General.AURHelper != config.AUROff {
		statusNote = "AUR browse-only (no yay/paru)"
	}
	return source, statusNote, nil
}

func availableSourceNames(caps backend.SystemCapabilities, cfg config.Config) []string {
	var out []string
	if caps.HasPacman {
		out = append(out, "pacman")
	}
	if caps.HasApt {
		out = append(out, "apt")
	}
	if caps.HasDnf {
		out = append(out, "dnf")
	}
	if caps.HasZypper {
		out = append(out, "zypper")
	}
	if caps.HasApk {
		out = append(out, "apk")
	}
	if caps.IsArchBased() && caps.HasPacman && cfg.General.AURHelper != config.AUROff {
		out = append(out, "aur")
	}
	if caps.HasFlatpak {
		out = append(out, "flatpak")
	}
	if caps.HasSnap {
		out = append(out, "snap")
	}
	return out
}

func providerByID(ctx context.Context, p backend.PackageProvider, id string) backend.PackageProvider {
	if p == nil || id == "" {
		return nil
	}
	if mp, ok := p.(*backend.MultiProvider); ok {
		return mp.ProviderForBackend(ctx, id)
	}
	if p.ID() == id {
		return p
	}
	return nil
}

func filterBySource(pkgs []backend.Package, sourceFilter string) []backend.Package {
	if sourceFilter == "" || strings.EqualFold(sourceFilter, "all") {
		return pkgs
	}
	var out []backend.Package
	for _, p := range pkgs {
		if matchesSourceFilter(p, sourceFilter) {
			out = append(out, p)
		}
	}
	return out
}

func searchFilterFromCLI(opts Options, sourceFilter, preferredRepo string) search.FilterOptions {
	var fo search.FilterOptions
	fo.OnlyInstalled = opts.OnlyInstalled
	fo.OnlyUpgradable = opts.OnlyUpdates
	fo.OnlyOrphan = opts.OnlyOrphans
	fo.OnlyExplicit = opts.OnlyExplicit
	fo.OnlyForeign = opts.OnlyForeign
	pref := strings.TrimSpace(preferredRepo)
	fo.PrioritizeZeroPrio = pref != "" && pref != "auto"
	switch strings.ToLower(strings.TrimSpace(sourceFilter)) {
	case "", "all":
	case "installed":
		fo.OnlyInstalled = true
	case "updates":
		fo.OnlyUpgradable = true
	case "not-installed", "notinstalled":
		fo.OnlyNotInst = true
	default:
		if isBackendID(sourceFilter) {
			fo.Backend = strings.ToLower(sourceFilter)
		} else {
			fo.Repo = strings.ToLower(stripRepoScope(sourceFilter))
		}
	}
	return fo
}

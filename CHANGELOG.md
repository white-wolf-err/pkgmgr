# Changelog

All notable changes to **`rig`** are documented in this file.

## [v1.0.0] - 2026-12-07

First stable release of **`rig`**.

### Changed & Cleaned
- Renamed the GitHub repository and all remaining legacy `pkgmgr` references to `white-wolf-err/rig`.
- Removed legacy prototype shell scripts (`pacman.sh`, `aur.sh`, `flatpak.sh`, `pkg-remove.sh`) and cleaned leftover build directories so the repository follows standard Go project layout (`cmd/rig`, `internal/...`, `completions/`, `docs/`, `scripts/`).
- Split large internal files (`internal/app/update.go`, `internal/cli/run.go`, `internal/backend/registry.go`) into cohesive, single-responsibility modules (`update_keys.go`, `update_sync.go`, `update_tx.go`, `sources.go`, `catalog.go`, `repo_manager.go`).
- Normalized documentation structure (`docs/handoff.md`) and updated installation, CI (`gofmt` check + `make check`), and release metadata to `v1.0.0`.
- Expanded release packaging (`packaging/nfpm.yaml` + `Makefile`) to ship clean `rig` / `rig-arm64` binaries alongside `.zip`, `.tar.gz`, `.tar.xz`, `.tar.zst` (each extracting `rig`), `.deb`, `.rpm`, `.apk`, `.pkg.tar.zst`, and `SHA256SUMS`.

## [v0.4.1] - 2026-12-06

- Added `--installer` / `--native` alias flags for targeting the host distro's primary native package manager in both TUI and headless CLI.
- Added `tryFastInfo` fast path for instant `rig info` metadata rendering with `CLICOLOR_FORCE=1`.
- Upgraded Zsh `fzf-tab` completion (`_rig`) with vectorized `compadd -Q -U` candidate loading and scope-aware right-pane `rig info` previews.

## [v0.4.0] - 2026-12-06

- Added asynchronous TCP mirror probe (`internal/backend/network.go`) and cyber-terminal header network HUD (`internal/netstatus`) with `reel`, `minimal`, `telemetry`, and `static` styles.
- Added `OSC 4` + `tea.BackgroundColorMsg` terminal palette blending and `bodyRenderKey` O(1) header-tick body caching.

## [v0.3.0] - 2026-12-06

- Renamed binary, Go module (`github.com/white-wolf-err/rig`), XDG directories, and completions from `pkgmgr` to `rig`.
- Added `00-omarchy-update-guard.hook` detection and explicit `[b]` / `--bypass-omarchy-hook` override support.
- Hardened cross-distro backends (`arch`, `aur`, `flatpak`, `apt`, `dnf`, `zypper`, `snap`, `apk`), `download-*` pre-cleanup on Arch, and PTY/sudo elevation wrappers.

## [v0.2.0] - 2026-12-06

- Added full headless CLI (`install`, `remove`, `update`, `search`, `info`, `list`, `orphans`, `clean-cache`, `reinstall`, `reinstall-all`, `repos`, `pick`, `completion`, `__complete`) and inline search DSL.
- Added non-root `SUDO_ASKPASS`/`doas` handling, Linux `/proc/locks` advisory lock inspection, and multi-shell completions (`zsh`, `bash`, `fish`, `nushell`).

## [v0.1.0] - 2026-12-05

- Initial Go architecture, Bubble Tea v2 4-tab TUI, sharded `fzf` fuzzy search, Arch/pacman backend, XDG config/cache/history, and Podman integration tests.

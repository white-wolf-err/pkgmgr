# `AGENTS.md` — Architecture & Maintainer Guide

This file documents the architecture, invariants, testing workflow, and extension points of this repository so future engineers and AI agents can make safe changes quickly.

---

## 1. Current Scope vs. Non-Scope

- **Implemented Core & Backends**:
  - Cross-distro interfaces & multiplexer (`internal/backend`: `MultiProvider`, `MultiRepoManager`), XDG TOML config (`internal/config`), distro-keyed atomic GOB cache (`internal/cache`), JSONL/text audit history + backups + crash recovery (`internal/history`), sharded `fzf/src/algo` search with primary-repo tiering (`internal/search`), dual non-interactive/PTY execution engine with `sudo`/`doas` support (`internal/runner`), and Bubble Tea v2 4-tab TUI (`internal/app`, `internal/ui`).
  - **Arch/Pacman & AUR**: `internal/backend/arch` (with `pacman.conf` section reorderer) and `internal/backend/aur` (`paru`/`yay` + `packages-meta-ext-v1.json.gz` ETag cache + AUR RPC v5).
  - **Universal Layers**: `internal/backend/flatpak` (user & system scopes, `--prio=` reordering) and `internal/backend/snap`.
  - **Additional Distros**: `internal/backend/apt` (Debian/Ubuntu/Mint + `99-<app>.pref`), `internal/backend/dnf` (Fedora/RHEL DNF4 & DNF5 `repos.override.d`), `internal/backend/zypper` (openSUSE XML + `mr -p`), and `internal/backend/apk` (Alpine + `/etc/apk/repositories`).
- **Explicit Non-Scope**:
  - Do **not** add Void (`xbps`), other non-systemd distros beyond Alpine, or atomic OS layers (`rpm-ostree`, `nix`).

---

## 2. Placeholder Naming & Rename Guide

The project currently uses the working placeholder **`pkgmgr`**. When renaming to the final chosen name `<newname>`:

1. Update `Name` and `RepoName` in `internal/appmeta/meta.go`.
2. Update `module github.com/white-wolf-err/<newname>` in `go.mod` and imports across `cmd/` + `internal/`.
3. Rename `cmd/pkgmgr` -> `cmd/<newname>`.
4. Update `APP_NAME` / `PKG_CMD` in `Makefile`, `scripts/build.sh`, `scripts/test-podman.sh`, and `.github/workflows/*.yml`.
5. Update `README.md` / `AGENTS.md` and run `gh repo rename <newname>` if already pushed.

All XDG directories (`$XDG_CONFIG_HOME/<Name>`, `$XDG_CACHE_HOME/<Name>`, `$XDG_STATE_HOME/<Name>`), lockfile paths, and UI titles derive dynamically from `appmeta.Name`.

---

## 3. Repository Layout & Strict Boundaries

```text
cmd/pkgmgr/           CLI flag parsing, root/lock checks, Bubble Tea program startup
internal/
  appmeta/            Single source of truth for app name, version, and ldflags vars
  config/             XDG TOML config loader/writer and defaults
  cache/              Versioned atomic GOB catalog store ($XDG_CACHE_HOME/<app>/)
  history/            Transaction audit log + timestamped config backup snapshots
  search/             Sharded parallel fzf FuzzyMatchV2 with pooled Slabs & gen-ID cancel
  backend/
    types.go          PkgKey, Package, RepoInfo, TxPlan, PackageProvider, RepoManager
    detect.go         /etc/os-release + available binary probing
    lock.go           System lockfile & /proc PID inspection
    helpers.go        Shared locale-safe runner, unit parsers, atomic config writer
    registry.go       MultiProvider & MultiRepoManager cross-backend orchestrator
    arch/             Arch/Pacman backend + pacman.conf section reorderer
    aur/              AUR helper backend (yay/paru) + ETag gzip meta + RPC v5
    flatpak/          Flatpak remotes/apps/updates + remote priority manager
    apt/              Debian/Ubuntu APT/dpkg backend + preferences.d pin manager
    dnf/              Fedora/RHEL DNF4/DNF5/RPM backend + repo/override priority manager
    zypper/           openSUSE Zypper XML/RPM backend + mr priority manager
    snap/             Ubuntu Snapd backend
    apk/              Alpine APK backend + /etc/apk/repositories reorderer
  runner/             Non-interactive streamed runner + tea.ExecProcess/cvt PTY + sudo/doas helper
  ui/
    theme/            ANSI-16 terminal-adaptive styles + dark/light + Nerd/Unicode/ASCII
    components/       Reusable widgets (tabbar, pkglist, detailcard, queuebar)
    views/            4 core tabs (install, remove, updates, repos)
    modals/           Overlays (confirm, progress, pty, repodiff, settings, cleanup, sudoprompt, history, help)
  app/                Root Bubble Tea v2 model, Vim key router, async Update loop, 4 layout variants (`layout_variants.go`)
```

### Non-Negotiable Engineering Invariants

1. **Zero UI-to-Shell Coupling**: `internal/app` and `internal/ui/*` must NEVER invoke `exec.Command` directly or shell out to tools like `fzf`, `gum`, or `bat`. All OS interactions go through `internal/backend` and `internal/runner`.
2. **Locale-Safe Parsing**: Every external command invoked by backends or runners MUST set `LC_ALL=C` and `LANG=C` in its environment so localized messages never break parsers.
3. **Never Auto-Install Dependencies or External Repos**: Backends may use fast helper tools when present (`expac`, `checkupdates`), but MUST work with baseline system binaries (`pacman`, `pacman-conf`) and NEVER install missing packages or third-party repositories (CachyOS, Chaotic-AUR, Flathub, etc.) unasked.
4. **Canonical `PkgKey` Identity**: Every package is keyed by `(Backend, Repo, Scope, Name)`. Never collapse overlapping repos (e.g. `omarchy/firefox` vs `extra/firefox`). Ignore `pacman -Sl` `[installed: <other_ver>]` annotations across overlapping repos; always derive installed/update state from `pacman -Q` + `checkupdates`/`pacman -Qu`.
5. **No Partial Upgrades**: Never construct `pacman -Sy <pkg>`. Individual installs use `pacman -S --needed <repo/pkg>`; updates use full `pacman -Syu`.
6. **Non-Destructive `/etc/pacman.conf` Edits**: Preserve `[options]`, comments, whitespace, `Server`, `Include`, and `SigLevel` blocks verbatim. Always save an atomic backup + manifest before editing, validate the candidate file with `pacman-conf --config <tmp> --repo-list`, and install atomically.
7. **Bubble Tea v2 APIs**:
   - `Model.View() tea.View` returns `tea.NewView(content)` with `v.AltScreen = true`.
   - Use `tea.RequestBackgroundColor` + `tea.BackgroundColorMsg` for dark/light terminal adaptation.
   - Use `tea.ExecProcess` for optional interactive PTY transactions.
   - Keep `theme` colors within ANSI 0–15 (`lipgloss.Black`..`BrightWhite`) and `lipgloss.NoColor{}` so the UI inherits the user's terminal theme cleanly.

---

## 4. Adding a Phase 2 Backend

To add a new distro/source backend (e.g. `internal/backend/apt`):

1. Implement `backend.PackageProvider`:
   - `ID()`, `DisplayName()`, `Available(ctx)`
   - `ListAvailable(ctx)`, `ListInstalled(ctx)`, `ListUpdates(ctx)`
   - `Inspect(ctx, pkgKey)`
   - `DryRun(ctx, plan)` (returns resolved actions, sizes, cascades, and warnings without mutating state)
   - `BuildTx(plan, interactive)` (returns structured command specs; `--noconfirm`/`-y` when `!interactive`)
2. Implement `backend.RepoManager` if the backend supports native repo priority configuration (e.g., APT `Pin-Priority` in `/etc/apt/preferences.d/99-<app>.pref`, DNF `priority=`, Zypper `mr -p`, Flatpak `remote-modify --prio=`).
3. Register the provider in `internal/backend/registry.go` gated by `detect.go`.
4. Add parser unit tests using real captured fixtures (no mocking away edge cases) and a Podman container test under `scripts/`.

---

## 5. Build & Verification Commands

```bash
# Download deps, vet, and build static binary
./scripts/build.sh

# Run full Go test suite with race detector
go test -race ./...

# Verify static binary linkage (must report "not a dynamic executable" or static)
ldd ./bin/pkgmgr

# Run isolated rootless Podman multi-distro integration tests (Arch/AUR, Alpine, Debian, Fedora, openSUSE)
./scripts/test-podman.sh

# Run isolated non-root Distrobox E2E tests (Alpine, Debian)
./scripts/test-distrobox.sh

# Safe host read-only verification (never modifies host state)
./bin/pkgmgr --dry-run
PKGMGR_ALLOW_LIVE_HOST_READONLY=1 go test -count=1 -tags integration -v ./internal/backend/aur ./internal/backend/flatpak
```

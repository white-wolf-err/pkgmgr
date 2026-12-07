# `AGENTS.md` — Architecture & Maintainer Guide

This file documents the architecture, engineering invariants, testing workflow, and extension points of **`rig`** so future engineers and AI agents can make safe, verifiable changes quickly.

---

## 1. Current Scope vs. Non-Scope

- **Implemented Core & Subsystems**:
  - Cross-distro interfaces & multiplexer (`internal/backend`: `MultiProvider`, `MultiRepoManager`), XDG TOML config (`internal/config`), distro-keyed atomic GOB cache (`internal/cache`, schema v5), JSONL/text audit history + SHA-256 backups + `/proc/<pid>` crash recovery (`internal/history`), sharded `fzf/src/algo` search with primary-repo tiering and inline DSL (`internal/search`), dual non-interactive/PTY execution engine with `sudo`/`doas` and Omarchy bypass wrapper support (`internal/runner`), cyber-terminal network telemetry state machine & TCP probe (`internal/netstatus`, `internal/backend/network.go`), Bubble Tea v2 4-tab TUI (`internal/app`, `internal/ui`), and full headless CLI + daemonless `__complete` / `fzf-tab` completion generator (`internal/cli`, `completions/`).
  - **Arch/Pacman & AUR**: `internal/backend/arch` (`pacman.conf` section reorderer, running-kernel & `HoldPkg` protection, stale `download-*` directory pre-cleanup before `pacman -Scc`, `00-omarchy-update-guard.hook` detection) and `internal/backend/aur` (`paru`/`yay` + `packages-meta-ext-v1.json.gz` ETag cache + AUR RPC v5).
  - **Universal Layers**: `internal/backend/flatpak` (user & system scopes, `--prio=` reordering) and `internal/backend/snap` (`--classic`, disabled-revision pruning).
  - **Additional Distros**: `internal/backend/apt` (Debian/Ubuntu/Mint + `99-rig.pref`), `internal/backend/dnf` (Fedora/RHEL DNF4 & DNF5 `repos.override.d`), `internal/backend/zypper` (openSUSE XML + `mr -p`), and `internal/backend/apk` (Alpine + `/etc/apk/repositories`).
- **Explicit Non-Scope**:
  - Do **not** add Void (`xbps`), other non-systemd distros beyond Alpine, or atomic OS layers (`rpm-ostree`, `nix`).

---

## 2. Project Identity & Naming

- App & Binary Name: **`rig`** (`Name` and `RepoName` defined in `internal/appmeta/meta.go`).
- Go Module Path: **`github.com/white-wolf-err/rig`** (`go.mod`, Go `1.27.4`).
- GitHub Remote: **`https://github.com/white-wolf-err/rig.git`**.
- Entrypoint & Build: `cmd/rig/` compiles statically (`CGO_ENABLED=0`) to `./bin/rig` (`Makefile`, `scripts/build.sh`, `.github/workflows/release.yml`).
- XDG & Runtime Identifiers: `$XDG_CONFIG_HOME/rig/config.toml`, `$XDG_CACHE_HOME/rig/catalog-<distro>.gob`, `$XDG_STATE_HOME/rig/`, `$XDG_RUNTIME_DIR/rig.lock`, `99-rig.pref`, `99-rig.repo`, `RIG_*` env vars, and `completions/` (`_rig`, `rig.bash`, `rig.fish`, `rig.nu`).

---

## 3. Repository Layout & Strict Boundaries

```text
cmd/rig/              CLI dispatch, root/flock checks, signal traps, Bubble Tea boot
completions/          Checked-in shell completion scripts (_rig, rig.bash, rig.fish, rig.nu)
docs/                 user-guide.md, architecture.md, backends.md, handoff.md
packaging/            nfpm.yaml (builds .deb, .rpm, .apk, and Arch .pkg.tar.zst packages)
scripts/              build.sh, test-podman.sh, test-distrobox.sh
internal/
  appmeta/            Single source of truth for app name, repo metadata, and ldflags vars
  config/             XDG TOML config loader/writer ([general], [priorities], [network])
  cache/              Versioned atomic GOB catalog store ($XDG_CACHE_HOME/rig/catalog-<distro>.gob)
  history/            JSONL history.log, text operations.log, active_run.json, SHA-256 backups
  search/             Sharded parallel fzf FuzzyMatchV2 with pooled Slabs, gen-ID cancel, inline DSL
  netstatus/          Pure cyber-terminal network HUD state machine & tick timers
  cli/                Headless CLI parser (parse.go), subcommand runner (run.go), source flags
                      (sources.go), catalog sync/reconcile (catalog.go), resolution (resolve.go),
                      exec/format/fzf/complete/completion_scripts
  backend/
    types.go          PkgKey, Package, RepoInfo, TxAction, CommandSpec, CacheCleanMode, interfaces
    detect.go         /etc/os-release + binary probing + Omarchy update hook detection
    lock.go           Sentinel PID checks + Linux kernel /proc/locks advisory lock checks
    network.go        ResolveProbeTargetFromPaths + non-blocking TCPProber
    helpers.go        Shared LC_ALL=C/LANG=C command runner, unit parsers, atomic config writer
    registry.go       MultiProvider cross-backend orchestrator & 2-stage sync
    repo_manager.go   MultiRepoManager repository priority, diff preview, apply, and rollback
    arch/             Arch/Pacman backend + pacman.conf reorderer + kernel protection
    aur/              AUR helper backend (yay/paru) + ETag gzip meta + RPC v5
    flatpak/          Flatpak remotes/apps/updates + remote priority manager
    apt/              Debian/Ubuntu APT/dpkg backend + 99-rig.pref pin manager
    dnf/              Fedora/RHEL DNF4/DNF5/RPM backend + repo/override priority manager
    zypper/           openSUSE Zypper XML/RPM backend + mr priority manager
    snap/             Ubuntu Snapd backend
    apk/              Alpine APK backend + /etc/apk/repositories reorderer
  runner/             Non-interactive PTY executor + cvt InteractiveSession + SUDO_ASKPASS/doas/Omarchy wrap
  ui/
    theme/            ANSI 0–15 terminal-adaptive styles + dark/light + Nerd/Unicode/ASCII icons
    components/       Reusable widgets (widgets.go, netstatus.go cyber-terminal header composer)
    views/            4 core tabs (install.go, remove.go, updates.go, repos.go, columns.go)
    modals/           confirm, progress, interactive PTY, summary, overlays (settings/cleanup/help/history/backups/diff)
  app/                Root Bubble Tea v2 model (model.go, keymap.go), Update router (update.go),
                      key handling (update_keys.go), catalog sync (update_sync.go), tx lifecycle
                      (update_tx.go), layouts (view.go, layout_variants.go), OSC 4 + cache (netstatus.go)
```

### Non-Negotiable Engineering Invariants

1. **Zero UI-to-Shell Coupling**: `internal/app` and `internal/ui/*` must NEVER call `exec.Command` directly or shell out to tools like `fzf`, `gum`, or `bat`. All OS interactions go through `internal/backend` and `internal/runner`.
2. **Locale-Safe Parsing**: Every external command invoked by backends or runners MUST set `LC_ALL=C` and `LANG=C` in its environment so localized strings never break parsers.
3. **Never Auto-Install Dependencies or External Repos**: Backends may use fast optional helpers when present (`expac`, `checkupdates`, `paccache`), but MUST work with baseline system binaries (`pacman`, `pacman-conf`) and NEVER install missing packages or third-party repositories (CachyOS, Chaotic-AUR, Flathub, COPR, etc.) unasked.
4. **Canonical `PkgKey` Identity**: Every package is keyed by `(Backend, Repo, Scope, Name)`. Never collapse overlapping repos (e.g. `omarchy/firefox` vs `extra/firefox` or Flatpak `user` vs `system`). Ignore `pacman -Sl` `[installed: ...]` cross-repo annotations; always derive installed/update state from `pacman -Q` + `checkupdates`/`pacman -Qu`.
5. **No Partial Upgrades**: Never construct `pacman -Sy <pkg>`. Individual installs use `pacman -S --needed <repo/pkg>`; updates use full `pacman -Syu`.
6. **Non-Destructive Config Edits**: Preserve `[options]`, comments, whitespace, `Server`, `Include`, and `SigLevel` blocks verbatim. Always write an atomic SHA-256 backup manifest before editing, validate candidates via native tooling (`pacman-conf --config <tmp> --repo-list`, etc.), and install atomically.
7. **Omarchy Update Guard Default-Safe Behavior**: Never bypass `00-omarchy-update-guard.hook` silently. Full Arch upgrades on Omarchy hosts must stop and advise `omarchy update` unless explicitly bypassed (`[b]` in TUI Confirm or `--bypass-omarchy-hook` in CLI, routing `OMARCHY_ALLOW_DIRECT_PACMAN=1` past `sudo`).
8. **Bubble Tea v2 APIs & True Terminal Color Inheritance**:
   - `Model.View() tea.View` returns `tea.NewView(content)` with `v.AltScreen = true`.
   - Use `tea.RequestBackgroundColor`, `tea.BackgroundColorMsg`, and `OSC 4` queries with ANSI 0–15 + `NoColor{}` fallback—never hardcode custom hex palettes that clash with the user's terminal theme.
   - Use `tea.ExecProcess` / `cvt` cleanly for interactive PTY transactions.
9. **O(1) Header-Tick Body Cache**: High-frequency animation frames in the header network HUD (`FrameInterval = 66ms`) must never trigger redundant full-table re-renders. Keep `bodyRenderKey` accurate whenever UI body state changes, and stop animation timers via `isNetAnimated`/`stopNetwork` when disabled or static.
10. **Completion & CLI Fast Path Parity**: Any update to completion logic in `internal/cli/completion_scripts.go` MUST regenerate/sync checked-in files under `completions/` (`TestCompletionScriptsMatchFilesAndHelpFilters`, `TestInstallerFlagFzfTabCompletionAndScriptsParity`). `rig __complete` must only hit local caches/indexes and never block on remote network fetches; `tryFastInfo` keeps `fzf-tab` previews responsive.

---

## 4. Adding or Extending a Backend

1. Implement `backend.PackageProvider` in `internal/backend/<name>/`:
   - `ID()`, `DisplayName()`, `Available(ctx)`
   - `ListAvailable(ctx)` (and optionally `CatalogFastProvider` `ListAvailableFast(ctx)`), `ListInstalled(ctx)`, `ListUpdates(ctx)`
   - `Inspect(ctx, pkgKey)`
   - `DryRun(ctx, actions, explicitPrefix)` (non-mutating predictions, sizes, warnings/blockers)
   - `BuildTx(actions, interactive, explicitPrefix)`, `BuildSystemUpgrade(interactive)`
   - `BuildCleanupOrphans`, `BuildCleanupCache` / `DeepCacheCleaner.BuildCleanupCacheMode` (`CacheCleanSmart` vs `CacheCleanFull`), `ProtectedPackages`
2. Implement `backend.RepoManager` if the backend supports non-destructive native repo priority editing (e.g., `pacman.conf`, APT `99-rig.pref`, DNF `priority=`, Zypper `mr -p`, Flatpak `--prio=`, APK `/etc/apk/repositories`), plus `ReinstallProvider` if supported.
3. Register the provider in `cmd/rig/main.go` (`buildProviders`) and capability probing in `internal/backend/detect.go`, plus mirror probing if applicable in `internal/backend/network.go`.
4. Add parser unit tests using real captured CLI fixtures, CLI resolution/completion coverage in `internal/cli/`, and container integration tests in `scripts/test-podman.sh`.

---

## 5. Build & Verification Commands

```bash
# Format check, vet, and race tests
make check

# Build static binary (CGO_ENABLED=0) and inspect linkage
./scripts/build.sh
ldd ./bin/rig

# Cross-check OS builds (CI runs go vet on linux & darwin)
GOOS=darwin go vet ./...

# Run isolated rootless Podman multi-distro integration tests (Arch/AUR, Alpine, Debian, Fedora, openSUSE)
./scripts/test-podman.sh

# Run isolated non-root Distrobox E2E tests (Alpine, Debian)
./scripts/test-distrobox.sh

# Safe host read-only verification (never modifies host state)
./bin/rig --backends
./bin/rig --dry-run
RIG_ALLOW_LIVE_HOST_READONLY=1 go test -count=1 -tags integration -v ./internal/backend/aur ./internal/backend/flatpak
```

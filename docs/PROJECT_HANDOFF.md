# Project Handoff & Context Brief (`rig`)

> **Purpose**: Self-contained onboarding brief for any engineer or AI agent starting cold without prior conversation history. It explains **what this project is**, **why it exists**, **how it is built and tested**, **what has been completed through Thread Runs 1–41**, and **what remains uncommitted, in-progress, or intentionally held off**.
>
> Companion maintainer docs already in the repository:
> - `AGENTS.md` — architecture boundaries, non-negotiable invariants, rename checklist
> - `README.md` — user-facing commands, keybindings, XDG paths, Podman testing snippets
> - `docs/architecture.md` & `docs/backends.md` — layer boundaries & backend capability matrix

---

## 1. What This Project Is All About

### Origin & Goal
This repository started as four standalone Bash + `fzf` + `gum` + `bat` scripts (`pacman.sh`, `aur.sh`, `flatpak.sh`, `pkg-remove.sh`, still kept untouched at the repo root as untracked reference files) used on an **Omarchy** (Arch-based) workstation.

The user decided to replace those scripts with a **single, unified, cross-distro, production-grade personal package manager** compiled into a **single static Go binary** (`CGO_ENABLED=0`) using the **Charm v2** stack (`bubbletea/v2`, `lipgloss/v2`, `bubbles/v2`, `cvt`), with:
- **Both a Vim-first 4-tab TUI** (launched with zero subcommands) **and a full headless CLI** (subcommands like `install`, `remove`, `update`, `search`, `info`, `list`, `orphans`, `clean-cache`, `reinstall`, `reinstall-all`, `repos`, `pick`, `completion`).
- **Cross-distro support** out of the box across Arch-based (`pacman` + AUR), Debian/Ubuntu/Mint (`apt`), Fedora/RHEL (`dnf`/`dnf5`), openSUSE (`zypper`), Alpine (`apk`), plus universal layers (`flatpak` user/system, `snap`).
- **Terminal-native adaptation**: ANSI 0–15 + `NoColor{}` palette and automatic light/dark adaptation (`tea.RequestBackgroundColor`) so it inherits the user's terminal theme cleanly, plus 4 switchable layouts (`modern`, `minimal`, `workbench`, `compact`).
- **Long-term resilience & personal OS provisioning**: A self-contained static binary published via GitHub Releases (`github.com/white-wolf-err/rig`) so the user's personal setup script (`~/Forge/deploy.py` — **explicitly do not touch or inspect/edit**) can download and deploy it cleanly on fresh OS installs.

### Working Placeholder Naming (`rig`)
- **`rig` is a temporary placeholder name** until the user chooses a final name.
- All XDG paths (`$XDG_CONFIG_HOME/rig`, `$XDG_CACHE_HOME/rig`, `$XDG_STATE_HOME/rig`), lockfiles, CLI headers, and repo metadata derive from `internal/appmeta/meta.go` (`Name`, `RepoOwner`, `RepoName`). Follow the 5-step rename checklist in `AGENTS.md` when renaming.

### Supported Scope vs. Explicit Non-Scope
- **Supported**:
  - Primary OS backends: `arch` (`pacman`, `pacman-conf`, optional `expac` & `checkupdates`), `apt` (`apt-get`, `apt-cache`, `dpkg-query`, `apt-mark`), `dnf` (`dnf5`/`dnf` + `rpm`), `zypper` (`zypper --xmlout` + `rpm`), `apk` (`apk-tools`).
  - Secondary / universal backends: `aur` (`yay`/`paru` + ETag-cached `packages-meta-ext-v1.json.gz` + AUR RPC v5; works read-only/browse-only on Arch even when no AUR helper is installed), `flatpak` (`--user` & `--system`), `snap`.
- **Explicit Non-Scope (Do NOT Add)**:
  - Void (`xbps`), other non-systemd distros beyond Alpine, or atomic/image layers (`rpm-ostree`, `nix`).

---

## 2. User Design Philosophy & Non-Negotiable Rules

These rules came directly from user decisions across the project thread and must be preserved:

1. **Zero UI-to-Shell Coupling**: `internal/app` and `internal/ui/*` must NEVER shell out (`exec.Command`) or depend on external CLI wrappers like `fzf`/`gum`/`bat` for the TUI. All OS commands go through `internal/backend` and `internal/runner`. *(Note: the headless CLI `pick` / `-i` / shell completion layer under `internal/cli/fzf.go` intentionally integrates `fzf` when available, with a built-in TTY fallback.)*
2. **Never Auto-Install Dependencies or Third-Party Repos**:
   - Never run `pacman -S` / `apt install` to install missing helpers, and never auto-configure CachyOS, Chaotic-AUR, Flathub, COPR, PPA, or Packman repos unasked.
   - Only detect and use repositories/tools already configured on the host (`internal/backend/detect.go`).
   - Wait gracefully / report clear capability errors if a requested backend isn't present (e.g., `--aur` rejects non-Arch distros; missing `yay`/`paru` on Arch falls back to browse/inspect/remove-only AUR mode).
3. **Non-Interactive Default, Optional Interactive PTY**:
   - Both TUI transactions and headless CLI commands run **non-interactively by default** (`--noconfirm` / `-y` / `--no-interactive`) inside a clean streamed progress view (TUI) or stdout (CLI).
   - Passing `-i` / `--interactive` (or pressing `r` on a failed TUI transaction) switches to **true interactive mode**—without `--noconfirm`—running inside an embedded `charm.land/cvt` virtual PTY (`ModalInteractivePTY`) in the TUI or direct stdin/stdout/stderr in the CLI, and prompting to choose sources when multiple backends match.
4. **Sudo Elevation Without Weakening `sudoers`**:
   - **Do NOT automate adding `NOPASSWD` rules to `/etc/sudoers` (`visudo`)**; the user discussed this and we explicitly keep credential elevation scoped to runtime execution.
   - Because `sudo` defaults to per-TTY tickets on Arch/Omarchy and `RunNonInteractiveTracked` executes inside a fresh `/dev/pts/N`, `runner.NeedsSudoPrompt` probes `sudo -n true` inside a detached session (`Setsid: true`), prompts once per session (`ModalSudoPrompt` in TUI or `readTerminalPassword` in CLI), and passes a temporary `0700` `SUDO_ASKPASS` script reading strictly from `$RIG_SUDO_PASS` (`sudo -A` / `yay --sudoflags -A` / `paru --sudoflags -A`).
5. **Canonical Package Identity & No Partial Upgrades**:
   - Every package is uniquely keyed by `PkgKey = (Backend, Repo, Scope, Name)`. Overlapping repos (`omarchy/firefox` vs `extra/firefox`, or Flatpak `user` vs `system`) are never collapsed by name alone.
   - Installed/upgrade state never trusts `pacman -Sl` `[installed: ...]` cross-repo annotations; it is reconciled from `pacman -Q` + `checkupdates` (treating exit `2` as 0 updates).
   - Never construct `pacman -Sy <pkg>`; installs use `pacman -S --needed <repo/pkg>`, upgrades use full `pacman -Syu`.
6. **Non-Destructive Repo Priority Management**:
   - Repo reorders preserve comments, whitespace, `[options]`, `Server`, `Include`, `SigLevel`, etc., validate via native tools (`pacman-conf`, etc.), display a unified diff (`ModalRepoDiff`), and snapshot timestamped backups (`$XDG_STATE_HOME/rig/backups/`) for one-key rollback (`b` / `rig repos rollback <id>`).
   - Supported priority mechanisms: Arch `/etc/pacman.conf` section order, Flatpak `--prio=N`, APT `/etc/apt/preferences.d/99-rig.pref` `Pin-Priority`, DNF `priority=N` (`/etc/yum.repos.d/*.repo` or DNF5 `/etc/dnf/repos.override.d/99-rig.repo`), Zypper `mr -p <N>`, APK `/etc/apk/repositories` line order.
7. **Locale-Safe Parsing**: All external commands executed by backends and runners set `LC_ALL=C` and `LANG=C`.
8. **Vim-First TUI UX Rules**:
   - `Esc` exits active modes, overlays, or search filters—**`Esc` NEVER quits the application**. Use `q` (or `Ctrl-c`) to quit.
   - `Ctrl+C` interrupts active child transactions cleanly (process-group signaling in `internal/runner`).
   - `Tab` / `Shift-Tab` (plus `1`–`4`, `H`/`L`, `gt`/`gT`) switch main tabs (`1 Install`, `2 Remove`, `3 Updates`, `4 Repos`); cursor positions are per-tab and reset appropriately.
   - `Space` toggles multi-select queue; `x`/`u` clears queue; `h`/`l` cycle filter chips; `/` or `i` enters incremental fuzzy search (beam cursor; `Esc`/`Enter` locks results so `Space`/`j`/`k` can act on results; second `Esc` clears).
   - Trailing `S` status column (`●` installed, `↑` update, `!` protected, `~` queued) sits as the **last column** on Install/Remove tables; `Package Info` always includes a word-wrapped `Description:` row.

---

## 3. How the Codebase Is Structured & Works

### Key Packages
- `cmd/rig/main.go` — Flag/subcommand parsing (`cli.ParseArgs`), root guard (`--allow-root` for containers), single-instance `flock` (`$XDG_RUNTIME_DIR/rig.lock`), distro/tool detection, signal handlers (`SIGHUP`/`SIGTERM`/`SIGQUIT`), crash-reconciliation startup, and either headless CLI dispatch or Bubble Tea v2 TUI boot.
- `internal/appmeta/meta.go` — Centralized `Name`, `RepoOwner`, `RepoName`, `Version`, `Commit`, `BuildDate`.
- `internal/config/config.go` — XDG TOML config (`$XDG_CONFIG_HOME/rig/config.toml`): `execution_mode`, `remove_flags` (`-Rs`/`-Rns`/`-R`), `aur_helper` (`auto`/`paru`/`yay`/`off`), `icon_mode`, `theme_mode`, `ui_variant`, `cache_ttl_seconds`, `protected_packages`, `preferred_repo`, `explicit_repo_prefix`.
- `internal/cache/store.go` — Versioned atomic GOB store keyed per distro (`$XDG_CACHE_HOME/rig/catalog-<distro>.gob`) so host and Distrobox containers sharing `$HOME` never overwrite each other's catalogs.
- `internal/history/` (`store.go`, `tracker.go`, `process_unix.go`) — Append-only JSONL (`history.log`) + human-readable (`operations.log`), `active_run.json` pre-exec marker + startup `/proc/<pid>` stale-run crash reconciliation, and config backup snapshots.
- `internal/search/` (`matcher.go`, `query.go`) — Sharded parallel `fzf/src/algo` `FuzzyMatchV2` with pooled `algo.Slab`s, gen-ID cancellation, primary-repo / `PreferredRepo` tiering, and structured inline query DSL (`repo:`, `backend:`, `size: 350MB - 550MB`, `@installed`, `@updates`, `@orphan`, `@explicit`, `@foreign`).
- `internal/backend/` — Domain types (`types.go`), `/etc/os-release` + binary probes (`detect.go`), lock detection (`lock.go`: sentinel PID checks for `db.lck` AND kernel `/proc/locks` `CheckAdvisoryLockFile` for APT lockfiles), `MultiProvider` / `MultiRepoManager` multiplexing (`registry.go`), plus subpackages `arch/`, `aur/`, `flatpak/`, `apt/`, `dnf/`, `zypper/`, `snap/`, `apk/`.
- `internal/runner/` — Streamed PTY non-interactive execution (`runner.go`, `pty_linux.go`), embedded `charm.land/cvt` PTY (`interactive.go`), real `(cur/total)` + byte/phase progress parser (`progress.go`), and `SUDO_ASKPASS` auth helper.
- `internal/cli/` — Headless CLI parser (`parse.go`), ANSI-16 styled help & `--backends` (`format.go`), smart multi-source resolver (`resolve.go`), runner/summary/sudo prompt (`exec.go`), subcommand handlers (`run.go`), dynamic `__complete` endpoint (`complete.go`), multi-shell completion templates (`completion_scripts.go`), and `fzf` multi-package picker (`fzf.go`).
- `completions/` — Pre-generated shell completion scripts for Zsh (`_rig`), Bash (`rig.bash`), Fish (`rig.fish`), and Nushell (`rig.nu`).
- `internal/ui/` & `internal/app/` — `theme/`, `components/widgets.go`, `views/` (`install.go`, `remove.go`, `updates.go`, `repos.go`), `modals/` (`confirm.go`, `progress.go`, `summary.go`, `interactive.go`, `overlays.go`), and root `Model` (`model.go`, `update.go`, `view.go`, `layout_variants.go`).

### Startup & Transaction Dataflow
1. **2-Stage Lazy Catalog Sync**: On TUI start, cached `catalog-<distro>.gob` renders immediately if present. Stage 1 fetches native primary catalog fast (`SyncAllFast` / `ListPrimaryCatalog`), rendering packages in ~0.7–1.8s; Stage 2 asynchronously hydrates AUR metadata, Flatpak remotes/apps, and pending updates, while explicitly clearing `Installed`/`Upgradable` flags for packages no longer installed and pruning stale queue entries.
2. **Pre-flight & Confirmation**: Pressing `Enter` runs `CheckLock`, `DryRun`, protected-package checks, and estimates `Install size`, `Remove size`, and `Net disk space change` in `ConfirmModal` (labeling partial metadata honestly as `"incomplete estimate"`).
3. **Execution & Audit**: `RunTracker` logs `tx_start` + writes `active_run.json`, runs commands sequentially (`Remove -> SystemUpgrade -> Upgrade -> Install -> Cleanup/Reinstall`), streams live output/counts, shows `TxSummary` (outcome, exit code, elapsed duration, `+installed`/`~upgraded`/`-removed`/`!failed` counts, download & size deltas), invalidates cache, and triggers a fresh sync.

---

## 4. How We Build, Test & Develop in This Workspace

### Build Directory Convention
- Standard builds (`./scripts/build.sh`, `Makefile`, `scripts/test-podman.sh`, `scripts/test-distrobox.sh`, `README.md`, `AGENTS.md`) output to **`./bin/rig`** (with `BIN_DIR=build make build` or `go build -o ./build/rig ./cmd/rig` available when placing an ad-hoc build in `./build/rig`). Both `/bin/` and `/build/` are gitignored.

### Verification Commands (Safe & Repeatable)
```bash
# 1. Vet (Linux & macOS compilation parity) + full race-enabled Go test suite
go vet ./...
GOOS=darwin go vet ./...
go test -count=1 -race ./...

# 2. Static binary build & linkage verification (must say "not a dynamic executable" or static)
./scripts/build.sh
ldd ./bin/rig

# 3. Rootless Podman 5-distro live integration + PTY TUI smoke tests
#    (Arch/AUR, Alpine, Debian, Fedora DNF5, openSUSE Tumbleweed — never mutates host)
./scripts/test-podman.sh

# 4. Non-root Distrobox E2E TUI tests (Alpine & Debian, isolated XDG_* paths)
./scripts/test-distrobox.sh

# 5. Read-only live host AUR + Flatpak verification (never modifies host)
RIG_ALLOW_LIVE_HOST_READONLY=1 go test -count=1 -tags integration -v ./internal/backend/aur ./internal/backend/flatpak
```

### Coverage & Known Testing Boundaries
- **Live container verified**: Arch (`pacman` + AUR), Alpine (`apk`), Debian (`apt`), Ubuntu 24.04 (`apt`), Fedora (`dnf5`), openSUSE Tumbleweed (`zypper`), plus live read-only Omarchy host (`pacman` + `aur` + `flatpak`).
- **`snap` caveat**: Unit-tested with real CLI fixtures (`internal/backend/snap/snap_test.go`), NOT live-tested in standard OCI/Distrobox containers because `snapd` requires systemd PID 1 + AppArmor/daemon socket (confirmed in Runs 40–41 when user tested Ubuntu Distrobox).

---

## 5. Current State & Stabilization Baseline

### Completed Milestones
- **Core TUI + Phase 1 (`pacman`) & Releases (`v0.1.0` -> `v0.2.0`)**: 4 tabs, 4 layout variants, ANSI-16 theme, Vim keybinds, GitHub Actions CI + Release (`white-wolf-err/rig`).
- **Phase 2 Multi-Distro Backends**: `aur`, `flatpak`, `apt`, `dnf` (DNF4 & DNF5 `repos.override.d`), `zypper`, `apk`, `snap` + distro-isolated GOB cache + audit history modal (`o`).
- **Auth, UX & CLI Expansion**: Detached `SUDO_ASKPASS` elevation, `doas` PTY fallback, Omarchy update guard (`00-omarchy-update-guard.hook` + `--bypass-omarchy-hook`), lazy 2-stage loading, `Description:` row, trailing `S` status column, cross-distro `ReinstallProvider` + Cleanup modal (`orphans`, `clean-cache`, `reinstall-all`), headless CLI + styled `--help` + `--backends`, inline search query DSL (`internal/search/query.go`), `fzf` CLI picker (`pick` / `--fzf`), dynamic `__complete` + `zsh`/`bash`/`fish`/`nushell` completions, `Ctrl+C` child interruption, interactive `r` retry without `--noconfirm`, unified `TxSummary`, and per-tab cursor tracking.
- **Cross-Distro Hardening**: `/proc/locks` advisory lock detection (`apt`), Install/Remove/Net disk size breakdown, narrow-terminal modal/layout clamping, and full placeholder rename (`pkgmgr` -> `rig`, with `cmd/rig/` and `completions/*`).

### Git Snapshot
- `origin/main` is at `fd0fc9c` (`v0.2.0`, `"fix(runner,backend,app,ui): harden non-root sudo/doas/yay auth, advisory locks, and live reload"`), with the `pkgmgr -> rig` rename and stabilization fixes layered cleanly in the working tree.
- Note: Git remote `origin` URL still points to `white-wolf-err/pkgmgr.git`; update the GitHub repo name / local remote URL when finalizing the `rig` (or final chosen name) repository identity.

---

## 6. Deferred / Held-Off Discussions & Open Items

1. **Manual Interactive Distro Testing In Progress**: User was walking through manual interactive Distrobox testing distro-by-distro (`debian` -> `fedora` -> `ubuntu`, with `arch`/`alpine` remaining or partial). Expect further UX feedback from real interactive runs across distros.
2. **Package Version Downgrading (Held Off)**:
   - User asked to hold off during Run 24 for a dedicated discussion.
   - Feasibility findings already discussed in side chat:
     - **High reliability**: `snap revert`, `flatpak remote-info --log` + `flatpak update --commit=<hash>` + `flatpak mask`.
     - **Medium (repo/cache dependent)**: `dnf downgrade`, `zypper in --oldpackage`, `apt-get install pkg=ver --allow-downgrades` + `apt-mark hold`.
     - **Low / high-risk**: Rolling Arch `pacman -U` (safe only from `/var/cache/pacman/pkg/` for leaf apps; dangerous for core libs/`HoldPkg`/kernels/Omarchy overrides, and ALA doesn't cover `[omarchy]`/`[cachyos-*]`/`AUR`). Old AUR rebuilds are unreliable.
3. **Deep Residual Cleaning Beyond `-Rns` (Explored)**:
   - User expressed interest in cleaning leftover `$HOME` configs/data beyond `-Rns`.
   - Flatpak (`--delete-data`) and Snap (`--purge`) already have native APIs wired in `rig`; Debian tracks `/etc` leftovers via `dpkg` `rc` state. Native `$HOME` cleanup has **no OS API** and would require an interactive, opt-in pre-removal metadata (`.desktop`/binaries) + XDG scan checklist with multi-owner guards (never automatic in headless mode).
4. **One More Forgotten Difficult Feature**: User noted there was another hard/potentially unreliable feature alongside package downgrading they hadn't recalled yet (already ruled out: history rollback, Snapper/Btrfs snapshots, version pinning/holding, version picker, `pacdiff`/AUR `checkrebuild`, `-Syuu` vendor switch, channel switching, file integrity repair, kernel switching, deep home cleanup, cross-distro package list sync, keyring repair, mirror ranking).
5. **Commit/Push & Final Rename**: Verify full `go test -race ./...` and container E2E checks, commit/push the `rig` migration + stabilization fixes to `origin/main`, tag a fresh GitHub Release, and eventually rename from placeholder `rig` once the final project name is chosen.

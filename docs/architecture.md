# Architecture

`rig` (`github.com/white-wolf-err/rig`) follows a strict layered architecture with hard separation between operating-system / package-manager execution (`internal/backend`, `internal/runner`, `internal/cli`) and the Bubble Tea v2 terminal UI (`internal/app`, `internal/ui`).

---

## High-Level Data & Control Flow

```mermaid
flowchart TD
    Entry["cmd/rig (parse, flock, signal trap, ReconcileStaleRuns)"]
    Detect["backend.DetectSystem (/etc/os-release + binary probe)"]
    Multi["backend.MultiProvider + MultiRepoManager"]
    Cache["internal/cache (catalog-distro.gob, schema v5)"]
    Search["internal/search (sharded fzf FuzzyMatchV2 + DSL)"]
    NetProbe["backend/network.go (ResolveProbeTargetFromPaths + TCPProber)"]
    NetSM["internal/netstatus (66ms HUD state machine)"]
    CLI["internal/cli (parse, resolve, fzf, tryFastInfo, __complete)"]
    TUI["internal/app + internal/ui (Bubble Tea v2, 4 views, 4 layouts)"]
    Runner["internal/runner (RunNonInteractive + cvt PTY + SUDO_ASKPASS)"]
    History["internal/history (history.log, operations.log, active_run.json, backups)"]

    Entry --> Detect --> Multi
    Entry -->|no subcommand| TUI
    Entry -->|subcommand / __complete| CLI
    Multi --> Cache
    Multi --> Runner
    CLI --> Multi
    CLI --> Search
    CLI --> Runner
    TUI --> Multi
    TUI --> Search
    TUI --> Cache
    TUI --> NetProbe --> NetSM --> TUI
    Runner --> History
```

---

## Package Boundaries

- **`cmd/rig/`** — Parses CLI flags via `cli.ParseArgs`, handles early exit paths (`--help`, `--version`, `completion`, `__complete`, `--backends`), enforces the non-root safety guard unless `--allow-root` is set, acquires the `$XDG_RUNTIME_DIR/rig.lock` single-instance `flock` for TUI and mutating CLI runs, reconciles stale `active_run.json` crash markers, wires detected backends into `MultiProvider`/`MultiRepoManager`, and boots either `cli.Run` or the Bubble Tea v2 program under `SIGHUP`/`SIGTERM`/`SIGQUIT`/`SIGINT` handling.
- **`internal/appmeta/`** — Single source of truth for identity & build metadata (`Name = "rig"`, `Tagline`, `RepoOwner`, `RepoName`, `DefaultMode`, and `-ldflags`-injected `Version`, `Commit`, `BuildDate`).
- **`internal/backend/`** — Domain model (`PkgKey`, `Package`, `UpdateItem`, `RepoInfo`, `TxAction`, `CommandSpec`, `CacheCleanMode`, `PackageProvider`, `CatalogFastProvider`, `RepoManager`, `ReinstallProvider`, `DeepCacheCleaner`), OS & capability discovery (`detect.go`), database lock inspection (`lock.go`), mirror resolution & TCP probing (`network.go`), locale-safe command & atomic file helpers (`helpers.go`), and cross-backend orchestration (`registry.go`, `repo_manager.go`).
- **`internal/backend/<name>/`** — Eight self-contained backends (`arch`, `aur`, `flatpak`, `apt`, `dnf`, `zypper`, `snap`, `apk`).
- **`internal/cache/`** — Versioned atomic GOB catalog store (`currentSchemaVersion = 5`) keyed per distro ID (`catalog-<distro>.gob`) in `$XDG_CACHE_HOME/<app>/` so host and container/Distrobox environments sharing `$HOME` never clobber one another.
- **`internal/config/`** — XDG TOML loader/writer (`$XDG_CONFIG_HOME/<app>/config.toml`) covering `[general]`, `[priorities]`, and `[network]`, with validation and safe defaults.
- **`internal/history/`** — Append-only structured JSONL (`history.log`), plain-text log (`operations.log`), pre-execution crash marker (`active_run.json`) checked against `/proc/<pid>`, and SHA-256 checksummed config backups (`backups/<id>/manifest.json`).
- **`internal/search/`** — Sharded parallel `fzf/src/algo` `FuzzyMatchV2` engine (`matcher.go`) with pooled `algo.Slab`s, context cancellation, primary-repo / `PreferredRepo` tiering, and forgiving inline DSL parser (`query.go`).
- **`internal/netstatus/`** — Pure state machine (`machine.go`) driving the header network telemetry HUD (`WidgetWidth = 30`, `TextWidth = 28`, 66ms frame interval, 400ms degraded threshold, 2-failure offline threshold, marquee roll & glitch timers, pulse phase calculation).
- **`internal/runner/`** — Dual execution engine: non-interactive PTY line streaming (`RunNonInteractiveTracked`), optional interactive embedded `charm.land/cvt` PTY session (`InteractiveSession`), unified progress & count parser, runtime `SUDO_ASKPASS` / `doas` wrapper scripts, and `OMARCHY_ALLOW_DIRECT_PACMAN=1` bypass wrapper (`sudo-wrap.sh`).
- **`internal/cli/`** — Subcommand parser (`parse.go`), ANSI-16 / `CLICOLOR_FORCE=1` output formatter (`format.go`), source resolution (`sources.go`), catalog loading & state reconciliation (`catalog.go`), cross-backend target resolver (`resolve.go`), fast single-package `info` (`tryFastInfo`) & subcommands (`run.go`), headless runner & summary renderer (`exec.go`), interactive `fzf` picker (`fzf.go`), ultra-fast `__complete` engine (`complete.go`), and Zsh/Fish/Bash/Nushell completion script generator (`completion_scripts.go`).
- **`internal/ui/`** — Pure presentation layer: terminal-adaptive `theme/` (ANSI 0–15 + `NoColor{}` + `IconMode`), reusable `components/` (`widgets.go`, `netstatus.go`), four tab views (`views/`), overlays & transaction modals (`modals/`). Zero direct `exec.Command` calls exist in `internal/ui/*` or `internal/app/*`.
- **`internal/app/`** — Root Bubble Tea v2 model (`model.go`, `keymap.go`), Update router & split handlers (`update.go`, `update_keys.go`, `update_sync.go`, `update_tx.go`), layout compositor (`view.go`, `layout_variants.go`), and network HUD integration & palette/cache optimization (`netstatus.go`).

---

## Canonical Package Identity & State Reconciliation

Every catalog item is uniquely keyed by:

```text
PkgKey = (Backend, Repo, Scope, Name)
```

Overlapping repositories (e.g. `omarchy/firefox` vs. `extra/firefox`, or `flathub/org.mozilla.firefox` under `user` vs. `system` scope) remain distinct entries rather than being deduplicated by package name alone.

Because `pacman -Sl` annotates installed packages across repos sharing a name, the Arch backend ignores cross-repo `[installed]` hints from `pacman -Sl` and reconciles `Installed` / `Upgradable` truth strictly from local database queries (`pacman -Q` / `expac -Q`) and update checks (`checkupdates` / `pacman -Qu`).

---

## 2-Stage Lazy Sync & Sharded Search

1. **Snapshot Render**: On TUI launch, `$XDG_CACHE_HOME/rig/catalog-<distro>.gob` is decoded immediately if present.
2. **Stage 1 (`ListPrimaryCatalog`)**: Fetches the native primary OS backend quickly (unblocked by remote AUR/Flatpak metadata downloads) so initial interactive browsing renders fast.
3. **Stage 2 (Async Full Sync)**: Hydrates secondary backends (`aur`, `flatpak`, `snap`), `RepoInfo`, backups, and `ListUpdates` in parallel, reconciles state flags (explicitly clearing `Installed`/`Upgradable` on packages that were removed externally), prunes stale queued actions, writes the refreshed GOB snapshot atomically, and rebuilds the `search.Index`.
4. **Search Indexing**: `search.NewIndex` precomputes lowercase names, descriptions, and `util.Chars` once per sync. Live keystrokes fan out across CPU shards with pooled `algo.Slab`s while `ParseQuery` parses partial inline filters (`[aur]`, `repo:`, `backend:`, `source:`, `from:`, `is:`, `@status`, `size: 100MB - 500MB`) forgivingly mid-typing.

---

## Header Network Telemetry & UI Performance

The cyber-terminal network status widget is architected to add zero UI stalls and zero frame stutter:

1. **Probe Loop**: `backend.ResolveProbeTargetFromPaths` resolves a concrete `host:port` mirror endpoint using local repo configs (no DNS-blocking startup). `TCPProber` dials via non-blocking `net.Dialer` on an asynchronous interval (`5000ms` default), pushing results back to the Bubble Tea loop.
2. **HUD State Machine**: `internal/netstatus` advances visual phases (`Reel`, `Minimal`, `Telemetry`, `Static`), pulse intensity (`1600ms` healthy / `2400ms` offline), marquee rolls (`2000ms` cadence), and glitch bursts cleanly per tick (`66ms`). Idle tick loops automatically stop (`stopNetwork`, `isNetAnimated`) when disabled or set to `static`.
3. **Terminal Palette Resolution**: Instead of hardcoding hex themes, `internal/app/netstatus.go` combines `tea.BackgroundColorMsg` with `OSC 4` queries (`parseOSC4Reply`) to blend header gradient shades directly against the user's active terminal colors, with clean fallback to ANSI 0–15 tokens when palette replies are unavailable.
4. **O(1) Body Cache (`bodyRenderKey`)**: High-frequency header ticks (15 FPS) invalidate only the top header row when package rows, scroll offsets, modals, dimensions, and inputs match `bodyRenderKey`, avoiding full table re-rendering on idle animation frames.

---

## Execution, Locking, & Crash Recovery

- **Lock Safety (`internal/backend/lock.go`)**: Distinguishes PID/sentinel lockfiles (`CheckLockFile`) from Linux kernel advisory locks read from `/proc/locks` (`CheckAdvisoryLockFile`, used for APT lockfiles) and validates PID liveness in `/proc/<pid>/comm` (`CheckPIDOrAdvisoryLockFile`) so idle/zero-byte files like inactive `/var/run/zypp.pid` never cause false blocks.
- **Privilege Elevation (`internal/runner/`)**: Keeps `/etc/sudoers` untouched. When a transaction needs root, `runner` probes non-interactive sudo readiness inside a detached session (`Setsid: true`), prompts once per session (`ModalSudoPrompt` / TTY password read), and injects a `0700` temporary `SUDO_ASKPASS` helper (and `PACMAN_AUTH` / `env OMARCHY_ALLOW_DIRECT_PACMAN=1` wrapper when Omarchy guard bypass is explicitly approved).
- **Multi-Backend Ordering**: `MultiProvider.BuildTx` sequences commands safely (`Remove -> SystemUpgrade -> Upgrade -> Install -> Cleanup/Reinstall`), propagating non-interactive flags (`--noconfirm`, `-y`, `--noninteractive`) or PTY prompt auto-confirmation where CLI tools require stdin prompts (such as `pacman -Scc`).
- **Crash Reconciliation (`internal/history/`)**: Every mutating operation writes `$XDG_STATE_HOME/rig/active_run.json` prior to spawning child processes and appends synced JSONL records (`history.log`) plus plain-text entries (`operations.log`) on completion or signal trap. Hard kills (`SIGKILL` / power loss) are detected via `/proc/<pid>` inspection inside `ReconcileStaleRuns()` on next startup.

---

## Headless CLI, `tryFastInfo`, and `fzf-tab` Completion

- **`tryFastInfo` (`internal/cli/run.go`)**: Invocations of `rig info <pkg>` (commonly executed repeatedly by `fzf` and `fzf-tab` preview windows) short-circuit full multi-backend catalog loading whenever possible, querying only the targeted backend/native provider and emitting styled ANSI metadata (honoring `CLICOLOR_FORCE=1`).
- **Vectorized Zsh `fzf-tab` (`internal/cli/complete.go` & `completions/_rig`)**: `rig __complete` reads cached/fast catalogs locally (never running slow remote syncs during Tab press). Under `RIG_COMPLETE_SHELL=fzf-tab`, Tab candidates stream as structured completion records parsed in Zsh with array slicing and `compadd -Q -U`, grouped into native/backend buckets with dynamic right-pane `rig info` previews.

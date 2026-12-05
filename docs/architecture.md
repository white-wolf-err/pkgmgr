# Architecture

`pkgmgr` follows a strict layered architecture with hard boundaries between OS/package-manager execution and the Bubble Tea v2 terminal UI.

## Package Boundaries

- `cmd/pkgmgr/` — CLI flag parsing (`--tab`, `--variant`, `--update`, `--interactive`, `--dry-run`, `--sync`, `--config`, `--allow-root`, `--version`), single-instance lockfile, signal handling (`SIGHUP`, `SIGTERM`, `SIGQUIT`), and multi-backend wiring.
- `internal/appmeta/` — Single source of truth for app name (`Name`), repository name, and `-ldflags` build metadata.
- `internal/backend/` — Core domain types (`PkgKey`, `Package`, `UpdateItem`, `RepoInfo`, `TxAction`, `CommandSpec`), `/etc/os-release` + binary detection (`detect.go`), `MultiProvider` / `MultiRepoManager` multiplexing (`registry.go`), and shared locale-safe command/atomic-write helpers (`helpers.go`).
- `internal/backend/<name>/` — Self-contained distro/source backends: `arch`, `aur`, `flatpak`, `apt`, `dnf`, `zypper`, `snap`, `apk`.
- `internal/cache/` — Atomic versioned GOB catalog cache (`schema v5`) keyed per distro (`catalog-<distro>.gob`) in `$XDG_CACHE_HOME/<app>/` so host and Distrobox containers sharing `$HOME` never overwrite each other.
- `internal/config/` — XDG TOML loader/writer with validation and normalization.
- `internal/history/` — Append-only JSONL audit log (`history.log`), human-readable log (`operations.log`), active-run crash marker (`active_run.json`), and timestamped config backup snapshots (`backups/`).
- `internal/search/` — Sharded parallel `fzf/src/algo` `FuzzyMatchV2` engine with pooled `algo.Slab`s, atomic generation-ID cancellation, and tiered repository sorting (native repos before secondary catalogs such as `aur`/`flatpak`/`snap`).
- `internal/runner/` — Non-interactive line-streaming executor (`run`), interactive embedded PTY executor via `cvt` (`InteractiveSession`), desktop notification helper, and cached `sudo`/`doas` credential validation.
- `internal/app/` & `internal/ui/` — Bubble Tea v2 model, Vim-first key router, async message handlers, theme/icons (`ANSI 0–15` + `NoColor{}`), widgets, 4 main views, 4 layout variants, and modals. Zero direct `exec.Command` calls exist in `internal/app` or `internal/ui/*`.

## Canonical Identity & State Reconciliation

Every package is uniquely addressed by:

```
PkgKey = (Backend, Repo, Scope, Name)
```

Overlapping repositories (e.g. `omarchy/chromium` and `extra/chromium`, or `flathub/org.mozilla.firefox` under `user` vs `system` scope) are preserved separately rather than deduplicated by name alone.

## Multi-Backend Multiplexing

`MultiProvider` queries enabled providers in parallel and merges available packages, installed packages, and pending updates cleanly. Transactions group actions by backend:

1. `DryRun` runs read-only inspection / dependency simulation (`pacman -Sp`, `apt-get -s`, `flatpak remote-info`, etc.) and aggregates net download and installed-size deltas.
2. `BuildTx` emits structured `CommandSpec` plans ordered safely (removals -> system upgrade -> package upgrades -> package installs).
3. `OpSystemUpgrade` triggers coordinated multi-backend upgrades (e.g., native distro packages + AUR + Flatpak).

## Audit Logging & Crash Recovery

Every session and transaction appends structured records to:

- `$XDG_STATE_HOME/<app>/history.log` (JSONL)
- `$XDG_STATE_HOME/<app>/operations.log` (plain text)

Before executing a transaction, `Tracker` writes `$XDG_STATE_HOME/<app>/active_run.json` containing the target PID, start time, command, and target packages. If `pkgmgr` receives `SIGHUP`, `SIGTERM`, `SIGQUIT`, or `SIGINT`, it records an explicit termination event; if the process suffers `SIGKILL` or power loss, the next startup calls `ReconcileStaleRuns()` to inspect `/proc/<pid>` and close out stale runs as `crashed`.

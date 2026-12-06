# `pkgmgr` — Fast Cross-Distro Terminal Package Manager

> **Working placeholder name**: The binary and module currently use **`pkgmgr`**; see [`AGENTS.md`](AGENTS.md#2-placeholder-naming--rename-guide) for the 5-step rename checklist once finalized.

`pkgmgr` is a single static Go binary built with [Bubble Tea v2](https://charm.land/bubbletea/v2) and [Lip Gloss v2](https://charm.land/lipgloss/v2), designed to provide a fast, terminal-adaptive, Vim-first interface across native Linux package managers, AUR helpers, Flatpak remotes, and Snap.

## Supported Ecosystems

- **Arch / Omarchy / CachyOS / EndeavourOS / Manjaro**: `pacman` + AUR (`yay` / `paru` + cached AUR metadata + AUR RPC v5 inspect) + `/etc/pacman.conf` repository priority reordering
- **Debian / Ubuntu / Mint**: `apt` + `dpkg-query` + `apt-mark` + `/etc/apt/preferences.d/99-pkgmgr.pref` `Pin-Priority` management
- **Fedora / RHEL**: `dnf` & `dnf5` + `rpm` + `/etc/yum.repos.d/*.repo` / DNF5 `/etc/dnf/repos.override.d/` priority overrides
- **openSUSE**: `zypper` XML search/updates + `rpm` + `zypper mr -p` priority reordering
- **Alpine Linux**: `apk` + `/etc/apk/repositories` ordering
- **Universal Layers**: `flatpak` (user & system remotes + remote priority) and `snap`

## Key Features

- **4 Focused Screens (`1`–`4` / `Tab`)**:
  - `1 Install` — Instant sharded parallel `fzf` fuzzy search across 145k+ packages, primary repo tiering, filter chips (`All`, `Installed`, `Updates`, `Not Installed`, per-repo, `aur`, `flathub`), live trailing `●` / `↑` status column, multi-select queue, and full `Package Info` card with always-visible `Description:`.
  - `2 Remove` — Scope filters (`All`, `Explicit`, `Deps`, `Foreign`, `Orphans`), configurable flags (`-Rs` / `-Rns` / `-R`), orphan cleanup, and `CONFIRM` safety lock for protected system/kernel packages.
  - `3 Updates` — Split pending updates view showing `Current -> New`, sizes, one-key `U` full multi-backend system update, and `a` select-all.
  - `4 Repos` — Reorder repository/remote priorities (`K`/`J`), inspect unified diffs (`Enter`), validate natively (`pacman-conf`, etc.), save automatic backups, and roll back in one keypress (`b`).
- **4 Switchable Layout Variations (`v`)**: `modern` (rounded panels + responsive side/stacked tiling), `minimal` (borderless hairline rules), `workbench` (3-column source/count cockpit), and `compact` (dense full-width list).
- **Dual Mode (Headless CLI + Interactive TUI)**: Run direct non-interactive CLI commands (`install`, `remove`, `update`, `search`, `info`, `list`, `orphans`, `clean-cache`, `reinstall`, `reinstall-all`, `repos`) or launch the interactive TUI with zero arguments. Pass `-i` / `--interactive` to choose interactively across multiple sources or run in an embedded PTY (`cvt`).
- **Smart Multi-Source Resolution**: Automatically searches all enabled sources on your distro and selects the highest-priority native repository (`PreferredRepo` / `#1` repo) ahead of secondary layers (`native > flatpak/aur > snap`), unless pinned with `--pacman`/`--aur`/`--flatpak`/`--snap` or chosen interactively with `-i`.
- **Dual Execution & Sudo Elevation**: Clean non-interactive progress streaming by default with automatic `sudo` / `doas` prompt fallback, plus optional interactive PTY execution.
- **Audit Logs & Crash Recovery (`o`)**: Append-only JSONL (`history.log`), readable text log (`operations.log`), signal tracking (`SIGTERM`/`SIGHUP`/`SIGQUIT`/`SIGINT`), stale PID reconciliation, and in-TUI history viewer with `All | Transactions | Issues` filters.

## Build & Run

```bash
# Build static binary (CGO_ENABLED=0) to ./bin/pkgmgr
./scripts/build.sh

# Prettified help & backend diagnostics
./bin/pkgmgr --help
./bin/pkgmgr --backends      # Print detected OS, active backends & XDG paths

# Headless CLI (non-interactive by default)
./bin/pkgmgr search firefox
./bin/pkgmgr info firefox
./bin/pkgmgr install firefox                  # Prefers native repo priority (or use -i to pick)
./bin/pkgmgr install -i firefox               # Interactive source selector + interactive execution
./bin/pkgmgr install --aur yay-bin            # Explicit AUR install (--pacman/--apt/--dnf/--zypper/--apk/--flatpak/--snap)
./bin/pkgmgr remove firefox
./bin/pkgmgr update --dry-run                 # Full cross-backend upgrade preview
./bin/pkgmgr list --orphans                   # Filter: --installed, --updates, --orphans, --explicit, --foreign
./bin/pkgmgr orphans                          # Remove unused orphan packages
./bin/pkgmgr clean-cache                      # Trim/clean package cache
./bin/pkgmgr reinstall bash pacman            # Reinstall specific native packages
./bin/pkgmgr reinstall-all --dry-run          # Reinstall all native (non-foreign) packages
./bin/pkgmgr repos                            # Inspect repo priority order, backups, or `repos rollback <id>`

# Interactive TUI (default with no subcommand)
./bin/pkgmgr
./bin/pkgmgr --dry-run
./bin/pkgmgr --source aur --search yay
./bin/pkgmgr --tab updates --variant workbench
./bin/pkgmgr --update        # Start on Updates ready to confirm
./bin/pkgmgr --sync          # Force catalog refresh on startup
./bin/pkgmgr --interactive   # Default to embedded interactive PTY execution
```

## Essential Shortcuts

| Key | Action |
|---|---|
| `j` / `k` / `↑` / `↓`, `gg` / `G`, `Ctrl-d` / `Ctrl-u` | Navigate lists & jump |
| `/` or `i` | Enter incremental fuzzy search (`Esc`/`Enter` locks, `Esc` again clears) |
| `h` / `l` / `←` / `→` | Cycle filter chips |
| `1`–`4`, `Tab` / `Shift-Tab` | Switch screens (`Install`, `Remove`, `Updates`, `Repos`) |
| `Space` / `x` / `a` / `U` | Toggle queue, clear queue, toggle all updates, queue full update |
| `J` / `K` | Scroll `Package Info` (or reorder repos on tab `4`) |
| `Enter` | Review dry-run transaction / preview repo diff |
| `v` / `p` / `s` | Cycle UI layout, toggle preview pane, open Settings |
| `o` / `c` / `b` / `?` | Open History Log, Cleanup, Repo Backups, Help |
| `Esc` / `q` | Close overlay/filter (`Esc` never exits TUI) / Quit app (`q`) |

## XDG Files

| Path | Purpose |
|---|---|
| `$XDG_CONFIG_HOME/pkgmgr/config.toml` | Execution mode, remove flags, AUR helper, layout variant, theme/icons, preferred repo |
| `$XDG_CACHE_HOME/pkgmgr/catalog-<distro>.gob` | Distro-isolated atomic GOB catalog snapshot (avoids cross-distro poisoning in Distrobox) |
| `$XDG_STATE_HOME/pkgmgr/history.log` | Structured JSONL audit history |
| `$XDG_STATE_HOME/pkgmgr/operations.log` | Human-readable transaction & signal log |
| `$XDG_STATE_HOME/pkgmgr/backups/` | Timestamped repo config backups + manifests for rollback |

## Testing & Verification

```bash
# Full Go unit & bubbletea/teatest suite with race detector
go test -race ./...

# Ephemeral rootless Podman live integration + PTY smoke tests
# across Arch (+AUR), Alpine, Debian, Fedora (DNF5), and openSUSE Tumbleweed
./scripts/test-podman.sh

# Ephemeral non-root Distrobox end-to-end TUI tests (Alpine & Debian)
./scripts/test-distrobox.sh

# Optional read-only host live verification (Arch/AUR + Flatpak)
PKGMGR_ALLOW_LIVE_HOST_READONLY=1 go test -count=1 -tags integration -v ./internal/backend/aur ./internal/backend/flatpak
```

### Trying Distros Interactively Yourself (Rootless Podman / Distrobox)

Since `./bin/pkgmgr` is a single `CGO_ENABLED=0` static binary, you can mount it directly into any ephemeral distro container (always use isolated `--config` / `XDG_*` dirs in Distrobox so host caches are untouched):

```bash
# Arch Linux (pacman):
podman run --rm -it -v ./bin/pkgmgr:/usr/local/bin/pkgmgr:ro,Z archlinux:latest sh -c 'pacman -Sy && pkgmgr --allow-root --dry-run'

# Debian / Ubuntu (apt):
podman run --rm -it -v ./bin/pkgmgr:/usr/local/bin/pkgmgr:ro,Z debian:bookworm-slim sh -c 'apt-get update && pkgmgr --allow-root --dry-run'

# Fedora (dnf5):
podman run --rm -it -v ./bin/pkgmgr:/usr/local/bin/pkgmgr:ro,Z registry.fedoraproject.org/fedora:latest sh -c 'dnf makecache && pkgmgr --allow-root --dry-run'

# openSUSE Tumbleweed (zypper):
podman run --rm -it -v ./bin/pkgmgr:/usr/local/bin/pkgmgr:ro,Z opensuse/tumbleweed:latest sh -c 'zypper --non-interactive ref && pkgmgr --allow-root --dry-run'

# Alpine Linux (apk):
podman run --rm -it -v ./bin/pkgmgr:/usr/local/bin/pkgmgr:ro,Z alpine:latest sh -c 'apk update && pkgmgr --allow-root --dry-run'
```

More architectural and backend notes live in [`docs/architecture.md`](docs/architecture.md) and [`docs/backends.md`](docs/backends.md).

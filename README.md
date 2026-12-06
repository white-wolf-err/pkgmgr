# `rig` — Fast Cross-Distro Terminal Package Manager

`rig` is a single static Go binary built with [Bubble Tea v2](https://charm.land/bubbletea/v2) and [Lip Gloss v2](https://charm.land/lipgloss/v2), designed to provide a fast, terminal-adaptive, Vim-first interface across native Linux package managers, AUR helpers, Flatpak remotes, and Snap.

## Supported Ecosystems

- **Arch / Omarchy / CachyOS / EndeavourOS / Manjaro**: `pacman` + AUR (`yay` / `paru` + cached AUR metadata + AUR RPC v5 inspect) + `/etc/pacman.conf` repository priority reordering
- **Debian / Ubuntu / Mint**: `apt` + `dpkg-query` + `apt-mark` + `/etc/apt/preferences.d/99-rig.pref` `Pin-Priority` management
- **Fedora / RHEL**: `dnf` & `dnf5` + `rpm` + `/etc/yum.repos.d/*.repo` / DNF5 `/etc/dnf/repos.override.d/99-rig.repo` priority overrides
- **openSUSE**: `zypper` XML search/updates + `rpm` + `zypper mr -p` priority reordering
- **Alpine Linux**: `apk` + `/etc/apk/repositories` ordering
- **Universal Layers**: `flatpak` (user & system remotes + remote priority + unused runtimes) and `snap` (install/refresh/remove + disabled revision cleanup)

## Key Features

- **4 Focused Screens (`1`–`4` / `Tab`)**:
  - `1 Install` — Instant sharded parallel `fzf` fuzzy search across 145k+ packages, primary repo tiering, filter chips (`All`, `Installed`, `Updates`, `Not Installed`, per-repo, `aur`, `flathub`), live trailing `●` / `↑` status column, multi-select queue, and full `Package Info` card with always-visible `Description:`.
  - `2 Remove` — Scope filters (`All`, `Explicit`, `Deps`, `Foreign`, `Orphans`), configurable flags (`-Rs` / `-Rns` / `-R`), orphan cleanup, and `CONFIRM` safety lock for protected system/kernel packages.
  - `3 Updates` — Split pending updates view showing `Current -> New`, sizes, one-key `U` full multi-backend system update, and `a` select-all.
  - `4 Repos` — Reorder repository/remote priorities (`K`/`J`), inspect unified diffs (`Enter`), validate natively (`pacman-conf`, etc.), save automatic backups, and roll back in one keypress (`b`).
- **4 Switchable Layout Variations (`v`)**: `modern` (rounded panels + responsive side/stacked tiling), `minimal` (borderless hairline rules), `workbench` (3-column source/count cockpit), and `compact` (dense full-width list).
- **Dual Mode (Headless CLI + Interactive TUI)**: Run direct non-interactive CLI commands (`install`, `remove`, `update`, `search`, `info`, `list`, `orphans`, `clean-cache`, `reinstall`, `reinstall-all`, `pick`, `repos`, `completion`) or launch the interactive TUI with zero arguments. Pass `-i` / `--interactive` (or `--fzf`) to select packages interactively with `fzf`, choose across multiple sources, or run with true interactive TTY prompts.
- **Cross-Ecosystem Cleanup (`c` / `orphans` / `clean-cache`)**: Remove unused orphan packages & Flatpak runtimes, clean smart-retention or full caches across native OS repos (`paccache`/`pacman`, `apt-get autoclean`/`clean`, `dnf clean packages`/`all`, `zypper clean`/`--all`, `apk cache clean`/`purge`), AUR (`yay`/`paru -Sc --aur` / `-Scc --aur`), Flatpak (`uninstall --unused`), and disabled Snap revisions (`snap remove --revision`).
- **Shell Completions & `fzf` Integration**: Built-in dynamic `rig __complete` helper and generated completion scripts (`rig completion <zsh|fish|bash|nushell>` and `completions/`) with repo/source/installed context awareness and `fzf` multi-select support.
- **Smart Multi-Source Resolution**: Automatically searches all enabled sources on your distro and selects the highest-priority native repository (`PreferredRepo` / `#1` repo) ahead of secondary layers (`native > flatpak/aur > snap`), unless pinned with `--pacman`/`--aur`/`--flatpak`/`--snap` or chosen interactively with `-i`.
- **Dual Execution & Sudo Elevation**: Clean non-interactive progress streaming by default with automatic `sudo` / `doas` prompt fallback, plus optional interactive PTY execution.
- **Audit Logs & Crash Recovery (`o`)**: Append-only JSONL (`history.log`), readable text log (`operations.log`), signal tracking (`SIGTERM`/`SIGHUP`/`SIGQUIT`/`SIGINT`), stale PID reconciliation, and in-TUI history viewer with `All | Transactions | Issues` filters.

## Build & Run

```bash
# Build static binary (CGO_ENABLED=0) to ./bin/rig
./scripts/build.sh

# Prettified help & backend diagnostics
./bin/rig --help
./bin/rig --backends      # Print detected OS, active backends & XDG paths

# Headless CLI (non-interactive by default; prints end-of-transaction summary)
./bin/rig search firefox
./bin/rig search "[aur] / size: 100MB - 500MB"   # Structured inline search filters
./bin/rig search "@installed / size:>50MB nvim" # Combine status, size, and fuzzy query
./bin/rig info firefox
./bin/rig install firefox                  # Prefers native repo priority (or use -i to pick)
./bin/rig install -i                       # Multi-select package(s) via fzf (with live info preview)
./bin/rig install -i firefox               # Interactive source selector + interactive TTY prompts
./bin/rig pick                             # Pick package(s) with fzf and install
./bin/rig install --aur yay-bin            # Explicit AUR install (--pacman/--apt/--dnf/--zypper/--apk/--flatpak/--snap)
./bin/rig remove -i                        # Multi-select installed package(s) with fzf to remove
./bin/rig update --dry-run                 # Full cross-backend upgrade preview
./bin/rig list --orphans                   # Filter: --installed, --updates, --orphans, --explicit, --foreign
./bin/rig orphans                          # Remove unused orphans & Flatpak runtimes (or --aur / --flatpak / --pacman ...)
./bin/rig clean-cache                      # Smart-keep cache cleanup across native, AUR, Flatpak & disabled Snaps
./bin/rig clean-cache --full               # Full cache purge across all active backends (or scope with --aur / --snap ...)
./bin/rig reinstall bash pacman            # Reinstall specific native packages
./bin/rig reinstall-all --dry-run          # Reinstall all native (non-foreign) packages
./bin/rig repos                            # Inspect repo priority order, backups, or `repos rollback <id>`
./bin/rig completion zsh                   # Emit completion script (zsh, fish, bash, nushell)

# Interactive TUI (default with no subcommand)
./bin/rig
./bin/rig --dry-run
./bin/rig --source aur --search yay
./bin/rig --tab updates --variant workbench
./bin/rig --update        # Start on Updates ready to confirm
./bin/rig --sync          # Force catalog refresh on startup
./bin/rig --interactive   # Default to embedded interactive PTY execution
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

## Shell Completions & `fzf` Integration

Static completion files are shipped in [`completions/`](completions/) and can also be generated directly via `rig completion <shell>`:

```bash
# Zsh (with fzf-tab compatible metadata & Ctrl-X Ctrl-P fzf widget)
rig completion zsh > "${XDG_DATA_HOME:-$HOME/.local/share}/zsh/site-functions/_rig"

# Fish (tabular candidate + description completion & Ctrl-X Ctrl-P fzf binding)
rig completion fish > "${XDG_CONFIG_HOME:-$HOME/.config}/fish/completions/rig.fish"

# Bash (dynamic COMPREPLY + Ctrl-X Ctrl-P / fzf **<Tab> support)
rig completion bash > "${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions/rig"

# Nushell (export extern + structured value/description completer + rig-fzf helper)
rig completion nushell > "${XDG_CONFIG_HOME:-$HOME/.config}/nushell/rig.nu"
# Then add `source ~/.config/nushell/rig.nu` to config.nu
```

### `fzf` Interactive Selection & Search Filters

- **Direct `fzf` picker inside `rig`**: Run `rig install -i`, `rig remove -i`, `rig reinstall -i`, `rig info -i`, `rig pick`, or pass `--fzf` on any of those subcommands to multi-select packages in `fzf` with a live `rig info {1}` preview pane (automatically falling back to a numbered prompt if `fzf` is not installed).
- **Inline structured search filters** (both TUI `/` and `rig search`):
  - `[repo]` / `[backend]` (`[aur]`, `[omarchy]`, `[extra]`, `[flathub]`) or `repo:<id>` / `backend:<id>`
  - `size: 100MB - 500MB`, `size:>50MB`, `size:<10M`, `size:1.5G..2G`
  - Status flags: `@installed`, `@updates`, `@not-installed`, `@orphan`, `@explicit`, `@foreign`

## XDG Files

| Path | Purpose |
|---|---|
| `$XDG_CONFIG_HOME/rig/config.toml` | Execution mode, remove flags, AUR helper, layout variant, theme/icons, preferred repo |
| `$XDG_CACHE_HOME/rig/catalog-<distro>.gob` | Distro-isolated atomic GOB catalog snapshot (avoids cross-distro poisoning in Distrobox) |
| `$XDG_STATE_HOME/rig/history.log` | Structured JSONL audit history |
| `$XDG_STATE_HOME/rig/operations.log` | Human-readable transaction & signal log |
| `$XDG_STATE_HOME/rig/backups/` | Timestamped repo config backups + manifests for rollback |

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
RIG_ALLOW_LIVE_HOST_READONLY=1 go test -count=1 -tags integration -v ./internal/backend/aur ./internal/backend/flatpak
```

### Trying Distros Interactively Yourself (Rootless Podman / Distrobox)

Since `./bin/rig` is a single `CGO_ENABLED=0` static binary, you can mount it directly into any ephemeral distro container (always use isolated `--config` / `XDG_*` dirs in Distrobox so host caches are untouched):

```bash
# Arch Linux (pacman):
podman run --rm -it -v ./bin/rig:/usr/local/bin/rig:ro,Z archlinux:latest sh -c 'pacman -Sy && rig --allow-root --dry-run'

# Debian / Ubuntu (apt):
podman run --rm -it -v ./bin/rig:/usr/local/bin/rig:ro,Z debian:bookworm-slim sh -c 'apt-get update && rig --allow-root --dry-run'

# Fedora (dnf5):
podman run --rm -it -v ./bin/rig:/usr/local/bin/rig:ro,Z registry.fedoraproject.org/fedora:latest sh -c 'dnf makecache && rig --allow-root --dry-run'

# openSUSE Tumbleweed (zypper):
podman run --rm -it -v ./bin/rig:/usr/local/bin/rig:ro,Z opensuse/tumbleweed:latest sh -c 'zypper --non-interactive ref && rig --allow-root --dry-run'

# Alpine Linux (apk):
podman run --rm -it -v ./bin/rig:/usr/local/bin/rig:ro,Z alpine:latest sh -c 'apk update && rig --allow-root --dry-run'
```

More architectural and backend notes live in [`docs/architecture.md`](docs/architecture.md) and [`docs/backends.md`](docs/backends.md).

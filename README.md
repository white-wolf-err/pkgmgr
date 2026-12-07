# `rig`

**Unified Cross-Distro Package Manager TUI & Headless CLI** — fast `fzf`-powered discovery, safe non-destructive transactions, multi-backend system updates, repository priority reordering with one-key rollback, cyber-terminal network telemetry, and native `fzf-tab` shell completions compiled into a single static Go binary.

[![Release](https://img.shields.io/badge/release-v1.0.0-blue?style=flat-square)](https://github.com/white-wolf-err/rig/releases)
[![Go Version](https://img.shields.io/badge/Go-1.27%2B-00ADD8?style=flat-square&logo=go)](go.mod)
[![Static Binary](https://img.shields.io/badge/binary-static%20(CGO__ENABLED%3D0)-brightgreen?style=flat-square)](Makefile)
[![Backends](https://img.shields.io/badge/backends-Arch%20%7C%20AUR%20%7C%20Flatpak%20%7C%20APT%20%7C%20DNF%20%7C%20Zypper%20%7C%20APK%20%7C%20Snap-8?style=flat-square)](docs/backends.md)

---

## Table of Contents

- [Highlights](#highlights)
- [Quick Install](#quick-install)
- [Interactive TUI Workflow](#interactive-tui-workflow)
- [Search DSL](#search-dsl)
- [Headless CLI & Native Routing](#headless-cli--native-routing)
- [Zsh `fzf-tab` & Multi-Shell Completions](#zsh-fzf-tab--multi-shell-completions)
- [Safety Guarantees](#safety-guarantees)
- [Supported Backends](#supported-backends)
- [Configuration & XDG Layout](#configuration--xdg-layout)
- [Documentation Index](#documentation-index)
- [Testing & Verification](#testing--verification)

---

## Highlights

- **Cross-Distro Native Core + Universal Layers**: Drives native `pacman`, `apt`, `dnf`/`dnf5`, `zypper`, and `apk` alongside `AUR` (`yay`/`paru` + ETag-cached metadata), `Flatpak` (`--user` & `--system`), and `Snap` (`snapd`) through one unified interface—**with zero third-party repos or missing tools auto-installed**.
- **2-Stage Lazy Catalog Sync & Sharded `fzf` Search**: Hydrates your distro-keyed GOB catalog snapshot immediately, loads the native OS catalog first, refreshes AUR/Flatpak/Snap/updates asynchronously, and filters tens of thousands of packages in milliseconds across parallel CPU shards.
- **4 Switchable TUI Layouts + Terminal Palette Inheritance**: Uses **Bubble Tea v2**, **Lip Gloss v2**, ANSI `0–15` + `NoColor{}`, and live `tea.RequestBackgroundColor` / `OSC 4` color adaptation across **`modern`**, **`minimal`**, **`workbench`**, and **`compact`** layouts (`v` to cycle).
- **Cyber-Terminal Header Network Monitor**: Non-blocking asynchronous TCP reachability monitor against your host's active distro mirror (no ICMP / raw socket privileges required), featuring 4 switchable HUD modes (`reel`, `minimal`, `telemetry`, `static`) and O(1) body caching so idle header animations never drop frame rate.
- **Safety-First Transaction Engine**: Dry-run size & cascade previews before execution, Omarchy `00-omarchy-update-guard.hook` detection (default-safe block with explicit opt-in bypass), `HoldPkg` + running-kernel `CONFIRM` protection locks, `/proc` + `/proc/locks` database lock inspection, `SUDO_ASKPASS` runtime elevation without touching `/etc/sudoers`, JSONL audit history, and SHA-256 verified config backups.
- **High-Speed Headless CLI & Vectorized `fzf-tab` Completion**: Fast `rig info` lookups (`tryFastInfo`), `--installer`/`--native` auto-routing, `Ctrl-X Ctrl-P` multi-select popups, and grouped Zsh `fzf-tab` previews.

---

## Quick Install

### Download Prebuilt Static Binary & Distro Packages (`v1.0.0`)

Works out of the box on glibc and musl distros (`linux/amd64` and `linux/arm64`) with zero runtime dependencies. Every release publishes clean, easy-to-remember URLs (no suffix for `x86_64`/`amd64`, `-arm64` for `aarch64`):
- **Direct Executable Binaries**: `rig` (x86_64) and `rig-arm64` — download, `chmod +x`, and run immediately
- **Archives**: `rig.zip`, `rig.tar.gz`, `rig.tar.xz`, `rig.tar.zst` (plus `rig-arm64.*`) — each extracts a clean **`rig`** executable
- **Native Distro Packages**: `rig.deb`, `rig.rpm`, `rig.apk`, `rig.pkg.tar.zst` (plus `rig-arm64.*`) — installing `/usr/bin/rig` and system shell completions
- **Checksums**: `SHA256SUMS`

#### Direct One-Line Binary Install

```bash
SUFFIX=$([ "$(uname -m)" = "aarch64" ] && echo "-arm64" || echo "")
mkdir -p ~/.local/bin
curl -fsSL "https://github.com/white-wolf-err/rig/releases/latest/download/rig${SUFFIX}" -o ~/.local/bin/rig
chmod +x ~/.local/bin/rig
```

#### Verify & Install from Archive (`.zip` / `.tar.gz` / `.tar.xz` / `.tar.zst`)

```bash
SUFFIX=$([ "$(uname -m)" = "aarch64" ] && echo "-arm64" || echo "")
mkdir -p ~/.local/bin /tmp/rig-install
curl -fsSL "https://github.com/white-wolf-err/rig/releases/latest/download/rig${SUFFIX}.tar.gz" \
  -o "/tmp/rig-install/rig${SUFFIX}.tar.gz"
curl -fsSL "https://github.com/white-wolf-err/rig/releases/latest/download/SHA256SUMS" \
  -o "/tmp/rig-install/SHA256SUMS"

(cd /tmp/rig-install && grep "  rig${SUFFIX}\.tar\.gz$" SHA256SUMS | sha256sum -c -)

tar -xzf "/tmp/rig-install/rig${SUFFIX}.tar.gz" -C /tmp/rig-install
install -Dm755 /tmp/rig-install/rig ~/.local/bin/rig
rm -rf /tmp/rig-install
```

#### Install via Native Package (`x86_64`; append `-arm64` on `aarch64`)

```bash
# Arch / Omarchy
curl -fsSLO https://github.com/white-wolf-err/rig/releases/latest/download/rig.pkg.tar.zst
sudo pacman -U ./rig.pkg.tar.zst

# Debian / Ubuntu
curl -fsSLO https://github.com/white-wolf-err/rig/releases/latest/download/rig.deb
sudo apt install ./rig.deb

# Fedora / openSUSE
curl -fsSLO https://github.com/white-wolf-err/rig/releases/latest/download/rig.rpm
sudo dnf install ./rig.rpm

# Alpine
curl -fsSLO https://github.com/white-wolf-err/rig/releases/latest/download/rig.apk
sudo apk add --allow-untrusted ./rig.apk
```

### Build from Source

Requires Go matching [`go.mod`](go.mod) (`go 1.27.4`):

```bash
git clone https://github.com/white-wolf-err/rig.git
cd rig
./scripts/build.sh --test --install   # runs go test -race ./..., builds static ./bin/rig, installs to ~/.local/bin/rig
```

---

## Interactive TUI Workflow

Run **`rig`** to launch the interactive TUI (or jump directly to a scoped view with **`rig --installer`**, **`rig --aur`**, **`rig --flatpak`**, or **`rig --update`**):

1. **`1 Install`**: Browse unified catalogs across native repos, AUR, Flatpak, and Snap. Cycle filter chips with `h`/`l`, focus inline search with `/`, inspect wrapped package info (`J`/`K` scroll), multi-queue `[~]` items across backends with `Space`, and press `Enter` to dry-run and confirm.
2. **`2 Remove`**: Audit installed packages (`All`, `Explicit`, `Deps`, `Foreign`, `Orphans`), cycle removal flags in Settings (`-Rs` / `-Rns` / `-R`), and protect core packages/running kernels behind an explicit `CONFIRM` lock.
3. **`3 Updates`**: Triage pending updates selectively (`Space` / `a`) or run a full coordinated system upgrade (`U`) across native repos + AUR + Flatpak + Snap.
4. **`4 Repos`**: Reorder native repository priorities or Flatpak remote `--prio` with `J`/`K`, preview validated unified diffs (`Enter`), and roll back timestamped backups (`b`).

### Essential Keybindings

> **`Esc` never quits `rig`.** It unfocuses search, clears queries/filters, and backs out of overlays cleanly. Press `q` or `Ctrl-c` to exit.

| Keys | Action | Keys | Action |
|---|---|---|---|
| `1`–`4` / `Tab` / `H`/`L` | Switch tabs | `j`/`k`, `gg`/`G`, `Ctrl-d`/`Ctrl-u` | Navigate & page lists |
| `/` or `i` | Focus incremental search | `h` / `l` | Cycle filter chips / cleanup scopes |
| `Space` / `x` / `u` | Toggle queue item / clear queue | `a` / `U` | Select all updates / full system upgrade |
| `Enter` | Preview transaction or repo diff | `J` / `K` | Scroll info (`Repos` tab: move priority) |
| `c` / `b` / `o` | Cleanup / Backups (`Repos`) / History | `p` or `Ctrl-/` | Toggle Package Info preview pane |
| `v` / `s` / `?` | Cycle layout / Settings / Help | `R` or `Ctrl-r` | Force fresh catalog sync |

---

## Search DSL

Combine plain fuzzy terms with structured inline clauses (separated by spaces, commas, or `/`):

```text
[aur] / size: 100MB - 500MB        # AUR packages sized 100 MiB to 500 MiB
@installed / size:>50MB / browser  # Installed browsers larger than 50 MiB
repo:extra neovim                  # Match packages specifically in [extra]
is:updates backend:flatpak         # Upgradable Flatpak packages
@orphan                            # Orphaned packages ready for cleanup
```

Supported status tags (`@status` or `is:<status>`): `installed`, `updates` (`upgradable`/`update`), `not-installed` (`uninstalled`), `orphan` (`orphans`), `explicit`, `foreign`, `dep` (`deps`/`dependency`).

Supported size forms: `>`, `>=`, `<`, `<=`, `=`, `10MB+`, `..500MB`, `100MB - 500MB`, `350 - 550MB` (`B`, `K`/`KB`/`KiB`, `M`/`MB`/`MiB`, `G`/`GB`/`GiB`, `T`/`TB`/`TiB`).

---

## Headless CLI & Native Routing

CLI operations run non-interactively by default (add `-i`/`--interactive` for PTY/source selection or `-n`/`--dry-run` to preview without mutating):

```bash
rig --backends                       # Inspect detected OS, backends, AUR helper, and XDG dirs
rig --installer                      # Open TUI filtered to host distro's native OS manager
rig --update                         # Open TUI directly on Updates tab

rig install --installer git neovim   # Install using host distro's native backend (pacman/apt/dnf/zypper/apk)
rig install --aur yay-bin            # Install explicitly from AUR
rig install -i                       # Pick packages interactively via fzf multi-select
rig info firefox                     # Fast colorized package metadata card
rig search "@installed / size:>100M" # Headless structured search
rig list --orphans                   # List unused orphan packages
rig update --dry-run                 # Simulate cross-backend system upgrade
rig update --bypass-omarchy-hook     # Explicitly bypass Omarchy update guard hook
rig clean-cache                      # Smart cache prune across active backends
rig clean-cache --full               # Full purge (pacman -Scc w/ stale dir clean, apt clean, dnf clean all...)
rig orphans                          # Remove unused native orphans + unused Flatpak runtimes
rig repos rollback <id>              # Restore config from SHA-256 verified backup
```

---

## Zsh `fzf-tab` & Multi-Shell Completions

Load fast local catalog completions via [`completions/`](completions/) or `rig completion <zsh|fish|bash|nushell>`:

```zsh
# In ~/.zshrc — load vectorized Zsh + fzf-tab completion with live package previews:
source <(rig completion zsh)

# Optional ergonomic aliases supported directly by #compdef rig aur install remove:
install() { rig install --installer "$@"; }
aur()     { rig install --aur "$@"; }
remove()  { rig remove "$@"; }
compdef _rig rig aur install remove
```

- **Vectorized `fzf-tab` Grouping**: `RIG_COMPLETE_SHELL=fzf-tab` renders native, AUR, Flatpak, Snap, and flag groups rapidly via Zsh `compadd -Q -U`.
- **Live Info Previews**: Highlighting any candidate automatically previews `CLICOLOR_FORCE=1 rig info` scoped to the active command/flag (`--aur`, `--installer`, `remove`, etc.).
- **Multi-Select Popup (`Ctrl-X Ctrl-P`)**: Works across **Zsh**, **Bash**, and **Fish** (`rig-fzf` in **Nushell**).

---

## Safety Guarantees

1. **Zero Partial Upgrades**: Arch installs use `pacman -S --needed <repo/pkg>`, never `pacman -Sy <pkg>`; upgrades use full `pacman -Syu`.
2. **Omarchy Update Hook Guard**: Automatically detects `00-omarchy-update-guard.hook` and stops full upgrades by default with clear guidance to run `omarchy update` (bypass requires explicit `[b]` in UI or `--bypass-omarchy-hook`).
3. **Protected Packages & Active Kernel Lock**: Prevents accidental removal of core packages (`HoldPkg`, init, libc, package manager) AND the currently booted kernel (`/usr/lib/modules/$(uname -r)`) without typing `CONFIRM`.
4. **Clean `sudo` Elevation & Smart Lock Detection**: Never touches `/etc/sudoers` (runtime `SUDO_ASKPASS` helper per session); inspects `/proc` and Linux kernel `/proc/locks` so stale lockfiles (like idle `/var/run/zypp.pid`) don't block runs while live locks are always respected.
5. **Audit Logs & Crash Recovery**: Appends JSONL (`$XDG_STATE_HOME/rig/history.log`) + human-readable logs (`operations.log`), validates atomic config backups with SHA-256 (`backups/`), and reconciles hard crashes via `active_run.json` + `/proc/<pid>`.

---

## Supported Backends

| Backend | Distros / Layer | Native Repo Priority Management |
|---|---|---|
| `arch` | Arch, Omarchy, CachyOS, EndeavourOS, Manjaro | `/etc/pacman.conf` section reorderer (`pacman-conf` validated) |
| `aur` | Arch hosts (`yay` / `paru` + RPC v5 + ETag gzip meta) | Tiered cleanly after native repos |
| `flatpak` | Any distro (`--user` & `--system`) | `flatpak remote-modify --prio=<N>` |
| `apt` | Debian, Ubuntu, Linux Mint | `/etc/apt/preferences.d/99-rig.pref` (`Pin-Priority`) |
| `dnf` | Fedora, RHEL, Rocky, Alma (`dnf` & `dnf5`) | `priority=<N>` in `.repo` or `/etc/dnf/repos.override.d/99-rig.repo` |
| `zypper` | openSUSE Tumbleweed / Leap | `zypper --non-interactive mr -p <N>` |
| `apk` | Alpine Linux | `/etc/apk/repositories` line reorderer |
| `snap` | Systems with `snapd` | Classic confinement aware + disabled revision cleanup |

See [`docs/backends.md`](docs/backends.md) for exact clean-cache commands and mirror resolution precedence.

---

## Configuration & XDG Layout

Config lives at **`$XDG_CONFIG_HOME/rig/config.toml`** (managed interactively via Settings `s`):

```toml
[general]
execution_mode = "non_interactive" # or "interactive"
remove_flags = "-Rs"               # "-Rs" | "-Rns" | "-R"
aur_helper = "auto"                # "auto" | "paru" | "yay" | "off"
icon_mode = "auto"                 # "auto" | "unicode" | "nerd" | "ascii"
theme_mode = "terminal"            # "terminal" | "high_contrast" | "mono"
ui_variant = "modern"              # "modern" | "minimal" | "workbench" | "compact"

[priorities]
preferred_repo = "auto"
explicit_repo_prefix = true

[network]
enabled = true
animation = true
style = "reel"                     # "reel" | "minimal" | "telemetry" | "static"
host = ""                          # optional host[:port] override; empty = active mirror
interval_ms = 5000
timeout_ms = 1500
```

---

## Documentation Index

- **[End-User Guide](docs/user-guide.md)** — Full tutorial, keybindings, Search DSL, CLI cookbook, Zsh/`fzf-tab` setup, config, and troubleshooting.
- **[Architecture Deep-Dive](docs/architecture.md)** — System diagram, subsystem boundaries, canonical `PkgKey`, network HUD design, `bodyRenderKey`, `tryFastInfo`, and crash recovery.
- **[Backends & Cross-Distro Matrix](docs/backends.md)** — Discovery tools, cache cleanup matrix, repo priority writers, Omarchy guard, and mirror probe resolution.
- **[Maintainer & Agent Guide (`AGENTS.md`)](AGENTS.md)** — Codebase invariants, strict boundaries, backend extension guide, and CI checks.
- **[Project Handoff Brief](docs/handoff.md)** — Cold-start onboarding context, release baseline, and architecture notes.
- **[Changelog](CHANGELOG.md)** — Release history from `v0.1.0` through `v1.0.0`.

---

## Testing & Verification

```bash
# Unit & integration tests with race detector
go vet ./...
go test -race ./...

# Rootless Podman cross-distro integration suite (Arch/AUR, Alpine, Debian, Fedora, openSUSE)
./scripts/test-podman.sh

# Non-root Distrobox E2E suite (Alpine, Debian)
./scripts/test-distrobox.sh

# Safe host read-only verification (never alters host packages)
./bin/rig --dry-run
RIG_ALLOW_LIVE_HOST_READONLY=1 go test -count=1 -tags integration -v ./internal/backend/aur ./internal/backend/flatpak
```

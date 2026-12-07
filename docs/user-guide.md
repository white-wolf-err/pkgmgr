# `rig` User Guide

A practical, end-to-end manual for using `rig` — the unified cross-distro package manager TUI and headless CLI.

---

## Table of Contents

1. [Installation & Upgrading](#1-installation--upgrading)
2. [Supported Systems & Optional Helpers](#2-supported-systems--optional-helpers)
3. [Launching `rig` & Quick Flags](#3-launching-rig--quick-flags)
4. [Inside the TUI: Tabs & Core Workflows](#4-inside-the-tui-tabs--core-workflows)
5. [Search Syntax (Inline DSL)](#5-search-syntax-inline-dsl)
6. [Complete Keybindings Reference](#6-complete-keybindings-reference)
7. [Header Network Status Monitor](#7-header-network-status-monitor)
8. [Safety Guards, Cleanup & Rollbacks](#8-safety-guards-cleanup--rollbacks)
9. [Headless CLI Usage](#9-headless-cli-usage)
10. [Shell Completions & `fzf-tab` Setup](#10-shell-completions--fzf-tab-setup)
11. [Configuration (`config.toml`) & XDG Paths](#11-configuration-configtoml--xdg-paths)
12. [Troubleshooting](#12-troubleshooting)

---

## 1. Installation & Upgrading

### Option A: Prebuilt Static Binary or Distro Package (Recommended)

`rig` ships as a self-contained static binary (`CGO_ENABLED=0`) for `linux/amd64` and `linux/arm64` on [GitHub Releases](https://github.com/white-wolf-err/rig/releases) in multiple formats:
- **Archives**: `.zip`, `.tar.gz`, `.tar.xz`, `.tar.zst` (each includes `rig-linux-<arch>`, `completions/`, `README.md`, and `CHANGELOG.md`)
- **Native Packages**: `.deb` (Debian/Ubuntu), `.rpm` (Fedora/RHEL/openSUSE), `.apk` (Alpine), `.pkg.tar.zst` (Arch/Omarchy) — automatically installing `/usr/bin/rig` and system shell completions
- **Raw Binaries + Checksums**: `rig-linux-amd64`, `rig-linux-arm64`, and `SHA256SUMS`

```bash
ARCH=$(uname -m)
case "$ARCH" in
  x86_64)  ARCH="amd64" ;;
  aarch64) ARCH="arm64" ;;
  *) echo "Unsupported arch: $ARCH"; exit 1 ;;
esac

VERSION="v1.0.0"
mkdir -p ~/.local/bin /tmp/rig-install
# Also published as .zip, .tar.xz, and .tar.zst
curl -fsSL "https://github.com/white-wolf-err/rig/releases/download/${VERSION}/rig-linux-${ARCH}.tar.gz" \
  -o "/tmp/rig-install/rig.tar.gz"
curl -fsSL "https://github.com/white-wolf-err/rig/releases/download/${VERSION}/SHA256SUMS" \
  -o "/tmp/rig-install/SHA256SUMS"

# Verify SHA-256 checksum
(cd /tmp/rig-install && grep "rig-linux-${ARCH}.tar.gz" SHA256SUMS | sed "s/rig-linux-${ARCH}.tar.gz/rig.tar.gz/" | sha256sum -c -)

tar -xzf /tmp/rig-install/rig.tar.gz -C /tmp/rig-install
install -Dm755 "/tmp/rig-install/rig-linux-${ARCH}" ~/.local/bin/rig
rm -rf /tmp/rig-install

# Make sure ~/.local/bin is in PATH
rig --version
```

If you prefer native packages (which install `/usr/bin/rig` plus Zsh/Bash/Fish completions):
```bash
sudo pacman -U rig-1.0.0-1-x86_64.pkg.tar.zst    # Arch / Omarchy
sudo apt install ./rig_1.0.0-1_amd64.deb         # Debian / Ubuntu
sudo dnf install ./rig-1.0.0-1.x86_64.rpm        # Fedora / RHEL / openSUSE
sudo apk add --allow-untrusted ./rig_1.0.0-r1_x86_64.apk  # Alpine
```

> [!TIP]
> Because `rig` is statically linked (`not a dynamic executable`), the exact same binary runs across Arch, Omarchy, Debian, Ubuntu, Fedora, openSUSE, Alpine (`musl`), and inside Distrobox/Podman containers without installing Go or shared libraries.

### Option B: Build from Source

Requires Go matching [go.mod](../go.mod) (`go 1.27.4`):

```bash
git clone https://github.com/white-wolf-err/rig.git
cd rig
./scripts/build.sh --test --install   # runs go test -race ./..., builds static binary, installs to ~/.local/bin/rig
```

---

## 2. Supported Systems & Optional Helpers

`rig` auto-detects what is already installed on your machine—run `rig --backends` to inspect everything `rig` sees on your system.

- **Native OS Backends**: Arch/Omarchy/CachyOS/EndeavourOS/Manjaro (`pacman`), Debian/Ubuntu/Linux Mint (`apt`), Fedora/RHEL/Rocky/Alma (`dnf` / `dnf5`), openSUSE (`zypper`), Alpine (`apk`).
- **Secondary / Universal Backends**: AUR (`yay` or `paru`, plus browse/inspect support via AUR RPC/metadata even without a helper), Flatpak (`--user` and `--system` remotes), Snap (`snapd`).
- **Optional Helpers Used When Available**:
  - `expac` & `checkupdates` (`pacman-contrib`): faster Arch catalog inspection and safe update checks without touching sync databases.
  - `paccache`: smart Arch cache pruning (`paccache -rk2`, keeping the two newest versions).
  - `fzf`: powers `rig pick`, `rig install -i`, `rig remove -i`, `Ctrl-X Ctrl-P` shell completion widgets, and Zsh `fzf-tab` previews.
- **What `rig` Never Does**: `rig` never installs missing tools, never adds third-party repositories (Chaotic-AUR, Flathub, COPR, Packman, etc.), and never modifies `/etc/sudoers`.

---

## 3. Launching `rig` & Quick Flags

Run `rig` with no subcommand to launch the interactive 4-tab TUI:

```bash
rig                        # Full interactive TUI across all detected backends
rig --installer            # Open Install tab filtered directly to this distro's native backend
rig --aur                  # Open Install tab filtered to AUR packages
rig --flatpak              # Open Install tab filtered to Flatpak apps & runtimes
rig --snap                 # Open Install tab filtered to Snap packages
rig --update               # Open Tab 3 (Updates) directly for upgrade triage
rig --source aur --search yay
rig --variant workbench    # Launch with wide-screen 3-column workbench layout
rig --dry-run              # Browse and inspect safely; transactions simulate instead of mutating
rig --sync                 # Force a fresh catalog reload on startup
rig --allow-root           # Required only when intentionally running as UID 0 (e.g., minimal containers)
```

> [!NOTE]
> `rig` uses a single-instance file lock (`$XDG_RUNTIME_DIR/rig.lock`) for live sessions and mutating CLI commands, plus checks distro database lockfiles (such as `/var/lib/pacman/db.lck`, `/var/lib/dpkg/lock-frontend`, `/var/run/zypp.pid`, etc.) before running transactions.

---

## 4. Inside the TUI: Tabs & Core Workflows

### Startup Behavior
1. **Instant Cache Hydration**: If a catalog snapshot exists in `$XDG_CACHE_HOME/rig/catalog-<distro>.gob`, `rig` displays it immediately.
2. **2-Stage Live Sync**:
   - **Stage 1**: Fetches your native primary OS package list first so browsing and searching feel instant.
   - **Stage 2**: Asynchronously refreshes secondary sources (AUR, Flatpak, Snap) and pending system updates in the background, reconciling installation status flags as results arrive.

### The 4 Main Tabs

#### `1 Install` — Discover & Queue Installations
- Browse every package across native repositories, AUR, Flatpak (`user`/`system`), and Snap.
- **Filter Chips (`h` / `l`)**: Filter quickly by `All`, `Installed`, `Updates`, `Not Installed`, or per-repository/source chips (`omarchy`, `extra`, `core`, `flathub`, `aur`, etc.).
- **Multi-Select Queue (`Space`)**: Toggle `[~]` on multiple packages across different backends; view the queued items summary box at the bottom-right (in `modern`/`workbench` layouts) and press `Enter` to dry-run and confirm.
- **Inspect Details**: Highlighting a row loads version, size (`DL` / `Inst`), repository, dependencies, license, URL, and word-wrapped `Description:` in `Package Info` (`J`/`K` scrolls).

#### `2 Remove` — Audit & Clean Installed Software
- Lists currently installed packages with installation reason (`explicit`, `dep`, `foreign`).
- **Scope Chips (`h` / `l`)**: `All`, `Explicit`, `Deps`, `Foreign`, `Orphans`.
- **Active Removal Mode Badge**: Shows the configured flag strategy (`-Rs` / `-Rns` / `-R` on Arch; editable anytime in Settings via `s`).
- Protected system packages show `!` / `⛨` in the status column `S`.

#### `3 Updates` — Triage Pending Upgrades & Full System Sync
- Lists pending upgrades across native OS packages, AUR, Flatpak, and Snap with `old -> new` versions and source/repo tags.
- Press `a` to select/unselect all update items, `Space` to pick specific Flatpak/non-native updates, or `U` from **any tab** to open a full cross-backend system upgrade confirmation (`pacman -Syu` / `apt full-upgrade` / `dnf upgrade` / etc. + AUR helper + `flatpak update` + `snap refresh`).
- **No Partial Upgrades**: On Arch systems, `rig` never performs partial `-Sy <pkg>` installs. Individual installs run `--needed` against synced databases; upgrades run full `-Syu`.

#### `4 Repos` — Safely Reorder Repository Priorities
- Inspect configured repositories/remotes sorted by active priority, along with source file paths and package counts.
- Move a highlighted repository up (`K`) or down (`J`), then press `Enter` to generate and validate a **unified diff** preview (`ModalRepoDiff`) before touching disk.
- Before applying any reorder, `rig` creates a timestamped, SHA-256 checksummed snapshot in `$XDG_STATE_HOME/rig/backups/`.
- Press `b` on Tab `4 Repos` at any time to browse saved backups and roll back in one keypress.

### Four Responsive Layout Variants (`v` to cycle, saved automatically)

| Variant | Ideal For | Layout Structure |
|---|---|---|
| `modern` (default) | Everyday desktop terminals | Tabs + search bar + filter chips + side-by-side (or responsive vertical stacked) `Packages` + `Package Info` + bottom-right `Selected Packages` queue card |
| `minimal` | Compact windows & focused browsing | Streamlined single-column catalog list + inline status strip (`p` or `Ctrl-/` toggles detail preview) |
| `workbench` | Ultrawide & large monitors | Dedicated wide multi-pane split with expanded package table, full live inspector, and persistent queue panel |
| `compact` | Small splits & tiling panes | Dense row spacing and minimal chrome padding while retaining full navigation |

---

## 5. Search Syntax (Inline DSL)

Press `/` or `i` on `1 Install` or `2 Remove` to focus the incremental fuzzy search box. Plain text runs parallel sharded `fzf` `FuzzyMatchV2` (smart-case: all lowercase matches case-insensitively; any uppercase character triggers case-sensitive matching), sorted with your native/preferred repositories ranked first.

Combine structured filter tokens using spaces, commas, or `/`:

| Token | Examples | Meaning |
|---|---|---|
| `[tag]` | `[aur]`, `[extra]`, `[flathub]` | Match package repository or backend |
| `repo:<id>` | `repo:omarchy`, `repo:core` | Match exact repository ID (Flatpak `(user)`/`(system)` suffixes stripped) |
| `backend:<id>` | `backend:flatpak`, `backend:aur` | Match package backend ID |
| `source:<id>` / `from:<id>` | `source:aur`, `from:flathub` | Alias matching repo or backend |
| `@status` or `is:<status>` | `@installed`, `is:updates`, `@orphan`, `@foreign`, `@explicit`, `@not-installed`, `@deps` | Filter by installation/orphan/update state |
| `size:<range-or-op>` | `size:>50MB`, `size:<=20M`, `size: 100MB - 500MB`, `size: 350 - 550MB`, `size:1.5G..4G`, `size:10MB+` | Filter by package size (units: `B`, `K`/`KB`/`KiB`, `M`/`MB`/`MiB`, `G`/`GB`/`GiB`, `T`/`TB`/`TiB`) |

**Multi-clause examples:**
```text
[aur] / size: 100MB - 500MB
@installed / size:>50MB / browser
repo:extra nvim
@orphan
```

---

## 6. Complete Keybindings Reference

> [!IMPORTANT]
> **`Esc` never quits `rig`.** It steps backward safely (exits search focus -> clears search text -> resets active filter chip -> closes open modal). Always press `q` or `Ctrl-c` to exit.

| Key | Context | Action |
|---|---|---|
| `1` – `4` | Global | Jump directly to `1 Install`, `2 Remove`, `3 Updates`, or `4 Repos` |
| `Tab` / `Shift-Tab`, `L` / `H`, `gt` / `gT` | Global | Next / previous tab |
| `j` / `k` or `↓` / `↑` | Lists / Modals | Move cursor down / up |
| `gg` / `G` | Lists | Jump to top / bottom |
| `Ctrl-d` / `Ctrl-u` | Lists / Help | Scroll half-page down / up |
| `h` / `l` or `←` / `→` | Install / Remove / Cleanup | Cycle filter chips or cleanup scopes |
| `/` or `i` | Install / Remove | Focus inline search input (`Enter`/`Esc` returns cursor to list) |
| `Space` | Install / Remove / Updates | Queue or unqueue highlighted package |
| `x` or `u` | Global | Clear entire transaction queue |
| `a` | Updates | Select / unselect all available updates |
| `U` | Global | Queue full system upgrade & open confirmation modal |
| `Enter` | Lists / Confirm | Open transaction preview (`DryRun`) on queued items, or apply modal action |
| `J` / `K` or `[` / `]` | Global / Repos | Scroll `Package Info` (`Repos` tab: `J`/`K` move repo priority down/up) |
| `p` or `Ctrl-/` | Modern / Minimal | Toggle Package Info preview pane |
| `c` | Global | Open System Cleanup modal (Orphans, Smart Cache, Full Purge, Reinstall Native) |
| `b` | Repos tab | Open Config Backups & Rollback modal |
| `o` | Global | Open Transaction & Operation History viewer (`history.log`) |
| `s` | Global | Open live Settings modal (`config.toml` saved automatically) |
| `v` | Global | Cycle UI layout variant (`modern`, `minimal`, `workbench`, `compact`) |
| `Ctrl-r` or `R` | Global | Force fresh catalog sync across backends |
| `?` | Global | Open in-app Keybindings Help modal |
| `Esc` | Global | Unfocus search / clear query / reset filter / close modal |
| `q` | Global | Quit `rig` |
| `Ctrl-c` | Running Progress / Global | Interrupt active transaction cleanly (`SIGINT` process group), or quit |

---

## 7. Header Network Status Monitor

The top-right corner of the `rig` header embeds a non-blocking **cyber-terminal network telemetry widget**:

- **Zero-ICMP, Zero-Blocking**: Dials your active package mirror over unprivileged TCP (no `CAP_NET_RAW` needed) in a background worker every `5000ms` (`1500ms` timeout).
- **Automatic Target Discovery**: Uses your explicit `[network].host` if set, otherwise resolves the active host from your distro's configured mirror (`/etc/pacman.conf`/mirrorlist, APT `sources`, DNF `.repo`, Zypper `.repo`, or APK `/etc/apk/repositories`), falling back to `archlinux.org:443`.
- **Health Classification**:
  - `ONLINE` (`●`): TCP handshake under `400ms`
  - `DEGRADED` (`!`): Latency `>= 400ms` or first failed probe
  - `OFFLINE` (`×`): Two or more consecutive failed probes
- **Styles (`network.style`)**: Cycle inside Settings (`s` -> row `9`) between:
  - `reel`: Scrolling marquee host + latency telemetry with rolling transitions
  - `minimal`: Clean compact dot + link health / latency readout
  - `telemetry`: Fixed high-density endpoint + round-trip stats
  - `static`: Still single-frame indicator (disables idle animation ticks)
- **Narrow Terminal Adaptation**: Automatically collapses down to a compact status dot (`●` / `!` / `×` or `*` under ASCII icons) when terminal width is tight.
- **Terminal-Native Colors**: Queries your terminal palette (`OSC 4` + `tea.BackgroundColorMsg`) and falls back to ANSI 0–15 so no hardcoded hex colors clash with your theme.

---

## 8. Safety Guards, Cleanup & Rollbacks

### Omarchy Update Hook Guard
On [Omarchy](https://omarchy.org) systems where `00-omarchy-update-guard.hook` blocks direct `pacman -Syu`:
- **Safe Default**: Running a full upgrade in TUI (`U`) or CLI (`rig update`) stops safely before executing `pacman -Syu`, explaining the hook and recommending `omarchy update` (which also updates Omarchy configs, runtimes, and `mise`).
- **Explicit Override**:
  - In TUI Confirm Modal: press `b` to toggle the Omarchy bypass for that transaction (highlighted as `OMARCHY_ALLOW_DIRECT_PACMAN=1`), then confirm with `Enter`.
  - In Headless CLI: pass `--bypass-omarchy-hook`.

### Protected Package Removal Lock
Before executing any removal, `rig` merges:
1. Built-in defaults & `general.protected_packages` from `config.toml` (`base`, `base-devel`, `pacman`, `glibc`, `systemd`, `filesystem`, `bash`, `sudo`).
2. Backend-detected protections (e.g., `HoldPkg` in `/etc/pacman.conf` and your **currently running kernel package** detected via `/proc/sys/kernel/osrelease`!).
3. If any protected package is in a removal plan, the Confirm modal disables `Enter` until you focus the lock box (`Tab`) and type `CONFIRM` in uppercase.

### System Cleanup (`c` / `rig orphans` / `rig clean-cache`)
Open `c` inside the TUI (use `h`/`l` to scope to `All Sources` or one backend) or run headless subcommands:
1. **Remove Unused Orphans & Runtimes**: Cleans native orphaned dependencies plus unused Flatpak runtimes (`--user` / `--system`).
2. **Smart Cache Clean (`rig clean-cache`)**: Runs `find ... -name 'download-*'` pre-cleanup on incomplete Arch downloads, `paccache -rk2` (keep 2 recent versions, or `pacman -Sc`), `apt-get autoclean`, `dnf clean packages`, `zypper clean`, `apk cache clean`, `yay/paru -Sc --aur`, `flatpak uninstall --unused`, and prunes disabled `snap` revisions.
3. **Full Cache Purge (`rig clean-cache --full`)**: Purges all cached archives (`pacman -Scc` with PTY-safe prompt auto-confirm, `apt-get clean`, `dnf clean all`, `zypper clean --all`, `apk cache purge`, `yay/paru -Scc --aur`).
4. **Reinstall All Native Packages (`rig reinstall-all`)**: Reinstalls explicitly/native tracked OS packages non-destructively (excludes foreign/AUR packages).

### Transaction Execution & Interactive Fallback
- By default (`execution_mode = "non_interactive"`), transactions stream real progress inside the modal (hiding misleading `0/N` counters during atomic commit phases) and prompt once per session for `sudo`/`doas` via an isolated `SUDO_ASKPASS` helper (never altering `/etc/sudoers`).
- If a transaction fails because a tool needs manual prompt answers, press `r` on the failed screen (or start with `-i` / `--interactive`) to run inside an embedded `cvt` virtual PTY.

---

## 9. Headless CLI Usage

All subcommands run non-interactively by default (override with `-i`/`--interactive`, simulate with `-n`/`--dry-run`):

```bash
# Info & search
rig info firefox                       # Fast metadata card (native color on TTY or CLICOLOR_FORCE=1)
rig info --aur yay-bin                 # Pin lookup to AUR
rig search "[aur] / size: 100MB - 500MB"
rig search --updates                   # Search only packages with pending updates
rig list --installed                   # List installed packages
rig list --orphans                     # List unused orphan packages
rig list --explicit                    # List explicitly installed native packages
rig list --foreign                     # List foreign / AUR packages

# Install & remove
rig install neovim ripgrep             # Auto-resolves preferring native repo priority
rig install --installer git curl       # Force host distro's native OS package manager
rig install --aur yay-bin              # Install strictly from AUR
rig install --flatpak org.mozilla.firefox
rig install -i                         # Interactive multi-select picker (via fzf if installed)
rig install -i firefox                 # Prompt interactively if multiple backends offer "firefox"
rig pick                               # Shortcut for fzf multi-select install
rig remove firefox                     # Uninstall package cleanly
rig remove -n neovim                   # Dry-run removal plan and commands

# Upgrades & maintenance
rig update                             # Cross-backend upgrade (blocks safely on Omarchy guard)
rig update --bypass-omarchy-hook       # Explicit bypass on Omarchy systems
rig orphans                            # Remove unused orphans & unused Flatpak runtimes
rig clean-cache                        # Smart cache prune across active backends
rig clean-cache --full                 # Full purge across active backends
rig reinstall neovim                   # Reinstall specific native packages
rig reinstall-all --dry-run            # Preview reinstallation of all native packages

# Repositories & backups
rig repos                              # Print priority-ordered repos/remotes
rig repos backups                      # List timestamped config backups
rig repos rollback <backup-id>         # Restore config from SHA-256 verified backup

# Introspection
rig --backends                         # Show OS detection, active backends, AUR helper, XDG paths
```

---

## 10. Shell Completions & `fzf-tab` Setup

`rig` ships rich completion generators (`rig completion <shell>`) and static scripts under [`completions/`](../completions/) backed by a sub-millisecond `rig __complete` daemonless query engine against the local catalog cache.

### Zsh (`_rig` + `fzf-tab` + Live Previews)

The Zsh completion script binds to **`rig`**, plus optional personal wrapper functions **`aur`**, **`install`**, and **`remove`**:

```zsh
# 1. Generate/load Zsh completions (or add repo completions/ dir to fpath)
source <(rig completion zsh)
# Or copy to your fpath:
# rig completion zsh > "${fpath[1]}/_rig"

# Optional ergonomic functions matching the #compdef rig aur install remove bindings:
install() { rig install --installer "$@"; }
aur()     { rig install --aur "$@"; }
remove()  { rig remove "$@"; }
compdef _rig rig aur install remove
```

Features automatically enabled in Zsh:
- **Vectorized `fzf-tab` Grouping**: Tab completion runs through `RIG_COMPLETE_SHELL=fzf-tab`, grouping native OS packages, AUR packages, Flatpak apps, Snap snaps, and subcommands cleanly using fast Zsh array operations (`compadd -Q -U`).
- **Live Package Info Preview**: When [`fzf-tab`](https://github.com/Aloxaf/fzf-tab) is loaded, highlighting any candidate runs `CLICOLOR_FORCE=1 rig info ... -- <word>` in the `fzf` right preview pane—scoped automatically when typing `--aur`, `--flatpak`, `--installer`, `aur ...`, `install ...`, or `remove ...`.
- **Interactive Multi-Select Popup (`Ctrl-X Ctrl-P`)**: Press `Ctrl-X Ctrl-P` mid-command (`rig install <Ctrl-X Ctrl-P>` or `remove <Ctrl-X Ctrl-P>`) to launch `fzf --multi` with live preview and insert every picked package onto your command line.

### Fish, Bash, and Nushell

```bash
# Fish (~/.config/fish/completions/rig.fish)
rig completion fish > ~/.config/fish/completions/rig.fish
# Press Ctrl-X Ctrl-P in Fish when fzf is installed for multi-select popup

# Bash (~/.bashrc)
source <(rig completion bash)
# Supports Ctrl-X Ctrl-P popup and fzf's `<Cmd> **<Tab>` completion trigger

# Nushell
rig completion nushell > ~/.config/nushell/rig.nu
# Adds `nu-complete rig` and `rig-fzf` helper command
```

---

## 11. Configuration (`config.toml`) & XDG Paths

Config file location: **`$XDG_CONFIG_HOME/rig/config.toml`** (default `~/.config/rig/config.toml`). Created/updated cleanly from Settings (`s`) or edited manually:

```toml
[general]
execution_mode = "non_interactive" # "non_interactive" | "interactive"
remove_flags = "-Rs"               # "-Rs" | "-Rns" | "-R" (Arch removal cascade flags)
aur_helper = "auto"                # "auto" | "paru" | "yay" | "off"
icon_mode = "auto"                 # "auto" | "unicode" | "nerd" | "ascii"
theme_mode = "terminal"            # "terminal" | "high_contrast" | "mono"
ui_variant = "modern"              # "modern" | "minimal" | "workbench" | "compact"
cache_ttl_seconds = 86400          # Catalog cache TTL in seconds
protected_packages = [
  "base",
  "base-devel",
  "pacman",
  "glibc",
  "systemd",
  "filesystem",
  "bash",
  "sudo",
]

[priorities]
preferred_repo = "auto"            # "auto" or repo ID to boost in All/search ranking
explicit_repo_prefix = true        # Prefix Arch installs as <repo>/<pkg>

[network]
enabled = true                     # Show header network monitor (Settings row 8)
animation = true                   # Enable 15 FPS scrolling/pulse HUD animation (row 10)
respect_exec_mode = false          # Optional exec-mode gating
style = "reel"                     # "reel" | "minimal" | "telemetry" | "static" (row 9)
host = ""                          # Override mirror host[:port]; empty = auto-detect mirror
interval_ms = 5000                 # Background TCP check interval (ms)
timeout_ms = 1500                  # Per-probe TCP connect timeout (ms)
```

### XDG Directory Map

| Purpose | Path | Details |
|---|---|---|
| Configuration | `$XDG_CONFIG_HOME/rig/config.toml` | Persistent settings edited via `s` modal or text editor |
| Catalog Cache | `$XDG_CACHE_HOME/rig/catalog-<distro>.gob` | Distro-keyed GOB snapshot (schema v5); prevents host/container collisions |
| AUR Meta Cache | `$XDG_CACHE_HOME/rig/packages-meta-ext-v1.json.gz` | Conditional-GET (`ETag`) compressed AUR catalog |
| Audit Log (JSONL) | `$XDG_STATE_HOME/rig/history.log` | Machine-readable record of sessions & transactions |
| Audit Log (Text) | `$XDG_STATE_HOME/rig/operations.log` | Human-readable transaction log viewed/referenced in TUI & summaries |
| Crash Marker | `$XDG_STATE_HOME/rig/active_run.json` | PID + timestamp + targets; reconciled via `/proc/<pid>` on restart |
| Config Backups | `$XDG_STATE_HOME/rig/backups/<id>/` | SHA-256 verified config snapshot + `manifest.json` |
| Instance Lock | `$XDG_RUNTIME_DIR/rig.lock` | `flock` lock preventing concurrent mutating sessions |

---

## 12. Troubleshooting

- **"another rig instance is already running"**: Only one live TUI or mutating CLI command holds `$XDG_RUNTIME_DIR/rig.lock` at a time. Close the other `rig` window or check running processes (`pgrep -a rig`).
- **Database Lock Warning (`db.lck`, `lock-frontend`, `/var/run/zypp.pid`)**: `rig` inspects `/proc` and Linux kernel `/proc/locks` to tell active locks apart from idle sentinel files (such as idle `/var/run/zypp.pid`). If a real lock holder PID is shown, wait for it to finish; never delete active locks while a package manager is running.
- **Colors look flat or monochrome**: Ensure `NO_COLOR` is unset and `$TERM` is not `dumb`. Notice `rig` inherits your terminal ANSI 0–15 color palette by design (`theme_mode = "terminal"`), or try `high_contrast` in Settings (`s`).
- **Completion works slowly or shows stale packages**: Run `rig --sync` once (or press `R` inside the TUI) to refresh `$XDG_CACHE_HOME/rig/catalog-<distro>.gob`, which `rig __complete` reads locally without hitting remote mirrors.
- **Update stopped by Omarchy hook**: Run `omarchy update` in your terminal to upgrade system packages alongside Omarchy tooling, or explicitly press `b` in the TUI Confirm modal / pass `--bypass-omarchy-hook` in CLI.

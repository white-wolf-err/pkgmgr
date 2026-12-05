# `pkgmgr` *(working placeholder name)*

A fast, clutter-free, Vim-first terminal UI (TUI) for managing system packages, updates, and repository priorities across Linux distributions—built in Go with [Bubble Tea v2](https://charm.land/bubbletea/v2) as a single static binary (`CGO_ENABLED=0`) with zero external runtime dependencies.

> **Status**: **Phase 1** delivers the core cross-distro architecture, complete **Arch / Pacman** support (`pacman`, `pacman-conf`, optional `expac` / `checkupdates` fast paths), multi-select queue, System Update (`U` / `--update`), non-interactive clean progress output, optional interactive PTY fallback, and safe `/etc/pacman.conf` priority reordering.
> **Phase 2** will plug into the same backend interfaces to add AUR (`paru`/`yay`), Flatpak, APT (Debian/Ubuntu), DNF (Fedora/RHEL), Zypper (openSUSE), Snap (Ubuntu), and APK (Alpine).

---

## Features

- **4 Clean Tabs**: `1 Install` · `2 Remove` · `3 Updates` · `4 Repos`
- **4 Live-Switchable UI Variations (`[v]` or `--variant`)**: `modern` (titled split panels), `minimal` (borderless editorial hairlines), `workbench` (3-pane cockpit with source counts & live basket), and `compact` (full-width table with inline descriptions)
- **Vim-First Ergonomics**: Dual-mode navigation (`j`/`k`, `g`/`G`, `Ctrl-d`/`Ctrl-u`, `h`/`l`, `H`/`L`, `/`, `Esc`) + standard arrow keys
- **Follows Your Terminal Theme**: Uses ANSI 16 semantic colors + `NoColor` backgrounds + live dark/light background detection (`NO_COLOR` supported)
- **Non-Interactive by Default**: Runs `--noconfirm` inside a structured in-TUI progress screen (phase bar, package checklist, collapsible raw log `[l]`, and `[r] Retry Interactively` on conflicts)
- **Optional Interactive PTY Mode**: Toggle per-transaction (`[i]`) or globally in Settings (`s`) for full terminal control via `tea.ExecProcess`
- **Configured Repos Only**: Never installs third-party repos or missing helper packages; discovers only existing repos and lets you reorder priorities safely with unified diff previews, atomic backups, and one-key rollback
- **Full System Update**: Press `U` (or run `pkgmgr --update`) to review outdated packages and apply an atomic full system upgrade (`pacman -Syu`)
- **Safety Guards**: Active `db.lck` PID inspection, `HoldPkg` + running kernel protection, dry-run dependency cascades (`pacman -Rs --print-format`), and partial-upgrade prevention (`pacman -Sy <pkg>` is never executed)

---

## Install

### Option 1: Prebuilt Static Binary (GitHub Releases)

```bash
curl -fsSL https://github.com/white-wolf-err/pkgmgr/releases/latest/download/pkgmgr-linux-amd64 \
  -o ~/.local/bin/pkgmgr
chmod +x ~/.local/bin/pkgmgr
```

### Option 2: Build From Source (`./scripts/build.sh`)

```bash
git clone https://github.com/white-wolf-err/pkgmgr.git
cd pkgmgr
./scripts/build.sh --test --install
```

Requirements for manual builds: Go `>= 1.25` (`go mod download` pulls all Go dependencies automatically).

---

## Usage & CLI Flags

```text
pkgmgr [flags]

  --tab <install|remove|updates|repos>   Initial active tab (default: install)
  --variant <modern|minimal|workbench|compact>  UI layout variation
  --update                               Open directly in Updates tab ready for system update
  --interactive                          Default to Interactive PTY mode for this session
  --dry-run                              Preview transactions without modifying the system
  --sync                                 Refresh package catalog on startup
  --config <path>                        Custom config TOML path
  --allow-root                           Allow running directly as UID 0 (containers/CI)
  --version                              Print version and exit
```

---

## Keybindings (Vim-First)

### Navigation Mode (default on `Remove`, `Updates`, `Repos`; `Esc` enters from `Install` search)

| Key | Action |
| --- | --- |
| `j` / `k` or `↓` / `↑` | Move cursor down / up |
| `g` / `G` | Jump to first / last row |
| `Ctrl-d` / `Ctrl-u` | Half-page down / up |
| `h` / `l` or `←` / `→` | Switch filter chip / scroll preview |
| `Tab` / `Shift-Tab`, `1`–`4`, `H` / `L`, `gt` / `gT` | Switch tabs (`Install`, `Remove`, `Updates`, `Repos`) |
| `/` or `i` | Focus search filter (beam cursor; `Esc` returns to Normal) |
| `Space` | Select / toggle item in Transaction Queue |
| `x` or `u` | Unselect all queued items |
| `a` | Select / clear all updates |
| `U` | Queue full System Update (`-Syu`) |
| `J` / `K` | Move repo priority up / down (`Repos` tab) |
| `Enter` | Review & confirm queue (or diff & apply on `Repos`) |
| `Ctrl-/` or `p` | Toggle detail preview pane |
| `Ctrl-r` or `R` | Refresh catalog & update check |
| `c` | Cleanup overlay (orphans / cache) |
| `b` | Rollback repo backup (`Repos` tab) |
| `v` | Cycle UI layout variation (`modern`, `minimal`, `workbench`, `compact`) |
| `s` | Open Settings overlay (Execution Mode, Preferred Repo, Layout, Theme, Icons) |
| `?` | Toggle Help overlay |
| `Esc` | Exit search / reset filter / close overlay (never quits app) |
| `q` / `Ctrl-c` | Quit application |

---

## Configuration & State (XDG Paths)

- Config: `~/.config/pkgmgr/config.toml`
- Cache: `~/.cache/pkgmgr/` (atomic GOB catalog cache + `checkup-db` temp sync)
- History & Backups: `~/.local/state/pkgmgr/history.log` and `~/.local/state/pkgmgr/backups/`

Example `config.toml`:

```toml
[general]
execution_mode = "non_interactive" # non_interactive | interactive
remove_flags = "-Rs"               # -Rs | -Rns | -R
ui_variant = "modern"              # modern | minimal | workbench | compact
icon_mode = "auto"                 # auto | nerd | unicode | ascii
theme_mode = "terminal"            # terminal | high_contrast | mono
cache_ttl_seconds = 86400
protected_packages = ["base", "base-devel", "pacman", "glibc", "systemd", "filesystem", "bash", "sudo"]

[priorities]
pacman_repo_order = []
preferred_repo = "auto"
explicit_repo_prefix = true
```

---

## Architecture & Development

See [AGENTS.md](AGENTS.md) for package boundaries, backend extension guides, and Podman integration tests (`./scripts/test-podman.sh`).

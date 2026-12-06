# Supported Backends & Cross-Distro Matrix

All external commands executed by `rig` backends and runners force `LC_ALL=C` and `LANG=C` so localized output never breaks parsers. Every distro backend also implements conservative `ProtectedPackages` detection (core init, C runtime, package manager binaries, and active running kernel packages) to lock dangerous removals behind an explicit `CONFIRM` prompt.

---

## Backend Capability Matrix

| Backend | Distros / Sources | Discovery & Query Tools | Repo / Remote Priority Mechanism | Verification Coverage |
|---|---|---|---|---|
| `arch` | Arch, Omarchy, CachyOS, EndeavourOS, Manjaro | `pacman`, `pacman-conf`, optional `expac` & `checkupdates` | Reorders `[repo]` sections in `/etc/pacman.conf` preserving `[options]`, comments, `Server`, `Include`, `SigLevel`; validates via `pacman-conf --config <tmp> --repo-list` | Unit tests + `archlinux:latest` Podman live tests |
| `aur` | Arch-based hosts with `yay` or `paru` | ETag-cached `packages-meta-ext-v1.json.gz`, AUR RPC v5, `yay`/`paru` (browse/inspect/remove works without helper) | N/A (tiered after native `pacman` repos in `All`) | Unit tests + host read-only + `archlinux:latest` Podman tests |
| `flatpak` | Any Linux distro with `flatpak` | `flatpak remotes/list/remote-ls --columns=...:full`, `remote-info`, `info` | `flatpak remote-modify [--user\|--system] --prio=<N>` (higher number wins; ordered highest first) | Fixture unit tests + host read-only |
| `apt` | Debian, Ubuntu, Linux Mint | `apt-cache dumpavail`, `apt-cache policy`, `dpkg-query`, `apt-mark showmanual`, `apt-get -s` | Writes `/etc/apt/preferences.d/99-rig.pref` `Pin-Priority` stanzas cleanly | Fixture unit tests + `debian:bookworm-slim` Podman & Distrobox |
| `dnf` | Fedora, RHEL, Rocky, Alma | `dnf` / `dnf5` (`repoquery`, `check-update`, `info`), `rpm -qa/-ql` | Updates `priority=<N>` in `/etc/yum.repos.d/*.repo` or `/etc/dnf/repos.override.d/99-rig.repo` (DNF5 vendor `/usr/share/dnf5/repos.d`) | Unit tests (DNF4 & DNF5) + `fedora:latest` Podman tests |
| `zypper` | openSUSE Tumbleweed / Leap | `zypper --xmlout se -s`, `zypper --xmlout lu`, `zypper -x lr`, `rpm -q/-ql` | `zypper --non-interactive mr -p <N> <alias>` (lower number = higher priority; backup snapshots recorded) | XML parser unit tests + `opensuse/tumbleweed` Podman tests |
| `apk` | Alpine Linux | `apk list -a`, `apk list -I`, `apk list -u`, `apk info -a` | Reorders repository URL lines in `/etc/apk/repositories` preserving comments & blank lines | Unit tests + `alpine:latest` Podman & Distrobox |
| `snap` | Ubuntu / systems with `snapd` | `snap list`, `snap find`, `snap refresh --list`, `snap info` | Uses `--classic` confinement flag where package metadata requires it | Unit tests + mocked fixture coverage |

---

## Cache Cleanup Matrix (`BuildCleanupCacheMode`)

Every backend supporting cache cleanup distinguishes between **Smart Clean** (`CacheCleanSmart`) and **Full Purge** (`CacheCleanFull`):

| Backend | Smart Clean (`rig clean-cache`) | Full Purge (`rig clean-cache --full`) | Special Pre-Steps & Behavior |
|---|---|---|---|
| `arch` | `paccache -rk2` (plus `-c <dir>` for custom `CacheDir`s) or fallback `pacman -Sc --noconfirm` | `pacman -Scc` (PTY prompt auto-confirm when non-interactive) | Always runs pre-cleanup `find <cacheDirs...> -maxdepth 1 -mindepth 1 -type d -name download-* -exec rm -rf -- {} +` when leftover incomplete `download-*` directories exist so `pacman -Scc` never fails with `Is a directory` |
| `aur` | `<yay\|paru> -Sc --aur` (with `--color never --noconfirm` when non-interactive) | `<yay\|paru> -Scc --aur` (with `--color never --noconfirm` when non-interactive) | Operates cleanly under user privileges (`NeedsRoot: false`) |
| `apt` | `apt-get autoclean -y` (`DEBIAN_FRONTEND=noninteractive`) | `apt-get clean` | Elevated via `sudo`/`doas` when non-root |
| `dnf` | `dnf clean packages` | `dnf clean all` | Supports both `dnf5` and `dnf` binaries |
| `zypper` | `zypper --non-interactive clean` | `zypper --non-interactive clean --all` | Elevated via `sudo`/`doas` when non-root |
| `apk` | `apk cache clean` | `apk cache purge` | Elevated via `sudo`/`doas` when non-root |
| `flatpak` | `flatpak uninstall --unused` (`--user` / `--system`) | `flatpak uninstall --unused` (`--user` / `--system`) | Runs separately per detected active scope (`user`, `system`) |
| `snap` | Removes disabled Snap revisions (`snap remove <name> --revision=<rev>`) | Removes disabled Snap revisions (`snap remove <name> --revision=<rev>`) | Only targets revisions marked `disabled` |

---

## Omarchy Upgrade Guard & Kernel Protection

### Omarchy Guard Detection & Default-Safe Handling
`internal/backend/detect.go` sets `HasOmarchyGuard = true` when all three hold:
1. `pacman` exists on `$PATH`.
2. `/etc/pacman.d/hooks/00-omarchy-update-guard.hook` or `/usr/share/libalpm/hooks/00-omarchy-update-guard.hook` exists.
3. `omarchy-update-pacman-guard` or `omarchy` exists on `$PATH`.

When an Arch upgrade transaction is built on an Omarchy host:
- **Default**: Blocking is active; TUI Confirm modal displays the Omarchy warning and rejects `Enter` until either the user runs `omarchy update` externally or explicitly toggles bypass (`[b]`). CLI `rig update` refuses unless `--bypass-omarchy-hook` is passed.
- **Explicit Bypass**: Toggling `[b]` or passing `--bypass-omarchy-hook` marks `CommandSpec.BypassOmarchyGuard = true`, wrapping direct elevation with `env OMARCHY_ALLOW_DIRECT_PACMAN=1` and injecting a `sudo-wrap.sh` helper via `PACMAN_AUTH` for `yay`/`paru` so `sudo`'s `env_reset` does not strip the variable.

### Running Kernel & System Package Protection
In addition to `[general].protected_packages` in `config.toml`:
- Arch reads `HoldPkg` entries via `pacman-conf HoldPkg` AND queries `pacman -Qoq /usr/lib/modules/$(</proc/sys/kernel/osrelease)` to dynamically protect the currently booted kernel package even if it is not listed in `HoldPkg`.
- APT, DNF, Zypper, and APK similarly protect core init, C libraries, package managers, and the active running kernel package.

---

## Network Probe Mirror Resolution (`internal/backend/network.go`)

`ResolveProbeTargetFromPaths` picks a zero-ICMP TCP reachability target in strict precedence order:
1. `[network].host` in `config.toml` (explicit user override)
2. Arch `/etc/pacman.conf` `[repo]` `Server` entries or included mirrorlist globs
3. APT `/etc/apt/sources.list` and `sources.list.d`
4. DNF `/etc/yum.repos.d/*.repo` `baseurl=` entries
5. Zypper `/etc/zypp/repos.d/*.repo` `baseurl=` entries
6. APK `/etc/apk/repositories` mirror URLs
7. Default fallback: `archlinux.org:443`

---

## Design Invariants

- **Never Auto-Install Missing Tools or Repos**: Backends only activate when the host binary already exists and never add third-party repos (Chaotic-AUR, Flathub, COPR, Packman, CachyOS) unasked.
- **No Partial Upgrades (`pacman -Sy <pkg>`)**: Arch installs use `pacman -S --needed <repo/pkg>`, and updates use full `pacman -Syu`.
- **Non-Destructive Repo Config Edits**: All repository reorders save atomic timestamped backups to `$XDG_STATE_HOME/<app>/backups/` and render unified diffs prior to writing.
- **Non-Scope Platforms**: Explicitly excluded by design are Void Linux (`xbps`), other non-systemd distros beyond Alpine, and image/atomic layers (`rpm-ostree`, `nix`).

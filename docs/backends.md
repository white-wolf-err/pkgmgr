# Supported Backends & Cross-Distro Matrix

All external commands executed by backends enforce `LC_ALL=C` and `LANG=C` so localized strings never break parsers. Every distro backend also implements conservative `ProtectedPackages` detection (core init, C runtime, package manager binaries, and active running kernel packages) to gate dangerous removals behind an explicit `CONFIRM` prompt.

| Backend | Distros / Sources | Discovery & Query Tools | Repo / Remote Priority Mechanism | Verification Coverage |
|---|---|---|---|---|
| `arch` | Arch, Omarchy, CachyOS, EndeavourOS, Manjaro | `pacman`, `pacman-conf`, optional `expac` & `checkupdates` | Reorders `[repo]` sections in `/etc/pacman.conf` preserving `[options]`, comments, `Server`, `Include`, `SigLevel`; validates with `pacman-conf` | Unit tests + `archlinux:latest` Podman live tests |
| `aur` | Arch-based hosts with `yay` or `paru` | ETag-cached `packages-meta-ext-v1.json.gz`, AUR RPC v5, `yay`/`paru` | N/A (tiered after primary pacman repos in `All`) | Unit tests + host read-only + `archlinux:latest` Podman tests |
| `flatpak` | Any Linux distro with `flatpak` | `flatpak remotes/list/remote-ls --columns=...:full`, `remote-info`, `info` | `flatpak remote-modify [--user\|--system] --prio=<N>` (high number wins; ordered highest first) | Fixture unit tests + host read-only (`Flatpak 1.18.4`) |
| `apt` | Debian, Ubuntu, Linux Mint | `apt-cache dumpavail`, `apt-cache policy`, `dpkg-query`, `apt-mark showmanual`, `apt-get -s` | Manages `/etc/apt/preferences.d/99-pkgmgr.pref` `Pin-Priority` stanzas cleanly | Fixture unit tests + `debian:bookworm-slim` Podman & Distrobox |
| `dnf` | Fedora, RHEL, Rocky, Alma | `dnf`/`dnf5` (`repoquery`, `check-update`, `info`), `rpm -qa/-ql` | Updates `priority=<N>` in `/etc/yum.repos.d/*.repo` or `/etc/dnf/repos.override.d/99-pkgmgr.repo` (DNF5 vendor `/usr/share/dnf5/repos.d`) | Unit tests (DNF4 & DNF5) + `fedora:latest` Podman tests |
| `zypper` | openSUSE Tumbleweed / Leap | `zypper --xmlout se -s`, `zypper --xmlout lu`, `zypper -x lr`, `rpm -q/-ql` | `zypper --non-interactive mr -p <N> <alias>` (lower number = higher priority; backup snapshots recorded) | XML parser unit tests + `opensuse/tumbleweed` Podman tests |
| `apk` | Alpine Linux | `apk list -a`, `apk list -I`, `apk list -u`, `apk info -a` | Reorders repository URL lines in `/etc/apk/repositories` preserving comments | Unit tests + `alpine:latest` Podman & Distrobox |
| `snap` | Ubuntu / systems with `snapd` | `snap list`, `snap find`, `snap refresh --list`, `snap info` | Uses classic confinement flags (`--classic`) where required | Unit tests + mocked fixture coverage |

## Design Invariants

- **Never Auto-Install Missing Tools or Repos**: Backends only activate when the host binary already exists and never add third-party repos (Chaotic-AUR, Flathub, COPR, Packman, CachyOS) automatically.
- **No Partial Upgrades (`pacman -Sy <pkg>`)**: Arch installs use `pacman -S --needed <repo/pkg>`, and updates use full `pacman -Syu`.
- **Non-Destructive Repo Config Edits**: All repository reorders save atomic timestamped backups to `$XDG_STATE_HOME/<app>/backups/` and render unified diffs prior to writing.
- **Non-Scope Platforms**: Explicitly excluded by design are Void Linux (`xbps`), other non-systemd distros beyond Alpine, and image/atomic layers (`rpm-ostree`, `nix`).

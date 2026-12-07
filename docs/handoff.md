# Project Handoff & Context Brief (`rig`)

> **Purpose**: Self-contained onboarding brief for any engineer or AI agent starting cold without prior conversation history. It explains **what this project is**, **why it exists**, **how it is built and tested**, **what is shipped in `v1.0.0`**, and **what architectural rules must never break**.
>
> Companion docs in this repository:
> - [`README.md`](../README.md) — showcase, installation, quick-start, and feature overview
> - [`docs/user-guide.md`](user-guide.md) — complete end-user manual (TUI workflows, keybindings, Search DSL, CLI, `fzf-tab`, config, troubleshooting)
> - [`AGENTS.md`](../AGENTS.md) — architecture boundaries, non-negotiable invariants, and verification commands
> - [`docs/architecture.md`](architecture.md) & [`docs/backends.md`](backends.md) — subsystem internals, Mermaid architecture diagram, and cross-distro capability matrix

---

## 1. Origin, Naming & Baseline State

- **Origin**: Evolved from four standalone Bash + `fzf` + `gum` + `bat` scripts (now retired and replaced by the static `rig` Go binary) originally created on an **Omarchy** (Arch-based) workstation.
- **Current Product**: A **single, static Go binary (`CGO_ENABLED=0`)** built on the **Charm v2** stack (`charm.land/bubbletea/v2`, `charm.land/lipgloss/v2`, `charm.land/bubbles/v2`, `charm.land/cvt`) providing:
  - A **Vim-first 4-tab TUI** (`1 Install`, `2 Remove`, `3 Updates`, `4 Repos`) with 4 switchable layout variants (`modern`, `minimal`, `workbench`, `compact`) and a live **cyber-terminal network telemetry HUD** in the header.
  - A **full headless CLI** (`install`, `remove`, `update`, `search`, `info`, `list`, `orphans`, `clean-cache`, `reinstall`, `reinstall-all`, `repos`, `pick`, `completion`, `__complete`) with `--installer` / `--native` auto-routing and `fzf`/`fzf-tab` completion integration.
- **Identity & Release Baseline**:
  - Binary & app name: **`rig`** (`internal/appmeta/meta.go`: `Name = "rig"`, `RepoOwner = "white-wolf-err"`, `RepoName = "rig"`; Go module path: `github.com/white-wolf-err/rig`).
  - GitHub Remote: `https://github.com/white-wolf-err/rig.git`
  - Stable Release Baseline: **`v1.0.0`**, with automated multi-arch GitHub Release artifacts (`rig-linux-amd64`/`arm64` binaries, `.zip`, `.tar.gz`, `.tar.xz`, `.tar.zst`, `.deb`, `.rpm`, `.apk`, `.pkg.tar.zst`, `SHA256SUMS`) built via `.github/workflows/release.yml` and `packaging/nfpm.yaml`.

---

## 2. Core User Design Philosophy & Non-Negotiable Rules

1. **Zero UI-to-Shell Coupling**: `internal/app/*` and `internal/ui/*` must NEVER invoke `exec.Command` directly or shell out to `fzf`, `gum`, or `bat` for TUI rendering. All OS interactions flow through `internal/backend` and `internal/runner`. *(Headless CLI interactive selection in `internal/cli/fzf.go` intentionally integrates `fzf` when present, with a clean TTY fallback.)*
2. **Never Auto-Install Dependencies or Third-Party Repos**: Never run `pacman -S` / `apt install` to install helpers, and never configure external repos (CachyOS, Chaotic-AUR, Flathub, COPR, Packman, PPA) unasked. Backends detect host tools (`internal/backend/detect.go`) and degrade cleanly if helpers are absent.
3. **Non-Interactive Default + Optional Interactive PTY**: Both TUI and CLI transactions default to non-interactive execution (`--noconfirm` / `-y` / `--noninteractive`) with streamed real-time output and honest progress states (avoiding stale `0/N` commit counters). Pressing `-i`/`--interactive` (or `r` on a failed TUI transaction) enters true interactive PTY mode via `charm.land/cvt`.
4. **Privilege Elevation Without Weakening `sudoers`**: Never write `NOPASSWD` rules to `/etc/sudoers`. `internal/runner` probes `sudo -n true` inside a detached session (`Setsid: true`), prompts once per session (`ModalSudoPrompt` or TTY prompt), and isolates credentials in a temporary `0700` `SUDO_ASKPASS` helper reading `$RIG_SUDO_PASS`.
5. **Omarchy Upgrade Guard (`00-omarchy-update-guard.hook`)**: On Omarchy hosts, full Arch upgrades refuse to execute `pacman -Syu` directly by default—explaining the hook and pointing the user to `omarchy update`. Bypass requires explicit opt-in (`[b]` in TUI Confirm modal or `--bypass-omarchy-hook` in CLI), routed through `env OMARCHY_ALLOW_DIRECT_PACMAN=1` / `sudo-wrap.sh`.
6. **Canonical Identity & No Partial Upgrades**: Every package is keyed by `(Backend, Repo, Scope, Name)`. Never construct `pacman -Sy <pkg>`; always reconcile installed/updatable state from `pacman -Q`/`checkupdates`, never from `pacman -Sl` `[installed: ...]` hints.
7. **True Terminal Palette Inheritance**: Theme styles strictly use ANSI 0–15 + `NoColor{}` (`internal/ui/theme/`). The cyber-terminal network widget blends shades dynamically using `OSC 4` + `tea.BackgroundColorMsg` with ANSI fallback—zero hardcoded hex themes.
8. **Explicit Non-Scope**: Void (`xbps`), other non-systemd distros beyond Alpine, and atomic/image OS layers (`rpm-ostree`, `nix`) remain explicitly out of scope.

---

## 3. Subsystem Map (`v1.0.0`)

- **`cmd/rig/main.go`** — Entrypoint, `cli.ParseArgs`, `--allow-root` container guard, `$XDG_RUNTIME_DIR/rig.lock` single-instance `flock`, OS/capability detection, crash-recovery startup (`ReconcileStaleRuns`), signal trapping, and TUI/CLI dispatch.
- **`internal/appmeta/`** — Centralized binary name, tagline, GitHub metadata, and `-ldflags` build variables.
- **`internal/config/`** — TOML loader/writer (`$XDG_CONFIG_HOME/rig/config.toml`) covering `[general]`, `[priorities]`, and `[network]`.
- **`internal/cache/`** — Atomic GOB store keyed per distro (`$XDG_CACHE_HOME/rig/catalog-<distro>.gob`, schema `v5`).
- **`internal/history/`** — Structured JSONL (`history.log`), plain text (`operations.log`), pre-exec crash marker (`active_run.json` checked via `/proc/<pid>`), and SHA-256 verified config backup snapshots (`backups/`).
- **`internal/search/`** — Sharded parallel `fzf` `FuzzyMatchV2` engine with pooled `algo.Slab`s, gen-ID/context cancellation, native/preferred-repo tiering, and forgiving inline filter DSL (`[repo]`, `repo:`, `backend:`, `source:`, `from:`, `is:`, `@status`, `size:`).
- **`internal/backend/`** — Core domain interfaces, `/etc/os-release` probe (`detect.go`), sentinel PID + `/proc/locks` kernel advisory lock checks (`lock.go`), TCP mirror probe & distro mirror resolution (`network.go`), `MultiProvider` (`registry.go`), `MultiRepoManager` (`repo_manager.go`), and 8 backend subpackages (`arch`, `aur`, `flatpak`, `apt`, `dnf`, `zypper`, `snap`, `apk`), including `BuildCleanupCacheMode` Smart vs Full cache purging (`download-*` pre-clean on Arch).
- **`internal/netstatus/`** — Pure HUD animation state machine (`machine.go`: `WidgetWidth = 30`, `66ms` ticks, `400ms` degraded latency threshold, `2`-failure offline threshold, `reel`/`minimal`/`telemetry`/`static` modes).
- **`internal/runner/`** — Non-interactive PTY executor, `cvt` interactive PTY, unified output/size progress parser, `SUDO_ASKPASS` / `doas` auth, and `OMARCHY_ALLOW_DIRECT_PACMAN=1` wrapper.
- **`internal/cli/`** — Subcommand parser (`parse.go`), ANSI-16 / `CLICOLOR_FORCE=1` formatter (`format.go`), source resolution (`sources.go`), catalog loading & state reconciliation (`catalog.go`), cross-distro target resolution (`resolve.go`), fast single-package `info` (`tryFastInfo`) & subcommands (`run.go`), headless runner/summary (`exec.go`), `fzf` picker (`fzf.go`), local fast `__complete` engine (`complete.go`), and completion script generator (`completion_scripts.go`).
- **`completions/`** — Checked-in completions for Zsh (`_rig`, including vectorized `compadd -Q -U`, `#compdef rig aur install remove`, `fzf-tab` preview config, and `Ctrl-X Ctrl-P`), Bash (`rig.bash`), Fish (`rig.fish`), and Nushell (`rig.nu`).
- **`internal/ui/` & `internal/app/`** — Theme/icons, widgets (`components/netstatus.go`, `widgets.go`), 4 views, modals, Bubble Tea v2 root model (`model.go`, `keymap.go`), modular Update handlers (`update.go`, `update_keys.go`, `update_sync.go`, `update_tx.go`), 4 layout variants (`view.go`, `layout_variants.go`), `OSC 4` + `BackgroundColorMsg` resolver, and `bodyRenderKey` O(1) header-tick body cache (`netstatus.go`).

---

## 4. Verification, CI & Release Workflow

- **Local Unit + Race Suite**:
  ```bash
  go vet ./...
  go test -race ./...
  ./scripts/build.sh --install
  ldd ./bin/rig   # must report static / not a dynamic executable
  ```
- **Container Integration Suites** (safe rootless Podman & Distrobox environments):
  ```bash
  ./scripts/test-podman.sh       # Arch/AUR, Alpine, Debian, Fedora, openSUSE + PTY TUI smoke
  ./scripts/test-distrobox.sh    # Non-root Alpine & Debian E2E checks
  ```
- **Host Read-Only Verification** (never mutates the host):
  ```bash
  ./bin/rig --backends
  ./bin/rig --dry-run
  RIG_ALLOW_LIVE_HOST_READONLY=1 go test -count=1 -tags integration -v ./internal/backend/aur ./internal/backend/flatpak
  ```
- **GitHub Actions**:
  - `.github/workflows/ci.yml`: Runs `gofmt -l .` check, `go vet ./...`, `GOOS=darwin go vet ./...`, `go test -race ./...`, and `./scripts/build.sh`.
  - `.github/workflows/release.yml`: Triggers on pushed `v*` tags, runs `go test -race ./...`, builds `amd64`/`arm64` static binaries + `.tar.gz` + `SHA256SUMS` via `make release-artifacts`, and publishes a GitHub Release.

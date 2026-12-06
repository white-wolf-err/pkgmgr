#!/usr/bin/env bash
set -euo pipefail

# Runs real cross-distro package & repo mutation integration tests inside
# ephemeral rootless Podman containers (never modifies the host OS).
# Usage:
#   ./scripts/test-podman.sh           # Arch + Alpine + Debian + Fedora + openSUSE
#   ./scripts/test-podman.sh arch      # Only Arch/AUR

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
TMP_BIN_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_BIN_DIR"' EXIT

if ! command -v podman >/dev/null 2>&1; then
    echo "Error: podman is required to run container integration tests." >&2
    exit 1
fi

TARGET="${1:-all}"
cd "$ROOT_DIR"

echo "==> Building static binary and integration test binaries..."
./scripts/build.sh
CGO_ENABLED=0 go test -c -tags integration ./internal/backend/arch -o "$TMP_BIN_DIR/arch-integration.test"
CGO_ENABLED=0 go test -c -tags integration ./internal/backend/aur -o "$TMP_BIN_DIR/aur-integration.test"
CGO_ENABLED=0 go test -c -tags integration ./internal/backend/apt -o "$TMP_BIN_DIR/apt-integration.test"
CGO_ENABLED=0 go test -c -tags integration ./internal/backend/dnf -o "$TMP_BIN_DIR/dnf-integration.test"
CGO_ENABLED=0 go test -c -tags integration ./internal/backend/apk -o "$TMP_BIN_DIR/apk-integration.test"
CGO_ENABLED=0 go test -c -tags integration ./internal/backend/zypper -o "$TMP_BIN_DIR/zypper-integration.test"
cp "$ROOT_DIR/bin/rig" "$TMP_BIN_DIR/rig"

run_pty_tui_smoke() {
    local image="$1"
    local prep_cmd="$2"
    local expect_str="$3"
    echo "==> Verifying live TUI boot + tab cycle + quit under PTY inside $image..."
    python3 - "$TMP_BIN_DIR" "$image" "$prep_cmd" "$expect_str" <<'PY'
import os, pty, select, subprocess, sys, time

tmp_dir, image, prep_cmd, expect_str = sys.argv[1:5]
master, slave = pty.openpty()
cmd = f"{prep_cmd} && exec /opt/rig-test/rig --allow-root --dry-run"
proc = subprocess.Popen(
    [
        "podman", "run", "--rm", "-it",
        "-v", f"{tmp_dir}:/opt/rig-test:ro,Z",
        image,
        "sh", "-ceu", cmd,
    ],
    stdin=slave, stdout=slave, stderr=slave, close_fds=True,
)
os.close(slave)

buf = b""
sent_tabs = False
sent_quit = False
deadline = time.time() + 90
while time.time() < deadline:
    r, _, _ = select.select([master], [], [], 0.25)
    if r:
        try:
            chunk = os.read(master, 4096)
            if not chunk:
                break
            buf += chunk
            if not sent_tabs and (b"1 Install" in buf or expect_str.encode() in buf):
                time.sleep(0.35)
                os.write(master, b"2341")
                sent_tabs = True
            elif sent_tabs and not sent_quit:
                time.sleep(0.35)
                os.write(master, b"q")
                sent_quit = True
        except OSError:
            break
    if proc.poll() is not None:
        break

rc = proc.wait(timeout=15)
os.close(master)
assert sent_quit, f"TUI never rendered expected screen in {image}; output={buf[-600:]!r}"
assert rc == 0, f"expected exit 0 from TUI dry-run in {image}, got {rc}; output={buf[-600:]!r}"
print(f"PTY TUI boot + tab cycle + quit verified inside {image} (exit 0)")
PY
}

if [[ "$TARGET" == "all" || "$TARGET" == "arch" ]]; then
    echo "==> Running ephemeral archlinux:latest live pacman, AUR, & repo reorder suite..."
    podman run --rm \
        -v "$TMP_BIN_DIR:/opt/rig-test:ro,Z" \
        -e RIG_ALLOW_LIVE_CONTAINER_TEST=1 \
        docker.io/library/archlinux:latest \
        bash -ceu '
            pacman -Sy --noconfirm >/dev/null
            /opt/rig-test/rig --version
            /opt/rig-test/rig --allow-root --backends
            /opt/rig-test/rig --allow-root search jq | grep -q jq
            /opt/rig-test/rig --allow-root install --dry-run jq | grep -q "pacman -S"
            /opt/rig-test/rig --allow-root reinstall-all --dry-run | grep -q "Reinstall All"
            /opt/rig-test/rig --allow-root clean-cache --dry-run | grep -qE "paccache -rk2|pacman -Sc"
            /opt/rig-test/rig --allow-root clean-cache --full --dry-run | grep -q "pacman -Scc"
            /opt/rig-test/arch-integration.test -test.v
            mkdir -p /var/cache/pacman/pkg/download-podmanStale
            touch /var/cache/pacman/pkg/rig-podman-dummy.pkg.tar.zst
            /opt/rig-test/rig --allow-root clean-cache --full
            test ! -e /var/cache/pacman/pkg/rig-podman-dummy.pkg.tar.zst
            test ! -e /var/cache/pacman/pkg/download-podmanStale
            /opt/rig-test/aur-integration.test -test.v
        '
    run_pty_tui_smoke "docker.io/library/archlinux:latest" "pacman -Sy --noconfirm >/dev/null" "Arch"
fi

if [[ "$TARGET" == "all" || "$TARGET" == "alpine" ]]; then
    echo "==> Running ephemeral alpine:latest live apk integration suite..."
    podman run --rm \
        -v "$TMP_BIN_DIR:/opt/rig-test:ro,Z" \
        -e RIG_ALLOW_LIVE_CONTAINER_TEST=1 \
        docker.io/library/alpine:latest \
        sh -ceu '
            apk update >/dev/null
            /opt/rig-test/rig --version
            /opt/rig-test/rig --allow-root --backends
            /opt/rig-test/rig --allow-root install jq && command -v jq >/dev/null
            /opt/rig-test/rig --allow-root reinstall jq
            /opt/rig-test/rig --allow-root remove jq
            /opt/rig-test/rig --allow-root clean-cache
            /opt/rig-test/rig --allow-root clean-cache --full
            /opt/rig-test/rig --allow-root orphans
            /opt/rig-test/rig --allow-root reinstall-all --dry-run | grep -q "apk fix --reinstall"
            /opt/rig-test/apk-integration.test -test.v
        '
    run_pty_tui_smoke "docker.io/library/alpine:latest" "apk update >/dev/null" "Alpine"
fi

if [[ "$TARGET" == "all" || "$TARGET" == "debian" ]]; then
    echo "==> Running ephemeral debian:bookworm-slim live apt integration suite..."
    podman run --rm \
        -v "$TMP_BIN_DIR:/opt/rig-test:ro,Z" \
        -e RIG_ALLOW_LIVE_CONTAINER_TEST=1 \
        docker.io/library/debian:bookworm-slim \
        sh -ceu '
            apt-get update -qq >/dev/null
            /opt/rig-test/rig --version
            /opt/rig-test/rig --allow-root --backends
            /opt/rig-test/rig --allow-root list | grep -q bash
            /opt/rig-test/rig --allow-root install --dry-run nano | grep -q "apt-get install -y nano"
            /opt/rig-test/rig --allow-root reinstall-all --dry-run | grep -q "apt-get install --reinstall"
            /opt/rig-test/rig --allow-root clean-cache --dry-run | grep -q "apt-get autoclean"
            /opt/rig-test/rig --allow-root clean-cache --full --dry-run | grep -q "apt-get clean"
            mkdir -p /var/cache/apt/archives/partial
            touch /var/cache/apt/archives/partial/rig-tmp.deb /var/cache/apt/archives/rig-old_1.0_all.deb
            /opt/rig-test/rig --allow-root clean-cache
            /opt/rig-test/rig --allow-root clean-cache --full
            test ! -e /var/cache/apt/archives/rig-old_1.0_all.deb
            test ! -e /var/cache/apt/archives/partial/rig-tmp.deb
            /opt/rig-test/rig --allow-root orphans
            /opt/rig-test/apt-integration.test -test.v
        '
    run_pty_tui_smoke "docker.io/library/debian:bookworm-slim" "apt-get update -qq >/dev/null" "Debian"
fi

if [[ "$TARGET" == "all" || "$TARGET" == "fedora" ]]; then
    echo "==> Running ephemeral fedora:latest live dnf5 integration suite..."
    podman run --rm \
        -v "$TMP_BIN_DIR:/opt/rig-test:ro,Z" \
        -e RIG_ALLOW_LIVE_CONTAINER_TEST=1 \
        registry.fedoraproject.org/fedora:latest \
        sh -ceu '
            /opt/rig-test/rig --version
            /opt/rig-test/rig --allow-root --backends
            /opt/rig-test/rig --allow-root list | grep -q bash
            /opt/rig-test/rig --allow-root repos | grep -q fedora
            ! /opt/rig-test/rig --allow-root reinstall-all --dry-run | grep -q gpg-pubkey
            /opt/rig-test/rig --allow-root clean-cache --dry-run | grep -q "clean packages"
            /opt/rig-test/rig --allow-root clean-cache --full --dry-run | grep -q "clean all"
            /opt/rig-test/dnf-integration.test -test.v
            mkdir -p /var/cache/libdnf5/rigtest/packages
            touch /var/cache/libdnf5/rigtest/packages/rig-dummy.rpm
            /opt/rig-test/rig --allow-root clean-cache
            /opt/rig-test/rig --allow-root clean-cache --full
            test ! -e /var/cache/libdnf5/rigtest/packages/rig-dummy.rpm
            /opt/rig-test/rig --allow-root orphans
        '
    run_pty_tui_smoke "registry.fedoraproject.org/fedora:latest" "true" "Fedora"
fi

if [[ "$TARGET" == "all" || "$TARGET" == "opensuse" ]]; then
    echo "==> Running ephemeral opensuse/tumbleweed live zypper integration suite..."
    podman run --rm \
        -v "$TMP_BIN_DIR:/opt/rig-test:ro,Z" \
        -e RIG_ALLOW_LIVE_CONTAINER_TEST=1 \
        registry.opensuse.org/opensuse/tumbleweed:latest \
        sh -ceu '
            /opt/rig-test/rig --version
            /opt/rig-test/rig --allow-root --backends
            /opt/rig-test/rig --allow-root list | grep -q bash
            /opt/rig-test/rig --allow-root repos | grep -q repo-oss
            ! /opt/rig-test/rig --allow-root reinstall-all --dry-run | grep -q gpg-pubkey
            /opt/rig-test/rig --allow-root clean-cache --dry-run | grep -q "zypper --non-interactive clean"
            /opt/rig-test/rig --allow-root clean-cache --full --dry-run | grep -q "clean --all"
            /opt/rig-test/zypper-integration.test -test.v
            mkdir -p /var/cache/zypp/packages/repo-oss/x86_64
            touch /var/cache/zypp/packages/repo-oss/x86_64/rig-dummy.rpm
            /opt/rig-test/rig --allow-root clean-cache
            /opt/rig-test/rig --allow-root clean-cache --full
            test ! -e /var/cache/zypp/packages/repo-oss/x86_64/rig-dummy.rpm
            /opt/rig-test/rig --allow-root orphans
        '
    run_pty_tui_smoke "registry.opensuse.org/opensuse/tumbleweed:latest" "true" "openSUSE"
fi

echo "==> All requested Podman integration suites passed!"

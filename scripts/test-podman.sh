#!/usr/bin/env bash
set -euo pipefail

# Runs real Arch Linux package & repo mutation integration tests inside an
# ephemeral rootless Podman container (never modifies the host OS).

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
TMP_BIN_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_BIN_DIR"' EXIT

if ! command -v podman >/dev/null 2>&1; then
    echo "Error: podman is required to run container integration tests." >&2
    exit 1
fi

cd "$ROOT_DIR"

echo "==> Building static binary and integration test binary..."
./scripts/build.sh
CGO_ENABLED=0 go test -c -tags integration ./internal/backend/arch -o "$TMP_BIN_DIR/arch-integration.test"
cp "$ROOT_DIR/bin/pkgmgr" "$TMP_BIN_DIR/pkgmgr"

echo "==> Running ephemeral archlinux:latest live pacman & repo reorder integration suite..."
podman run --rm \
    -v "$TMP_BIN_DIR:/opt/pkgmgr-test:ro,Z" \
    -e PKGMGR_ALLOW_LIVE_CONTAINER_TEST=1 \
    docker.io/library/archlinux:latest \
    bash -ceu '
        pacman -Sy --noconfirm >/dev/null
        /opt/pkgmgr-test/pkgmgr --version
        /opt/pkgmgr-test/arch-integration.test -test.v
    '

echo "==> Verifying live TUI boot + quit under PTY inside archlinux:latest..."
python3 - "$TMP_BIN_DIR" <<'PY'
import os, pty, select, subprocess, sys, time

tmp_dir = sys.argv[1]
master, slave = pty.openpty()
proc = subprocess.Popen(
    [
        "podman", "run", "--rm", "-it",
        "-v", f"{tmp_dir}:/opt/pkgmgr-test:ro,Z",
        "docker.io/library/archlinux:latest",
        "bash", "-ceu",
        "pacman -Sy --noconfirm >/dev/null && exec /opt/pkgmgr-test/pkgmgr --allow-root --dry-run",
    ],
    stdin=slave, stdout=slave, stderr=slave, close_fds=True,
)
os.close(slave)

buf = b""
sent_quit = False
deadline = time.time() + 45
while time.time() < deadline:
    r, _, _ = select.select([master], [], [], 0.25)
    if r:
        try:
            chunk = os.read(master, 4096)
            if not chunk:
                break
            buf += chunk
            if not sent_quit and (b"Install" in buf or b"Arch" in buf):
                time.sleep(0.3)
                os.write(master, b"q")
                sent_quit = True
        except OSError:
            break
    if proc.poll() is not None:
        break

rc = proc.wait(timeout=10)
os.close(master)
assert sent_quit, f"TUI never rendered expected screen; output={buf[-600:]!r}"
assert rc == 0, f"expected exit 0 from TUI dry-run, got {rc}; output={buf[-600:]!r}"
print("PTY TUI boot + quit verified inside archlinux:latest (exit 0)")
PY

echo "==> Podman integration tests passed!"

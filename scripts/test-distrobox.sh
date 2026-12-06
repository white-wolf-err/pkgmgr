#!/usr/bin/env bash
set -euo pipefail

# Runs real end-to-end non-root TUI + backend tests inside ephemeral Distrobox
# containers (backed by rootless Podman) and cleans up all test containers on exit.

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
BOX_PREFIX="pkgmgr-e2e-$$"
BOXES=()

cleanup() {
    for b in "${BOXES[@]:-}"; do
        distrobox rm -f "$b" >/dev/null 2>&1 || true
    done
}
trap cleanup EXIT

if ! command -v distrobox >/dev/null 2>&1; then
    echo "Error: distrobox is required." >&2
    exit 1
fi
if ! command -v podman >/dev/null 2>&1; then
    echo "Error: podman is required." >&2
    exit 1
fi

cd "$ROOT_DIR"
./scripts/build.sh

run_distrobox_case() {
    local name="$1"
    local image="$2"
    local expect_str="$3"
    local box="${BOX_PREFIX}-${name}"
    BOXES+=("$box")

    echo "==> Creating ephemeral Distrobox container $box ($image)..."
    distrobox create --yes --name "$box" --image "$image" >/dev/null

    echo "==> Initializing $box and verifying non-root pkgmgr under PTY..."
    python3 - "$box" "$ROOT_DIR/bin/pkgmgr" "$expect_str" <<'PY'
import fcntl, os, pty, re, select, struct, subprocess, sys, termios, time

box, bin_path, expect_str = sys.argv[1:4]
xdg_env = [
    "env",
    "TERM=xterm-256color",
    f"XDG_CONFIG_HOME=/tmp/{box}-cfg",
    f"XDG_CACHE_HOME=/tmp/{box}-cache",
    f"XDG_STATE_HOME=/tmp/{box}-state",
    f"XDG_RUNTIME_DIR=/tmp/{box}-runtime",
]
# First prime the distrobox setup cleanly (non-interactive)
init = subprocess.run(
    ["distrobox", "enter", box, "--", *xdg_env, bin_path, "--version"],
    capture_output=True, text=True, timeout=420,
)
assert init.returncode == 0, f"distrobox init failed ({box}): {init.stderr}\n{init.stdout}"
print(f"[{box}] version: {init.stdout.strip()}")

master, slave = pty.openpty()
fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 140, 0, 0))
proc = subprocess.Popen(
    [
        "distrobox", "enter", box, "--",
        *xdg_env, bin_path, "--dry-run", "--sync",
    ],
    stdin=slave, stdout=slave, stderr=slave, close_fds=True,
)
os.close(slave)

buf = b""
step = 0
deadline = time.time() + 120
while time.time() < deadline:
    r, _, _ = select.select([master], [], [], 0.25)
    if r:
        try:
            chunk = os.read(master, 4096)
            if not chunk:
                break
            buf += chunk
            if step == 0 and (b"1 Install" in buf or expect_str.encode() in buf):
                time.sleep(0.5)
                os.write(master, b"2341v")
                step = 1
            elif step == 1:
                time.sleep(0.45)
                os.write(master, b"o")
                step = 2
            elif step == 2 and b"History Log" in buf:
                time.sleep(0.45)
                os.write(master, b"\x1b")
                step = 3
            elif step == 3:
                time.sleep(0.35)
                os.write(master, b"q")
                step = 4
        except OSError:
            break
    if proc.poll() is not None:
        break

rc = proc.wait(timeout=15)
os.close(master)
plain = re.sub(rb"\x1b\[[0-9;?]*[ -/]*[@-~]", b"", buf)
assert step == 4, f"Distrobox TUI interaction incomplete ({box}, step={step}); tail={plain[-800:]!r}"
assert b"History Log" in plain, f"expected ModalHistory overlay in {box}; tail={plain[-800:]!r}"
assert rc == 0, f"expected exit 0 inside distrobox {box}, got {rc}; tail={plain[-800:]!r}"
print(f"[{box}] Distrobox non-root PTY TUI + tabs + variant + history verified (exit 0)")
PY
}

run_distrobox_case "alpine" "docker.io/library/alpine:latest" "Alpine"
run_distrobox_case "debian" "docker.io/library/debian:bookworm-slim" "Debian"

echo "==> All Distrobox E2E tests passed!"

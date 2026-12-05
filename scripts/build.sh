#!/usr/bin/env bash
set -euo pipefail

# Manual dependency download and static binary builder for pkgmgr.
# Usage:
#   ./scripts/build.sh              # downloads Go deps, vets, builds ./bin/pkgmgr
#   ./scripts/build.sh --install    # also installs to ~/.local/bin/pkgmgr
#   ./scripts/build.sh --test       # runs go test -race ./... before building

APP_NAME="pkgmgr"
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
BIN_DIR="$ROOT_DIR/bin"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"

DO_INSTALL=0
DO_TEST=0

while [[ $# -gt 0 ]]; do
    case "$1" in
        --install)
            DO_INSTALL=1
            shift
            ;;
        --test)
            DO_TEST=1
            shift
            ;;
        -h|--help)
            cat <<'EOF'
Usage: ./scripts/build.sh [options]

Options:
  --test       Run 'go test -race ./...' before building
  --install    Install built binary into ~/.local/bin (override with INSTALL_DIR)
  -h, --help   Show this help message
EOF
            exit 0
            ;;
        *)
            echo "Unknown option: $1" >&2
            exit 2
            ;;
    esac
done

if ! command -v go >/dev/null 2>&1; then
    cat >&2 <<'EOF'
Error: Go toolchain not found in PATH.
Install Go >= 1.25 for your distribution:
  Arch / Omarchy : sudo pacman -S go
  Debian / Ubuntu: sudo apt install golang-go
  Fedora         : sudo dnf install golang
  openSUSE       : sudo zypper install go
  Alpine         : apk add go
EOF
    exit 1
fi

cd "$ROOT_DIR"

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo "0.1.0-dev")}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo "none")}"
BUILD_DATE="${BUILD_DATE:-$(date -u +"%Y-%m-%dT%H:%M:%SZ")}"

LDFLAGS="-s -w -X github.com/white-wolf-err/pkgmgr/internal/appmeta.Version=${VERSION} -X github.com/white-wolf-err/pkgmgr/internal/appmeta.Commit=${COMMIT} -X github.com/white-wolf-err/pkgmgr/internal/appmeta.BuildDate=${BUILD_DATE}"

echo "==> Downloading Go module dependencies..."
go mod download

echo "==> Running go vet..."
go vet ./...

if [[ "$DO_TEST" -eq 1 ]]; then
    echo "==> Running unit tests..."
    go test -race ./...
fi

echo "==> Building static binary (CGO_ENABLED=0)..."
mkdir -p "$BIN_DIR"
CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o "$BIN_DIR/$APP_NAME" ./cmd/pkgmgr

echo "Built: $BIN_DIR/$APP_NAME ($("$BIN_DIR/$APP_NAME" --version))"

if [[ "$DO_INSTALL" -eq 1 ]]; then
    install -Dm755 "$BIN_DIR/$APP_NAME" "$INSTALL_DIR/$APP_NAME"
    echo "Installed: $INSTALL_DIR/$APP_NAME"
fi

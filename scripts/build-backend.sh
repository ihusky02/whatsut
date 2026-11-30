#!/usr/bin/env bash
set -euo pipefail

SRC_DIR="${1:?SRC_DIR required}"
BUILD_DIR="${2:?BUILD_DIR required}"
INSTALL_DIR="${3:?INSTALL_DIR required}"
TARGET_ARCH="${4:-arm64}"

case "${TARGET_ARCH}" in
    arm64)
        GOARCH_VAL="arm64"
        CC_VAL="aarch64-linux-gnu-gcc"
        ;;
    armhf)
        GOARCH_VAL="arm"
        CC_VAL="arm-linux-gnueabihf-gcc"
        ;;
    amd64)
        GOARCH_VAL="amd64"
        CC_VAL="gcc"
        ;;
    *)
        echo "Unsupported architecture: ${TARGET_ARCH}" >&2
        exit 1
        ;;
esac

# Ensure a recent Go toolchain is available (whatsmeow requires modern Go).
GO_CACHE_DIR="${BUILD_DIR}/go-toolchain"
GO_BIN=""

find_usable_go() {
    for candidate in "${GO_CACHE_DIR}/go/bin/go" "/usr/local/go/bin/go" "$(command -v go 2>/dev/null || true)"; do
        if [[ -n "${candidate}" && -x "${candidate}" ]]; then
            local ver
            ver="$("${candidate}" version | awk '{print $3}' | sed 's/^go//')"
            local major minor
            major="$(echo "${ver}" | cut -d. -f1)"
            minor="$(echo "${ver}" | cut -d. -f2)"
            if [[ "${major}" -gt 1 ]] || [[ "${major}" -eq 1 && "${minor}" -ge 24 ]]; then
                GO_BIN="${candidate}"
                return 0
            fi
        fi
    done
    return 1
}

if ! find_usable_go; then
    echo ">>> Fetching modern Go toolchain for Linux amd64 host..."
    mkdir -p "${GO_CACHE_DIR}"
    HOST_GOARCH="amd64"
    if [[ "$(uname -m)" == "aarch64" ]]; then
        HOST_GOARCH="arm64"
    fi
    GO_LATEST="$(curl -fsSL https://go.dev/VERSION?m=text | head -n 1 | tr -d '\r\n')"
    echo ">>> Downloading ${GO_LATEST}.linux-${HOST_GOARCH}.tar.gz"
    curl -fsSL "https://go.dev/dl/${GO_LATEST}.linux-${HOST_GOARCH}.tar.gz" -o "${GO_CACHE_DIR}/go.tar.gz"
    rm -rf "${GO_CACHE_DIR}/go"
    tar -C "${GO_CACHE_DIR}" -xzf "${GO_CACHE_DIR}/go.tar.gz"
    rm -f "${GO_CACHE_DIR}/go.tar.gz"
    GO_BIN="${GO_CACHE_DIR}/go/bin/go"
fi

echo ">>> Using Go: $("${GO_BIN}" version)"
echo ">>> Cross-compiling whatsut-daemon for linux/${GOARCH_VAL} with CC=${CC_VAL}"

export PATH="$(dirname "${GO_BIN}"):${PATH}"
export GOPATH="${BUILD_DIR}/gopath"
export GOCACHE="${BUILD_DIR}/gocache"
export GOMODCACHE="${BUILD_DIR}/gomodcache"
export GOTOOLCHAIN="auto"
export CGO_ENABLED=1
export GOOS=linux
export GOARCH="${GOARCH_VAL}"
export CC="${CC_VAL}"
if [[ "${GOARCH_VAL}" == "arm" ]]; then
    export GOARM=7
fi

mkdir -p "${GOPATH}" "${GOCACHE}" "${GOMODCACHE}" "${INSTALL_DIR}/bin"

cd "${SRC_DIR}/backend"

# Resolve/sync module dependencies and generate go.sum if needed
if [[ ! -f "go.sum" ]]; then
    "${GO_BIN}" get \
        go.mau.fi/whatsmeow@latest \
        github.com/godbus/dbus/v5@latest \
        github.com/mattn/go-sqlite3@latest \
        google.golang.org/protobuf@latest
fi
"${GO_BIN}" mod tidy

# Build the ARM64 daemon binary with CGO+SQLite support
"${GO_BIN}" build \
    -trimpath \
    -ldflags="-s -w" \
    -o "${INSTALL_DIR}/bin/whatsut-daemon" \
    .

echo ">>> Built backend binary:"
file "${INSTALL_DIR}/bin/whatsut-daemon" || ls -lh "${INSTALL_DIR}/bin/whatsut-daemon"

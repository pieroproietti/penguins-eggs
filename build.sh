#!/usr/bin/env bash
set -euo pipefail

RAW_VERSION="${VERSION:-$(date +%y.%m.%d-%H%M)}"
PKG_VERSION="${RAW_VERSION#v}"
HOST_ARCH="$(go env GOARCH)"

rm -f ./eggs-setup*
if [ "${1:-}" = "--all" ] || [ "${1:-}" = "--release" ]; then
    make release VERSION="${PKG_VERSION}"
    sudo "./dist/eggs-setup-${PKG_VERSION}-${HOST_ARCH}"
else
    make setup VERSION="${PKG_VERSION}" TARGET_ARCH="${HOST_ARCH}"
    sudo "./eggs-setup-${PKG_VERSION}-${HOST_ARCH}"
fi

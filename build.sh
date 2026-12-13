#!/usr/bin/env bash
set -euo pipefail

RAW_VERSION="${VERSION:-$(date +%y.%m.%d-%H%M)}"
PKG_VERSION="${RAW_VERSION#v}"
HOST_ARCH="$(go env GOARCH)"

rm -f ./eggs-setup*
make release VERSION="${PKG_VERSION}"
sudo "./dist/eggs-setup-${PKG_VERSION}-${HOST_ARCH}"

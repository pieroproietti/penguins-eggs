#!/usr/bin/env bash
set -euo pipefail

VERSION="${VERSION:-$(date +%y.%m.%d-%H%M)}"
HOST_ARCH="$(go env GOARCH)"

rm -f ./eggs-setup*
make release VERSION="${VERSION}"
sudo "./dist/eggs-setup-${VERSION}-${HOST_ARCH}"

#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

VERSION="${VERSION:-$(git describe --tags --always 2>/dev/null || echo "devel")}"
LDFLAGS="-s -w -X main.AppVersion=${VERSION}"

echo "==> Compilazione statica di eggs, chef e wizard..."
CGO_ENABLED=0 go build -trimpath -ldflags="${LDFLAGS}" -o eggs ./src/cmd
CGO_ENABLED=0 go build -trimpath -ldflags="${LDFLAGS}" -o chef ./src/cmd/chef
CGO_ENABLED=0 go build -trimpath -ldflags="${LDFLAGS}" -o wizard ./src/cmd/wizard

echo "==> Copia in /usr/bin/{eggs,chef,wizard} e installazione shell completions..."
if [ "$(id -u)" -eq 0 ]; then
    install -m 0755 eggs /usr/bin/eggs
    install -m 0755 chef /usr/bin/chef
    install -m 0755 wizard /usr/bin/wizard
    /usr/bin/eggs completion --install
    /usr/bin/chef completion --install
else
    sudo install -m 0755 eggs /usr/bin/eggs
    sudo install -m 0755 chef /usr/bin/chef
    sudo install -m 0755 wizard /usr/bin/wizard
    sudo /usr/bin/eggs completion --install
    sudo /usr/bin/chef completion --install
fi

echo "==> Installato: $(/usr/bin/eggs version)"
echo "==> Installato: $(/usr/bin/chef version)"
echo "==> Installato: $(/usr/bin/wizard version)"

#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

echo "==> Compilazione statica di eggs..."
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o eggs ./src/cmd

echo "==> Copia in /usr/bin/eggs..."
if [ "$(id -u)" -eq 0 ]; then
    install -m 0755 eggs /usr/bin/eggs
else
    sudo install -m 0755 eggs /usr/bin/eggs
fi

echo "==> Installato: $(/usr/bin/eggs version)"

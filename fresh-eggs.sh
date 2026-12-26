#!/usr/bin/env bash
# fresh-eggs.sh - install or upgrade to the newest penguins-eggs release.
# Usage: ./fresh-eggs.sh [eggs-setup options, e.g. -y or --usr-bin]
# Set FORCE=1 to reinstall the version you already have.
set -euo pipefail

REPO="pieroproietti/penguins-eggs"
API="https://api.github.com/repos/$REPO/releases?per_page=10"

die() { echo "fresh-eggs: $*" >&2; exit 1; }

case "$(uname -m)" in
  x86_64|amd64)        arch=amd64 ;;
  aarch64|arm64)       arch=arm64 ;;
  riscv64)             arch=riscv64 ;;
  loongarch64|loong64) arch=loong64 ;;
  *) die "unsupported architecture: $(uname -m)" ;;
esac

# Newest first. Uses the list, not /releases/latest, so pre-releases count too.
json=$(curl -fsSL --retry 3 -H 'Accept: application/vnd.github+json' "$API") ||
  die "GitHub API request failed (offline, or over the hourly rate limit)"

# Each asset lists its digest before its download URL.
found=$(printf '%s' "$json" |
  grep -oE '"(digest|browser_download_url)": *("[^"]*"|null)' |
  awk -F'"' -v a="$arch" '
    $2 == "digest" { d = $4 }
    $2 == "browser_download_url" {
      if (!done && $4 ~ ("/eggs-setup-[^/]*-" a "$")) { print $4, d; done = 1 }
      d = ""
    }') || true
[ -n "$found" ] || die "no eggs-setup asset for $arch in recent releases"
read -r url digest <<<"$found"

file=${url##*/}
ver=${file#eggs-setup-}
ver=${ver%-"$arch"}

have=$(eggs version 2>/dev/null | awk '{print $NF}') || true
if [ "${have:-}" = "v$ver" ] && [ "${FORCE:-0}" != 1 ]; then
  echo "penguins-eggs v$ver is already installed."
  exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "Downloading $file (installed: ${have:-none})"
curl -fL --retry 3 -o "$tmp/$file" "$url"

case "${digest:-}" in
  sha256:*) echo "${digest#sha256:}  $tmp/$file" | sha256sum -c - ||
              die "checksum mismatch, not installing" ;;
  *) die "GitHub gave no SHA-256 for $file, not installing" ;;
esac

chmod +x "$tmp/$file"
if [ "$(id -u)" -eq 0 ]; then
  "$tmp/$file" "$@"
else
  sudo "$tmp/$file" "$@"
fi
